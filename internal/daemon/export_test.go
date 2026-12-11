package daemon

import (
	"fmt"
	"time"

	"github.com/go-rod/rod"
)

// SetNavTimeout lets tests shorten the navigation deadline.
func (br *Browser) SetNavTimeout(d time.Duration) { br.navTimeout = d }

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
