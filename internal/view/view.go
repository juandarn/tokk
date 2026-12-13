// Package view renders the page text view: the units the page script found,
// as compact text under a token budget, optionally ranked by a query.
package view

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Part is a piece of running text: plain, or a link with its target.
type Part struct {
	Text string `json:"t"`
	Href string `json:"h,omitempty"`
	Ref  int    `json:"r,omitempty"`
	Link bool   `json:"a,omitempty"`
}

// Control is a link or a control that belongs to an item.
type Control struct {
	Role  string `json:"role"`
	Label string `json:"label"`
	Href  string `json:"href,omitempty"`
	Ref   int    `json:"ref,omitempty"`
	Value string `json:"value,omitempty"`
}

// Unit is one block of the page: a heading, a text block, a standalone link or
// control, or an item (a card, row or list entry with everything in it).
type Unit struct {
	Kind  string    `json:"k"` // h, t, l, c, i
	Level int       `json:"l,omitempty"`
	Parts []Part    `json:"p,omitempty"` // h, t
	Segs  [][]Part  `json:"s,omitempty"` // i
	Ctrl  Control   `json:"c"`           // l, c: the control itself; i: the primary link
	Extra []Control `json:"x,omitempty"`
}

// Doc is what the page script returns.
type Doc struct {
	Title string `json:"title"`
	Units []Unit `json:"units"`
	Ref   int    `json:"ref"` // highest ref issued in the session so far
}

// Options select what Render keeps.
type Options struct {
	Query  string
	Budget int // tokens; 0 means DefaultBudget
}

// Result is the rendered view.
type Result struct {
	Text      string
	Tokens    int
	Shown     int
	Total     int
	Truncated bool
}

// DefaultBudget is the size under which a page is returned whole.
const DefaultBudget = 2000

func tokens(bytes int) int { return (bytes + 3) / 4 }

// Render returns d whole when it fits the budget, else the best query matches
// or the first blocks, with a last line saying how to see more.
func Render(url string, d Doc, o Options) Result {
	budget := o.Budget
	if budget <= 0 {
		budget = DefaultBudget
	}
	header := "# " + quote(d.Title) + " " + quote(url) + "\n"
	lines := make([]string, len(d.Units))
	ctx := make([]int, len(d.Units)) // nearest preceding heading, -1 for none
	size := len(header)
	cur := -1
	for i, u := range d.Units {
		lines[i] = renderUnit(u) + "\n"
		size += len(lines[i])
		ctx[i] = cur
		if u.Kind == "h" {
			cur = i
		}
	}
	res := Result{}
	for _, u := range d.Units {
		if u.Kind != "h" {
			res.Total++
		}
	}
	if tokens(size) <= budget {
		var b strings.Builder
		b.WriteString(header)
		for _, l := range lines {
			b.WriteString(l)
		}
		res.Text, res.Shown = b.String(), res.Total
		res.Tokens = tokens(len(res.Text))
		return res
	}

	chosen := pick(d, lines, ctx, o.Query, budget*4-len(header))
	matched := chosen.matched
	var b strings.Builder
	b.WriteString(header)
	last := -1
	for i, u := range d.Units {
		if !chosen.units[i] {
			continue
		}
		if c := ctx[i]; u.Kind != "h" && c >= 0 && c != last {
			b.WriteString(lines[c])
			last = c
		}
		b.WriteString(lines[i])
		if u.Kind == "h" {
			last = i
		} else {
			res.Shown++
		}
	}
	res.Truncated = true
	b.WriteString(trailer(strings.TrimSpace(o.Query), matched, res.Shown, res.Total, tokens(chosen.bytes+len(header)), tokens(size)))
	res.Text = b.String()
	res.Tokens = tokens(len(res.Text))
	return res
}

type selection struct {
	units   map[int]bool
	bytes   int
	matched bool
}

// pick chooses blocks within room bytes; the first is kept even when it alone
// is over, so a view is never empty.
func pick(d Doc, lines []string, ctx []int, query string, room int) selection {
	sel := selection{units: map[int]bool{}}
	ctxShown := map[int]bool{}
	add := func(i int) bool {
		cost := len(lines[i])
		c := ctx[i]
		needCtx := d.Units[i].Kind != "h" && c >= 0 && !sel.units[c] && !ctxShown[c]
		if needCtx {
			cost += len(lines[c])
		}
		if sel.bytes+cost > room && len(sel.units) > 0 {
			return false
		}
		sel.units[i] = true
		sel.bytes += cost
		if needCtx {
			ctxShown[c] = true
		}
		return true
	}
	if q := terms(query); len(q) > 0 {
		docs := make([][]string, len(d.Units))
		for i, u := range d.Units {
			docs[i] = terms(plain(u))
			if c := ctx[i]; c >= 0 && u.Kind != "h" {
				docs[i] = append(docs[i], terms(plain(d.Units[c]))...)
			}
		}
		scores := bm25(docs, q)
		order := make([]int, 0, len(scores))
		for i, s := range scores {
			if s > 0 {
				order = append(order, i)
			}
		}
		sort.SliceStable(order, func(a, b int) bool { return scores[order[a]] > scores[order[b]] })
		for _, i := range order {
			add(i)
		}
		if len(sel.units) > 0 {
			sel.matched = true
			return sel
		}
	}
	for i, u := range d.Units {
		if u.Kind != "h" && !add(i) { // a heading comes with the first block under it
			break
		}
	}
	return sel
}

func trailer(query string, matched bool, shown, total, shownTok, totalTok int) string {
	more := "--budget " + strconv.Itoa((totalTok+499)/500*500)
	switch {
	case matched:
		return fmt.Sprintf("# truncated: %d blocks matching %s of %d, ~%d of ~%d tokens. See more: a more specific --query or %s\n",
			shown, quote(query), total, shownTok, totalTok, more)
	case query != "":
		return fmt.Sprintf("# truncated: no block matches %s; showing the first %d of %d blocks, ~%d of ~%d tokens. See more: another --query or %s\n",
			quote(query), shown, total, shownTok, totalTok, more)
	}
	return fmt.Sprintf("# truncated: first %d of %d blocks, ~%d of ~%d tokens. See more: --query \"<what you look for>\" or %s\n",
		shown, total, shownTok, totalTok, more)
}

// plain is the text of a unit without markers, for ranking.
func plain(u Unit) string {
	var s []string
	for _, p := range u.Parts {
		s = append(s, p.Text)
	}
	for _, seg := range u.Segs {
		for _, p := range seg {
			s = append(s, p.Text)
		}
	}
	if u.Kind == "l" || u.Kind == "c" {
		s = append(s, u.Ctrl.Label)
	}
	for _, c := range u.Extra {
		s = append(s, c.Label)
	}
	return strings.Join(s, " ")
}

// inner is s as the inside of a JSON string literal. A literal @ followed by a
// digit is written @, so @<digit> in the output is always a ref.
func inner(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	q := strings.TrimSuffix(b.String(), "\n")
	q = q[1 : len(q)-1]
	var out strings.Builder
	for i := 0; i < len(q); i++ {
		if q[i] == '@' && i+1 < len(q) && q[i+1] >= '0' && q[i+1] <= '9' {
			out.WriteString("\\" + "u0040")
			continue
		}
		out.WriteByte(q[i])
	}
	return out.String()
}

func quote(s string) string { return `"` + inner(s) + `"` }

func ref(r int) string {
	if r > 0 {
		return " @" + strconv.Itoa(r)
	}
	return ""
}

func target(href string) string {
	if href != "" {
		return " -> " + quote(href)
	}
	return ""
}

func renderParts(ps []Part) string {
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(inner(p.Text))
		if !p.Link || (p.Ref == 0 && p.Href == "") {
			continue
		}
		b.WriteString(" [")
		if p.Ref > 0 {
			b.WriteString("@" + strconv.Itoa(p.Ref))
			if p.Href != "" {
				b.WriteByte(' ')
			}
		}
		b.WriteString(inner(p.Href) + "]")
	}
	return `"` + b.String() + `"`
}

func renderCtrl(c Control) string {
	s := c.Role + " " + quote(c.Label)
	if c.Value != "" {
		s += " value=" + quote(c.Value)
	}
	return s + target(c.Href) + ref(c.Ref)
}

func renderUnit(u Unit) string {
	switch u.Kind {
	case "h":
		return strings.Repeat("#", min(u.Level+1, 6)) + " " + renderParts(u.Parts)
	case "t":
		return renderParts(u.Parts)
	case "l", "c":
		return renderCtrl(u.Ctrl)
	}
	segs := make([]string, len(u.Segs))
	for i, s := range u.Segs {
		segs[i] = renderParts(s)
	}
	s := "- " + strings.Join(segs, " ") + target(u.Ctrl.Href) + ref(u.Ctrl.Ref)
	if len(u.Extra) > 0 {
		extra := make([]string, len(u.Extra))
		for i, c := range u.Extra {
			extra[i] = renderCtrl(c)
		}
		s += " [" + strings.Join(extra, ", ") + "]"
	}
	return s
}
