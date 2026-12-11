package approval

import (
	"slices"
	"strconv"
	"testing"
	"time"
)

var (
	t0  = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cfg = Config{ApprovalTimeout: 5 * time.Minute, Retention: 10 * time.Minute, DedupeWindow: 10 * time.Minute}
)

func mach(s State, mods ...func(*Machine)) Machine {
	m := Machine{
		Cfg: cfg, ID: "a1", Key: "k1", StepsHash: "h1", Kind: KindAct, State: s,
		DialogOpenedAt: t0, ApprovedAt: t0, EndedAt: t0,
	}
	for _, f := range mods {
		f(&m)
	}
	return m
}

func connected(m *Machine)   { m.Connected = true }
func intent(m *Machine)      { m.IntentWritten, m.Consumed = true, true }
func resolveKind(m *Machine) { m.Kind, m.Target = KindResolve, "i1" }
func job(m *Machine)         { m.Job = true }
func result(r ResultKind) func(*Machine) {
	return func(m *Machine) { m.Result = r }
}
func reason(r string) func(*Machine) { return func(m *Machine) { m.Reason = r } }

func ev(k EventKind) Event { return Event{Kind: k, At: t0.Add(time.Minute)} }
func evAt(k EventKind, d time.Duration) Event {
	return Event{Kind: k, At: t0.Add(d)}
}
func evKey(key, hash string) Event {
	e := ev(EvAct)
	e.Key, e.StepsHash = key, hash
	return e
}
func evID(id string) Event {
	e := ev(EvResumeID)
	e.ID = id
	return e
}
func evDisc(sig int, canPrint bool) Event {
	e := ev(EvCLIDisconnect)
	e.Signal, e.CanPrint = sig, canPrint
	return e
}
func evStep(f StepFacts) Event {
	e := ev(EvIrreversibleStep)
	e.Step = f
	return e
}
func evResolve(f StepFacts) Event {
	e := ev(EvResolveRequest)
	e.Step = f
	return e
}
func evRQ(f RequeryFacts) Event {
	e := ev(EvRequery)
	e.Requery = f
	return e
}
func evDispatch(r ResultKind) Event {
	e := ev(EvDispatchResult)
	e.Dispatch = r
	return e
}
func evTurn(open bool) Event {
	e := ev(EvTurnComes)
	e.DialogCanOpen = open
	return e
}

func goodStep() StepFacts {
	return StepFacts{Ledger: Ledger{Readable: true}, Session: "s1", HelperAvailable: true}
}
func goodRQ() RequeryFacts {
	return RequeryFacts{Ledger: Ledger{Readable: true}, Actionable: true, DigestSame: true, FsyncOK: true}
}
func withEntries(l Ledger, es ...Entry) Ledger { l.Entries = es; return l }

func fx(kinds ...EffectKind) []Effect {
	var out []Effect
	for _, k := range kinds {
		out = append(out, Effect{Kind: k})
	}
	return out
}

func out(row string, next State, st Status, exit int, eff ...Effect) Outcome {
	return Outcome{Row: row, Next: next, Status: st, Exit: exit, Effects: eff}
}
func (o Outcome) why(r string) Outcome { o.Reason = r; return o }
func (o Outcome) newKey() Outcome      { o.Notes = []string{NoteUseNewKey}; return o }
func (o Outcome) withID() Outcome      { o.IncludesID = true; return o }

type tc struct {
	name     string
	m        Machine
	ev       Event
	want     Outcome
	consumed bool
	skip     string
}

func sameOutcome(t *testing.T, got, want Outcome) {
	t.Helper()
	if got.Row != want.Row {
		t.Errorf("row = %q, want %q", got.Row, want.Row)
	}
	if got.Next != want.Next {
		t.Errorf("next = %q, want %q", got.Next, want.Next)
	}
	if got.Status != want.Status {
		t.Errorf("status = %q, want %q", got.Status, want.Status)
	}
	if got.Exit != want.Exit {
		t.Errorf("exit = %d, want %d", got.Exit, want.Exit)
	}
	if got.Reason != want.Reason {
		t.Errorf("reason = %q, want %q", got.Reason, want.Reason)
	}
	if !slices.Equal(got.Notes, want.Notes) {
		t.Errorf("notes = %v, want %v", got.Notes, want.Notes)
	}
	if got.IncludesID != want.IncludesID {
		t.Errorf("includes id = %v, want %v", got.IncludesID, want.IncludesID)
	}
	if !slices.Equal(got.Effects, want.Effects) {
		t.Errorf("effects = %v, want %v", got.Effects, want.Effects)
	}
}

func tableCases() []tc {
	foreign := Entry{Kind: EntryUnresolvedIntent, ApprovalID: "x", IntentID: "i7", Session: "s2"}
	other := Entry{Kind: EntryPending, ApprovalID: "x", Session: "s2"}
	cases := []tc{
		{name: "T1_none_new_act_unknown_key_evaluates", m: Machine{Cfg: cfg}, ev: evKey("k1", "h1"),
			want: out("T1", StateEvaluating, StatusContinue, ExitNone)},
		{name: "T2_none_resume_unknown_id_not_found", m: Machine{Cfg: cfg}, ev: evID("a9"),
			want: out("T2", StateNone, StatusApprovalNotFound, 12)},
		{name: "T3_evaluating_free_origin_opens_dialog", m: mach(StateEvaluating), ev: evStep(goodStep()),
			want: out("T3", StateWaiting, StatusCLIWaits, ExitNone, fx(EffOpenDialog, EffTakeReservation)...)},
		{name: "T4_evaluating_unresolved_intent_unknown_outcome", m: mach(StateEvaluating),
			ev:   evStep(func() StepFacts { f := goodStep(); f.Ledger = withEntries(f.Ledger, foreign); return f }()),
			want: out("T4", StateNone, StatusUnknownOutcome, 7)},
		{name: "T5_evaluating_other_session_reservation_busy", m: mach(StateEvaluating),
			ev:   evStep(func() StepFacts { f := goodStep(); f.Ledger = withEntries(f.Ledger, other); return f }()),
			want: out("T5", StateNone, StatusBusy, 9)},
		{name: "T6_evaluating_no_helper_unavailable", m: mach(StateEvaluating),
			ev:   evStep(func() StepFacts { f := goodStep(); f.HelperAvailable = false; return f }()),
			want: out("T6", StateNone, StatusApprovalUnavailable, 10)},
		{name: "T6_evaluating_unreadable_ledger_unavailable", m: mach(StateEvaluating),
			ev:   evStep(func() StepFacts { f := goodStep(); f.Ledger.Readable = false; return f }()),
			want: out("T6", StateNone, StatusApprovalUnavailable, 10)},
		{name: "T6_evaluating_no_input_unavailable", m: mach(StateEvaluating),
			ev:   evStep(func() StepFacts { f := goodStep(); f.NoInput = true; return f }()),
			want: out("T6", StateNone, StatusApprovalUnavailable, 10)},
		{name: "T7_evaluating_sigint_interrupted", m: mach(StateEvaluating), ev: evDisc(ExitSIGINT, true),
			want: out("T7", StateNone, StatusInterrupted, 130)},
		{name: "T7_evaluating_sigterm_interrupted", m: mach(StateEvaluating), ev: evDisc(ExitSIGTERM, true),
			want: out("T7", StateNone, StatusInterrupted, 143)},
		{name: "T7_evaluating_client_cannot_print", m: mach(StateEvaluating), ev: evDisc(ExitSIGINT, false),
			skip: "gap: T7 says interrupted 'if the client can print it' but not what is reported otherwise"},
		{name: "T8_evaluating_session_close_session_error", m: mach(StateEvaluating), ev: ev(EvSessionClose),
			want: out("T8", StateNone, StatusSessionError, 5)},
		{name: "T8_evaluating_chromium_crash_session_error", m: mach(StateEvaluating), ev: ev(EvChromiumCrash),
			want: out("T8", StateNone, StatusSessionError, 5)},
		{name: "T8_evaluating_daemon_crash_daemon_error", m: mach(StateEvaluating), ev: ev(EvDaemonCrash),
			want: out("T8", StateNone, StatusDaemonError, 6)},
		{name: "T9_waiting_wait_passes_detaches", m: mach(StateWaiting, connected), ev: ev(EvApprovalWaitPassed),
			want: out("T9", StateOpenDetached, StatusApprovalPending, 11, fx(EffReleaseOriginMutex)...).withID()},
		{name: "T10_waiting_cli_disconnect_detaches", m: mach(StateWaiting, connected), ev: evDisc(ExitSIGINT, true),
			want: out("T10", StateOpenDetached, StatusInterrupted, 130, fx(EffReleaseOriginMutex)...)},
		{name: "T11_waiting_approve_executes", m: mach(StateWaiting, connected), ev: ev(EvApprove),
			want: out("T11", StateExecuting, StatusContinue, ExitNone, fx(EffCloseDialog)...)},
		{name: "T12_waiting_reject_denied", m: mach(StateWaiting, connected), ev: ev(EvReject),
			want: out("T12", StateRejected, StatusDenied, 3, fx(EffCloseDialog, EffReleaseReservation)...)},
		{name: "T13_waiting_timeout_expired", m: mach(StateWaiting, connected), ev: evAt(EvTick, 5*time.Minute),
			want: out("T13", StateExpired, StatusApprovalTimeout, 3, fx(EffCloseDialogInvalidateAuth, EffReleaseReservation)...)},
		{name: "T13_waiting_deadline_boundary", m: mach(StateWaiting, connected), ev: evAt(EvTick, 5*time.Minute),
			skip: "gap: the table does not say whether the instant dialog+timeout is already expired"},
		{name: "T14_waiting_same_key_busy_with_id", m: mach(StateWaiting, connected), ev: evKey("k1", "h1"),
			want: out("T14", StateWaiting, StatusBusy, 9).withID()},
		{name: "T14_queued_connected_resume_busy_with_id", m: mach(StateQueued, connected), ev: evID("a1"),
			want: out("T14", StateQueued, StatusBusy, 9).withID()},
		{name: "T15_waiting_session_close_cancelled", m: mach(StateWaiting, connected), ev: ev(EvSessionClose),
			want: out("T15", StateCancelled, StatusSessionError, 5, fx(EffCloseDialogInvalidateAuth, EffReleaseReservation)...)},
		{name: "T15_waiting_chromium_crash_cancelled", m: mach(StateWaiting, connected), ev: ev(EvChromiumCrash),
			want: out("T15", StateCancelled, StatusSessionError, 5, fx(EffCloseDialogInvalidateAuth, EffReleaseReservation)...)},
		{name: "T15_queued_no_cli_session_close_cancelled", m: mach(StateQueued), ev: ev(EvSessionClose),
			want: out("T15", StateCancelled, StatusNone, ExitNone, fx(EffReleaseReservation)...)},
		{name: "T15_queued_connected_session_close_cancelled", m: mach(StateQueued, connected), ev: ev(EvSessionClose),
			want: out("T15", StateCancelled, StatusSessionError, 5, fx(EffReleaseReservation)...)},
		{name: "T16_waiting_daemon_crash_cancelled_marker", m: mach(StateWaiting, connected), ev: ev(EvDaemonCrash),
			want: out("T16", StateCancelled, StatusDaemonError, 6, fx(EffDiscardReservationOnStart, EffWriteCancelledMarker)...)},
		{name: "T16_queued_no_cli_daemon_crash_cancelled_marker", m: mach(StateQueued), ev: ev(EvDaemonCrash),
			want: out("T16", StateCancelled, StatusNone, ExitNone, fx(EffDiscardReservationOnStart, EffWriteCancelledMarker)...)},
		{name: "T17_open_detached_resume_back_to_waiting", m: mach(StateOpenDetached), ev: evID("a1"),
			want: out("T17", StateWaiting, StatusContinue, ExitNone, fx(EffTakeOriginMutex)...)},
		{name: "T18_open_detached_approve", m: mach(StateOpenDetached), ev: ev(EvApprove),
			want: out("T18", StateApprovedDetached, StatusNone, ExitNone, fx(EffCloseDialog)...)},
		{name: "T19_open_detached_reject", m: mach(StateOpenDetached), ev: ev(EvReject),
			want: out("T19", StateRejected, StatusNone, ExitNone, fx(EffCloseDialog, EffReleaseReservation)...)},
		{name: "T20_open_detached_timeout", m: mach(StateOpenDetached), ev: evAt(EvTick, 5*time.Minute),
			want: out("T20", StateExpired, StatusNone, ExitNone, fx(EffCloseDialogInvalidateAuth, EffReleaseReservation)...)},
		{name: "T21_open_detached_session_close", m: mach(StateOpenDetached), ev: ev(EvSessionClose),
			want: out("T21", StateCancelled, StatusNone, ExitNone, fx(EffCloseDialogInvalidateAuth, EffReleaseReservation)...)},
		{name: "T21_open_detached_chromium_crash", m: mach(StateOpenDetached), ev: ev(EvChromiumCrash),
			want: out("T21", StateCancelled, StatusNone, ExitNone, fx(EffCloseDialogInvalidateAuth, EffReleaseReservation)...)},
		{name: "T21_approved_detached_session_close", m: mach(StateApprovedDetached), ev: ev(EvSessionClose),
			skip: "gap: T21 says the dialog closes in approved_detached, but T18 already closed it"},
		{name: "T22_open_detached_daemon_crash", m: mach(StateOpenDetached), ev: ev(EvDaemonCrash),
			want: out("T22", StateCancelled, StatusNone, ExitNone, fx(EffDiscardReservationOnStart, EffWriteCancelledMarker)...)},
		{name: "T22_approved_detached_daemon_crash", m: mach(StateApprovedDetached), ev: ev(EvDaemonCrash),
			want: out("T22", StateCancelled, StatusNone, ExitNone, fx(EffDiscardReservationOnStart, EffWriteCancelledMarker)...)},
		{name: "T23_approved_detached_resume_executes", m: mach(StateApprovedDetached), ev: evKey("k1", "h1"),
			want: out("T23", StateExecuting, StatusContinue, ExitNone, fx(EffTakeOriginMutex)...)},
		{name: "T24_approved_detached_grant_expired_retention_dominates",
			m:  mach(StateApprovedDetached, func(m *Machine) { m.ApprovedAt = t0.Add(2 * time.Minute) }),
			ev: evAt(EvTick, 12*time.Minute),
			want: out("T24", StateExpired, StatusNone, ExitNone,
				fx(EffReleaseReservation, EffRetainGrantExpiredMarker)...).why(ReasonGrantExpired)},
		{name: "T24_approved_detached_grant_expired_dialog_timeout_dominates",
			m:  mach(StateApprovedDetached, func(m *Machine) { m.DialogOpenedAt = t0.Add(8 * time.Minute) }),
			ev: evAt(EvTick, 13*time.Minute),
			want: out("T24", StateExpired, StatusNone, ExitNone,
				fx(EffReleaseReservation, EffRetainGrantExpiredMarker)...).why(ReasonGrantExpired)},
		{name: "T25_waiting_other_key_busy_with_id", m: mach(StateWaiting, connected), ev: evKey("k2", "h2"),
			want: out("T25", StateWaiting, StatusBusy, 9).withID()},
		{name: "T25_queued_other_key_busy_with_id", m: mach(StateQueued), ev: evKey("k2", "h2"),
			want: out("T25", StateQueued, StatusBusy, 9).withID()},
		{name: "T25_open_detached_other_key_busy_with_id", m: mach(StateOpenDetached), ev: evKey("k2", "h2"),
			want: out("T25", StateOpenDetached, StatusBusy, 9).withID()},
		{name: "T25_approved_detached_other_key_busy_with_id", m: mach(StateApprovedDetached), ev: evKey("k2", "h2"),
			want: out("T25", StateApprovedDetached, StatusBusy, 9).withID()},
		{name: "T26_executing_foreign_intent_completed_unknown", m: mach(StateExecuting, connected),
			ev: evRQ(func() RequeryFacts { f := goodRQ(); f.Ledger = withEntries(f.Ledger, foreign); return f }()),
			want: out("T26", StateCompleted, StatusUnknownOutcome, 7,
				Effect{EffReleaseReservation, ""}, Effect{EffConsume, ""}, Effect{EffRetainForeignMarker, "i7"}).why(ReasonForeignIntent),
			consumed: true},
		{name: "T27_executing_digest_changed", m: mach(StateExecuting, connected),
			ev: evRQ(func() RequeryFacts { f := goodRQ(); f.DigestSame = false; return f }()),
			want: out("T27", StateDigestChanged, StatusFailed, 1,
				fx(EffReleaseReservation, EffConsume)...).why(ReasonDigestChanged).newKey(),
			consumed: true},
		{name: "T28_executing_same_key_busy_with_id", m: mach(StateExecuting, connected), ev: evKey("k1", "h1"),
			want: out("T28", StateExecuting, StatusBusy, 9).withID()},
		{name: "T28_executing_after_disconnect_resume_busy_with_id", m: mach(StateExecuting, intent), ev: evID("a1"),
			want: out("T28", StateExecuting, StatusBusy, 9).withID(), consumed: true},
		{name: "T29_executing_other_key_busy_with_id", m: mach(StateExecuting, connected), ev: evKey("k2", "h2"),
			want: out("T29", StateExecuting, StatusBusy, 9).withID()},
		{name: "T30_executing_clean_requery_writes_intent_and_dispatches", m: mach(StateExecuting, connected), ev: evRQ(goodRQ()),
			want: out("T30", StateExecuting, StatusContinue, ExitNone,
				fx(EffWriteIntent, EffConsume, EffDispatchStep)...),
			consumed: true},
		{name: "T31_executing_dispatch_ok", m: mach(StateExecuting, connected, intent), ev: evDispatch(ResultOK),
			want: out("T31", StateCompleted, StatusOK, 0, fx(EffReleaseReservation, EffWriteDoneOK)...), consumed: true},
		{name: "T32_executing_dispatch_error", m: mach(StateExecuting, connected, intent), ev: evDispatch(ResultError),
			want: out("T32", StateCompleted, StatusFailed, 1, fx(EffReleaseReservation, EffWriteDoneError)...), consumed: true},
		{name: "T33_executing_dispatch_unknown", m: mach(StateExecuting, connected, intent), ev: evDispatch(ResultUnknown),
			want: out("T33", StateCompleted, StatusUnknownOutcome, 7, fx(EffReleaseReservation, EffWriteDoneUnknown)...), consumed: true},
		{name: "T34_executing_cli_disconnect_after_intent", m: mach(StateExecuting, connected, intent), ev: evDisc(ExitSIGINT, true),
			want: out("T34", StateExecuting, StatusNone, ExitNone, fx(EffRetainFinalResult)...), consumed: true},
		{name: "T35_executing_session_close_after_intent_defers", m: mach(StateExecuting, connected, intent), ev: ev(EvSessionClose),
			want: out("T35", StateExecuting, StatusNone, ExitNone, fx(EffDeferSessionClose)...), consumed: true},
		{name: "T36_executing_chromium_crash_before_intent", m: mach(StateExecuting, connected), ev: ev(EvChromiumCrash),
			want: out("T36", StateCancelled, StatusSessionError, 5, fx(EffReleaseReservation)...)},
		{name: "T36_executing_daemon_crash_before_intent", m: mach(StateExecuting, connected), ev: ev(EvDaemonCrash),
			want: out("T36", StateCancelled, StatusDaemonError, 6, fx(EffDiscardReservationOnStart, EffWriteCancelledMarker)...)},
		{name: "T37_executing_chromium_crash_after_intent", m: mach(StateExecuting, connected, intent), ev: ev(EvChromiumCrash),
			want: out("T37", StateCompleted, StatusUnknownOutcome, 7, fx(EffReleaseReservation, EffWriteDoneUnknown)...), consumed: true},
		{name: "T37_executing_daemon_crash_after_intent", m: mach(StateExecuting, connected, intent), ev: ev(EvDaemonCrash),
			want: out("T37", StateNone, StatusUnknownOutcome, 7, fx(EffDiscardReservationOnStart)...), consumed: true},
		{name: "T38_completed_ok_same_key_returns_retained", m: mach(StateCompleted, intent, result(ResultOK)), ev: evKey("k1", "h1"),
			want: out("T38", StateCompleted, StatusOK, 0), consumed: true},
		{name: "T38_completed_ok_resume_returns_retained", m: mach(StateCompleted, intent, result(ResultOK)), ev: evID("a1"),
			want: out("T38", StateCompleted, StatusOK, 0), consumed: true},
		{name: "T39_rejected_key_denied", m: mach(StateRejected), ev: evKey("k1", "h1"),
			want: out("T39", StateRejected, StatusDenied, 3).newKey()},
		{name: "T39_expired_key_approval_timeout", m: mach(StateExpired), ev: evKey("k1", "h1"),
			want: out("T39", StateExpired, StatusApprovalTimeout, 3).newKey()},
		{name: "T39_expired_grant_expired_key", m: mach(StateExpired, reason(ReasonGrantExpired)), ev: evID("a1"),
			want: out("T39", StateExpired, StatusApprovalTimeout, 3).why(ReasonGrantExpired).newKey()},
		{name: "T40_cancelled_key_not_found_new_key", m: mach(StateCancelled), ev: evKey("k1", "h1"),
			want: out("T40", StateCancelled, StatusApprovalNotFound, 12).newKey()},
		{name: "T41_digest_changed_same_result", m: mach(StateDigestChanged, intent), ev: evKey("k1", "h1"),
			want: out("T41", StateDigestChanged, StatusFailed, 1).why(ReasonDigestChanged).newKey(), consumed: true},
		{name: "T41_not_actionable_same_result", m: mach(StateNotActionable, intent), ev: evID("a1"),
			want: out("T41", StateNotActionable, StatusFailed, 1).why(ReasonNotActionable).newKey(), consumed: true},
		{name: "T41_unavailable_same_result", m: mach(StateUnavailable), ev: evKey("k1", "h1"),
			want: out("T41", StateUnavailable, StatusApprovalUnavailable, 10).newKey()},
		{name: "T42_completed_ok_dedupe_window_expires", m: mach(StateCompleted, intent, result(ResultOK)), ev: evAt(EvTick, 10*time.Minute),
			want: out("T42", StateForgotten, StatusNone, ExitNone), consumed: true},
		{name: "T42_job_closes_context", m: mach(StateCompleted, intent, result(ResultOK), job), ev: evAt(EvTick, 10*time.Minute),
			want: out("T42", StateForgotten, StatusNone, ExitNone, fx(EffCloseJobContext)...), consumed: true},
		{name: "T43_rejected_retention_expires", m: mach(StateRejected), ev: evAt(EvTick, 10*time.Minute),
			want: out("T43", StateForgotten, StatusNone, ExitNone, fx(EffDeleteMarker)...)},
		{name: "T44_forgotten_same_key_evaluates", m: mach(StateForgotten), ev: evKey("k1", "h1"),
			want: out("T44", StateEvaluating, StatusContinue, ExitNone)},
		{name: "T45_forgotten_resume_not_found_no_note", m: mach(StateForgotten), ev: evID("a1"),
			want: out("T45", StateForgotten, StatusApprovalNotFound, 12)},
		{name: "T46_completed_error_key_unknown_outcome", m: mach(StateCompleted, intent, result(ResultError)), ev: evKey("k1", "h1"),
			want: out("T46", StateCompleted, StatusUnknownOutcome, 7), consumed: true},
		{name: "T46_completed_unknown_resume_unknown_outcome", m: mach(StateCompleted, intent, result(ResultUnknown)), ev: evID("a1"),
			want: out("T46", StateCompleted, StatusUnknownOutcome, 7), consumed: true},
		{name: "T46_completed_foreign_intent_key_unknown_outcome", m: mach(StateCompleted, intent, result(ResultForeignIntent)), ev: evKey("k1", "h1"),
			want: out("T46", StateCompleted, StatusUnknownOutcome, 7), consumed: true},
		{name: "T46_completed_error_hours_later_still_unknown_outcome", m: mach(StateCompleted, intent, result(ResultError)),
			ev:   Event{Kind: EvAct, At: t0.Add(5 * time.Hour), Key: "k1", StepsHash: "h1"},
			want: out("T46", StateCompleted, StatusUnknownOutcome, 7), consumed: true},
		{name: "T47_evaluating_same_key_busy", m: mach(StateEvaluating), ev: evKey("k1", "h1"),
			want: out("T47", StateEvaluating, StatusBusy, 9)},
		{name: "T47_evaluating_new_act_busy", m: mach(StateEvaluating), ev: evKey("k2", "h2"),
			want: out("T47", StateEvaluating, StatusBusy, 9)},
		{name: "T48_executing_not_actionable", m: mach(StateExecuting, connected),
			ev: evRQ(func() RequeryFacts { f := goodRQ(); f.Actionable = false; return f }()),
			want: out("T48", StateNotActionable, StatusFailed, 1,
				fx(EffReleaseReservation, EffConsume)...).why(ReasonNotActionable).newKey(),
			consumed: true},
		{name: "T49_executing_unreadable_ledger_unavailable", m: mach(StateExecuting, connected),
			ev: evRQ(func() RequeryFacts { f := goodRQ(); f.Ledger.Readable = false; return f }()),
			want: out("T49", StateUnavailable, StatusApprovalUnavailable, 10,
				fx(EffReleaseReservation, EffConsume)...).newKey(),
			consumed: true},
		{name: "T49_executing_fsync_fails_unavailable", m: mach(StateExecuting, connected),
			ev: evRQ(func() RequeryFacts { f := goodRQ(); f.FsyncOK = false; return f }()),
			want: out("T49", StateUnavailable, StatusApprovalUnavailable, 10,
				fx(EffReleaseReservation, EffConsume)...).newKey(),
			consumed: true},
		{name: "T50_waiting_helper_lost", m: mach(StateWaiting, connected), ev: ev(EvHelperLost),
			want: out("T50", StateUnavailable, StatusApprovalUnavailable, 10,
				fx(EffCloseDialog, EffReleaseReservation)...).newKey()},
		{name: "T50_open_detached_helper_lost_nobody_connected", m: mach(StateOpenDetached), ev: ev(EvHelperLost),
			want: out("T50", StateUnavailable, StatusNone, ExitNone, fx(EffCloseDialog, EffReleaseReservation)...)},
		{name: "T50_queued_helper_lost_connected", m: mach(StateQueued, connected), ev: ev(EvHelperLost),
			want: out("T50", StateUnavailable, StatusApprovalUnavailable, 10, fx(EffReleaseReservation)...).newKey()},
		{name: "T50_queued_turn_comes_dialog_cannot_open", m: mach(StateQueued, connected), ev: evTurn(false),
			want: out("T50", StateUnavailable, StatusApprovalUnavailable, 10, fx(EffReleaseReservation)...).newKey()},
		{name: "T51_executing_cli_disconnect_before_intent_cancels_not_consumed", m: mach(StateExecuting, connected), ev: evDisc(ExitSIGTERM, true),
			want: out("T51", StateCancelled, StatusNone, ExitNone, fx(EffReleaseReservation)...)},
		{name: "T52_executing_session_close_before_intent", m: mach(StateExecuting, connected), ev: ev(EvSessionClose),
			want: out("T52", StateCancelled, StatusSessionError, 5, fx(EffReleaseReservation)...)},
		{name: "T52_executing_session_close_before_intent_no_cli", m: mach(StateExecuting), ev: ev(EvSessionClose),
			want: out("T52", StateCancelled, StatusNone, ExitNone, fx(EffReleaseReservation)...)},
		{name: "T53_none_intent_without_done_key_unknown_outcome", m: mach(StateNone, func(m *Machine) { m.IntentUnresolved = true }), ev: evKey("k1", "h1"),
			want: out("T53", StateNone, StatusUnknownOutcome, 7)},
		{name: "T53_none_intent_without_done_resume_unknown_outcome", m: mach(StateNone, func(m *Machine) { m.IntentUnresolved = true }), ev: evID("a1"),
			want: out("T53", StateNone, StatusUnknownOutcome, 7)},
		{name: "T54_evaluating_other_dialog_open_queues", m: mach(StateEvaluating),
			ev:   evStep(func() StepFacts { f := goodStep(); f.OtherDialogOpen = true; return f }()),
			want: out("T54", StateQueued, StatusCLIWaits, ExitNone, fx(EffTakeReservation)...)},
		{name: "T55_queued_wait_passes_pending", m: mach(StateQueued, connected), ev: ev(EvApprovalWaitPassed),
			want: out("T55", StateQueued, StatusApprovalPending, 11, fx(EffReleaseOriginMutex)...).withID()},
		{name: "T55_queued_cli_disconnect_interrupted", m: mach(StateQueued, connected), ev: evDisc(ExitSIGTERM, true),
			want: out("T55", StateQueued, StatusInterrupted, 143, fx(EffReleaseOriginMutex)...)},
		{name: "T56_queued_no_cli_resume_takes_mutex", m: mach(StateQueued), ev: evKey("k1", "h1"),
			want: out("T56", StateQueued, StatusContinue, ExitNone, fx(EffTakeOriginMutex)...)},
		{name: "T57_queued_turn_with_cli_waits", m: mach(StateQueued, connected), ev: evTurn(true),
			want: out("T57", StateWaiting, StatusContinue, ExitNone, fx(EffOpenDialog)...)},
		{name: "T57_queued_turn_without_cli_detached", m: mach(StateQueued), ev: evTurn(true),
			want: out("T57", StateOpenDetached, StatusNone, ExitNone, fx(EffOpenDialog)...)},
		{name: "T58_completed_error_resolved_forgotten", m: mach(StateCompleted, intent, result(ResultError)), ev: ev(EvIntentResolved),
			want: out("T58", StateForgotten, StatusNone, ExitNone, fx(EffDeleteMarker)...), consumed: true},
		{name: "T58_completed_foreign_intent_resolved_forgotten", m: mach(StateCompleted, intent, result(ResultForeignIntent)), ev: ev(EvIntentResolved),
			want: out("T58", StateForgotten, StatusNone, ExitNone, fx(EffDeleteMarker)...), consumed: true},
		{name: "T58_none_intent_without_done_resolved_forgotten", m: mach(StateNone, func(m *Machine) { m.IntentUnresolved = true }), ev: ev(EvIntentResolved),
			want: out("T58", StateForgotten, StatusNone, ExitNone, fx(EffDeleteMarker)...)},
		{name: "T58_job_closes_context", m: mach(StateCompleted, intent, result(ResultUnknown), job), ev: ev(EvIntentResolved),
			want: out("T58", StateForgotten, StatusNone, ExitNone, fx(EffDeleteMarker, EffCloseJobContext)...), consumed: true},
		{name: "T59_resolve_free_origin_ignores_other_session_reservation", m: mach(StateEvaluating, resolveKind),
			ev: evResolve(resolveFacts(withEntries(Ledger{Readable: true},
				Entry{Kind: EntryUnresolvedIntent, IntentID: "i1", ApprovalID: "z"}, other))),
			want: out("T59", StateWaiting, StatusCLIWaits, ExitNone, fx(EffOpenDialog, EffTakeReservation)...)},
		{name: "T59_resolve_other_dialog_open_queues", m: mach(StateEvaluating, resolveKind),
			ev: evResolve(func() StepFacts {
				f := resolveFacts(withEntries(Ledger{Readable: true}, Entry{Kind: EntryUnresolvedIntent, IntentID: "i1", ApprovalID: "z"}))
				f.OtherDialogOpen = true
				return f
			}()),
			want: out("T59", StateQueued, StatusCLIWaits, ExitNone, fx(EffTakeReservation)...)},
		{name: "T60_resolve_executing_writes_resolution", m: mach(StateExecuting, resolveKind, connected),
			ev: evRQ(func() RequeryFacts {
				f := goodRQ()
				f.Target = "i1"
				f.Actionable, f.DigestSame = false, false
				f.Ledger = withEntries(f.Ledger, Entry{Kind: EntryUnresolvedIntent, IntentID: "i1", ApprovalID: "z"})
				return f
			}()),
			want: out("T60", StateCompleted, StatusOK, 0,
				fx(EffReleaseReservation, EffWriteResolution, EffConsume)...),
			consumed: true},
		{name: "T61_evaluating_act_ends_without_irreversible_step", m: mach(StateEvaluating), ev: ev(EvActFinished),
			want: out("T61", StateNone, StatusActResult, ExitNone)},
		{name: "T62_resolve_unknown_intent_invalid_input", m: mach(StateEvaluating, resolveKind),
			ev:   evResolve(func() StepFacts { f := resolveFacts(Ledger{Readable: true}); f.TargetState = TargetUnknown; return f }()),
			want: out("T62", StateNone, StatusInvalidInput, 2).why(ReasonIntentNotFound)},
		{name: "T62_resolve_already_resolved_invalid_input", m: mach(StateEvaluating, resolveKind),
			ev:   evResolve(func() StepFacts { f := resolveFacts(Ledger{Readable: true}); f.TargetState = TargetResolved; return f }()),
			want: out("T62", StateNone, StatusInvalidInput, 2).why(ReasonAlreadyResolve)},
		{name: "T63_resolve_waiting_same_intent_busy_with_id", m: mach(StateWaiting, resolveKind, connected),
			ev:   evResolve(resolveFacts(Ledger{Readable: true})),
			want: out("T63", StateWaiting, StatusBusy, 9).withID()},
		{name: "T63_resolve_executing_same_intent_busy_with_id", m: mach(StateExecuting, resolveKind, connected),
			ev:   evResolve(resolveFacts(Ledger{Readable: true})),
			want: out("T63", StateExecuting, StatusBusy, 9).withID()},
		{name: "T63_resolve_evaluating_open_resolve_busy_with_id", m: mach(StateEvaluating, resolveKind),
			ev:   evResolve(func() StepFacts { f := resolveFacts(Ledger{Readable: true}); f.OpenResolveID = "a0"; return f }()),
			want: out("T63", StateNone, StatusBusy, 9).withID()},
		{name: "T64_resolve_completed_resume_returns_retained", m: mach(StateCompleted, resolveKind, intent, result(ResultOK)), ev: evID("a1"),
			want: out("T64", StateCompleted, StatusOK, 0), consumed: true},
		{name: "T65_resolve_executing_disconnect_before_resolution_cancels", m: mach(StateExecuting, resolveKind, connected), ev: evDisc(ExitSIGINT, true),
			want: out("T65", StateCancelled, StatusNone, ExitNone, fx(EffReleaseReservation)...)},
		{name: "T65_resolve_executing_disconnect_after_resolution_completes", m: mach(StateExecuting, resolveKind, connected, intent), ev: evDisc(ExitSIGINT, true),
			want: out("T65", StateCompleted, StatusNone, ExitNone, fx(EffReleaseReservation, EffRetainFinalResult)...), consumed: true},
	}
	// T43 for every state that retains a marker.
	for _, s := range []State{StateExpired, StateCancelled, StateDigestChanged, StateNotActionable, StateUnavailable} {
		cases = append(cases, tc{name: "T43_" + string(s) + "_retention_expires", m: mach(s), ev: evAt(EvTick, 10*time.Minute),
			want: out("T43", StateForgotten, StatusNone, ExitNone, fx(EffDeleteMarker)...)})
	}
	return cases
}

func resolveFacts(l Ledger) StepFacts {
	return StepFacts{Ledger: l, Session: "s1", HelperAvailable: true, Target: "i1", TargetState: TargetUnresolved}
}

func TestApprovalTable(t *testing.T) {
	for _, c := range tableCases() {
		t.Run(c.name, func(t *testing.T) {
			if c.skip != "" {
				t.Skip(c.skip)
			}
			m := c.m
			wasConsumed := m.Consumed
			got, err := m.Apply(c.ev)
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			sameOutcome(t, got, c.want)
			if m.State != c.want.Next {
				t.Errorf("machine state = %q, want %q", m.State, c.want.Next)
			}
			if m.Consumed != (c.consumed || wasConsumed) {
				t.Errorf("consumed = %v, want %v", m.Consumed, c.consumed)
			}
		})
	}
}

func TestApprovalTableCoversEveryRow(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range tableCases() {
		seen[rowOf(c.name)] = true
	}
	for i := 1; i <= 65; i++ {
		id := "T" + strconv.Itoa(i)
		if !seen[id] {
			t.Errorf("row %s has no case", id)
		}
	}
}
