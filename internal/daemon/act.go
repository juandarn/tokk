package daemon

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/juandarn/tokk/internal/act"
	"github.com/juandarn/tokk/internal/page"
	"github.com/juandarn/tokk/internal/protocol"
)

const (
	defaultActBudget = 30 * time.Second
	maxActBudget     = 5 * time.Minute
	finalTimeout     = 10 * time.Second
	// DiffPageSize is the diff budget: changes per response (design "Output budgets").
	DiffPageSize = 40
)

func (s *Server) sessionCmd(ctx context.Context, req protocol.Request) protocol.Response {
	switch req.Op {
	case "open":
		sess, errResp := s.openSession(ctx)
		if errResp != nil {
			return *errResp
		}
		return protocol.Response{V: protocol.Version, Status: protocol.StatusOK, Session: sess.id}
	case "close":
		if req.Session == "" {
			return fail(protocol.StatusInvalidInput, protocol.ReasonMissingSession, "session close needs a session id")
		}
		return s.closeSession(req.Session)
	case "list":
		return s.listSessions()
	}
	return fail(protocol.StatusInvalidInput, protocol.ReasonUnknownSubcommand, fmt.Sprintf("unknown subcommand %q; valid: open, close, list", req.Op))
}

// reviveAfter runs after a step failed because the browser did not answer. If
// the browser is dead it relaunches it and reports the session as lost.
func (s *Server) reviveAfter(sess *session) *protocol.Response {
	lost, err := s.backend.Revive(sess.gen)
	if err != nil {
		resp := fail(protocol.StatusDaemonError, protocol.ReasonBrowserRelaunchFailed, err.Error())
		var pe *protocol.Error
		if errors.As(err, &pe) {
			resp.Reason, resp.Message = pe.Reason, pe.Message
		}
		s.fatal.CompareAndSwap(nil, &err)
		return &resp
	}
	if !lost {
		return nil
	}
	s.drop(sess)
	r := sessionError(protocol.ReasonSessionLost, sess.id, "the browser restarted and session %s was lost; open a new one", sess.id)
	return &r
}

// begin takes the session (opening one when the request names none) and an
// operation slot. The returned func gives both back.
func (s *Server) begin(ctx context.Context, id string) (*session, func(), *protocol.Response) {
	if id == "" {
		created, errResp := s.openSession(ctx)
		if errResp != nil {
			return nil, nil, errResp
		}
		id = created.id
	}
	sess, errResp := s.acquire(id)
	if errResp != nil {
		return nil, nil, errResp
	}
	slotRelease, ok := s.slot(ctx)
	if !ok {
		s.release(sess)
		r := fail(protocol.StatusFailed, protocol.ReasonBrowserUnavailable, "daemon is shutting down")
		return nil, nil, &r
	}
	return sess, func() { slotRelease(); s.release(sess) }, nil
}

// budgetFor turns the requested timeout into the act's deadline.
func budgetFor(ms int) (time.Duration, *protocol.Response) {
	switch {
	case ms < 0 || time.Duration(ms)*time.Millisecond > maxActBudget:
		r := fail(protocol.StatusInvalidInput, protocol.ReasonBadTimeout, fmt.Sprintf("timeout must be between 1 ms and %s", maxActBudget))
		return 0, &r
	case ms == 0:
		return defaultActBudget, nil
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func (s *Server) act(ctx context.Context, req protocol.Request) protocol.Response {
	if req.Steps == "" {
		return fail(protocol.StatusInvalidInput, protocol.ReasonMissingSteps, "act needs steps: a JSON array such as [{\"goto\":\"https://example.com\"}]")
	}
	steps, perr := act.Parse(string(req.Steps))
	if perr != nil {
		return fail(protocol.StatusInvalidInput, perr.Reason, perr.Message)
	}
	budget, berr := budgetFor(req.TimeoutMS)
	if berr != nil {
		return *berr
	}
	sess, done, errResp := s.begin(ctx, req.Session)
	if errResp != nil {
		return *errResp
	}
	defer done()

	actx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	s.sess.mu.Lock()
	sess.cancel = cancel
	s.sess.mu.Unlock()

	results := make([]protocol.StepResult, 0, len(steps))
	var bad *page.Outcome
	navigated, notSettled := false, false
	for i, st := range steps {
		opts := page.StepOpts{
			Quiet:   i == len(steps)-1 || steps[i+1].Target.Name == "",
			Grace:   i > 0,
			Approve: s.approver,
		}
		out := sess.tab.Do(actx, st, opts)
		navigated = navigated || out.Navigated
		notSettled = notSettled || out.NotSettled
		results = append(results, protocol.StepResult{I: i, Step: st.Kind, Status: out.Status, Reason: out.Reason, Message: out.Message})
		if out.Status != protocol.StatusOK {
			bad = &out
			break
		}
	}
	// A dead browser surfaces as many reasons (network_error: EOF, timeout...),
	// so every failed step checks that the browser still answers.
	if bad != nil && bad.Status == protocol.StatusFailed {
		if r := s.reviveAfter(sess); r != nil {
			return *r
		}
	}

	fctx, fcancel := context.WithTimeout(ctx, finalTimeout)
	defer fcancel()
	st, ferr := sess.tab.Final(fctx, navigated)
	if s.isClosed(sess) {
		return sessionError(protocol.ReasonSessionNotFound, sess.id, "session %s was closed during the act", sess.id)
	}

	resp := protocol.Response{V: protocol.Version, Status: protocol.StatusOK, Session: sess.id, Change: st.Change, Steps: results}
	if notSettled {
		resp.Notes = []string{protocol.NotePageNotSettled}
	}
	if ferr != nil && st.Change == "" {
		st.Change = protocol.ChangeDiff
	}
	resp.Change = st.Change
	resp.State = &protocol.PageState{URL: st.URL}
	s.fillState(sess, &resp, st)
	if bad == nil && st.Empty != "" {
		resp.Reason, resp.Message = st.Empty, page.EmptyMessage(st.Empty)
		resp.Status = protocol.StatusFailed
		// A step other than goto already did something: not a plain failure.
		if slices.ContainsFunc(steps, func(s act.Step) bool { return s.Kind != act.Goto }) {
			resp.Status = protocol.StatusPartial
		}
	}
	if bad != nil {
		resp.Reason, resp.Message, resp.Kind = bad.Reason, bad.Message, bad.Kind
		resp.State.Candidates, resp.State.Closest, resp.State.CoveredBy = bad.Candidates, bad.Closest, bad.CoveredBy
		switch bad.Status {
		case protocol.StatusFailed:
			resp.Status = protocol.StatusFailed
			if len(results) > 1 {
				resp.Status = protocol.StatusPartial
			}
		default: // ambiguous, denied
			resp.Status = bad.Status
		}
	}
	return resp
}

func (s *Server) isClosed(sess *session) bool {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	return sess.closed
}

// fillState puts the page state into resp, paged: the outline by PageSize
// entries, the diff by DiffPageSize. The whole diff is kept on the session so
// read --mode diff can serve the pages that did not fit.
func (s *Server) fillState(sess *session, resp *protocol.Response, st page.State) {
	if st.Change == protocol.ChangeOutline {
		pages := pageCount(len(st.Outline), PageSize)
		resp.State.Outline = st.Outline[:min(len(st.Outline), PageSize)]
		setPaging(resp, 1, pages)
		s.sess.mu.Lock()
		sess.diff = nil
		s.sess.mu.Unlock()
		return
	}
	pages := pageCount(len(st.Diff), DiffPageSize)
	resp.State.Diff = st.Diff[:min(len(st.Diff), DiffPageSize)]
	setPaging(resp, 1, pages)
	s.sess.mu.Lock()
	sess.diff = st.Diff
	s.sess.mu.Unlock()
}

func pageCount(n, size int) int { return max((n+size-1)/size, 1) }

func setPaging(resp *protocol.Response, page, pages int) {
	if pages > 1 {
		resp.Pages = pages
		resp.Truncated = page < pages
		if page < pages {
			resp.NextPage = page + 1
		}
	}
}

// readSession is read for a session: the outline of its current page (after
// going to req.URL when one is given) or a page of the last act's diff.
func (s *Server) readSession(ctx context.Context, req protocol.Request) protocol.Response {
	if req.Mode != "outline" && req.Mode != "diff" && req.Mode != "text" {
		return fail(protocol.StatusInvalidInput, protocol.ReasonUnsupportedMode, fmt.Sprintf("unsupported mode %q; valid: text, outline, diff", req.Mode))
	}
	if req.URL != "" {
		if perr := act.CheckURL(req.URL); perr != nil {
			return fail(protocol.StatusInvalidInput, perr.Reason, perr.Message)
		}
	}
	budget, berr := budgetFor(req.TimeoutMS)
	if berr != nil {
		return *berr
	}
	sess, done, errResp := s.begin(ctx, req.Session)
	if errResp != nil {
		return *errResp
	}
	defer done()
	actx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	s.sess.mu.Lock()
	sess.cancel = cancel
	s.sess.mu.Unlock()

	if req.Mode == "diff" {
		return s.readDiff(sess, req.Page)
	}
	notSettled := false
	if req.URL != "" {
		out := sess.tab.Do(actx, act.Step{Kind: act.Goto, URL: req.URL}, page.StepOpts{Quiet: true, Approve: s.approver})
		if out.Status != protocol.StatusOK {
			if out.Status == protocol.StatusFailed {
				if r := s.reviveAfter(sess); r != nil {
					return *r
				}
			}
			resp := fail(out.Status, out.Reason, out.Message)
			resp.Kind = out.Kind
			resp.Session, resp.URL = sess.id, sess.tab.URL()
			return resp
		}
		notSettled = out.NotSettled
	}
	// The budget may be spent by now: what loaded is still outlined.
	octx, ocancel := context.WithTimeout(ctx, finalTimeout)
	defer ocancel()
	if req.Mode == "text" {
		doc, err := sess.tab.Text(octx, true)
		if err != nil {
			if r := s.reviveAfter(sess); r != nil {
				return *r
			}
			resp := fail(protocol.StatusFailed, protocol.ReasonOutlineFailed, err.Error())
			resp.Session = sess.id
			return resp
		}
		resp := renderText(Result{URL: sess.tab.URL(), Doc: doc, NotSettled: notSettled}, req)
		resp.Session = sess.id
		return resp
	}
	res, err := sess.tab.Outline(octx)
	if err != nil {
		if r := s.reviveAfter(sess); r != nil {
			return *r
		}
		resp := fail(protocol.StatusFailed, protocol.ReasonOutlineFailed, err.Error())
		resp.Session = sess.id
		return resp
	}
	if res.Empty != "" {
		resp := fail(protocol.StatusFailed, res.Empty, page.EmptyMessage(res.Empty))
		resp.Session, resp.URL = sess.id, sess.tab.URL()
		return resp
	}
	resp := paginate(Result{URL: sess.tab.URL(), Nodes: res.Nodes, Unnamed: res.Unnamed, NotSettled: notSettled}, req.Page)
	resp.Session = sess.id
	return resp
}

func (s *Server) readDiff(sess *session, pageNo int) protocol.Response {
	s.sess.mu.Lock()
	diff := sess.diff
	s.sess.mu.Unlock()
	pages := pageCount(len(diff), DiffPageSize)
	if pageNo == 0 {
		pageNo = 1
	}
	if pageNo < 1 || pageNo > pages {
		r := fail(protocol.StatusInvalidInput, protocol.ReasonBadPage, fmt.Sprintf("page %d is out of range; valid: 1-%d", pageNo, pages))
		r.Session = sess.id
		return r
	}
	slice := diff[(pageNo-1)*DiffPageSize : min(pageNo*DiffPageSize, len(diff))]
	resp := protocol.Response{
		V: protocol.Version, Status: protocol.StatusOK, Session: sess.id, Change: protocol.ChangeDiff,
		Steps: []protocol.StepResult{}, State: &protocol.PageState{URL: sess.tab.URL(), Diff: slice},
	}
	setPaging(&resp, pageNo, pages)
	return resp
}
