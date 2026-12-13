package daemon

import (
	"fmt"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// HasIframeTarget reports whether any frame runs in its own process.
func (br *Browser) HasIframeTarget() bool {
	b, _ := br.current()
	res, err := proto.TargetGetTargets{}.Call(b)
	if err != nil {
		return false
	}
	for _, ti := range res.TargetInfos {
		if ti.Type == "iframe" {
			return true
		}
	}
	return false
}

// KillIframeProcesses kills the renderer of every out-of-process frame, which
// leaves their iframe elements with no target to attach to.
func (br *Browser) KillIframeProcesses() error {
	b, _ := br.current()
	res, err := proto.TargetGetTargets{}.Call(b)
	if err != nil {
		return err
	}
	for _, ti := range res.TargetInfos {
		if ti.Type != "iframe" {
			continue
		}
		if _, err := (proto.TargetCloseTarget{TargetID: ti.TargetID}).Call(b); err != nil {
			return err
		}
	}
	return nil
}

// SetClock replaces the clock that stamps session use, so tests can age sessions.
func (s *Server) SetClock(now func() time.Time) { s.now = now }

// Sweep closes the sessions idle for the TTL, as the background janitor does.
func (s *Server) Sweep() { s.sweep() }

// SetOnQueue installs a hook that fires when an operation waits for a slot.
func (s *Server) SetOnQueue(f func()) { s.onQueue = f }

// PID is the process id of the current Chromium, so tests can kill it.
func (br *Browser) PID() int {
	br.mu.Lock()
	defer br.mu.Unlock()
	return br.l.PID()
}

// Rod exposes the current CDP connection.
func (br *Browser) Rod() *rod.Browser {
	b, _ := br.current()
	return b
}

// ForcedKills is how many stops had to fall back to Kill.
func ForcedKills() int64 { return forcedKills.Load() }

// FailRelaunch makes every later relaunch fail with err.
func (br *Browser) FailRelaunch(err error) {
	br.mu.Lock()
	defer br.mu.Unlock()
	br.launch = func() (*chromeProc, *rod.Browser, error) {
		return nil, nil, fmt.Errorf("launch browser: %w", err)
	}
}
