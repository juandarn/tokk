package approval

import "testing"

func rec(s State, mods ...func(*Record)) *Record {
	r := &Record{StepsHash: "h1", State: s, Kind: KindAct}
	for _, f := range mods {
		f(r)
	}
	return r
}

func recConnected(r *Record) { r.Connected = true }
func recIntent(r *Record)    { r.IntentUnresolved = true }
func recResult(k ResultKind) func(*Record) {
	return func(r *Record) { r.Result = k }
}

func TestLookupOrder(t *testing.T) {
	key := func(h string, r *Record) LookupQuery { return LookupQuery{StepsHash: h, Rec: r} }
	id := func(h string, r *Record) LookupQuery { return LookupQuery{ByID: true, StepsHash: h, Rec: r} }
	cases := []struct {
		name   string
		q      LookupQuery
		step   int
		row    string
		status Status
		exit   int
	}{
		// step 0
		{"step0_known_key_different_steps_hash", key("h2", rec(StateCompleted, recResult(ResultOK))), 0, "", StatusInvalidInput, 2},
		{"step0_beats_step1_evaluating", key("h2", rec(StateEvaluating)), 0, "", StatusInvalidInput, 2},
		{"step0_beats_step2_open", key("h2", rec(StateWaiting, recConnected)), 0, "", StatusInvalidInput, 2},
		{"step0_beats_step3_executing", key("h2", rec(StateExecuting)), 0, "", StatusInvalidInput, 2},
		{"step0_beats_step4_unresolved", key("h2", rec(StateCompleted, recResult(ResultError))), 0, "", StatusInvalidInput, 2},
		{"step0_beats_step6_retained", key("h2", rec(StateRejected)), 0, "", StatusInvalidInput, 2},
		{"step0_does_not_apply_to_resume_by_id", id("h2", rec(StateRejected)), 6, "T39", StatusDenied, 3},
		{"step0_does_not_apply_without_record", key("h2", nil), 7, "T1", StatusContinue, ExitNone},
		// step 1
		{"step1_key_in_evaluating_busy", key("h1", rec(StateEvaluating)), 1, "T47", StatusBusy, 9},
		// step 2
		{"step2_waiting_busy", key("h1", rec(StateWaiting, recConnected)), 2, "T14", StatusBusy, 9},
		{"step2_queued_connected_busy", id("", rec(StateQueued, recConnected)), 2, "T14", StatusBusy, 9},
		{"step2_queued_no_cli_continues", key("h1", rec(StateQueued)), 2, "T56", StatusContinue, ExitNone},
		{"step2_open_detached_back_to_waiting", key("h1", rec(StateOpenDetached)), 2, "T17", StatusContinue, ExitNone},
		{"step2_approved_detached_executes", key("h1", rec(StateApprovedDetached)), 2, "T23", StatusContinue, ExitNone},
		{"step2_beats_step4", key("h1", rec(StateOpenDetached, recIntent)), 2, "T17", StatusContinue, ExitNone},
		// step 3
		{"step3_executing_busy_not_7", key("h1", rec(StateExecuting)), 3, "T28", StatusBusy, 9},
		{"step3_beats_step4_executing_with_intent", key("h1", rec(StateExecuting, recIntent)), 3, "T28", StatusBusy, 9},
		// step 4
		{"step4_intent_without_done_after_daemon_crash", id("", rec(StateNone, recIntent)), 4, "T53", StatusUnknownOutcome, 7},
		{"step4_completed_error", key("h1", rec(StateCompleted, recResult(ResultError))), 4, "T46", StatusUnknownOutcome, 7},
		{"step4_completed_unknown", key("h1", rec(StateCompleted, recResult(ResultUnknown))), 4, "T46", StatusUnknownOutcome, 7},
		{"step4_completed_foreign_intent", key("h1", rec(StateCompleted, recResult(ResultForeignIntent))), 4, "T46", StatusUnknownOutcome, 7},
		{"step4_beats_step5_cancelled_with_intent", key("h1", rec(StateCancelled, recIntent)), 4, "T53", StatusUnknownOutcome, 7},
		// step 5
		{"step5_cancelled_marker", key("h1", rec(StateCancelled)), 5, "T40", StatusApprovalNotFound, 12},
		// step 6
		{"step6_completed_ok", key("h1", rec(StateCompleted, recResult(ResultOK))), 6, "T38", StatusOK, 0},
		{"step6_completed_ok_resolve", id("", rec(StateCompleted, recResult(ResultOK), func(r *Record) { r.Kind = KindResolve })), 6, "T64", StatusOK, 0},
		{"step6_rejected", key("h1", rec(StateRejected)), 6, "T39", StatusDenied, 3},
		{"step6_expired", key("h1", rec(StateExpired)), 6, "T39", StatusApprovalTimeout, 3},
		{"step6_digest_changed", key("h1", rec(StateDigestChanged)), 6, "T41", StatusFailed, 1},
		{"step6_not_actionable", key("h1", rec(StateNotActionable)), 6, "T41", StatusFailed, 1},
		{"step6_unavailable", key("h1", rec(StateUnavailable)), 6, "T41", StatusApprovalUnavailable, 10},
		// step 7
		{"step7_unknown_key_runs_new_act", key("h1", nil), 7, "T1", StatusContinue, ExitNone},
		{"step7_unknown_id_not_found", id("", nil), 7, "T2", StatusApprovalNotFound, 12},
		{"step7_forgotten_key_runs_new_act", key("h1", rec(StateForgotten)), 7, "T44", StatusContinue, ExitNone},
		{"step7_forgotten_id_not_found", id("", rec(StateForgotten)), 7, "T45", StatusApprovalNotFound, 12},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Lookup(c.q)
			if got.Step != c.step {
				t.Errorf("step = %d, want %d", got.Step, c.step)
			}
			if got.Out.Row != c.row {
				t.Errorf("row = %q, want %q", got.Out.Row, c.row)
			}
			if got.Out.Status != c.status || got.Out.Exit != c.exit {
				t.Errorf("status = %q (%d), want %q (%d)", got.Out.Status, got.Out.Exit, c.status, c.exit)
			}
		})
	}
}
