package daemon

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-rod/rod"

	"github.com/juandarn/tokk/internal/act"
	"github.com/juandarn/tokk/internal/page"
	"github.com/juandarn/tokk/internal/protocol"
)

const (
	livenessTimeout = 3 * time.Second
	// A Chromium closed while still starting on a loaded machine has taken 9s to
	// exit. Keep this under the 15s `daemon stop` timeout.
	stopGrace = 12 * time.Second
)

// forcedKills counts stops that fell back to Kill. Tests read it
// to prove the graceful CDP close path was used.
var forcedKills atomic.Int64

// ErrFatal marks a failure the daemon cannot recover from. The server answers
// daemon_error and stops serving, so the process exits non-zero and a
// supervisor restarts it.
var ErrFatal = errors.New("fatal daemon error")

type fatalError struct{ pe *protocol.Error }

func (f *fatalError) Error() string   { return f.pe.Message }
func (f *fatalError) Unwrap() []error { return []error{f.pe, ErrFatal} }

// Browser owns one headless Chromium process shared by all requests and
// relaunches it once when it dies.
type Browser struct {
	mu     sync.Mutex
	l      *chromeProc
	b      *rod.Browser
	gen    int // bumped on every relaunch
	launch func() (*chromeProc, *rod.Browser, error)

	// Test seam: run hand-off windows headless and hand their page to onWindow.
	windowHeadless bool
	onWindow       func(*rod.Page)
}

// NewBrowser launches Chromium.
func NewBrowser() (*Browser, error) {
	l, b, err := launchChromium()
	if err != nil {
		return nil, err
	}
	return &Browser{l: l, b: b, launch: launchChromium}, nil
}

// Close shuts Chromium down and removes its profile directory.
func (br *Browser) Close() error {
	br.mu.Lock()
	defer br.mu.Unlock()
	return stop(br.l, br.b)
}

// stop closes the browser over CDP and waits for the process to exit, killing
// it only if it ignores the close request.
func stop(l *chromeProc, b *rod.Browser) error {
	cctx, cancel := context.WithTimeout(b.GetContext(), livenessTimeout)
	defer cancel()
	err := b.Context(cctx).Close() // a frozen browser never answers
	exited := make(chan struct{})
	go func() { l.Cleanup(); close(exited) }()
	select {
	case <-exited:
	case <-time.After(stopGrace):
		forcedKills.Add(1)
		l.Kill()
		<-exited
	}
	return err
}

func (br *Browser) current() (*rod.Browser, int) {
	br.mu.Lock()
	defer br.mu.Unlock()
	return br.b, br.gen
}

// relaunch replaces the browser seen at generation gen. If another request
// already did, it is a no-op. A failed launch is fatal.
func (br *Browser) relaunch(gen int) error {
	br.mu.Lock()
	defer br.mu.Unlock()
	if br.gen != gen {
		return nil
	}
	_ = stop(br.l, br.b)
	l, b, err := br.launch()
	if err != nil {
		return &fatalError{&protocol.Error{
			Reason:  protocol.ReasonBrowserRelaunchFailed,
			Message: "browser died and could not be relaunched: " + err.Error(),
		}}
	}
	br.l, br.b = l, b
	br.gen++
	return nil
}

// NewTab opens a session tab in its own context and reports the browser
// generation it belongs to.
func (br *Browser) NewTab(ctx context.Context) (*page.Tab, int, error) {
	b, gen := br.current()
	tab, err := page.NewTab(ctx, b)
	if err == nil {
		return tab, gen, nil
	}
	if alive(b) {
		return nil, gen, err
	}
	if rerr := br.relaunch(gen); rerr != nil {
		return nil, gen, rerr
	}
	b, gen = br.current()
	tab, err = page.NewTab(ctx, b)
	return tab, gen, err
}

// Generation changes every time the browser is relaunched.
func (br *Browser) Generation() int {
	_, gen := br.current()
	return gen
}

// Revive implements Sessioner.
func (br *Browser) Revive(gen int) (bool, error) {
	b, cur := br.current()
	if cur != gen {
		return true, nil
	}
	if alive(b) {
		return false, nil
	}
	if err := br.relaunch(gen); err != nil {
		return true, err
	}
	return true, nil
}

func alive(b *rod.Browser) bool {
	ctx, cancel := context.WithTimeout(context.Background(), livenessTimeout)
	defer cancel()
	_, err := b.Context(ctx).Version()
	return err == nil
}

// suspectsBrowser reports whether err may come from a dead browser rather
// than from the page or the network.
func suspectsBrowser(err error) bool {
	var pe *protocol.Error
	if !errors.As(err, &pe) {
		return true
	}
	switch pe.Reason {
	case protocol.ReasonBrowserUnavailable, protocol.ReasonNetworkError, protocol.ReasonOutlineFailed:
		return true
	}
	return false
}

// Outline reads url in a fresh incognito context discarded afterwards, so
// requests never share cookies. Result.URL is the post-redirect URL. If the
// browser turns out to be dead, it is relaunched and the read retried once.
func (br *Browser) Outline(ctx context.Context, url string) (Result, error) {
	return br.read(ctx, url, false)
}

// Text reads url the same way and returns its text blocks.
func (br *Browser) Text(ctx context.Context, url string) (Result, error) {
	return br.read(ctx, url, true)
}

func (br *Browser) read(ctx context.Context, url string, text bool) (Result, error) {
	res, gen, err := br.outlineOnce(ctx, url, text)
	if err == nil || !suspectsBrowser(err) {
		return res, err
	}
	lost, rerr := br.Revive(gen)
	if rerr != nil {
		return Result{URL: url}, rerr
	}
	if !lost {
		return res, err
	}
	res, _, err = br.outlineOnce(ctx, url, text)
	return res, err
}

func (br *Browser) outlineOnce(ctx context.Context, url string, text bool) (Result, int, error) {
	res := Result{URL: url}
	tab, gen, err := br.NewTab(ctx)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = &protocol.Error{Reason: protocol.ReasonTimeout, Message: page.NeverCommitted}
		}
		return res, gen, err
	}
	defer tab.Close()
	nav := tab.Do(ctx, act.Step{Kind: act.Goto, URL: url}, page.StepOpts{Quiet: true})
	if nav.Status != protocol.StatusOK {
		switch {
		case strings.HasPrefix(nav.Reason, "http_"):
			res.URL = tab.ResponseURL()
		case nav.Reason == protocol.ReasonWall:
			if u := tab.URL(); strings.HasPrefix(u, "http") {
				res.URL = u
			}
		}
		return res, gen, &protocol.Error{Reason: nav.Reason, Message: nav.Message, Kind: nav.Kind}
	}
	// The budget may be spent by now: what loaded is still outlined.
	octx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalTimeout)
	defer cancel()
	if text {
		doc, err := tab.Text(octx, false)
		if err != nil {
			return res, gen, &protocol.Error{Reason: protocol.ReasonOutlineFailed, Message: err.Error()}
		}
		if u := tab.URL(); strings.HasPrefix(u, "http") {
			res.URL = u
		}
		res.Doc, res.NotSettled = doc, nav.NotSettled
		return res, gen, nil
	}
	out, err := tab.Outline(octx)
	if err != nil {
		return res, gen, &protocol.Error{Reason: protocol.ReasonOutlineFailed, Message: err.Error()}
	}
	if u := tab.URL(); strings.HasPrefix(u, "http") {
		res.URL = u
	}
	if out.Empty != "" {
		return res, gen, &protocol.Error{Reason: out.Empty, Message: page.EmptyMessage(out.Empty)}
	}
	res.Nodes, res.Unnamed, res.NotSettled = out.Nodes, out.Unnamed, nav.NotSettled
	return res, gen, nil
}
