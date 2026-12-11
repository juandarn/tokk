package approval

import "time"

// Apply feeds one event to the machine. On error the machine is unchanged.
func (m *Machine) Apply(ev Event) (Outcome, error) {
	n := *m
	if n.State == "" {
		n.State = StateNone
	}
	if n.Kind == "" {
		n.Kind = KindAct
	}
	o, err := n.step(ev)
	if err != nil {
		return Outcome{}, err
	}
	if o.Next != n.State {
		n.EndedAt = ev.At
		if o.Next == StateApprovedDetached {
			n.ApprovedAt = ev.At
		}
	}
	for _, e := range o.Effects {
		switch e.Kind {
		case EffOpenDialog:
			n.DialogOpenedAt = ev.At
		case EffConsume:
			n.Consumed = true
		case EffWriteIntent, EffWriteResolution:
			n.IntentWritten = true
		}
	}
	n.State = o.Next
	*m = n
	return o, nil
}

func (m *Machine) step(ev Event) (Outcome, error) {
	switch ev.Kind {
	case EvAct, EvResumeID:
		return m.onKey(ev)
	case EvIrreversibleStep:
		if m.State != StateEvaluating {
			return Outcome{}, ErrNotApplicable
		}
		return m.onNewStep(ev), nil
	case EvResolveRequest:
		switch {
		case m.State == StateEvaluating:
			return m.onNewStep(ev), nil
		case m.Kind == KindResolve && ev.Step.Target == m.Target && (m.State.IsOpen() || m.State == StateExecuting):
			return busyWithID("T63", m.State), nil
		}
		return Outcome{}, ErrNotApplicable
	case EvActFinished:
		if m.State != StateEvaluating {
			return Outcome{}, ErrNotApplicable
		}
		return mk("T61", StateNone, StatusActResult, ExitNone), nil
	case EvApprovalWaitPassed:
		switch m.State {
		case StateWaiting:
			m.Connected = false
			o := mk("T9", StateOpenDetached, StatusApprovalPending, 11, eff(EffReleaseOriginMutex)...)
			o.IncludesID = true
			return o, nil
		case StateQueued:
			m.Connected = false
			o := mk("T55", StateQueued, StatusApprovalPending, 11, eff(EffReleaseOriginMutex)...)
			o.IncludesID = true
			return o, nil
		}
	case EvCLIDisconnect:
		return m.onDisconnect(ev)
	case EvApprove:
		switch m.State {
		case StateWaiting:
			return mk("T11", StateExecuting, StatusContinue, ExitNone, eff(EffCloseDialog)...), nil
		case StateOpenDetached:
			return mk("T18", StateApprovedDetached, StatusNone, ExitNone, eff(EffCloseDialog)...), nil
		}
	case EvReject:
		switch m.State {
		case StateWaiting:
			return mk("T12", StateRejected, StatusDenied, 3, eff(EffCloseDialog, EffReleaseReservation)...), nil
		case StateOpenDetached:
			return mk("T19", StateRejected, StatusNone, ExitNone, eff(EffCloseDialog, EffReleaseReservation)...), nil
		}
	case EvSessionClose, EvChromiumCrash, EvDaemonCrash:
		return m.onTeardown(ev)
	case EvHelperLost:
		if m.State == StateQueued || m.State == StateWaiting || m.State == StateOpenDetached {
			return m.unavailable(), nil
		}
	case EvTurnComes:
		if m.State != StateQueued {
			break
		}
		if !ev.DialogCanOpen {
			return m.unavailable(), nil
		}
		if m.Connected {
			return mk("T57", StateWaiting, StatusContinue, ExitNone, eff(EffOpenDialog)...), nil
		}
		return mk("T57", StateOpenDetached, StatusNone, ExitNone, eff(EffOpenDialog)...), nil
	case EvRequery:
		if m.State == StateExecuting && !m.IntentWritten {
			return m.onRequery(ev), nil
		}
	case EvDispatchResult:
		if m.State == StateExecuting && m.IntentWritten && m.Kind == KindAct {
			return m.onDispatch(ev.Dispatch)
		}
	case EvTick:
		return m.onTick(ev.At), nil
	case EvIntentResolved:
		return m.onResolved()
	}
	return Outcome{}, ErrNotApplicable
}

func (m *Machine) onKey(ev Event) (Outcome, error) {
	known := (m.State != StateNone && m.State != StateForgotten) || m.IntentUnresolved
	if known {
		if ev.Kind == EvResumeID && ev.ID != m.ID {
			return Outcome{}, ErrNotApplicable
		}
		if ev.Kind == EvAct && ev.Key != m.Key {
			switch {
			case m.State == StateEvaluating:
				return mk("T47", m.State, StatusBusy, 9), nil
			case m.State.IsOpen():
				return busyWithID("T25", m.State), nil
			case m.State == StateExecuting:
				return busyWithID("T29", m.State), nil
			}
			return Outcome{}, ErrNotApplicable
		}
	}
	rec := &Record{
		StepsHash: m.StepsHash, State: m.State, Kind: m.Kind, Connected: m.Connected,
		IntentUnresolved: m.IntentUnresolved, Result: m.Result, Reason: m.Reason,
	}
	res := Lookup(LookupQuery{ByID: ev.Kind == EvResumeID, StepsHash: ev.StepsHash, Rec: rec})
	switch res.Out.Row {
	case "T17", "T23", "T56":
		m.Connected = true
	case "T1", "T44":
		m.Key, m.StepsHash = ev.Key, ev.StepsHash
	}
	return res.Out, nil
}

func (m *Machine) ledgerBlocks(l Ledger, target string, session string) (intent *Entry, reservation bool) {
	for i := range l.Entries {
		e := l.Entries[i]
		if m.ID != "" && e.ApprovalID == m.ID {
			continue
		}
		switch e.Kind {
		case EntryUnresolvedIntent:
			if intent == nil && (target == "" || e.IntentID != target) {
				intent = &l.Entries[i]
			}
		case EntryPending:
			if e.Session != session {
				reservation = true
			}
		}
	}
	return intent, reservation
}

// onNewStep applies the check order of an irreversible step (T3 to T6, T54)
// or of an `intent resolve` request (T59, T62, T63).
func (m *Machine) onNewStep(ev Event) Outcome {
	f := ev.Step
	resolve := ev.Kind == EvResolveRequest
	refuse := func(row string, st Status, exit int) Outcome { return mk(row, StateNone, st, exit) }

	if !f.Ledger.Readable {
		return refuse("T6", StatusApprovalUnavailable, 10)
	}
	target := ""
	if resolve {
		target = f.Target
		switch f.TargetState {
		case TargetUnknown:
			o := refuse("T62", StatusInvalidInput, 2)
			o.Reason = ReasonIntentNotFound
			return o
		case TargetResolved:
			o := refuse("T62", StatusInvalidInput, 2)
			o.Reason = ReasonAlreadyResolve
			return o
		}
		if f.OpenResolveID != "" {
			o := refuse("T63", StatusBusy, 9)
			o.IncludesID = true
			return o
		}
	}
	intent, reservation := m.ledgerBlocks(f.Ledger, target, f.Session)
	if intent != nil {
		return refuse("T4", StatusUnknownOutcome, 7)
	}
	if reservation && !resolve {
		return refuse("T5", StatusBusy, 9)
	}
	if !f.HelperAvailable || f.NoInput {
		return refuse("T6", StatusApprovalUnavailable, 10)
	}
	m.Connected = true
	row3, row54 := "T3", "T54"
	if resolve {
		row3, row54 = "T59", "T59"
	}
	if f.OtherDialogOpen {
		return mk(row54, StateQueued, StatusCLIWaits, ExitNone, eff(EffTakeReservation)...)
	}
	return mk(row3, StateWaiting, StatusCLIWaits, ExitNone, eff(EffOpenDialog, EffTakeReservation)...)
}

func interrupted(ev Event) (Status, int) {
	if ev.CanPrint {
		return StatusInterrupted, ev.Signal
	}
	return StatusNone, ExitNone
}

func (m *Machine) onDisconnect(ev Event) (Outcome, error) {
	st, exit := interrupted(ev)
	switch m.State {
	case StateEvaluating:
		return mk("T7", StateNone, st, exit), nil
	case StateWaiting:
		m.Connected = false
		return mk("T10", StateOpenDetached, st, exit, eff(EffReleaseOriginMutex)...), nil
	case StateQueued:
		m.Connected = false
		return mk("T55", StateQueued, st, exit, eff(EffReleaseOriginMutex)...), nil
	case StateExecuting:
		m.Connected = false
		switch {
		case m.Kind == KindResolve && m.IntentWritten:
			m.Result = ResultOK
			return mk("T65", StateCompleted, StatusNone, ExitNone, eff(EffReleaseReservation, EffRetainFinalResult)...), nil
		case m.Kind == KindResolve:
			return mk("T65", StateCancelled, StatusNone, ExitNone, eff(EffReleaseReservation)...), nil
		case m.IntentWritten:
			return mk("T34", StateExecuting, StatusNone, ExitNone, eff(EffRetainFinalResult)...), nil
		}
		return mk("T51", StateCancelled, StatusNone, ExitNone, eff(EffReleaseReservation)...), nil
	}
	return Outcome{}, ErrNotApplicable
}

func (m *Machine) onTeardown(ev Event) (Outcome, error) {
	daemon := ev.Kind == EvDaemonCrash
	crash := []EffectKind{EffDiscardReservationOnStart, EffWriteCancelledMarker}
	sessionOrDaemon := func() (Status, int) {
		if daemon {
			return StatusDaemonError, 6
		}
		return StatusSessionError, 5
	}
	toConnected := func() (Status, int) {
		if m.Connected {
			return sessionOrDaemon()
		}
		return StatusNone, ExitNone
	}
	switch m.State {
	case StateEvaluating:
		st, exit := sessionOrDaemon()
		return mk("T8", StateNone, st, exit), nil
	case StateWaiting, StateQueued:
		st, exit := toConnected()
		switch {
		case daemon:
			return mk("T16", StateCancelled, st, exit, eff(crash...)...), nil
		case m.State == StateWaiting:
			return mk("T15", StateCancelled, st, exit, eff(EffCloseDialogInvalidateAuth, EffReleaseReservation)...), nil
		}
		return mk("T15", StateCancelled, st, exit, eff(EffReleaseReservation)...), nil
	case StateOpenDetached, StateApprovedDetached:
		if daemon {
			return mk("T22", StateCancelled, StatusNone, ExitNone, eff(crash...)...), nil
		}
		return mk("T21", StateCancelled, StatusNone, ExitNone, eff(EffCloseDialogInvalidateAuth, EffReleaseReservation)...), nil
	case StateExecuting:
		if m.IntentWritten {
			switch ev.Kind {
			case EvSessionClose:
				return mk("T35", StateExecuting, StatusNone, ExitNone, eff(EffDeferSessionClose)...), nil
			case EvChromiumCrash:
				m.Result = ResultUnknown
				return mk("T37", StateCompleted, StatusUnknownOutcome, 7, eff(EffReleaseReservation, EffWriteDoneUnknown)...), nil
			}
			m.IntentUnresolved = true
			return mk("T37", StateNone, StatusUnknownOutcome, 7, eff(EffDiscardReservationOnStart)...), nil
		}
		switch ev.Kind {
		case EvSessionClose:
			st, exit := toConnected()
			return mk("T52", StateCancelled, st, exit, eff(EffReleaseReservation)...), nil
		case EvChromiumCrash:
			return mk("T36", StateCancelled, StatusSessionError, 5, eff(EffReleaseReservation)...), nil
		}
		return mk("T36", StateCancelled, StatusDaemonError, 6, eff(crash...)...), nil
	}
	return Outcome{}, ErrNotApplicable
}

// unavailable is T50: the helper died, the screen locked or the dialog could
// not be opened.
func (m *Machine) unavailable() Outcome {
	st, exit := StatusNone, ExitNone
	if m.Connected {
		st, exit = StatusApprovalUnavailable, 10
	}
	effects := eff(EffReleaseReservation)
	if m.State != StateQueued {
		effects = eff(EffCloseDialog, EffReleaseReservation)
	}
	o := mk("T50", StateUnavailable, st, exit, effects...)
	if m.Connected {
		o = newKey(o)
	}
	return o
}

func (m *Machine) onRequery(ev Event) Outcome {
	f := ev.Requery
	if !f.Ledger.Readable {
		return m.unreadable()
	}
	target := f.Target
	if target == "" {
		target = m.Target
	}
	if e, _ := m.ledgerBlocks(f.Ledger, target, ""); e != nil {
		m.Result, m.Reason = ResultForeignIntent, ReasonForeignIntent
		o := mk("T26", StateCompleted, StatusUnknownOutcome, 7,
			Effect{Kind: EffReleaseReservation}, Effect{Kind: EffConsume}, Effect{Kind: EffRetainForeignMarker, Ref: e.IntentID})
		o.Reason = ReasonForeignIntent
		return o
	}
	if m.Kind == KindAct {
		if !f.Actionable {
			o := newKey(mk("T48", StateNotActionable, StatusFailed, 1, eff(EffReleaseReservation, EffConsume)...))
			o.Reason = ReasonNotActionable
			return o
		}
		if !f.DigestSame {
			o := newKey(mk("T27", StateDigestChanged, StatusFailed, 1, eff(EffReleaseReservation, EffConsume)...))
			o.Reason = ReasonDigestChanged
			return o
		}
	}
	if !f.FsyncOK {
		return m.unreadable()
	}
	if m.Kind == KindResolve {
		m.Result = ResultOK
		return mk("T60", StateCompleted, StatusOK, 0, eff(EffReleaseReservation, EffWriteResolution, EffConsume)...)
	}
	return mk("T30", StateExecuting, StatusContinue, ExitNone, eff(EffWriteIntent, EffConsume, EffDispatchStep)...)
}

// unreadable is T49: the ledger cannot be read or the fsync of the intent fails.
func (m *Machine) unreadable() Outcome {
	return newKey(mk("T49", StateUnavailable, StatusApprovalUnavailable, 10, eff(EffReleaseReservation, EffConsume)...))
}

func (m *Machine) onDispatch(r ResultKind) (Outcome, error) {
	switch r {
	case ResultOK:
		m.Result = ResultOK
		return mk("T31", StateCompleted, StatusOK, 0, eff(EffReleaseReservation, EffWriteDoneOK)...), nil
	case ResultError:
		m.Result = ResultError
		return mk("T32", StateCompleted, StatusFailed, 1, eff(EffReleaseReservation, EffWriteDoneError)...), nil
	case ResultUnknown:
		m.Result = ResultUnknown
		return mk("T33", StateCompleted, StatusUnknownOutcome, 7, eff(EffReleaseReservation, EffWriteDoneUnknown)...), nil
	}
	return Outcome{}, ErrNotApplicable
}

func (m *Machine) noChange() Outcome {
	return Outcome{Next: m.State, Status: StatusNone, Exit: ExitNone}
}

func (m *Machine) onTick(at time.Time) Outcome {
	due := func(from time.Time, d time.Duration) bool { return !at.Before(from.Add(d)) }
	switch m.State {
	case StateWaiting:
		if due(m.DialogOpenedAt, m.Cfg.ApprovalTimeout) {
			return mk("T13", StateExpired, StatusApprovalTimeout, 3, eff(EffCloseDialogInvalidateAuth, EffReleaseReservation)...)
		}
	case StateOpenDetached:
		if due(m.DialogOpenedAt, m.Cfg.ApprovalTimeout) {
			return mk("T20", StateExpired, StatusNone, ExitNone, eff(EffCloseDialogInvalidateAuth, EffReleaseReservation)...)
		}
	case StateApprovedDetached:
		deadline := m.DialogOpenedAt.Add(m.Cfg.ApprovalTimeout)
		if r := m.ApprovedAt.Add(m.Cfg.Retention); r.After(deadline) {
			deadline = r
		}
		if !at.Before(deadline) {
			m.Reason = ReasonGrantExpired
			o := mk("T24", StateExpired, StatusNone, ExitNone, eff(EffReleaseReservation, EffRetainGrantExpiredMarker)...)
			o.Reason = ReasonGrantExpired
			return o
		}
	case StateCompleted:
		if m.Result == ResultOK && due(m.EndedAt, m.Cfg.DedupeWindow) {
			effects := []Effect(nil)
			if m.Job {
				effects = eff(EffCloseJobContext)
			}
			return mk("T42", StateForgotten, StatusNone, ExitNone, effects...)
		}
	case StateRejected, StateExpired, StateCancelled, StateDigestChanged, StateNotActionable, StateUnavailable:
		if due(m.EndedAt, m.Cfg.Retention) {
			return mk("T43", StateForgotten, StatusNone, ExitNone, eff(EffDeleteMarker)...)
		}
	}
	return m.noChange()
}

func (m *Machine) onResolved() (Outcome, error) {
	nonOK := m.State == StateCompleted && (m.Result == ResultError || m.Result == ResultUnknown || m.Result == ResultForeignIntent)
	if !nonOK && !(m.State == StateNone && m.IntentUnresolved) {
		return Outcome{}, ErrNotApplicable
	}
	m.IntentUnresolved = false
	effects := eff(EffDeleteMarker)
	if m.Job {
		effects = append(effects, Effect{Kind: EffCloseJobContext})
	}
	return mk("T58", StateForgotten, StatusNone, ExitNone, effects...), nil
}
