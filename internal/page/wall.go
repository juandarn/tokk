package page

// Walls are recognised by generic signals only (status, final path, title,
// page shape), never by site. tokk reports them and never tries to pass.

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/juandarn/tokk/internal/protocol"
)

// smallPage is the visible text length under which a page is a challenge, not
// content: a captcha widget inside an article is not a wall.
const smallPage = 600

// wallProbe is what the page-side script reports about the document.
type wallProbe struct {
	Title    string `json:"title"`
	Text     int    `json:"text"`
	Widget   bool   `json:"widget"`
	Password bool   `json:"password"`
	OTP      bool   `json:"otp"`
}

// pathWalls holds the path words of challenge pages, in the order they win.
var pathWalls = []struct {
	kind string
	re   *regexp.Regexp
}{
	{protocol.KindCaptcha, regexp.MustCompile(`(^|[^a-z])(captcha|recaptcha|challenge)([^a-z]|$)`)},
	{protocol.KindVerification, regexp.MustCompile(`(^|[^a-z])(verification|verify)([^a-z]|$)`)},
	{protocol.KindBlocked, regexp.MustCompile(`(^|[^a-z])(blocked|forbidden|access[-_]denied)([^a-z]|$)`)},
	{protocol.KindLogin, regexp.MustCompile(`(^|[^a-z])(login|log[-_]in|signin|sign[-_]in)([^a-z]|$)`)},
}

var titleWalls = []struct {
	kind string
	re   *regexp.Regexp
}{
	{protocol.KindCaptcha, regexp.MustCompile(`(?i)just a moment|attention required|checking your browser|security check|captcha|verify (that )?you are (a )?human|are you a (robot|human)`)},
	{protocol.KindBlocked, regexp.MustCompile(`(?i)access denied|forbidden|request blocked|you have been blocked`)},
}

func pathKind(u *url.URL) string {
	p := strings.ToLower(u.Path)
	for _, w := range pathWalls {
		if w.re.MatchString(p) {
			return w.kind
		}
	}
	return ""
}

func parse(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		return &url.URL{}
	}
	return u
}

// classifyWall names the wall a navigation from requested ended on at final,
// or "" when it ended on a page.
func classifyWall(requested, final string, p wallProbe) string {
	req, fin := parse(requested), parse(final)
	// Asking for a sign-in or verification page is not running into one.
	moved := req.Host+req.Path != fin.Host+fin.Path && pathKind(req) == ""
	if k := pathKind(fin); k != "" && moved {
		return k
	}
	if p.Text < smallPage {
		for _, w := range titleWalls {
			if w.re.MatchString(p.Title) {
				return w.kind
			}
		}
		if p.Widget {
			return protocol.KindCaptcha
		}
	}
	switch {
	case moved && p.Password:
		return protocol.KindLogin
	case moved && p.OTP:
		return protocol.KindVerification
	}
	return ""
}

var wallKinds = map[string]string{
	protocol.KindCaptcha:      "a captcha or bot challenge",
	protocol.KindLogin:        "a login page",
	protocol.KindVerification: "an identity verification page",
	protocol.KindBlocked:      "a block (HTTP 403 or 429, or an access denied page)",
}

// WallMessage tells the agent what happened and what to do. It holds no text
// from the page.
func WallMessage(kind string) string {
	return "the site answered with " + wallKinds[kind] + " instead of the page you asked for (the final URL is in url). " +
		"tokk does not bypass walls: do not retry this URL. " +
		"Ask the owner to solve it with `tokk handoff -s SESSION`, or use another source."
}

func wallOutcome(kind string) Outcome {
	out := failed(protocol.ReasonWall, "%s", WallMessage(kind))
	out.Kind = kind
	return out
}

// wall classifies the document a goto to requested ended on.
func (t *Tab) wall(ctx context.Context, requested string) string {
	var p wallProbe
	if err := t.value(ctx, "globalThis.__tokk.wall()", &p); err != nil {
		return "" // the page cannot answer; the outline that follows reports why
	}
	return classifyWall(requested, t.URL(), p)
}
