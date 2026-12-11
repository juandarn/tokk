// Package approval is the pure approval state machine (docs/design.md, section 5).
// No clock, files or dialogs: they come in as event facts and go out as effects.
package approval

import (
	"errors"
	"time"
)

// State is the state of an approval.
type State string

const (
	StateNone             State = "none"
	StateEvaluating       State = "evaluating"
	StateQueued           State = "queued"
	StateWaiting          State = "waiting"
	StateOpenDetached     State = "open_detached"
	StateApprovedDetached State = "approved_detached"
	StateExecuting        State = "executing"
	StateCompleted        State = "completed"
	StateRejected         State = "rejected"
	StateExpired          State = "expired"
	StateCancelled        State = "cancelled"
	StateDigestChanged    State = "digest_changed"
	StateNotActionable    State = "not_actionable"
	StateUnavailable      State = "unavailable"
	StateForgotten        State = "forgotten"
)

// IsOpen reports whether the state is one of the four open states.
func (s State) IsOpen() bool {
	switch s {
	case StateQueued, StateWaiting, StateOpenDetached, StateApprovedDetached:
		return true
	}
	return false
}

// Status is the `status` the CLI reports. The pseudo statuses describe rows
// where the table says "the act continues", "the CLI waits", "none" or "the
// act's own result".
type Status string

const (
	StatusContinue            Status = "continue"
	StatusCLIWaits            Status = "cli_waits"
	StatusNone                Status = "none"
	StatusActResult           Status = "act_result"
	StatusOK                  Status = "ok"
	StatusFailed              Status = "failed"
	StatusInvalidInput        Status = "invalid_input"
	StatusDenied              Status = "denied"
	StatusApprovalTimeout     Status = "approval_timeout"
	StatusSessionError        Status = "session_error"
	StatusDaemonError         Status = "daemon_error"
	StatusUnknownOutcome      Status = "unknown_outcome"
	StatusBusy                Status = "busy"
	StatusApprovalUnavailable Status = "approval_unavailable"
	StatusApprovalPending     Status = "approval_pending"
	StatusApprovalNotFound    Status = "approval_not_found"
	StatusInterrupted         Status = "interrupted"
)

// ExitNone is the exit code of rows that produce no exit.
const ExitNone = -1

const (
	ExitSIGINT  = 130
	ExitSIGTERM = 143
)

// Notes and reasons are fixed codes.
const (
	NoteUseNewKey = "use_new_key"

	ReasonDigestChanged  = "digest_changed"
	ReasonNotActionable  = "not_actionable"
	ReasonForeignIntent  = "foreign_intent"
	ReasonGrantExpired   = "grant_expired"
	ReasonIntentNotFound = "intent_not_found"
	ReasonAlreadyResolve = "already_resolved"
)

// Kind tells an `act` approval from an `intent resolve` approval.
type Kind string

const (
	KindAct     Kind = "act"
	KindResolve Kind = "resolve"
)

// ResultKind is the retained result of a completed approval.
type ResultKind string

const (
	ResultNone          ResultKind = ""
	ResultOK            ResultKind = "ok"
	ResultError         ResultKind = "error"
	ResultUnknown       ResultKind = "unknown"
	ResultForeignIntent ResultKind = "foreign_intent"
)

// Config holds the durations the machine needs. All of them are inputs.
type Config struct {
	ApprovalTimeout time.Duration
	Retention       time.Duration // approval_result_retention
	DedupeWindow    time.Duration
}

// EffectKind is a side effect the caller must carry out.
type EffectKind string

const (
	EffOpenDialog                EffectKind = "open_dialog"
	EffCloseDialog               EffectKind = "close_dialog"
	EffCloseDialogInvalidateAuth EffectKind = "close_dialog_invalidate_auth"
	EffTakeReservation           EffectKind = "take_reservation"
	EffReleaseReservation        EffectKind = "release_reservation"
	EffReleaseOriginMutex        EffectKind = "release_origin_mutex"
	EffTakeOriginMutex           EffectKind = "take_origin_mutex"
	EffDiscardReservationOnStart EffectKind = "discard_reservation_on_startup"
	EffWriteIntent               EffectKind = "write_intent"
	EffConsume                   EffectKind = "consume"
	EffDispatchStep              EffectKind = "dispatch_step"
	EffWriteDoneOK               EffectKind = "write_done_ok"
	EffWriteDoneError            EffectKind = "write_done_error"
	EffWriteDoneUnknown          EffectKind = "write_done_unknown"
	EffWriteResolution           EffectKind = "write_resolution"
	EffWriteCancelledMarker      EffectKind = "write_cancelled_marker"
	EffRetainForeignMarker       EffectKind = "retain_foreign_intent_marker"
	EffRetainGrantExpiredMarker  EffectKind = "retain_grant_expired_marker"
	EffRetainFinalResult         EffectKind = "retain_final_result"
	EffDeleteMarker              EffectKind = "delete_marker"
	EffDeferSessionClose         EffectKind = "defer_session_close"
	EffCloseJobContext           EffectKind = "close_job_context"
)

// Effect is one side effect. Ref carries an id when the effect needs one.
type Effect struct {
	Kind EffectKind
	Ref  string
}

// Outcome is what one Apply produces.
type Outcome struct {
	Row        string // table row id ("T14"), "" when no row applies
	Next       State
	Status     Status
	Exit       int
	Reason     string
	Notes      []string
	IncludesID bool // the status carries the approval id
	Effects    []Effect
}

// EventKind enumerates the events of the table.
type EventKind string

const (
	EvAct                EventKind = "act"            // an act with Key
	EvResumeID           EventKind = "resume_id"      // --resume <ID>
	EvIrreversibleStep   EventKind = "irreversible"   // evaluating reached an irreversible step
	EvResolveRequest     EventKind = "resolve"        // intent resolve <id>
	EvActFinished        EventKind = "act_finished"   // no irreversible step reached
	EvApprovalWaitPassed EventKind = "wait_passed"    // --approval-wait passes
	EvCLIDisconnect      EventKind = "cli_disconnect" // or agent timeout
	EvApprove            EventKind = "approve"
	EvReject             EventKind = "reject"
	EvSessionClose       EventKind = "session_close"
	EvChromiumCrash      EventKind = "chromium_crash"
	EvDaemonCrash        EventKind = "daemon_crash"
	EvHelperLost         EventKind = "helper_lost"
	EvTurnComes          EventKind = "turn_comes"
	EvRequery            EventKind = "requery"
	EvDispatchResult     EventKind = "dispatch_result"
	EvTick               EventKind = "tick"
	EvIntentResolved     EventKind = "intent_resolved"
)

// EntryKind is the kind of a ledger entry for one origin.
type EntryKind string

const (
	EntryUnresolvedIntent EntryKind = "unresolved_intent"
	EntryPending          EntryKind = "pending"
)

// Entry is a ledger entry of the origin.
type Entry struct {
	Kind       EntryKind
	ApprovalID string
	IntentID   string
	Session    string
}

// Ledger is the view of the intent ledger the caller read.
type Ledger struct {
	Readable bool
	Entries  []Entry
}

// TargetState is the state of the intent an `intent resolve` points to.
type TargetState string

const (
	TargetUnresolved TargetState = "unresolved"
	TargetResolved   TargetState = "resolved"
	TargetUnknown    TargetState = "unknown"
)

// StepFacts are the facts for the check order of a new irreversible step or
// of an `intent resolve` request.
type StepFacts struct {
	Ledger          Ledger
	Session         string
	HelperAvailable bool // interactive session, unlocked screen, helper alive
	NoInput         bool // --no-input
	OtherDialogOpen bool
	// intent resolve only
	Target        string
	TargetState   TargetState
	OpenResolveID string // open approval already resolving Target
}

// RequeryFacts are the facts of the ledger re-query in `executing`.
type RequeryFacts struct {
	Ledger     Ledger
	Target     string // intent resolve: the targeted intent id
	Actionable bool
	DigestSame bool
	FsyncOK    bool
}

// Event is one input of the machine.
type Event struct {
	Kind EventKind
	At   time.Time

	Key       string // EvAct
	StepsHash string // EvAct
	ID        string // EvResumeID

	Signal   int  // EvCLIDisconnect: ExitSIGINT or ExitSIGTERM
	CanPrint bool // EvCLIDisconnect: the client can print the result

	Step    StepFacts    // EvIrreversibleStep, EvResolveRequest
	Requery RequeryFacts // EvRequery

	DialogCanOpen bool       // EvTurnComes
	Dispatch      ResultKind // EvDispatchResult
}

// Machine is one approval. The zero value is the state `none`.
type Machine struct {
	Cfg       Config
	ID        string
	Key       string
	StepsHash string
	Kind      Kind
	Target    string // intent resolve: targeted intent id
	Job       bool

	State State
	// Connected: a CLI is connected to the approval.
	Connected bool
	// IntentWritten: the intent (or, in intent resolve, the resolution) was
	// written with fsync.
	IntentWritten bool
	// Consumed: the approval is not reusable.
	Consumed bool
	// IntentUnresolved: an intent without done exists for this approval
	// (state none after a daemon crash, T53).
	IntentUnresolved bool
	Result           ResultKind
	Reason           string

	DialogOpenedAt time.Time
	ApprovedAt     time.Time
	EndedAt        time.Time
}

// ErrNotApplicable is returned when the table has no row for the event in
// the machine's state (for example "approve" in queued).
var ErrNotApplicable = errors.New("approval: event does not apply in this state")

// Apply feeds one event to the machine.
func (m *Machine) Apply(ev Event) (Outcome, error) {
	panic("not implemented")
}

// Record is what the daemon knows about a key or an approval id.
type Record struct {
	StepsHash        string
	State            State
	Kind             Kind
	Connected        bool
	IntentUnresolved bool
	Result           ResultKind
	Reason           string
}

// LookupQuery is the input of the key lookup.
type LookupQuery struct {
	ByID      bool // --resume <id> (no steps hash check)
	StepsHash string
	Rec       *Record // nil: nothing known
}

// Resolution is the result of the lookup.
type Resolution struct {
	Step int // 0 to 7
	Out  Outcome
}

// Lookup implements the ordered lookup of a key or --resume (steps 0 to 7).
func Lookup(q LookupQuery) Resolution {
	panic("not implemented")
}
