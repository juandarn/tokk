package page

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/act"
	"github.com/juandarn/tokk/internal/protocol"
)

const (
	quietWindow = 300 * time.Millisecond // no mutations for this long counts as settled
	settleCap   = 5 * time.Second        // per-step cap on settling
	targetGrace = 2 * time.Second        // how long a later step waits for its target to appear
	defaultWait = 5 * time.Second        // cap of a wait step
)

// Approval describes an irreversible step that wants to run.
type Approval struct {
	Step act.Step
	Why  string // flag (the agent said so), form_submit or name
}

// Denial is the answer of an Approver that does not let the step run.
type Denial struct {
	Reason  string
	Message string
}

// Approver is the seam for the approval flow of design section 5: it is asked
// before an irreversible step is dispatched, after its element is resolved. A
// nil result lets the step run.
type Approver func(ctx context.Context, a Approval) *Denial

// DenyAll is the approver of this milestone: the approval flow does not exist
// yet, so no irreversible step runs.
func DenyAll(context.Context, Approval) *Denial {
	return &Denial{
		Reason:  protocol.ReasonApprovalNotReady,
		Message: "this step is irreversible and the approval flow is not implemented yet; it was not executed",
	}
}

// StepOpts tunes how a step is run inside its act.
type StepOpts struct {
	// Quiet waits for the DOM to be quiet after the step. It is off when the
	// next step names a target, which waits for that element instead.
	Quiet bool
	// Grace lets the step's target appear for a moment: an earlier step of the
	// act may still be changing the page.
	Grace   bool
	Approve Approver
}

// Outcome is what one step did. Status is ok, failed, ambiguous or denied.
type Outcome struct {
	Status     string
	Reason     string
	Message    string
	Candidates []protocol.Candidate
	Closest    []string
	CoveredBy  string
	NotSettled bool
	Navigated  bool
}

func failed(reason, format string, args ...any) Outcome {
	return Outcome{Status: protocol.StatusFailed, Reason: reason, Message: fmt.Sprintf(format, args...)}
}

func okOutcome() Outcome { return Outcome{Status: protocol.StatusOK} }

// failure maps an error from a CDP call to an outcome: the act's deadline, a
// dead page or browser, or a plain failure.
func failure(ctx context.Context, what string, err error) Outcome {
	if ctx.Err() != nil {
		return failed(protocol.ReasonTimeout, "the act ran out of time during %s", what)
	}
	var pe *protocol.Error
	if errors.As(err, &pe) {
		return failed(pe.Reason, "%s", pe.Message)
	}
	return failed(protocol.ReasonBrowserUnavailable, "%s: %v", what, err)
}

// Do runs one step and waits for the page to settle.
func (t *Tab) Do(ctx context.Context, s act.Step, o StepOpts) Outcome {
	if o.Approve == nil {
		o.Approve = DenyAll
	}
	ctx, done := bounded(ctx, t.life)
	defer done()
	before := t.docID(ctx)
	var out Outcome
	switch s.Kind {
	case act.Goto:
		out = t.doGoto(ctx, s)
	case act.Click, act.Type, act.Select:
		out = t.doElement(ctx, s, o)
	case act.Press:
		out = t.doPress(ctx, s, o)
	case act.Wait:
		return t.doWait(ctx, s)
	}
	if out.Status != protocol.StatusOK {
		return out
	}
	out.NotSettled = t.settle(ctx, o.Quiet)
	if ctx.Err() != nil {
		return failed(protocol.ReasonTimeout, "the act ran out of time while the page settled")
	}
	if after := t.docID(ctx); s.Kind == act.Goto || before != after {
		out.Navigated = true
	}
	return out
}

func denied(d *Denial) Outcome {
	return Outcome{Status: protocol.StatusDenied, Reason: d.Reason, Message: d.Message}
}

// settle waits until the main frame and the network are idle and, if quiet,
// the DOM has not mutated for quietWindow. It reports whether the cap ran out.
func (t *Tab) settle(ctx context.Context, quiet bool) (notSettled bool) {
	sctx, cancel := context.WithTimeout(ctx, settleCap)
	defer cancel()
	for {
		if !t.tr.await(sctx, func() bool { return t.tr.idle() }) {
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

func (t *Tab) doGoto(ctx context.Context, s act.Step) Outcome {
	gctx := ctx
	if s.TimeoutMS > 0 {
		var cancel context.CancelFunc
		gctx, cancel = context.WithTimeout(ctx, time.Duration(s.TimeoutMS)*time.Millisecond)
		defer cancel()
	}
	nav, err := proto.PageNavigate{URL: s.URL}.Call(t.p.Context(gctx))
	if err != nil {
		return failure(gctx, "navigation", NavigationError(err))
	}
	if nav.ErrorText != "" && !strings.Contains(nav.ErrorText, "ERR_HTTP_RESPONSE_CODE_FAILURE") {
		pe := NavigationError(errors.New(nav.ErrorText))
		return failed(pe.Reason, "%s", pe.Message)
	}
	if nav.LoaderID == "" {
		return okOutcome() // same-document navigation: nothing loads
	}
	if !t.tr.await(gctx, func() bool { return t.tr.loader == nav.LoaderID && !t.tr.loading }) {
		return failed(protocol.ReasonTimeout, "the page did not finish loading in time")
	}
	t.tr.mu.Lock()
	status := t.tr.status
	t.tr.mu.Unlock()
	if status >= 400 {
		return failed(fmt.Sprintf("http_%d", status), "main document answered HTTP %d", status)
	}
	return okOutcome()
}

type spec struct {
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
	Nth  int    `json:"nth,omitempty"`
}

type resolution struct {
	Status     string               `json:"status"`
	Closest    []string             `json:"closest"`
	Candidates []protocol.Candidate `json:"candidates"`
}

// resolve finds the target through the page index. On success it returns the
// element; otherwise the outcome says why not.
func (t *Tab) resolve(ctx context.Context, tg act.Target, grace bool) (proto.RuntimeRemoteObjectID, *Outcome) {
	sp := js(spec{Name: tg.Name, Role: tg.Role, Nth: tg.Nth})
	graced := !grace
	for {
		obj, err := t.evaluate(ctx, "globalThis.__tokk.resolve("+sp+")", false)
		if err != nil {
			o := failure(ctx, "resolving the target", err)
			return "", &o
		}
		if obj.Subtype == proto.RuntimeRemoteObjectSubtypeNode {
			return obj.ObjectID, nil
		}
		var r resolution
		if err := t.call(ctx, obj.ObjectID, "function(){return this}", &r); err != nil {
			o := failure(ctx, "reading the resolution", err)
			return "", &o
		}
		switch r.Status {
		case "ambiguous":
			return "", &Outcome{
				Status: protocol.StatusAmbiguous, Reason: protocol.ReasonAmbiguousTarget,
				Message:    "more than one element matches; the candidates are in page.candidates",
				Candidates: r.Candidates,
			}
		default:
			if !graced {
				graced = true
				var found bool
				gctx, cancel := context.WithTimeout(ctx, targetGrace)
				err := t.value(gctx, fmt.Sprintf("globalThis.__tokk.waitTarget(%s,%d)", sp, targetGrace.Milliseconds()), &found)
				cancel()
				if err == nil && found {
					continue
				}
				if ctx.Err() != nil {
					o := failure(ctx, "waiting for the target", ctx.Err())
					return "", &o
				}
			}
			o := failed(protocol.ReasonTargetNotFound, "no element matches the target; the closest names are in page.closest")
			o.Closest = r.Closest
			return "", &o
		}
	}
}

type check struct {
	Connected bool    `json:"connected"`
	Visible   bool    `json:"visible"`
	Disabled  bool    `json:"disabled"`
	Editable  bool    `json:"editable"`
	Select    bool    `json:"select"`
	VW        float64 `json:"vw"`
	VH        float64 `json:"vh"`
}

func (t *Tab) isPseudo(ctx context.Context, id proto.DOMBackendNodeID) bool {
	d, err := proto.DOMDescribeNode{BackendNodeID: id}.Call(t.p.Context(ctx))
	return err == nil && d.Node.PseudoType != ""
}

func (t *Tab) doElement(ctx context.Context, s act.Step, o StepOpts) Outcome {
	el, out := t.resolve(ctx, s.Target, o.Grace)
	if out != nil {
		return *out
	}
	why := ""
	if s.Irreversible {
		why = "flag"
	} else if s.Kind == act.Click {
		reason, err := t.paymentReason(ctx, el, false)
		if err != nil {
			return failure(ctx, "classifying the step", err)
		}
		why = reason
	}
	if why != "" {
		if d := o.Approve(ctx, Approval{Step: s, Why: why}); d != nil {
			return denied(d)
		}
	}
	chk, out := t.actionable(ctx, el, s.Kind)
	if out != nil {
		return *out
	}
	switch s.Kind {
	case act.Click:
		x, y, out := t.clickPoint(ctx, el, chk)
		if out != nil && out.Reason == protocol.ReasonCovered {
			// It may be in view but under a sticky header or bar, where scrolling
			// "if needed" leaves it. Centre it and look once more.
			fn := "function(){this.scrollIntoView({block:'center',inline:'center',behavior:'instant'})}"
			if err := t.call(ctx, el, fn, nil); err != nil {
				return failure(ctx, "scrolling into view", err)
			}
			x, y, out = t.clickPoint(ctx, el, chk)
		}
		if out != nil {
			return *out
		}
		if err := t.mouseClick(ctx, x, y); err != nil {
			return failure(ctx, "clicking", err)
		}
	case act.Type:
		if err := t.typeText(ctx, el, s); err != nil {
			return failure(ctx, "typing", err)
		}
	case act.Select:
		var r struct {
			Error string `json:"error"`
		}
		fn := "function(w){return globalThis.__tokk.chooseOption(this,w)}"
		if err := t.callWithValue(ctx, el, fn, s.Text, &r); err != nil {
			return failure(ctx, "selecting", err)
		}
		switch r.Error {
		case "option_not_found":
			return failed(protocol.ReasonOptionNotFound, "the select has no option with that label or value")
		case "option_disabled":
			return failed(protocol.ReasonOptionDisabled, "that option is disabled")
		}
	}
	return okOutcome()
}

// callWithValue is call with one plain JSON argument.
func (t *Tab) callWithValue(ctx context.Context, obj proto.RuntimeRemoteObjectID, fn string, arg any, out any) error {
	req := proto.RuntimeCallFunctionOn{
		FunctionDeclaration: fn, ObjectID: obj, ReturnByValue: true, AwaitPromise: true,
		Arguments: []*proto.RuntimeCallArgument{{Value: gsonValue(arg)}},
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

// actionable scrolls the element into view and checks it the way a person
// would before acting: attached, visible, enabled, the right kind, not moving.
func (t *Tab) actionable(ctx context.Context, el proto.RuntimeRemoteObjectID, kind string) (check, *Outcome) {
	var c check
	stale := func() (check, *Outcome) {
		o := failed(protocol.ReasonStaleTarget, "the element left the page before it could be used")
		return c, &o
	}
	if err := (proto.DOMScrollIntoViewIfNeeded{ObjectID: el}).Call(t.p.Context(ctx)); err != nil {
		if ctx.Err() == nil && strings.Contains(err.Error(), "detached") {
			return stale()
		}
		o := failure(ctx, "scrolling into view", err)
		return c, &o
	}
	if err := t.call(ctx, el, "function(){return globalThis.__tokk.check(this)}", &c); err != nil {
		o := failure(ctx, "checking the element", err)
		return c, &o
	}
	switch {
	case !c.Connected:
		return stale()
	case !c.Visible:
		o := failed(protocol.ReasonNotVisible, "the element is not visible")
		return c, &o
	case c.Disabled:
		o := failed(protocol.ReasonDisabled, "the element is disabled")
		return c, &o
	case kind == act.Type && !c.Editable:
		o := failed(protocol.ReasonNotEditable, "the element is not an editable text field")
		return c, &o
	case kind == act.Select && !c.Select:
		o := failed(protocol.ReasonNotASelect, "the element is not a native select")
		return c, &o
	}
	var st string
	if err := t.call(ctx, el, "function(){return globalThis.__tokk.stable(this)}", &st); err != nil {
		o := failure(ctx, "waiting for the element to settle", err)
		return c, &o
	}
	switch st {
	case "stale":
		return stale()
	case "unstable":
		o := failed(protocol.ReasonNotStable, "the element kept moving and never settled")
		return c, &o
	}
	return c, nil
}

// clickPoint picks the centre of the visible part of the element and checks
// with a hit test that the element, not something on top of it, is there.
func (t *Tab) clickPoint(ctx context.Context, el proto.RuntimeRemoteObjectID, c check) (x, y float64, out *Outcome) {
	hidden := func() (float64, float64, *Outcome) {
		o := failed(protocol.ReasonNotVisible, "the element is outside the visible area")
		return 0, 0, &o
	}
	box, err := proto.DOMGetBoxModel{ObjectID: el}.Call(t.p.Context(ctx))
	if err != nil || box.Model == nil || len(box.Model.Content) < 8 {
		if ctx.Err() != nil {
			o := failure(ctx, "measuring the element", err)
			return 0, 0, &o
		}
		return hidden()
	}
	q := box.Model.Content
	minX, maxX, minY, maxY := q[0], q[0], q[1], q[1]
	for i := 2; i < 8; i += 2 {
		minX, maxX = min(minX, q[i]), max(maxX, q[i])
		minY, maxY = min(minY, q[i+1]), max(maxY, q[i+1])
	}
	minX, minY = max(minX, 0), max(minY, 0)
	maxX, maxY = min(maxX, c.VW), min(maxY, c.VH)
	if maxX <= minX || maxY <= minY {
		return hidden()
	}
	x, y = (minX+maxX)/2, (minY+maxY)/2
	// Box quads and mouse events are relative to the viewport, but the CDP hit
	// test takes document coordinates: add how far the page is scrolled.
	var scroll [2]float64
	if err := t.call(ctx, el, "function(){return [scrollX,scrollY]}", &scroll); err != nil {
		o := failure(ctx, "hit testing", err)
		return 0, 0, &o
	}
	hit, err := proto.DOMGetNodeForLocation{X: int(x + scroll[0]), Y: int(y + scroll[1])}.Call(t.p.Context(ctx))
	if err != nil {
		if ctx.Err() != nil {
			o := failure(ctx, "hit testing", err)
			return 0, 0, &o
		}
		return hidden()
	}
	wid, err := t.world(ctx)
	if err != nil {
		o := failure(ctx, "hit testing", err)
		return 0, 0, &o
	}
	node, err := proto.DOMResolveNode{BackendNodeID: hit.BackendNodeID, ExecutionContextID: wid}.Call(t.p.Context(ctx))
	if err != nil {
		o := failure(ctx, "hit testing", err)
		return 0, 0, &o
	}
	var reached bool
	if err := t.call(ctx, el, "function(h){return globalThis.__tokk.reaches(this,h)}", &reached, node.Object.ObjectID); err != nil {
		o := failure(ctx, "hit testing", err)
		return 0, 0, &o
	}
	// A pseudo-element hit has no parent from script; elementFromPoint names
	// the element that generated it.
	if !reached && t.isPseudo(ctx, hit.BackendNodeID) {
		fn := fmt.Sprintf("function(){const h=document.elementFromPoint(%f,%f);return !!h&&globalThis.__tokk.reaches(this,h)}", x, y)
		if err := t.call(ctx, el, fn, &reached); err != nil {
			o := failure(ctx, "hit testing", err)
			return 0, 0, &o
		}
	}
	if !reached {
		var by string
		_ = t.call(ctx, node.Object.ObjectID, "function(){return globalThis.__tokk.describe(this)}", &by)
		o := failed(protocol.ReasonCovered, "another element covers the click point; it is named in page.covered_by")
		o.CoveredBy = by
		return 0, 0, &o
	}
	return x, y, nil
}

func (t *Tab) mouseClick(ctx context.Context, x, y float64) error {
	p := t.p.Context(ctx)
	one := 1
	for _, e := range []proto.InputDispatchMouseEvent{
		{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: x, Y: y},
		{Type: proto.InputDispatchMouseEventTypeMousePressed, X: x, Y: y, Button: proto.InputMouseButtonLeft, Buttons: &one, ClickCount: 1},
		{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: x, Y: y, Button: proto.InputMouseButtonLeft, ClickCount: 1},
	} {
		if err := e.Call(p); err != nil {
			return err
		}
	}
	return nil
}

func (t *Tab) keyEvents(ctx context.Context, k act.Key) error {
	p := t.p.Context(ctx)
	down := proto.InputDispatchKeyEvent{
		Type: proto.InputDispatchKeyEventTypeRawKeyDown, Key: k.Key, Code: k.Code, WindowsVirtualKeyCode: k.VK,
	}
	if k.Text != "" {
		down.Type, down.Text, down.UnmodifiedText = proto.InputDispatchKeyEventTypeKeyDown, k.Text, k.Text
	}
	if err := down.Call(p); err != nil {
		return err
	}
	return proto.InputDispatchKeyEvent{Type: proto.InputDispatchKeyEventTypeKeyUp, Key: k.Key, Code: k.Code, WindowsVirtualKeyCode: k.VK}.Call(p)
}

// typeText focuses the field, selects its content (or moves to the end when
// appending) and then inserts the text, or sends one key event per character.
func (t *Tab) typeText(ctx context.Context, el proto.RuntimeRemoteObjectID, s act.Step) error {
	p := t.p.Context(ctx)
	if err := (proto.DOMFocus{ObjectID: el}).Call(p); err != nil {
		return err
	}
	if err := t.callWithValue(ctx, el, "function(a){globalThis.__tokk.prepareText(this,a)}", s.Append, nil); err != nil {
		return err
	}
	switch {
	case s.Text == "":
		if s.Append {
			return nil
		}
		return t.keyEvents(ctx, act.Key{Key: "Backspace", Code: "Backspace", VK: 8})
	case s.Keys:
		for _, r := range s.Text {
			if err := t.keyEvents(ctx, act.CharKey(string(r))); err != nil {
				return err
			}
		}
		return nil
	}
	return proto.InputInsertText{Text: s.Text}.Call(p)
}

func (t *Tab) doPress(ctx context.Context, s act.Step, o StepOpts) Outcome {
	why := ""
	if s.Irreversible {
		why = "flag"
	} else if s.Key.Key == "Enter" || s.Key.Key == " " { // the keys that activate
		enter := s.Key.Key == "Enter"
		focused, err := t.evaluate(ctx, fmt.Sprintf("globalThis.__tokk.activated(%v)", enter), false)
		if err != nil {
			return failure(ctx, "classifying the step", err)
		}
		reason, err := t.paymentReason(ctx, focused.ObjectID, enter)
		if err != nil {
			return failure(ctx, "classifying the step", err)
		}
		why = reason
	}
	if why != "" {
		if d := o.Approve(ctx, Approval{Step: s, Why: why}); d != nil {
			return denied(d)
		}
	}
	if err := t.keyEvents(ctx, s.Key); err != nil {
		return failure(ctx, "pressing a key", err)
	}
	return okOutcome()
}

func (t *Tab) doWait(ctx context.Context, s act.Step) Outcome {
	cap := defaultWait
	if s.TimeoutMS > 0 {
		cap = time.Duration(s.TimeoutMS) * time.Millisecond
	}
	var sp string
	if s.Target.Name != "" {
		sp = js(struct {
			Name string `json:"name"`
			Role string `json:"role"`
		}{s.Target.Name, s.Target.Role})
	} else {
		sp = js(struct {
			Text string `json:"text"`
		}{s.Text})
	}
	deadline := time.Now().Add(cap)
	for {
		left := time.Until(deadline)
		var found bool
		err := t.value(ctx, fmt.Sprintf("globalThis.__tokk.waitFor(%s,%d)", sp, max(left.Milliseconds(), 1)), &found)
		switch {
		case err == nil && found:
			return okOutcome()
		case err == nil:
			return failed(protocol.ReasonWaitTimeout, "the text or element did not appear within %d ms", cap.Milliseconds())
		case ctx.Err() != nil:
			return failure(ctx, "waiting", err)
		case gone(err):
			wctx, cancel := context.WithDeadline(ctx, deadline)
			ok := t.tr.nextChange(wctx)
			cancel()
			if !ok && ctx.Err() == nil {
				return failed(protocol.ReasonWaitTimeout, "the text or element did not appear within %d ms", cap.Milliseconds())
			}
		default:
			return failure(ctx, "waiting", err)
		}
	}
}
