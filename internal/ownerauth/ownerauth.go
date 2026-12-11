// Package ownerauth asks the host owner to approve an irreversible step.
// It fails closed: every helper failure maps to a non-approved Result.
package ownerauth

import (
	"context"
	"errors"
	"time"
)

// Outcome is the final state of one approval request.
type Outcome string

const (
	// Approved means the owner authenticated.
	Approved Outcome = "approved"
	// Denied means the owner rejected or cancelled the dialog.
	Denied Outcome = "denied"
	// Timeout means the owner did not answer in time.
	Timeout Outcome = "timeout"
	// Unavailable means authentication is not possible (no GUI session,
	// locked screen, helper missing, crashed or misbehaving).
	Unavailable Outcome = "unavailable"
	// Cancelled means the caller cancelled the request and the dialog was closed.
	Cancelled Outcome = "cancelled"
)

// Result is the outcome of Approve. Only Outcome == Approved grants anything.
type Result struct {
	Outcome Outcome
	// Detail is a short diagnostic. It never goes back to the agent.
	Detail string
}

// ErrInvalidInput is returned when the reason or timeout are not acceptable.
var ErrInvalidInput = errors.New("ownerauth: invalid input")

// Approver blocks until the owner answers, the timeout expires or ctx is done.
// Result is never Approved when err is non-nil.
type Approver interface {
	Approve(ctx context.Context, reason string, timeout time.Duration) (Result, error)
}
