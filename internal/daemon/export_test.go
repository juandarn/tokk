package daemon

import (
	"fmt"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
)

// SetNavTimeout lets tests shorten the navigation deadline.
func (br *Browser) SetNavTimeout(d time.Duration) { br.navTimeout = d }

// PID is the process id of the current Chromium, so tests can kill it.
func (br *Browser) PID() int {
	br.mu.Lock()
	defer br.mu.Unlock()
	return br.l.PID()
}

// ForcedKills is how many stops had to fall back to the launcher Kill.
func ForcedKills() int64 { return forcedKills.Load() }

// FailRelaunch makes every later relaunch fail with err.
func (br *Browser) FailRelaunch(err error) {
	br.mu.Lock()
	defer br.mu.Unlock()
	br.launch = func() (*launcher.Launcher, *rod.Browser, error) {
		return nil, nil, fmt.Errorf("launch browser: %w", err)
	}
}
