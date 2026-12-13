package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/page/script"
	"github.com/juandarn/tokk/internal/protocol"
)

const worldName = "tokk"

// Tab is one session's page: a tab in its own incognito context, with the
// page-side script installed and the network and loading state tracked.
type Tab struct {
	p       *rod.Page
	inc     *rod.Browser
	tr      *tracker
	stop    context.CancelFunc
	markDoc string          // document the diff base was taken on
	refBase int             // highest ref issued in this session
	life    context.Context // ends when the browser dies
}

// callTimeout bounds the CDP calls that have no step budget of their own.
const callTimeout = 10 * time.Second

// bounded returns a context that ends with ctx or when the browser dies.
func bounded(ctx, life context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	unhook := context.AfterFunc(life, cancel)
	return ctx, func() { unhook(); cancel() }
}

// NewTab opens an empty tab in a new incognito context of b. b's context must
// end when the browser dies.
func NewTab(ctx context.Context, b *rod.Browser) (*Tab, error) {
	life := b.GetContext()
	// rod keeps the creating context inside the page and its browser, so the
	// setup deadline is a timer that is disarmed, not a context that expires.
	own, cancel := context.WithCancel(life)
	defer time.AfterFunc(callTimeout, cancel).Stop()
	defer context.AfterFunc(ctx, cancel)()
	inc, err := b.Context(own).Incognito()
	if err != nil {
		return nil, unavailable("new context", err)
	}
	p, err := inc.Page(proto.TargetCreateTarget{})
	if err != nil {
		return nil, unavailable("new page", err)
	}
	t := &Tab{p: p, inc: inc, tr: newTracker(), life: life}
	fail := func(what string, err error) (*Tab, error) {
		_ = inc.Close()
		return nil, unavailable(what, err)
	}
	if err := (proto.PageEnable{}).Call(p); err != nil {
		return fail("enable page", err)
	}
	if err := (proto.NetworkEnable{}).Call(p); err != nil {
		return fail("enable network", err)
	}
	_, err = proto.PageAddScriptToEvaluateOnNewDocument{Source: script.Core, WorldName: worldName, RunImmediately: true}.Call(p)
	if err != nil {
		return fail("install script", err)
	}
	ectx, cancel := context.WithCancel(life)
	t.stop = cancel
	// Subscribe before returning: a navigation must not outrun the listener.
	wait := t.tr.watch(inc.Context(ectx), p)
	go wait()
	return t, nil
}

// Close discards the tab and its context, with every cookie in it.
func (t *Tab) Close() {
	t.stop()
	ctx, cancel := context.WithTimeout(t.life, callTimeout)
	defer cancel()
	_ = t.inc.Context(ctx).Close()
}

// Cookies returns every cookie of the tab's context.
func (t *Tab) Cookies(ctx context.Context) ([]*proto.NetworkCookie, error) {
	ctx, done := bounded(ctx, t.life)
	defer done()
	return t.inc.Context(ctx).GetCookies()
}

// SetCookies adds cookies to the tab's context.
func (t *Tab) SetCookies(ctx context.Context, cookies []*proto.NetworkCookieParam) error {
	if len(cookies) == 0 {
		return nil // rod clears the context on an empty list
	}
	ctx, done := bounded(ctx, t.life)
	defer done()
	return t.inc.Context(ctx).SetCookies(cookies)
}

// URL is the tab's current URL.
func (t *Tab) URL() string {
	ctx, cancel := context.WithTimeout(t.life, callTimeout)
	defer cancel()
	info, err := t.p.Context(ctx).Info()
	if err != nil {
		return ""
	}
	return info.URL
}

// ResponseURL is the URL of the last main-frame document response.
func (t *Tab) ResponseURL() string {
	t.tr.mu.Lock()
	defer t.tr.mu.Unlock()
	return t.tr.url
}

func unavailable(what string, err error) *protocol.Error {
	return &protocol.Error{Reason: protocol.ReasonBrowserUnavailable, Message: fmt.Sprintf("%s: %v", what, err)}
}

// world returns the isolated world of the main frame. Calling it again for the
// same document returns the same world, and with it the script's state.
func (t *Tab) world(ctx context.Context) (proto.RuntimeExecutionContextID, error) {
	w, err := proto.PageCreateIsolatedWorld{FrameID: t.p.FrameID, WorldName: worldName}.Call(t.p.Context(ctx))
	if err != nil {
		return 0, err
	}
	return w.ExecutionContextID, nil
}

func exception(res *proto.RuntimeEvaluateResult) error {
	if res.ExceptionDetails == nil {
		return nil
	}
	msg := res.ExceptionDetails.Text
	if ex := res.ExceptionDetails.Exception; ex != nil && ex.Description != "" {
		msg = ex.Description
	}
	return errors.New(msg)
}

// evaluate runs expr in the isolated world. If the script is not installed in
// this document yet it installs it and tries again.
func (t *Tab) evaluate(ctx context.Context, expr string, byValue bool) (*proto.RuntimeRemoteObject, error) {
	for attempt := 0; ; attempt++ {
		id, err := t.world(ctx)
		if err != nil {
			return nil, err
		}
		res, err := proto.RuntimeEvaluate{
			Expression: expr, ContextID: id, ReturnByValue: byValue, AwaitPromise: true,
		}.Call(t.p.Context(ctx))
		if err != nil {
			return nil, err
		}
		if err := exception(res); err != nil {
			if attempt == 0 && strings.Contains(err.Error(), "__tokk") {
				install := proto.RuntimeEvaluate{Expression: script.Core, ContextID: id}
				if _, ierr := install.Call(t.p.Context(ctx)); ierr != nil {
					return nil, ierr
				}
				continue
			}
			return nil, err
		}
		return res.Result, nil
	}
}

func decode(obj *proto.RuntimeRemoteObject, out any) error {
	if out == nil || obj.Type == proto.RuntimeRemoteObjectTypeUndefined {
		return nil
	}
	return json.Unmarshal([]byte(obj.Value.JSON("", "")), out)
}

// value evaluates expr and decodes its JSON result into out.
func (t *Tab) value(ctx context.Context, expr string, out any) error {
	obj, err := t.evaluate(ctx, expr, true)
	if err != nil {
		return err
	}
	return decode(obj, out)
}

// call runs fn with this bound to obj and decodes the JSON result into out.
func (t *Tab) call(ctx context.Context, obj proto.RuntimeRemoteObjectID, fn string, out any, args ...proto.RuntimeRemoteObjectID) error {
	req := proto.RuntimeCallFunctionOn{FunctionDeclaration: fn, ObjectID: obj, ReturnByValue: true, AwaitPromise: true}
	for _, a := range args {
		req.Arguments = append(req.Arguments, &proto.RuntimeCallArgument{ObjectID: a})
	}
	res, err := req.Call(t.p.Context(ctx))
	if err != nil {
		return err
	}
	if res.ExceptionDetails != nil {
		return exception(&proto.RuntimeEvaluateResult{ExceptionDetails: res.ExceptionDetails})
	}
	return decode(res.Result, out)
}

func js(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// gone reports whether err means the document or its world went away under
// the call, which is what a navigation does to a call in flight.
func gone(err error) bool {
	if err == nil {
		return false
	}
	m := err.Error()
	for _, s := range []string{
		"Execution context was destroyed", "Cannot find context", "Inspected target navigated",
		"context with specified id", "Frame with the given id was not found",
	} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}

// docID identifies the document the script lives in; it changes on navigation.
func (t *Tab) docID(ctx context.Context) string {
	var id string
	if err := t.value(ctx, "globalThis.__tokk.doc", &id); err != nil {
		return ""
	}
	return id
}

// tracker follows the tab's network requests and main-frame loading from CDP
// events, so settling waits for events and never sleeps.
type tracker struct {
	mu      sync.Mutex
	pending map[proto.NetworkRequestID]request
	loading bool
	loader  proto.NetworkLoaderID // loader of the last main-frame document response
	status  int                   // its HTTP status
	url     string                // its URL, after redirects
	dcl     proto.NetworkLoaderID // loader of the last document that fired DOMContentLoaded
	changed chan struct{}
}

func newTracker() *tracker {
	return &tracker{pending: map[proto.NetworkRequestID]request{}, changed: make(chan struct{})}
}

func (tr *tracker) bump() { // tr.mu held
	close(tr.changed)
	tr.changed = make(chan struct{})
}

// counted request types; sockets, event streams and beacons never settle.
var counted = map[proto.NetworkResourceType]bool{
	proto.NetworkResourceTypeDocument: true, proto.NetworkResourceTypeStylesheet: true,
	proto.NetworkResourceTypeImage: true, proto.NetworkResourceTypeMedia: true,
	proto.NetworkResourceTypeFont: true, proto.NetworkResourceTypeScript: true,
	proto.NetworkResourceTypeXHR: true, proto.NetworkResourceTypeFetch: true,
}

// watch follows the page's session and those of its out-of-process frames,
// which report their own network events.
func (tr *tracker) watch(browser *rod.Browser, p *rod.Page) (wait func()) {
	own := map[proto.TargetSessionID]bool{p.SessionID: true} // this goroutine only
	frames := proto.TargetSetAutoAttach{AutoAttach: true, Flatten: true}
	wait = browser.EachEvent(
		func(e *proto.TargetAttachedToTarget, from proto.TargetSessionID) {
			if !own[from] || e.TargetInfo.Type != "iframe" {
				return
			}
			own[e.SessionID] = true
			// The frame's own load is reported by neither session once it moves.
			tr.drop(func(r request) bool { return r.document && r.frame == proto.PageFrameID(e.TargetInfo.TargetID) })
			child := session{browser, e.SessionID, browser.GetContext()}
			go func() { // not on the event goroutine: it waits for replies
				_ = proto.NetworkEnable{}.Call(child)
				_ = frames.Call(child)
			}()
		},
		func(e *proto.TargetDetachedFromTarget, from proto.TargetSessionID) {
			if own[from] {
				delete(own, e.SessionID)
				tr.drop(func(r request) bool { return r.session == e.SessionID })
			}
		},
		func(e *proto.NetworkRequestWillBeSent, from proto.TargetSessionID) {
			if own[from] && counted[e.Type] {
				tr.mu.Lock()
				tr.pending[e.RequestID] = request{session: from, frame: e.FrameID, document: e.Type == proto.NetworkResourceTypeDocument, since: time.Now()}
				tr.bump()
				tr.mu.Unlock()
			}
		},
		func(e *proto.NetworkLoadingFinished, from proto.TargetSessionID) {
			if own[from] {
				tr.done(e.RequestID)
			}
		},
		func(e *proto.NetworkLoadingFailed, from proto.TargetSessionID) {
			if own[from] {
				tr.done(e.RequestID)
			}
		},
		func(e *proto.NetworkResponseReceived, from proto.TargetSessionID) {
			if from == p.SessionID && e.Type == proto.NetworkResourceTypeDocument && e.FrameID == p.FrameID {
				tr.mu.Lock()
				tr.loader, tr.status, tr.url = e.LoaderID, e.Response.Status, e.Response.URL
				tr.bump()
				tr.mu.Unlock()
			}
		},
		func(e *proto.PageLifecycleEvent, from proto.TargetSessionID) {
			if from == p.SessionID && e.FrameID == p.FrameID && e.Name == "DOMContentLoaded" {
				tr.mu.Lock()
				tr.dcl = e.LoaderID
				tr.bump()
				tr.mu.Unlock()
			}
		},
		func(e *proto.PageFrameStartedLoading, from proto.TargetSessionID) {
			if from == p.SessionID && e.FrameID == p.FrameID {
				tr.setLoading(true)
			}
		},
		func(e *proto.PageFrameStoppedLoading, from proto.TargetSessionID) {
			if from == p.SessionID && e.FrameID == p.FrameID {
				tr.setLoading(false)
			}
		},
	)
	// Attach only once subscribed, so no frame is missed.
	_ = frames.Call(p)
	_ = proto.PageSetLifecycleEventsEnabled{Enabled: true}.Call(p)
	return wait
}

type request struct {
	session  proto.TargetSessionID
	frame    proto.PageFrameID
	document bool
	since    time.Time
}

func (tr *tracker) drop(match func(request) bool) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for id, r := range tr.pending {
		if match(r) {
			delete(tr.pending, id)
		}
	}
	tr.bump()
}

func (tr *tracker) done(id proto.NetworkRequestID) {
	tr.mu.Lock()
	delete(tr.pending, id)
	tr.bump()
	tr.mu.Unlock()
}

func (tr *tracker) setLoading(v bool) {
	tr.mu.Lock()
	tr.loading = v
	tr.bump()
	tr.mu.Unlock()
}

// idleIn is how long until the tab counts as idle: 0 when it already does, -1
// when only an event can change it. Requests older than longPoll are long polls
// or stuck trackers and do not count; a load still in progress does. tr.mu held.
func (tr *tracker) idleIn() time.Duration {
	if tr.loading {
		return -1
	}
	var left time.Duration
	for _, r := range tr.pending {
		left = max(left, longPoll-time.Since(r.since))
	}
	return left
}

// awaitIdle blocks until the tab is idle or ctx ends.
func (tr *tracker) awaitIdle(ctx context.Context) bool {
	for {
		tr.mu.Lock()
		left, ch := tr.idleIn(), tr.changed
		tr.mu.Unlock()
		if left == 0 {
			return true
		}
		var aged <-chan time.Time // a request turns into a long poll without an event
		if left > 0 {
			aged = time.After(left)
		}
		select {
		case <-ch:
		case <-aged:
		case <-ctx.Done():
			return false
		}
	}
}

// await blocks until cond (called with the lock held) is true or ctx ends.
func (tr *tracker) await(ctx context.Context, cond func() bool) bool {
	for {
		tr.mu.Lock()
		ok, ch := cond(), tr.changed
		tr.mu.Unlock()
		if ok {
			return true
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return false
		}
	}
}

func (tr *tracker) isIdle() bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.idleIn() == 0
}

// nextChange blocks until the tracker changes or ctx ends.
func (tr *tracker) nextChange(ctx context.Context) bool {
	tr.mu.Lock()
	ch := tr.changed
	tr.mu.Unlock()
	select {
	case <-ch:
		return true
	case <-ctx.Done():
		return false
	}
}
