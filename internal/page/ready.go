package page

// The readiness rule of docs/page-model.md section 5, shared by read and act:
// a document is ready at DOMContentLoaded or readyCap after its commit, then it
// settles for at most settleCap. Only a document that never commits times out.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/act"
	"github.com/juandarn/tokk/internal/protocol"
)

const (
	readyCap    = 5 * time.Second        // longest wait for DOMContentLoaded after the commit
	settleCap   = 5 * time.Second        // longest wait for the page to settle
	quietWindow = 300 * time.Millisecond // no mutations for this long counts as settled
	longPoll    = 3 * time.Second        // a request pending this long no longer holds back idle
)

// NeverCommitted is the message of the only navigation timeout.
const NeverCommitted = "the document did not respond before the timeout"

// EmptyMessage describes why a page has no usable outline.
func EmptyMessage(reason string) string {
	switch reason {
	case protocol.ReasonEmptyPage:
		return "the document has no content"
	case protocol.ReasonNotRendered:
		return "the page has elements but nothing visible was rendered"
	}
	return "the page has visible text but nothing the outline can name"
}

func (t *Tab) doGoto(ctx context.Context, s act.Step) Outcome {
	if act.IsRootRelative(s.URL) {
		base, err := url.Parse(t.URL())
		if err != nil || (base.Scheme != "http" && base.Scheme != "https") {
			return failed(protocol.ReasonInvalidURL, "%q needs an open http or https page to resolve against; goto an absolute URL first", s.URL)
		}
		next, err := base.Parse(s.URL)
		if err != nil {
			return failed(protocol.ReasonInvalidURL, "%q is not a valid path", s.URL)
		}
		s.URL = next.String()
	}
	nav, err := proto.PageNavigate{URL: s.URL}.Call(t.p.Context(ctx))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return failed(protocol.ReasonTimeout, "%s", NeverCommitted)
		}
		return failure(ctx, "navigation", NavigationError(err))
	}
	if nav.ErrorText != "" && !strings.Contains(nav.ErrorText, "ERR_HTTP_RESPONSE_CODE_FAILURE") {
		pe := NavigationError(errors.New("navigation failed: " + nav.ErrorText))
		return failed(pe.Reason, "%s", pe.Message)
	}
	if nav.LoaderID == "" {
		return okOutcome() // same-document navigation: nothing loads
	}
	rctx, cancel := context.WithTimeout(ctx, readyCap)
	defer cancel()
	ready := t.tr.await(rctx, func() bool {
		return t.tr.loader == nav.LoaderID && (t.tr.dcl == nav.LoaderID || !t.tr.loading)
	})
	if errors.Is(ctx.Err(), context.Canceled) {
		return failure(ctx, "navigation", NavigationError(ctx.Err()))
	}
	t.tr.mu.Lock()
	status := 0
	if t.tr.loader == nav.LoaderID {
		status = t.tr.status
	}
	t.tr.mu.Unlock()
	if status == 403 || status == 429 {
		return wallOutcome(protocol.KindBlocked)
	}
	if status >= 400 {
		return failed(fmt.Sprintf("http_%d", status), "main document answered HTTP %d", status)
	}
	out := okOutcome()
	out.NotSettled = !ready
	return out
}

// settle waits until the main frame and the network are idle and, if quiet,
// the DOM has not mutated for quietWindow. It reports whether the cap ran out.
func (t *Tab) settle(ctx context.Context, quiet bool) (notSettled bool) {
	sctx, cancel := context.WithTimeout(ctx, settleCap)
	defer cancel()
	for {
		if !t.tr.awaitIdle(sctx) {
			return true
		}
		if !quiet {
			return false
		}
		var res string
		expr := fmt.Sprintf("globalThis.__tokk.quiet(%d,%d)", quietWindow.Milliseconds(), settleCap.Milliseconds())
		err := t.value(sctx, expr, &res)
		switch {
		case err == nil && res == "cap":
			return true
		case err == nil && t.tr.isIdle():
			return false
		case err == nil:
			continue
		case sctx.Err() != nil:
			return true
		case gone(err):
			// A navigation tore the document down under the call: wait for the next
			// loading event, then check again.
			if !t.tr.nextChange(sctx) {
				return true
			}
		default:
			return false // the page cannot answer; the next call reports why
		}
	}
}

// awaitContent lets a document with nothing to outline keep rendering until the
// budget runs out: a client-rendered page can look quiet before it renders
// anything, and an empty page is not worth returning.
func (t *Tab) awaitContent(ctx context.Context) {
	left := settleCap
	if d, ok := ctx.Deadline(); ok {
		left = time.Until(d)
	}
	if left <= 0 {
		return
	}
	// A failure here is not an error: the outline that follows reports the page.
	_ = t.value(ctx, fmt.Sprintf("globalThis.__tokk.content(%d,%d)", quietWindow.Milliseconds(), left.Milliseconds()), nil)
}
