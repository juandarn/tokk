package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/page"
	"github.com/juandarn/tokk/internal/protocol"
)

const (
	defaultNavTimeout = 30 * time.Second
	livenessTimeout   = 3 * time.Second
	// A Chromium closed while still starting on a loaded machine has taken 9s to
	// exit. Keep this, plus Kill's 1s, under the 15s `daemon stop` timeout.
	stopGrace = 12 * time.Second
)

// forcedKills counts stops that fell back to the launcher Kill. Tests read it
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
	mu         sync.Mutex
	l          *launcher.Launcher
	b          *rod.Browser
	gen        int // bumped on every relaunch
	launch     func() (*launcher.Launcher, *rod.Browser, error)
	navTimeout time.Duration
}

// launchChromium starts Chromium. A locally installed Chrome is preferred;
// rod downloads Chromium only when none is found.
func launchChromium() (*launcher.Launcher, *rod.Browser, error) {
	l := launcher.New().Headless(true)
	if bin, ok := launcher.LookPath(); ok {
		l = l.Bin(bin)
	}
	u, err := l.Launch()
	if err != nil {
		return nil, nil, fmt.Errorf("launch browser: %w", err)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		l.Kill()
		l.Cleanup()
		return nil, nil, fmt.Errorf("connect browser: %w", err)
	}
	return l, b, nil
}

// NewBrowser launches Chromium.
func NewBrowser() (*Browser, error) {
	l, b, err := launchChromium()
	if err != nil {
		return nil, err
	}
	return &Browser{l: l, b: b, launch: launchChromium, navTimeout: defaultNavTimeout}, nil
}

// Close shuts Chromium down and removes its profile directory.
func (br *Browser) Close() error {
	br.mu.Lock()
	defer br.mu.Unlock()
	return stop(br.l, br.b)
}

// stop closes the browser over CDP and waits for the process to exit. The
// launcher's Kill always sleeps 1s first, so it is only used if the browser
// ignores the close request.
func stop(l *launcher.Launcher, b *rod.Browser) error {
	err := b.Close()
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
	b, gen := br.current()
	res, err := br.outlineOn(ctx, b, url)
	if err == nil || !suspectsBrowser(err) || alive(b) {
		return res, err
	}
	if rerr := br.relaunch(gen); rerr != nil {
		return Result{URL: url}, rerr
	}
	b, _ = br.current()
	return br.outlineOn(ctx, b, url)
}

// mainDoc records the last main-frame document response seen by the page.
type mainDoc struct {
	mu     sync.Mutex
	status int
	url    string
	seen   chan struct{}
	once   sync.Once
}

func (d *mainDoc) record(status int, url string) {
	d.mu.Lock()
	d.status, d.url = status, url
	d.mu.Unlock()
	d.once.Do(func() { close(d.seen) })
}

func (d *mainDoc) get() (int, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status, d.url
}

func (br *Browser) outlineOn(ctx context.Context, b *rod.Browser, url string) (Result, error) {
	res := Result{URL: url}
	timeout := &protocol.Error{Reason: protocol.ReasonTimeout, Message: fmt.Sprintf("page did not load within %s", br.navTimeout)}
	ictx, cancel := context.WithTimeout(ctx, br.navTimeout)
	defer cancel()
	inc, err := b.Context(ictx).Incognito()
	if err != nil {
		return res, unavailable("new context", err)
	}
	defer inc.Close()
	p, err := inc.Page(proto.TargetCreateTarget{})
	if err != nil {
		return res, unavailable("new page", err)
	}
	if err := (proto.NetworkEnable{}).Call(p); err != nil {
		return res, unavailable("enable network", err)
	}
	doc := &mainDoc{seen: make(chan struct{})}
	go p.EachEvent(func(e *proto.NetworkResponseReceived) {
		if e.Type == proto.NetworkResourceTypeDocument && e.FrameID == p.FrameID {
			doc.record(e.Response.Status, e.Response.URL)
		}
	})()

	navErr := p.Navigate(url)
	if navErr == nil {
		navErr = p.WaitLoad()
	}
	if errors.Is(ictx.Err(), context.DeadlineExceeded) {
		return res, timeout
	}
	if navErr != nil && !strings.Contains(navErr.Error(), "ERR_HTTP_RESPONSE_CODE_FAILURE") {
		return res, navigationError(navErr)
	}
	select { // the response event always precedes load; wait for its delivery
	case <-doc.seen:
	case <-ictx.Done():
		if errors.Is(ictx.Err(), context.DeadlineExceeded) {
			return res, timeout
		}
		return res, navigationError(ictx.Err())
	}
	status, final := doc.get()
	res.URL = final
	if info, err := p.Info(); err == nil && strings.HasPrefix(info.URL, "http") && status < 400 {
		res.URL = info.URL
	}
	if status >= 400 {
		return res, &protocol.Error{Reason: fmt.Sprintf("http_%d", status), Message: fmt.Sprintf("main document answered HTTP %d", status)}
	}
	out, err := page.Outline(p)
	res.Nodes, res.Unnamed = out.Nodes, out.Unnamed
	return res, err
}

func unavailable(what string, err error) *protocol.Error {
	return &protocol.Error{Reason: protocol.ReasonBrowserUnavailable, Message: fmt.Sprintf("%s: %v", what, err)}
}

// navigationError turns a Chromium net error into a reason code.
func navigationError(err error) *protocol.Error {
	reason := protocol.ReasonNetworkError
	msg := err.Error()
	switch {
	case strings.Contains(msg, "ERR_NAME_NOT_RESOLVED"):
		reason = protocol.ReasonDNS
	case strings.Contains(msg, "ERR_CONNECTION_REFUSED"):
		reason = protocol.ReasonConnectionRefused
	case strings.Contains(msg, "ERR_CERT_"), strings.Contains(msg, "ERR_SSL_"):
		reason = protocol.ReasonTLS
	case strings.Contains(msg, "ERR_TIMED_OUT"), strings.Contains(msg, "ERR_CONNECTION_TIMED_OUT"):
		reason = protocol.ReasonTimeout
	}
	return &protocol.Error{Reason: reason, Message: msg}
}
