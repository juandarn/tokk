package page

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

// cardTokens are the standard autocomplete tokens of a card field.
var cardTokens = []string{"cc-number", "cc-csc", "cc-exp", "cc-exp-month", "cc-exp-year", "cc-name"}

var (
	savedMethod = regexp.MustCompile(`(?i)([•●*·∙]{2,}|x{4})[\s-]*\d{4}\b|\b(ending in|ends in|terminad[ao] en)\s*\d{4}\b`)
	orderTotal  = regexp.MustCompile(`(?i)\b(order total|grand total|total to pay|amount due|total a pagar|total del pedido|total de la compra)\b|` +
		`\btotal\b\s*:?\s*([$€£¥]|usd|eur|cop|mxn|brl|ars|clp|pen)\s*\d|\btotal\b\s*:?\s*\d[\d.,]*\s*([$€£¥]|usd|eur|cop|mxn|brl|ars|clp|pen)`)
)

// regionTags delimit the region of a control that is not in a form.
var regionTags = []string{"DIALOG", "SECTION", "FIELDSET", "ARTICLE", "ASIDE", "MAIN", "HEADER", "NAV", "FOOTER", "BODY"}

// paymentReason says why activating el is a payment, or "" when it is not.
// enter marks an Enter press, which submits from inside a field.
func (t *Tab) paymentReason(ctx context.Context, el proto.RuntimeRemoteObjectID, enter bool) (string, error) {
	if el == "" {
		return "", nil
	}
	named, err := t.paymentNamed(ctx, el)
	if err != nil {
		return "", err
	}
	if named {
		return "name", nil
	}
	return t.regionReason(ctx, el, enter)
}

// paymentNamed matches both names of the element: the page index's, which the
// agent targets by, and Chrome's, which includes CSS content and spacing. A
// plain navigation link never matches; its region is still classified.
func (t *Tab) paymentNamed(ctx context.Context, el proto.RuntimeRemoteObjectID) (bool, error) {
	var nav, named bool
	if err := t.call(ctx, el, "function(){return globalThis.__tokk.navigates(this)}", &nav); err != nil || nav {
		return false, err
	}
	if err := t.call(ctx, el, "function(){return globalThis.__tokk.payNamed(this)}", &named); err != nil || named {
		return named, err
	}
	ax, err := proto.AccessibilityGetPartialAXTree{ObjectID: el}.Call(t.p.Context(ctx))
	if err != nil {
		return false, err
	}
	if len(ax.Nodes) == 0 || ax.Nodes[0].Name == nil {
		return false, nil
	}
	err = t.value(ctx, "globalThis.__tokk.payName("+js(ax.Nodes[0].Name.Value.Str())+")", &named)
	return named, err
}

// regionReason looks for a card field, a saved method or an order total in the
// form or region of el. It reads the CDP DOM, so closed shadow roots and frames
// are included, and fails when a frame there cannot be inspected.
func (t *Tab) regionReason(ctx context.Context, el proto.RuntimeRemoteObjectID, enter bool) (string, error) {
	target, err := proto.DOMDescribeNode{ObjectID: el}.Call(t.p.Context(ctx))
	if err != nil {
		return "", err
	}
	doc, err := proto.DOMGetDocument{Depth: gson.Int(-1), Pierce: true}.Call(t.p.Context(ctx))
	if err != nil {
		return "", err
	}
	path := pathTo(doc.Root, target.Node.BackendNodeID)
	if path == nil {
		return "", nil
	}
	node := path[len(path)-1]
	if !enter && isField(node) {
		return "", nil // a click that only edits a value submits nothing
	}
	region, isForm := regionOf(doc.Root, path)
	s := &scan{t: t, ctx: ctx, skipForms: !isForm}
	if err := s.walk(region, false); err != nil {
		return "", err
	}
	if isForm && !s.card {
		s.card = associatedCard(doc.Root, attr(region, "id"))
	}
	text := strings.Join(strings.Fields(s.text.String()), " ")
	switch {
	case s.card:
		return "payment_field", nil
	case savedMethod.MatchString(text):
		return "saved_method", nil
	case orderTotal.MatchString(text):
		return "order_total", nil
	}
	return "", nil
}

// pathTo returns the nodes from root down to id, within the main document and
// its shadow roots.
func pathTo(n *proto.DOMNode, id proto.DOMBackendNodeID) []*proto.DOMNode {
	if n.BackendNodeID == id {
		return []*proto.DOMNode{n}
	}
	for _, c := range append(slices.Clone(n.Children), n.ShadowRoots...) {
		if p := pathTo(c, id); p != nil {
			return append([]*proto.DOMNode{n}, p...)
		}
	}
	return nil
}

func find(n *proto.DOMNode, ok func(*proto.DOMNode) bool) *proto.DOMNode {
	if ok(n) {
		return n
	}
	for _, c := range append(slices.Clone(n.Children), n.ShadowRoots...) {
		if f := find(c, ok); f != nil {
			return f
		}
	}
	return nil
}

// regionOf is the target's form (by its form attribute or an ancestor), else
// its nearest region container.
func regionOf(root *proto.DOMNode, path []*proto.DOMNode) (region *proto.DOMNode, isForm bool) {
	if id := attr(path[len(path)-1], "form"); id != "" {
		if f := find(root, func(n *proto.DOMNode) bool { return n.NodeName == "FORM" && attr(n, "id") == id }); f != nil {
			return f, true
		}
	}
	for i := len(path) - 1; i >= 0; i-- {
		if path[i].NodeName == "FORM" {
			return path[i], true
		}
	}
	for i := len(path) - 1; i >= 0; i-- {
		role := attr(path[i], "role")
		if slices.Contains(regionTags, path[i].NodeName) || role == "dialog" || role == "alertdialog" || role == "form" || role == "region" {
			return path[i], false
		}
	}
	return root, false
}

type scan struct {
	t    *Tab
	ctx  context.Context
	card bool
	text strings.Builder
	// skipForms leaves out other forms of the same document that have their own
	// submit: their fields belong to that submit, not to this region.
	skipForms bool
}

func (s *scan) walk(n *proto.DOMNode, inFrame bool) error {
	switch {
	case n.NodeName == "SCRIPT" || n.NodeName == "STYLE" || n.NodeName == "TEMPLATE":
		return nil
	case n.NodeName == "FORM" && s.skipForms && !inFrame && find(n, isSubmit) != nil:
		return nil
	case n.NodeType == 3:
		s.text.WriteString(n.NodeValue + " ")
	}
	s.card = s.card || isCard(n)
	for _, c := range append(slices.Clone(n.Children), n.ShadowRoots...) {
		if err := s.walk(c, inFrame); err != nil {
			return err
		}
	}
	if n.NodeName != "IFRAME" && n.NodeName != "FRAME" {
		return nil
	}
	child := n.ContentDocument
	if child == nil {
		// Out of process: ask the frame's own session. Any error fails the step.
		doc, err := s.t.frameDocument(s.ctx, proto.TargetTargetID(n.FrameID))
		if err != nil {
			return err
		}
		child = doc
	}
	return s.walk(child, true)
}

func attr(n *proto.DOMNode, name string) string {
	for i := 0; i+1 < len(n.Attributes); i += 2 {
		if strings.EqualFold(n.Attributes[i], name) {
			return n.Attributes[i+1]
		}
	}
	return ""
}

func isCard(n *proto.DOMNode) bool {
	return slices.ContainsFunc(strings.Fields(strings.ToLower(attr(n, "autocomplete"))), func(token string) bool {
		return slices.Contains(cardTokens, token)
	})
}

func isSubmit(n *proto.DOMNode) bool {
	kind := strings.ToLower(attr(n, "type"))
	return (n.NodeName == "BUTTON" && (kind == "" || kind == "submit")) ||
		(n.NodeName == "INPUT" && (kind == "submit" || kind == "image"))
}

func isField(n *proto.DOMNode) bool {
	switch n.NodeName {
	case "TEXTAREA", "SELECT", "OPTION":
		return true
	case "INPUT":
		kind := strings.ToLower(attr(n, "type"))
		return kind != "submit" && kind != "button" && kind != "image"
	}
	return false
}

// associatedCard finds a card field outside the form that names it.
func associatedCard(root *proto.DOMNode, id string) bool {
	return id != "" && find(root, func(n *proto.DOMNode) bool { return attr(n, "form") == id && isCard(n) }) != nil
}

// session addresses a raw CDP session as a proto client.
type session struct {
	*rod.Browser
	id  proto.TargetSessionID
	ctx context.Context
}

func (s session) GetSessionID() proto.TargetSessionID { return s.id }
func (s session) GetContext() context.Context         { return s.ctx }

// attachFault, when set, fails every frame attach so a test can prove the
// gate fails closed on a frame it cannot read.
var attachFault atomic.Pointer[error]

// SetAttachFault makes frame attaches fail with err; nil restores them.
func SetAttachFault(err error) {
	if err == nil {
		attachFault.Store(nil)
		return
	}
	attachFault.Store(&err)
}

// frameDocument reads an out-of-process frame's DOM. It attaches by hand: rod's
// PageFromTarget sends commands only top-level targets accept.
func (t *Tab) frameDocument(ctx context.Context, id proto.TargetTargetID) (*proto.DOMNode, error) {
	if f := attachFault.Load(); f != nil {
		return nil, *f
	}
	browser := t.inc.Context(ctx)
	att, err := proto.TargetAttachToTarget{TargetID: id, Flatten: true}.Call(browser)
	if err != nil {
		return nil, err
	}
	defer func() { _ = proto.TargetDetachFromTarget{SessionID: att.SessionID}.Call(browser) }()
	doc, err := proto.DOMGetDocument{Depth: gson.Int(-1), Pierce: true}.Call(session{browser, att.SessionID, ctx})
	if err != nil {
		return nil, err
	}
	return doc.Root, nil
}
