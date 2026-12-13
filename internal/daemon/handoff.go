package daemon

// Headed hand-off (docs/page-model.md section 6): a visible Chrome with its
// own profile; only cookies cross over. Reads and acts are busy meanwhile.

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/act"
	"github.com/juandarn/tokk/internal/page"
	"github.com/juandarn/tokk/internal/protocol"
)

// windowLoadWait is how long opening a window waits for the page to load.
const windowLoadWait = 5 * time.Second

// Window is a visible Chrome opened for the owner. It shares nothing with the
// headless browser but the cookies copied in and out.
type Window struct {
	l    *chromeProc
	b    *rod.Browser
	inc  *rod.Browser
	p    *rod.Page
	once sync.Once
}

// URL is where the owner ended up.
func (w *Window) URL(ctx context.Context) (string, error) {
	info, err := w.p.Context(ctx).Info()
	if err != nil {
		return "", err
	}
	return info.URL, nil
}

// Cookies returns what the window's profile holds.
func (w *Window) Cookies(ctx context.Context) ([]*proto.NetworkCookie, error) {
	return w.inc.Context(ctx).GetCookies()
}

// Close shuts the window down and deletes its profile.
func (w *Window) Close() { w.once.Do(func() { _ = stop(w.l, w.b) }) }

// Windower opens hand-off windows. The browser implements it.
type Windower interface {
	OpenWindow(ctx context.Context, tab *page.Tab) (*Window, error)
}

// OpenWindow starts a visible Chrome loaded with tab's cookies and URL.
func (br *Browser) OpenWindow(ctx context.Context, tab *page.Tab) (*Window, error) {
	cookies, err := tab.Cookies(ctx)
	if err != nil {
		return nil, &protocol.Error{Reason: protocol.ReasonBrowserUnavailable, Message: "read the session cookies: " + err.Error()}
	}
	br.mu.Lock()
	launch, hook := launchWindow, br.onWindow
	if br.windowHeadless {
		launch = launchChromium
	}
	br.mu.Unlock()
	l, b, err := launch()
	if err != nil {
		return nil, &protocol.Error{Reason: protocol.ReasonBrowserUnavailable, Message: err.Error()}
	}
	w := &Window{l: l, b: b}
	fail := func(what string, err error) (*Window, error) {
		w.Close()
		return nil, &protocol.Error{Reason: protocol.ReasonBrowserUnavailable, Message: fmt.Sprintf("hand-off window: %s: %v", what, err)}
	}
	// inc and the page outlive this call: they take the browser's context, and
	// only the calls below are bounded by ctx.
	if w.inc, err = b.Incognito(); err != nil {
		return fail("new context", err)
	}
	if len(cookies) > 0 {
		if err := w.inc.Context(ctx).SetCookies(proto.CookiesToParams(cookies)); err != nil {
			return fail("copy cookies", err)
		}
	}
	if w.p, err = w.inc.Page(proto.TargetCreateTarget{}); err != nil {
		return fail("new page", err)
	}
	if err := w.p.Context(ctx).Navigate(tab.URL()); err != nil {
		return fail("open the page", err)
	}
	// The URL is only known once the page committed. A slow page is not an error.
	lctx, stopWait := context.WithTimeout(ctx, windowLoadWait)
	defer stopWait()
	_ = w.p.Context(lctx).WaitLoad()
	if hook != nil {
		hook(w.p)
	}
	return w, nil
}

func handoffBusy(id string) protocol.Response {
	r := fail(protocol.StatusBusy, protocol.ReasonHandoff, fmt.Sprintf(
		"session %s is in a hand-off: the owner is working in the visible window. Wait for `tokk handoff done -s %s`.", id, id))
	r.Session = id
	return r
}

func (s *Server) handoffCmd(ctx context.Context, req protocol.Request) protocol.Response {
	win, ok := s.backend.(Windower)
	if !ok {
		return fail(protocol.StatusInvalidInput, protocol.ReasonUnknownCommand, `unknown command "handoff"; valid: read, act, session`)
	}
	switch req.Op {
	case "open", "done", "cancel":
	default:
		return fail(protocol.StatusInvalidInput, protocol.ReasonUnknownSubcommand, fmt.Sprintf("unknown subcommand %q; valid: open, done, cancel", req.Op))
	}
	if req.Session == "" {
		return fail(protocol.StatusInvalidInput, protocol.ReasonMissingSession, "handoff needs a session id")
	}
	sess, errResp := s.acquireFor(req.Session, true)
	if errResp != nil {
		return *errResp
	}
	defer s.release(sess)
	release, ok := s.slot(ctx)
	if !ok {
		return fail(protocol.StatusFailed, protocol.ReasonBrowserUnavailable, "daemon is shutting down")
	}
	defer release()
	hctx, cancel := context.WithTimeout(ctx, defaultActBudget)
	defer cancel()

	if req.Op == "open" {
		if sess.handoff.Load() != nil {
			return handoffBusy(sess.id)
		}
		w, err := win.OpenWindow(hctx, sess.tab)
		if err != nil {
			resp := fail(protocol.StatusFailed, protocol.ReasonBrowserUnavailable, err.Error())
			if pe, ok := err.(*protocol.Error); ok {
				resp.Reason, resp.Message = pe.Reason, pe.Message
			}
			return resp
		}
		sess.handoff.Store(w)
		s.sess.mu.Lock()
		gone := s.sess.byID[sess.id] != sess
		s.sess.mu.Unlock()
		if gone { // closed while the window was starting
			sess.discard()
			return sessionError(protocol.ReasonSessionNotFound, sess.id, "session %s was closed during the hand-off", sess.id)
		}
		return handoffAnswer(sess, "open", fmt.Sprintf(
			"A visible Chrome window is open at the session's URL. The owner solves the wall there, then you run `tokk handoff done -s %s`. "+
				"Until then read and act on this session return busy with reason handoff.", sess.id))
	}

	w := sess.handoff.Swap(nil)
	if w == nil {
		return fail(protocol.StatusInvalidInput, protocol.ReasonNoHandoff,
			fmt.Sprintf("session %s has no hand-off open; start one with `tokk handoff -s %s`", sess.id, sess.id))
	}
	if req.Op == "cancel" {
		w.Close()
		return handoffAnswer(sess, "cancelled", "The window is closed and the session is unchanged.")
	}
	final, uerr := w.URL(hctx)
	cookies, cerr := w.Cookies(hctx)
	w.Close()
	if uerr != nil || cerr != nil {
		return fail(protocol.StatusFailed, protocol.ReasonBrowserUnavailable,
			"the hand-off window was closed before done, so nothing was copied; the session is unchanged")
	}
	if err := sess.tab.SetCookies(hctx, proto.CookiesToParams(cookies)); err != nil {
		return fail(protocol.StatusFailed, protocol.ReasonBrowserUnavailable, "copy the window's cookies into the session: "+err.Error())
	}
	out := sess.tab.Do(hctx, act.Step{Kind: act.Goto, URL: final}, page.StepOpts{Quiet: true, Approve: s.approver})
	if out.Status != protocol.StatusOK {
		resp := fail(out.Status, out.Reason, out.Message)
		resp.Kind, resp.Session, resp.URL = out.Kind, sess.id, sess.tab.URL()
		return resp
	}
	return handoffAnswer(sess, "done", "The window is closed and its cookies are in the session, which loaded the window's final URL. "+
		"Refs from before are stale: read the session again.")
}

func handoffAnswer(sess *session, state, message string) protocol.Response {
	return protocol.Response{V: protocol.Version, Status: protocol.StatusOK, Session: sess.id, Handoff: state, URL: sess.tab.URL(), Message: message}
}
