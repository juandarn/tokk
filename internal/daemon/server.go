// Package daemon serves tokk requests over a Unix socket and owns the browser.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/juandarn/tokk/internal/page"
	"github.com/juandarn/tokk/internal/protocol"
	"github.com/juandarn/tokk/internal/view"
)

// Reader produces page outlines. The production implementation drives
// Chromium; tests use fakes.
type Reader interface {
	Outline(ctx context.Context, url string) (Result, error)
	Text(ctx context.Context, url string) (Result, error)
}

// Result is a successful read: the final URL after redirects and the nodes.
// On failure Outline still sets URL to the best URL known (may be empty).
type Result struct {
	URL     string
	Nodes   []protocol.Node
	Unnamed int // nameless interactive elements left out of Nodes
	// NotSettled says the page was still loading or changing when outlined.
	NotSettled bool
	Doc        view.Doc // the text view of a Text read
}

// Server handles one request per connection.
type Server struct {
	reader  Reader
	cfg     Config
	slots   chan struct{} // semaphore bounding concurrent operations (max_concurrent)
	onQueue func()        // test hook: an operation is waiting for a free slot
	fatal   atomic.Pointer[error]

	backend     Sessioner // nil when the Reader cannot open sessions
	sess        *sessions
	now         func() time.Time
	approver    page.Approver // the approval seam; see page.DenyAll
	connTimeout time.Duration // bounds reading the request and writing the answer
}

// New returns a Server backed by r, configured by opts over DefaultConfig.
func New(r Reader, opts ...Option) *Server {
	cfg := DefaultConfig()
	for _, o := range opts {
		o(&cfg)
	}
	def := DefaultConfig()
	if cfg.MaxConcurrent < 1 {
		cfg.MaxConcurrent = def.MaxConcurrent
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = def.SessionTTL
	}
	if cfg.MaxSessions < 1 {
		cfg.MaxSessions = def.MaxSessions
	}
	s := &Server{reader: r, cfg: cfg, slots: make(chan struct{}, cfg.MaxConcurrent), now: time.Now, approver: page.DenyAll, connTimeout: connTimeout}
	if b, ok := r.(Sessioner); ok {
		s.backend, s.sess = b, newSessions()
	}
	return s
}

const connTimeout = 60 * time.Second

// PageSize is the outline budget: entries per response (design "Output budgets").
const PageSize = 60

// Serve accepts connections on l until ctx is cancelled, then closes l and
// drains in-flight requests. A fatal reader error stops it with that error.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	sctx, halt := context.WithCancelCause(ctx)
	defer halt(nil)
	defer l.Close()
	// AfterFunc starts no goroutine unless sctx is cancelled, so returning
	// early on an Accept error leaks nothing.
	defer context.AfterFunc(sctx, func() { l.Close() })()
	if s.sess != nil {
		jdone := make(chan struct{})
		go func() { defer close(jdone); s.janitor(sctx) }()
		defer func() { halt(nil); <-jdone }()
	}
	var wg sync.WaitGroup
	err := s.acceptLoop(sctx, l, &wg, halt)
	wg.Wait()
	if cause := context.Cause(sctx); errors.Is(cause, ErrFatal) {
		return cause
	}
	return err
}

func (s *Server) acceptLoop(ctx context.Context, l net.Listener, wg *sync.WaitGroup, halt context.CancelCauseFunc) error {
	var delay time.Duration
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			var te interface{ Temporary() bool }
			if errors.As(err, &te) && te.Temporary() {
				delay = min(max(2*delay, 5*time.Millisecond), time.Second)
				select {
				case <-time.After(delay):
					continue
				case <-ctx.Done():
					return nil
				}
			}
			return err
		}
		delay = 0
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.handle(ctx, c, halt)
		}()
	}
}

func (s *Server) handle(ctx context.Context, c net.Conn, halt context.CancelCauseFunc) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(s.connTimeout))
	var req protocol.Request
	var resp protocol.Response
	if err := protocol.Decode(c, &req); err != nil {
		var pe *protocol.Error
		reason := protocol.ReasonMalformedMessage
		if errors.As(err, &pe) {
			reason = pe.Reason
		}
		resp = fail(protocol.StatusInvalidInput, reason, err.Error())
	} else {
		resp = s.dispatch(ctx, req)
	}
	_ = c.SetWriteDeadline(time.Now().Add(s.connTimeout)) // a long --timeout may outlive the first one
	_ = protocol.Encode(c, resp)
	if p := s.fatal.Load(); p != nil {
		halt(*p)
	}
}

func fail(status, reason, msg string) protocol.Response {
	return protocol.Response{V: protocol.Version, Status: status, Reason: reason, Message: msg}
}

const badURL = "url must be an absolute http or https URL"

func (s *Server) dispatch(ctx context.Context, req protocol.Request) protocol.Response {
	switch {
	case req.Cmd == "read" && req.Session != "" && s.sess != nil:
		return s.readSession(ctx, req)
	case req.Cmd == "act" && s.sess != nil:
		return s.act(ctx, req)
	case req.Cmd == "session" && s.sess != nil:
		return s.sessionCmd(ctx, req)
	case req.Cmd == "handoff" && s.sess != nil:
		return s.handoffCmd(ctx, req)
	case req.Cmd != "read":
		valid := "read"
		if s.sess != nil {
			valid = "read, act, session"
		}
		return fail(protocol.StatusInvalidInput, protocol.ReasonUnknownCommand, fmt.Sprintf("unknown command %q; valid: %s", req.Cmd, valid))
	}
	if req.Mode != "outline" && req.Mode != "text" {
		return fail(protocol.StatusInvalidInput, protocol.ReasonUnsupportedMode, fmt.Sprintf("unsupported mode %q; valid: text, outline", req.Mode))
	}
	if req.URL == "" {
		return fail(protocol.StatusInvalidInput, protocol.ReasonMissingURL, badURL)
	}
	u, err := url.Parse(req.URL)
	switch {
	case err != nil || u.Scheme == "":
		return fail(protocol.StatusInvalidInput, protocol.ReasonInvalidURL, badURL)
	case u.Scheme != "http" && u.Scheme != "https":
		return fail(protocol.StatusInvalidInput, protocol.ReasonUnsupportedScheme, badURL)
	case u.Host == "":
		return fail(protocol.StatusInvalidInput, protocol.ReasonInvalidURL, badURL)
	}
	budget, berr := budgetFor(req.TimeoutMS)
	if berr != nil {
		return *berr
	}
	release, ok := s.slot(ctx)
	if !ok {
		return fail(protocol.StatusFailed, protocol.ReasonBrowserUnavailable, "daemon is shutting down")
	}
	defer release()
	rctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	read := s.reader.Outline
	if req.Mode == "text" {
		read = s.reader.Text
	}
	res, err := read(rctx, req.URL)
	if err != nil {
		resp := fail(protocol.StatusFailed, protocol.ReasonOutlineFailed, err.Error())
		var pe *protocol.Error
		if errors.As(err, &pe) {
			resp.Reason, resp.Message, resp.Kind = pe.Reason, pe.Message, pe.Kind
		}
		resp.URL = res.URL
		if errors.Is(err, ErrFatal) {
			resp.Status = protocol.StatusDaemonError
			s.fatal.CompareAndSwap(nil, &err)
		}
		return resp
	}
	if req.Mode == "text" {
		return renderText(res, req)
	}
	return paginate(res, req.Page)
}

// renderText builds the response of a text read, failing with
// response_too_large when the view cannot fit one message.
func renderText(res Result, req protocol.Request) protocol.Response {
	v := view.Render(res.URL, res.Doc, view.Options{Query: req.Query, Budget: req.Budget})
	resp := protocol.Response{
		V: protocol.Version, Status: protocol.StatusOK, URL: res.URL, Text: v.Text,
		Tokens: v.Tokens, Shown: v.Shown, Total: v.Total, Truncated: v.Truncated,
	}
	if res.NotSettled {
		resp.Notes = []string{protocol.NotePageNotSettled}
	}
	if b, _ := json.Marshal(resp); len(b)+1 > protocol.MaxMessage {
		over := fail(protocol.StatusFailed, protocol.ReasonResponseTooLarge,
			fmt.Sprintf("response is %d bytes, over the %d byte limit; request a smaller --budget", len(b)+1, protocol.MaxMessage))
		over.URL = res.URL
		return over
	}
	return resp
}

// slot takes one of the max_concurrent operation slots, waiting for one if
// all are taken. It fails only when ctx ends first.
func (s *Server) slot(ctx context.Context) (release func(), ok bool) {
	select {
	case s.slots <- struct{}{}:
	default:
		if s.onQueue != nil {
			s.onQueue()
		}
		select {
		case s.slots <- struct{}{}:
		case <-ctx.Done():
			return nil, false
		}
	}
	return func() { <-s.slots }, true
}

// paginate cuts the outline to one page of PageSize entries and builds the
// response, failing with response_too_large when it cannot fit one message.
func paginate(res Result, page int) protocol.Response {
	pages := (len(res.Nodes) + PageSize - 1) / PageSize
	if pages < 1 {
		pages = 1
	}
	if page == 0 {
		page = 1
	}
	if page < 1 {
		return fail(protocol.StatusInvalidInput, protocol.ReasonBadPage, fmt.Sprintf("page must be 1 or greater, got %d", page))
	}
	if page > pages {
		return fail(protocol.StatusInvalidInput, protocol.ReasonBadPage, fmt.Sprintf("page %d is out of range; valid: 1-%d", page, pages))
	}
	nodes := []protocol.Node{}
	if len(res.Nodes) > 0 {
		nodes = res.Nodes[(page-1)*PageSize : min(page*PageSize, len(res.Nodes))]
	}
	payload, _ := json.Marshal(nodes)
	resp := protocol.Response{
		V: protocol.Version, Status: protocol.StatusOK, URL: res.URL,
		Outline: nodes, Tokens: len(payload) / 4, Unnamed: res.Unnamed,
	}
	if res.NotSettled {
		resp.Notes = []string{protocol.NotePageNotSettled}
	}
	if pages > 1 {
		resp.Page, resp.Pages = page, pages
		if page < pages {
			resp.Truncated, resp.NextPage = true, page+1
		}
	}
	if b, _ := json.Marshal(resp); len(b)+1 > protocol.MaxMessage {
		over := fail(protocol.StatusFailed, protocol.ReasonResponseTooLarge,
			fmt.Sprintf("response is %d bytes, over the %d byte limit; request a later page or a smaller page", len(b)+1, protocol.MaxMessage))
		over.URL = res.URL
		return over
	}
	return resp
}
