package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/page"
	"github.com/juandarn/tokk/internal/protocol"
)

const defaultNavTimeout = 30 * time.Second

// Browser owns one headless Chromium process shared by all requests.
type Browser struct {
	l          *launcher.Launcher
	b          *rod.Browser
	navTimeout time.Duration
}

// NewBrowser launches Chromium. A locally installed Chrome is preferred; rod
// downloads Chromium only when none is found.
func NewBrowser() (*Browser, error) {
	l := launcher.New().Headless(true)
	if bin, ok := launcher.LookPath(); ok {
		l = l.Bin(bin)
	}
	u, err := l.Launch()
	if err != nil {
		return nil, fmt.Errorf("launch browser: %w", err)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		l.Kill()
		return nil, fmt.Errorf("connect browser: %w", err)
	}
	return &Browser{l: l, b: b, navTimeout: defaultNavTimeout}, nil
}

// Close shuts Chromium down and removes its profile directory.
func (br *Browser) Close() error {
	err := br.b.Close()
	br.l.Kill()
	br.l.Cleanup()
	return err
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

// Outline reads url in a fresh incognito context discarded afterwards, so
// requests never share cookies. Result.URL is the post-redirect URL.
func (br *Browser) Outline(ctx context.Context, url string) (Result, error) {
	res := Result{URL: url}
	ictx, cancel := context.WithTimeout(ctx, br.navTimeout)
	defer cancel()
	inc, err := br.b.Context(ictx).Incognito()
	if err != nil {
		return res, &protocol.Error{Reason: protocol.ReasonBrowserUnavailable, Message: fmt.Sprintf("new context: %v", err)}
	}
	defer inc.Close()
	p, err := inc.Page(proto.TargetCreateTarget{})
	if err != nil {
		return res, &protocol.Error{Reason: protocol.ReasonBrowserUnavailable, Message: fmt.Sprintf("new page: %v", err)}
	}
	if err := (proto.NetworkEnable{}).Call(p); err != nil {
		return res, &protocol.Error{Reason: protocol.ReasonBrowserUnavailable, Message: fmt.Sprintf("enable network: %v", err)}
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
	if ictx.Err() != nil && errors.Is(ictx.Err(), context.DeadlineExceeded) {
		return res, &protocol.Error{Reason: protocol.ReasonTimeout, Message: fmt.Sprintf("page did not load within %s", br.navTimeout)}
	}
	if navErr != nil && !strings.Contains(navErr.Error(), "ERR_HTTP_RESPONSE_CODE_FAILURE") {
		return res, navigationError(navErr)
	}
	select { // the response event always precedes load; wait for its delivery
	case <-doc.seen:
	case <-ictx.Done():
		return res, &protocol.Error{Reason: protocol.ReasonTimeout, Message: fmt.Sprintf("page did not load within %s", br.navTimeout)}
	}
	status, final := doc.get()
	res.URL = final
	if info, err := p.Info(); err == nil && strings.HasPrefix(info.URL, "http") && status < 400 {
		res.URL = info.URL
	}
	if status >= 400 {
		return res, &protocol.Error{Reason: fmt.Sprintf("http_%d", status), Message: fmt.Sprintf("main document answered HTTP %d", status)}
	}
	res.Nodes, err = page.Outline(p)
	return res, err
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
