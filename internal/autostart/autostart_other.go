//go:build !unix

package autostart

import (
	"time"

	"github.com/juandarn/tokk/internal/protocol"
)

// HoldPID is a no-op where the daemon cannot run.
func HoldPID(string) (func(), error) { return func() {}, nil }

// Ensure reports that auto-start needs a Unix platform.
func Ensure(string, string, time.Duration) *protocol.Error {
	return &protocol.Error{Reason: protocol.ReasonAutostartFailed, Message: "auto-start is not supported on this platform"}
}

// Stop reports that stopping needs a Unix platform.
func Stop(string, time.Duration) (int, *protocol.Error) {
	return 0, &protocol.Error{Reason: protocol.ReasonStopFailed, Message: "daemon stop is not supported on this platform"}
}
