package approval

func eff(kinds ...EffectKind) []Effect {
	out := make([]Effect, 0, len(kinds))
	for _, k := range kinds {
		out = append(out, Effect{Kind: k})
	}
	return out
}

func mk(row string, next State, st Status, exit int, effects ...Effect) Outcome {
	return Outcome{Row: row, Next: next, Status: st, Exit: exit, Effects: effects}
}

func busyWithID(row string, s State) Outcome {
	o := mk(row, s, StatusBusy, 9)
	o.IncludesID = true
	return o
}

func newKey(o Outcome) Outcome {
	o.Notes = []string{NoteUseNewKey}
	return o
}

// Lookup applies the ordered lookup of a key or `--resume <id>`: the first
// matching step wins.
func Lookup(q LookupQuery) Resolution {
	r := q.Rec
	if r == nil {
		r = &Record{State: StateNone}
	}
	known := (r.State != StateNone && r.State != StateForgotten) || r.IntentUnresolved

	// 0) known key with a different steps hash.
	if !q.ByID && known && r.StepsHash != q.StepsHash {
		return Resolution{0, mk("", r.State, StatusInvalidInput, 2)}
	}
	// 1) key in evaluating.
	if r.State == StateEvaluating {
		return Resolution{1, mk("T47", r.State, StatusBusy, 9)}
	}
	// 2) open states.
	switch r.State {
	case StateWaiting:
		return Resolution{2, busyWithID("T14", r.State)}
	case StateQueued:
		if r.Connected {
			return Resolution{2, busyWithID("T14", r.State)}
		}
		return Resolution{2, mk("T56", StateQueued, StatusContinue, ExitNone, eff(EffTakeOriginMutex)...)}
	case StateOpenDetached:
		return Resolution{2, mk("T17", StateWaiting, StatusContinue, ExitNone, eff(EffTakeOriginMutex)...)}
	case StateApprovedDetached:
		return Resolution{2, mk("T23", StateExecuting, StatusContinue, ExitNone, eff(EffTakeOriginMutex)...)}
	}
	// 3) executing.
	if r.State == StateExecuting {
		return Resolution{3, busyWithID("T28", r.State)}
	}
	// 4) unresolved intent, or a completed result that never expires.
	if r.State == StateCompleted && (r.Result == ResultError || r.Result == ResultUnknown || r.Result == ResultForeignIntent) {
		return Resolution{4, mk("T46", r.State, StatusUnknownOutcome, 7)}
	}
	if r.IntentUnresolved {
		return Resolution{4, mk("T53", r.State, StatusUnknownOutcome, 7)}
	}
	// 5) cancelled marker.
	if r.State == StateCancelled {
		return Resolution{5, newKey(mk("T40", r.State, StatusApprovalNotFound, 12))}
	}
	// 6) retained results.
	switch r.State {
	case StateCompleted:
		if r.Result == ResultOK {
			row := "T38"
			if r.Kind == KindResolve {
				row = "T64"
			}
			return Resolution{6, mk(row, r.State, StatusOK, 0)}
		}
	case StateRejected:
		return Resolution{6, newKey(mk("T39", r.State, StatusDenied, 3))}
	case StateExpired:
		o := newKey(mk("T39", r.State, StatusApprovalTimeout, 3))
		if r.Reason == ReasonGrantExpired {
			o.Reason = ReasonGrantExpired
		}
		return Resolution{6, o}
	case StateDigestChanged:
		o := newKey(mk("T41", r.State, StatusFailed, 1))
		o.Reason = ReasonDigestChanged
		return Resolution{6, o}
	case StateNotActionable:
		o := newKey(mk("T41", r.State, StatusFailed, 1))
		o.Reason = ReasonNotActionable
		return Resolution{6, o}
	case StateUnavailable:
		return Resolution{6, newKey(mk("T41", r.State, StatusApprovalUnavailable, 10))}
	}
	// 7) nothing: an unknown key runs as a new act, an unknown id is not found.
	if q.ByID {
		row := "T2"
		if r.State == StateForgotten {
			row = "T45"
		}
		return Resolution{7, mk(row, r.State, StatusApprovalNotFound, 12)}
	}
	row := "T1"
	if r.State == StateForgotten {
		row = "T44"
	}
	return Resolution{7, mk(row, StateEvaluating, StatusContinue, ExitNone)}
}
