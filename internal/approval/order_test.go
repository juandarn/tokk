package approval

import (
	"strings"
	"testing"
	"time"
)

func TestCheckOrderNewIrreversibleStep(t *testing.T) {
	intentE := Entry{Kind: EntryUnresolvedIntent, ApprovalID: "x", IntentID: "i7", Session: "s2"}
	pendingE := Entry{Kind: EntryPending, ApprovalID: "x", Session: "s2"}
	ownPending := Entry{Kind: EntryPending, ApprovalID: "a1", Session: "s2"}
	facts := func(mod func(*StepFacts)) StepFacts {
		f := goodStep()
		mod(&f)
		return f
	}
	cases := []struct {
		name string
		f    StepFacts
		row  string
		next State
	}{
		{"1_unreadable_ledger_beats_intent_reservation_and_helper", facts(func(f *StepFacts) {
			f.Ledger = Ledger{Readable: false, Entries: []Entry{intentE, pendingE}}
			f.HelperAvailable = false
		}), "T6", StateNone},
		{"2_intent_beats_reservation_and_helper", facts(func(f *StepFacts) {
			f.Ledger = Ledger{Readable: true, Entries: []Entry{intentE, pendingE}}
			f.HelperAvailable = false
		}), "T4", StateNone},
		{"3_reservation_beats_helper", facts(func(f *StepFacts) {
			f.Ledger = Ledger{Readable: true, Entries: []Entry{pendingE}}
			f.HelperAvailable = false
		}), "T5", StateNone},
		{"4_no_helper_beats_queueing_and_takes_no_reservation", facts(func(f *StepFacts) {
			f.HelperAvailable = false
			f.OtherDialogOpen = true
		}), "T6", StateNone},
		{"4_no_input_beats_queueing", facts(func(f *StepFacts) {
			f.NoInput = true
			f.OtherDialogOpen = true
		}), "T6", StateNone},
		{"5_other_dialog_queues", facts(func(f *StepFacts) { f.OtherDialogOpen = true }), "T54", StateQueued},
		{"5_free_waits", facts(func(f *StepFacts) {}), "T3", StateWaiting},
		{"own_pending_reservation_does_not_block", facts(func(f *StepFacts) {
			f.Ledger = Ledger{Readable: true, Entries: []Entry{ownPending}}
		}), "T3", StateWaiting},
		{"same_session_pending_does_not_block", facts(func(f *StepFacts) {
			f.Ledger = Ledger{Readable: true, Entries: []Entry{{Kind: EntryPending, ApprovalID: "x", Session: "s1"}}}
		}), "T3", StateWaiting},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := mach(StateEvaluating)
			got, err := m.Apply(evStep(c.f))
			if err != nil {
				t.Fatal(err)
			}
			if got.Row != c.row || got.Next != c.next {
				t.Errorf("row/next = %s/%s, want %s/%s", got.Row, got.Next, c.row, c.next)
			}
			if c.row == "T6" || c.row == "T4" || c.row == "T5" {
				for _, e := range got.Effects {
					if e.Kind == EffTakeReservation {
						t.Errorf("reservation taken on a refused step")
					}
				}
			}
		})
	}
}

func TestCheckOrderIntentResolveRequest(t *testing.T) {
	target := Entry{Kind: EntryUnresolvedIntent, IntentID: "i1", ApprovalID: "z"}
	foreign := Entry{Kind: EntryUnresolvedIntent, IntentID: "i2", ApprovalID: "y"}
	f := func(mod func(*StepFacts)) StepFacts {
		s := resolveFacts(Ledger{Readable: true, Entries: []Entry{target, foreign}})
		mod(&s)
		return s
	}
	cases := []struct {
		name string
		f    StepFacts
		row  string
		skip string
	}{
		{"T62_beats_T63_and_T4", f(func(s *StepFacts) { s.TargetState = TargetUnknown; s.OpenResolveID = "a0" }), "T62", ""},
		{"T63_beats_T4", f(func(s *StepFacts) { s.OpenResolveID = "a0" }), "T63", ""},
		{"T4_other_intent_counts", f(func(s *StepFacts) {}), "T4", ""},
		{"target_alone_does_not_block", f(func(s *StepFacts) {
			s.Ledger.Entries = []Entry{target}
		}), "T59", ""},
		{"no_helper_after_T4", f(func(s *StepFacts) { s.Ledger.Entries = []Entry{target}; s.HelperAvailable = false }), "T6", ""},
		{"unreadable_ledger_vs_T62", f(func(s *StepFacts) { s.Ledger.Readable = false; s.TargetState = TargetUnknown }), "",
			"gap: the spec orders T62, T63, T4 but does not say where an unreadable ledger (T6) goes for intent resolve"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.skip != "" {
				t.Skip(c.skip)
			}
			m := mach(StateEvaluating, resolveKind)
			got, err := m.Apply(evResolve(c.f))
			if err != nil {
				t.Fatal(err)
			}
			if got.Row != c.row {
				t.Errorf("row = %s, want %s", got.Row, c.row)
			}
		})
	}
}

func TestCheckOrderExecuting(t *testing.T) {
	foreign := Entry{Kind: EntryUnresolvedIntent, ApprovalID: "x", IntentID: "i7"}
	own := Entry{Kind: EntryUnresolvedIntent, ApprovalID: "a1", IntentID: "i0"}
	pending := Entry{Kind: EntryPending, ApprovalID: "a1", Session: "s1"}
	f := func(mod func(*RequeryFacts)) RequeryFacts {
		r := goodRQ()
		mod(&r)
		return r
	}
	cases := []struct {
		name string
		kind func(*Machine)
		f    RequeryFacts
		row  string
		ref  string
	}{
		{"1_unreadable_beats_foreign_actionable_digest_fsync", func(*Machine) {}, f(func(r *RequeryFacts) {
			r.Ledger = Ledger{Readable: false, Entries: []Entry{foreign}}
			r.Actionable, r.DigestSame, r.FsyncOK = false, false, false
		}), "T49", ""},
		{"2_foreign_beats_actionable_digest_fsync", func(*Machine) {}, f(func(r *RequeryFacts) {
			r.Ledger.Entries = []Entry{foreign}
			r.Actionable, r.DigestSame, r.FsyncOK = false, false, false
		}), "T26", "i7"},
		{"3_not_actionable_beats_digest_and_fsync", func(*Machine) {}, f(func(r *RequeryFacts) {
			r.Actionable, r.DigestSame, r.FsyncOK = false, false, false
		}), "T48", ""},
		{"4_digest_beats_fsync", func(*Machine) {}, f(func(r *RequeryFacts) { r.DigestSame, r.FsyncOK = false, false }), "T27", ""},
		{"5_fsync_failure", func(*Machine) {}, f(func(r *RequeryFacts) { r.FsyncOK = false }), "T49", ""},
		{"6_all_good", func(*Machine) {}, goodRQ(), "T30", ""},
		{"own_unresolved_intent_does_not_block_itself", func(*Machine) {}, f(func(r *RequeryFacts) {
			r.Ledger.Entries = []Entry{own, pending}
		}), "T30", ""},
		{"own_entry_excluded_but_foreign_still_counts", func(*Machine) {}, f(func(r *RequeryFacts) {
			r.Ledger.Entries = []Entry{own, foreign}
		}), "T26", "i7"},
		{"resolve_ignores_actionable_and_digest", resolveKind, f(func(r *RequeryFacts) {
			r.Actionable, r.DigestSame = false, false
		}), "T60", ""},
		{"resolve_targeted_intent_does_not_count", resolveKind, f(func(r *RequeryFacts) {
			r.Target = "i1"
			r.Ledger.Entries = []Entry{{Kind: EntryUnresolvedIntent, ApprovalID: "z", IntentID: "i1"}}
		}), "T60", ""},
		{"resolve_other_intent_counts", resolveKind, f(func(r *RequeryFacts) {
			r.Target = "i1"
			r.Ledger.Entries = []Entry{{Kind: EntryUnresolvedIntent, ApprovalID: "z", IntentID: "i1"}, foreign}
		}), "T26", "i7"},
		{"resolve_unreadable_ledger", resolveKind, f(func(r *RequeryFacts) { r.Ledger.Readable = false }), "T49", ""},
		{"resolve_fsync_failure", resolveKind, f(func(r *RequeryFacts) { r.FsyncOK = false }), "T49", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := mach(StateExecuting, connected, c.kind)
			got, err := m.Apply(evRQ(c.f))
			if err != nil {
				t.Fatal(err)
			}
			if got.Row != c.row {
				t.Fatalf("row = %s, want %s", got.Row, c.row)
			}
			if c.ref != "" {
				found := false
				for _, e := range got.Effects {
					if e.Kind == EffRetainForeignMarker && e.Ref == c.ref {
						found = true
					}
				}
				if !found {
					t.Errorf("foreign marker with ref %q missing in %v", c.ref, got.Effects)
				}
			}
		})
	}
}

func rowOf(name string) string { return strings.SplitN(name, "_", 2)[0] }

// The approval is consumed when the intent is written (T30) or when it ends
// in T26, T27, T48 or T49 (T60 in intent resolve). T51 does not consume.
func TestConsumedDefinition(t *testing.T) {
	consumes := map[string]bool{"T26": true, "T27": true, "T30": true, "T48": true, "T49": true, "T60": true}
	for _, c := range tableCases() {
		if c.skip != "" || c.m.Consumed || c.m.IntentWritten || c.m.State == StateNone && c.m.IntentUnresolved {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			m := c.m
			got, err := m.Apply(c.ev)
			if err != nil {
				t.Fatal(err)
			}
			if want := consumes[got.Row]; m.Consumed != want {
				t.Errorf("%s: consumed = %v, want %v", got.Row, m.Consumed, want)
			}
		})
	}
}

func TestTickBeforeDeadlineChangesNothing(t *testing.T) {
	cases := []struct {
		name string
		m    Machine
		at   time.Duration
	}{
		{"waiting", mach(StateWaiting, connected), 5*time.Minute - time.Second},
		{"open_detached", mach(StateOpenDetached), 5*time.Minute - time.Second},
		{"approved_detached_retention_dominates", mach(StateApprovedDetached, func(m *Machine) { m.ApprovedAt = t0.Add(2 * time.Minute) }), 12*time.Minute - time.Second},
		{"approved_detached_dialog_timeout_dominates", mach(StateApprovedDetached, func(m *Machine) { m.DialogOpenedAt = t0.Add(8 * time.Minute) }), 13*time.Minute - time.Second},
		{"completed_ok_dedupe", mach(StateCompleted, intent, result(ResultOK)), 10*time.Minute - time.Second},
		{"rejected_retention", mach(StateRejected), 10*time.Minute - time.Second},
		{"completed_error_never_expires_by_window", mach(StateCompleted, intent, result(ResultError)), 24 * time.Hour},
		{"queued_timeout_does_not_run", mach(StateQueued, connected), 24 * time.Hour},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := c.m
			before := m
			got, err := m.Apply(evAt(EvTick, c.at))
			if err != nil {
				t.Fatal(err)
			}
			if got.Next != before.State || got.Row != "" || len(got.Effects) != 0 || got.Status != StatusNone {
				t.Errorf("tick changed something: %+v", got)
			}
			if m != before {
				t.Errorf("machine mutated: %+v", m)
			}
		})
	}
}

func TestEventsThatDoNotApplyAreErrors(t *testing.T) {
	cases := []struct {
		name string
		m    Machine
		ev   Event
	}{
		{"approve_in_queued", mach(StateQueued, connected), ev(EvApprove)},
		{"reject_in_queued", mach(StateQueued, connected), ev(EvReject)},
		{"approve_in_approved_detached", mach(StateApprovedDetached), ev(EvApprove)},
		{"reject_in_approved_detached", mach(StateApprovedDetached), ev(EvReject)},
		{"approve_in_executing", mach(StateExecuting, connected), ev(EvApprove)},
		{"reject_in_executing", mach(StateExecuting, connected), ev(EvReject)},
		{"dispatch_before_intent", mach(StateExecuting, connected), evDispatch(ResultOK)},
		{"requery_after_intent", mach(StateExecuting, connected, intent), evRQ(goodRQ())},
		{"approve_in_evaluating", mach(StateEvaluating), ev(EvApprove)},
		{"resolved_in_waiting", mach(StateWaiting, connected), ev(EvIntentResolved)},
		{"resolved_in_completed_ok", mach(StateCompleted, intent, result(ResultOK)), ev(EvIntentResolved)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := c.m
			before := m
			if _, err := m.Apply(c.ev); err != ErrNotApplicable {
				t.Errorf("err = %v, want ErrNotApplicable", err)
			}
			if m != before {
				t.Errorf("machine mutated on error")
			}
		})
	}
}

func TestMachineBookkeeping(t *testing.T) {
	m := mach(StateEvaluating)
	if _, err := m.Apply(evStep(goodStep())); err != nil {
		t.Fatal(err)
	}
	if !m.Connected || !m.DialogOpenedAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("T3 must connect the CLI and stamp the dialog opening: %+v", m)
	}
	if _, err := m.Apply(ev(EvApprovalWaitPassed)); err != nil {
		t.Fatal(err)
	}
	if m.Connected {
		t.Errorf("T9 must detach the CLI")
	}
	if _, err := m.Apply(ev(EvApprove)); err != nil {
		t.Fatal(err)
	}
	if !m.ApprovedAt.Equal(t0.Add(time.Minute)) || m.State != StateApprovedDetached {
		t.Errorf("T18 must stamp the approval moment: %+v", m)
	}
	if _, err := m.Apply(evID("a1")); err != nil || m.State != StateExecuting || !m.Connected {
		t.Fatalf("T23: %v %+v", err, m)
	}
	if _, err := m.Apply(evRQ(goodRQ())); err != nil || !m.IntentWritten || !m.Consumed {
		t.Fatalf("T30 must write the intent and consume: %v %+v", err, m)
	}
	if _, err := m.Apply(evDispatch(ResultError)); err != nil || m.Result != ResultError {
		t.Fatalf("T32 must retain the result: %v %+v", err, m)
	}

	d := mach(StateExecuting, connected, intent)
	if _, err := d.Apply(ev(EvDaemonCrash)); err != nil || d.State != StateNone || !d.IntentUnresolved {
		t.Errorf("T37 daemon crash must leave an unresolved intent in state none: %v %+v", err, d)
	}

	f := mach(StateExecuting, connected)
	if _, err := f.Apply(evRQ(func() RequeryFacts {
		r := goodRQ()
		r.Ledger.Entries = []Entry{{Kind: EntryUnresolvedIntent, ApprovalID: "x", IntentID: "i7"}}
		return r
	}())); err != nil || f.Result != ResultForeignIntent || f.Reason != ReasonForeignIntent {
		t.Errorf("T26 must retain foreign_intent: %v %+v", err, f)
	}

	g := mach(StateApprovedDetached, func(m *Machine) { m.ApprovedAt = t0.Add(2 * time.Minute) })
	if _, err := g.Apply(evAt(EvTick, 12*time.Minute)); err != nil || g.Reason != ReasonGrantExpired {
		t.Errorf("T24 must keep the grant_expired reason: %v %+v", err, g)
	}
}
