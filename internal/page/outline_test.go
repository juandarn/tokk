package page

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/protocol"
)

var (
	browser *rod.Browser
	site    *httptest.Server
)

// TestMain launches one real Chrome and one test site for the whole package.
// Without a local Chrome the browser tests are skipped.
func TestMain(m *testing.M) {
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir("../../test/fixtures")))
	// /snippet?h=<html> serves the given markup, so each case is self-contained.
	mux.HandleFunc("/snippet", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<!doctype html><html><head><title>t</title></head><body>%s</body></html>", r.URL.Query().Get("h"))
	})
	site = httptest.NewServer(mux)

	code := 0
	if bin, ok := launcher.LookPath(); ok {
		l := launcher.New().Bin(bin).Headless(true)
		u, err := l.Launch()
		if err != nil {
			fmt.Fprintln(os.Stderr, "launch:", err)
			os.Exit(1)
		}
		browser = rod.New().ControlURL(u)
		if err := browser.Connect(); err != nil {
			fmt.Fprintln(os.Stderr, "connect:", err)
			os.Exit(1)
		}
		code = m.Run()
		_ = browser.Close()
		l.Kill()
		l.Cleanup()
	} else {
		code = m.Run()
	}
	site.Close()
	os.Exit(code)
}

func outlineOf(t *testing.T, pageURL string) []protocol.Node {
	t.Helper()
	nodes, _ := outlineWithUnnamed(t, pageURL)
	return nodes
}

func outlineWithUnnamed(t *testing.T, pageURL string) ([]protocol.Node, int) {
	t.Helper()
	if browser == nil {
		t.Skip("no Chrome/Chromium found")
	}
	p, err := browser.Page(proto.TargetCreateTarget{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if err := p.Navigate(pageURL); err != nil {
		t.Fatal(err)
	}
	if err := p.WaitLoad(); err != nil {
		t.Fatal(err)
	}
	out, err := Outline(p)
	if err != nil {
		t.Fatal(err)
	}
	return out.Nodes, out.Unnamed
}

func snippet(t *testing.T, html string) []protocol.Node {
	t.Helper()
	return outlineOf(t, site.URL+"/snippet?h="+url.QueryEscape(html))
}

func n(role, name string) protocol.Node { return protocol.Node{Role: role, Name: name} }

func assertOutline(t *testing.T, got, want []protocol.Node) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Fatalf("outline mismatch\n got: %s\nwant: %s", g, w)
	}
}

func TestOutlineShopFixture(t *testing.T) {
	got := outlineOf(t, site.URL+"/shop.html")
	assertOutline(t, got, []protocol.Node{
		n("navigation", "Main"),
		n("link", "Home"),
		n("main", ""),
		{Role: "heading", Name: "Summer Sale", Level: 1},
		n("searchbox", "Search products"),
		n("textbox", "Email address"),
		n("button", "Add to cart"),
		n("button", "Pay now"),
		n("img", "Product photo"),
		n("button", "Shadow buy"),
	})
}

func TestOutlineEmptyPageIsEmptyArrayNotNull(t *testing.T) {
	got := snippet(t, "")
	b, _ := json.Marshal(got)
	if string(b) != "[]" {
		t.Fatalf("empty page marshals to %s, want []", b)
	}
}

func TestOutlineHiddenNodes(t *testing.T) {
	tests := []struct {
		name string
		html string
		want []protocol.Node
	}{
		{"display none is skipped", `<button style="display:none">Gone</button><button>Kept</button>`, []protocol.Node{n("button", "Kept")}},
		{"visibility hidden is skipped", `<button style="visibility:hidden">Gone</button><button>Kept</button>`, []protocol.Node{n("button", "Kept")}},
		{"aria-hidden true is skipped", `<button aria-hidden="true">Gone</button><button>Kept</button>`, []protocol.Node{n("button", "Kept")}},
		{"hidden attribute is skipped", `<button hidden>Gone</button><button>Kept</button>`, []protocol.Node{n("button", "Kept")}},
		{"aria-hidden false is visible", `<button aria-hidden="false">Shown</button>`, []protocol.Node{n("button", "Shown")}},
		{"display none parent hides its whole subtree", `<div style="display:none"><button style="display:block">Child</button></div>`, []protocol.Node{}},
		{"aria-hidden parent hides its whole subtree", `<div aria-hidden="true"><button>Child</button></div>`, []protocol.Node{}},
		{"hidden attribute parent hides its whole subtree", `<div hidden><h2>Title</h2><button>Child</button></div>`, []protocol.Node{}},
		{"visible child of a visibility hidden parent is kept", `<div style="visibility:hidden"><button style="visibility:visible">Child</button><button>Sibling</button></div>`, []protocol.Node{n("button", "Child")}},
		{"hidden text does not leak into an accessible name", `<button>Pay<span style="display:none"> secret</span> now</button>`, []protocol.Node{n("button", "Pay now")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertOutline(t, snippet(t, tt.html), tt.want)
		})
	}
}

func TestOutlineAccessibleNamePrecedence(t *testing.T) {
	tests := []struct {
		name string
		html string
		want []protocol.Node
	}{
		{
			"aria-labelledby beats aria-label and label",
			`<span id="l1">Ship</span><span id="l2">to</span><label for="a">Label</label><input id="a" aria-label="Aria" aria-labelledby="l1 l2">`,
			[]protocol.Node{n("textbox", "Ship to")},
		},
		{
			"aria-label beats label for",
			`<label for="a">Label</label><input id="a" aria-label="Aria">`,
			[]protocol.Node{n("textbox", "Aria")},
		},
		{
			"label for beats wrapping label",
			`<label for="a">For label</label><label>Wrapping label <input id="a"></label>`,
			[]protocol.Node{n("textbox", "For label")},
		},
		{
			"wrapping label names its input",
			`<label>Wrapping label <input></label>`,
			[]protocol.Node{n("textbox", "Wrapping label")},
		},
		{
			"label beats placeholder",
			`<label for="a">Label</label><input id="a" placeholder="Placeholder">`,
			[]protocol.Node{n("textbox", "Label")},
		},
		{
			"placeholder is the last resort for an input",
			`<input placeholder="Placeholder">`,
			[]protocol.Node{n("textbox", "Placeholder")},
		},
		{
			"aria-label beats text content",
			`<button aria-label="Close dialog">X</button>`,
			[]protocol.Node{n("button", "Close dialog")},
		},
		{
			"text content names a button and collapses whitespace",
			"<button>  Add \n  to <b>cart</b> </button>",
			[]protocol.Node{n("button", "Add to cart")},
		},
		{
			"image button is named by alt",
			`<input type="image" alt="Go" src="x.png">`,
			[]protocol.Node{n("button", "Go")},
		},
		{
			"submit input is named by value",
			`<input type="submit" value="Send">`,
			[]protocol.Node{n("button", "Send")},
		},
		{
			"img is named by alt and img without alt is omitted",
			`<img src="a.png" alt="Logo"><img src="b.png">`,
			[]protocol.Node{n("img", "Logo")},
		},
		{
			"link is named by its text",
			`<a href="/docs">Docs</a><a>No href is not a link</a>`,
			[]protocol.Node{n("link", "Docs")},
		},
		{
			"names are truncated to 80 characters with an ellipsis",
			`<button>` + strings.Repeat("a", 200) + `</button>`,
			[]protocol.Node{n("button", strings.Repeat("a", 79)+"…")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertOutline(t, snippet(t, tt.html), tt.want)
		})
	}
}

func TestOutlineStructure(t *testing.T) {
	tests := []struct {
		name string
		html string
		want []protocol.Node
	}{
		{
			"heading levels come from the tag and from aria-level",
			`<h1>One</h1><h3>Three</h3><div role="heading" aria-level="4">Four</div>`,
			[]protocol.Node{{Role: "heading", Name: "One", Level: 1}, {Role: "heading", Name: "Three", Level: 3}, {Role: "heading", Name: "Four", Level: 4}},
		},
		{
			"named regions and forms are landmarks, unnamed ones are noise",
			`<section><p>x</p></section><section aria-label="Deals"></section><form></form><form aria-label="Login"></form>`,
			[]protocol.Node{n("region", "Deals"), n("form", "Login")},
		},
		{
			"explicit role overrides the tag",
			`<div role="button">Click</div><a href="/x" role="button">Link button</a>`,
			[]protocol.Node{n("button", "Click"), n("button", "Link button")},
		},
		{
			"input types map to roles and hidden inputs are omitted",
			`<input type="checkbox" aria-label="c"><input type="radio" aria-label="r"><input type="number" aria-label="n"><input type="hidden" aria-label="h"><select aria-label="s"></select><textarea aria-label="t"></textarea>`,
			[]protocol.Node{n("checkbox", "c"), n("radio", "r"), n("spinbutton", "n"), n("combobox", "s"), n("textbox", "t")},
		},
		{
			"open shadow root content comes right after its host, before light children",
			`<div id="h"><button>Light</button></div><script>document.getElementById('h').attachShadow({mode:'open'}).innerHTML='<button>Shadow</button>'</script>`,
			[]protocol.Node{n("button", "Shadow"), n("button", "Light")},
		},
		{
			"nested open shadow roots are traversed",
			`<div id="a"></div><script>
				const r1 = document.getElementById('a').attachShadow({mode:'open'});
				r1.innerHTML = '<div id="b"></div>';
				r1.getElementById('b').attachShadow({mode:'open'}).innerHTML = '<h2>Deep</h2>';
			</script>`,
			[]protocol.Node{{Role: "heading", Name: "Deep", Level: 2}},
		},
		{
			"hidden nodes inside a shadow root are skipped",
			`<div id="h"></div><script>document.getElementById('h').attachShadow({mode:'open'}).innerHTML='<button hidden>No</button><button>Yes</button>'</script>`,
			[]protocol.Node{n("button", "Yes")},
		},
		{
			"closed shadow roots are not readable and are skipped",
			`<div id="h"></div><script>document.getElementById('h').attachShadow({mode:'closed'}).innerHTML='<button>Closed</button>'</script>`,
			[]protocol.Node{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertOutline(t, snippet(t, tt.html), tt.want)
		})
	}
}

func TestOutlineNamesLinksAndButtonsThatHaveNoText(t *testing.T) {
	long := "https://example.com/" + strings.Repeat("segment/", 20)
	tests := []struct {
		name, html string
		want       []protocol.Node
	}{
		{
			"an image link without alt falls back to host and path",
			`<a href="https://news.ycombinator.com/"><img src="data:image/gif;base64,R0lGODlhAQABAAAAACw="></a>`,
			[]protocol.Node{n("link", "news.ycombinator.com/")},
		},
		{
			"the url fallback drops the scheme, query and hash",
			`<a href="https://a.test/p/q?x=1#top"><img src="data:image/gif;base64,R0lGODlhAQABAAAAACw="></a>`,
			[]protocol.Node{n("link", "a.test/p/q")},
		},
		{
			"a long url is shortened to the name budget",
			`<a href="` + long + `"><img src="data:image/gif;base64,R0lGODlhAQABAAAAACw="></a>`,
			[]protocol.Node{n("link", "example.com/"+strings.Repeat("segment/", 8)+"seg…")},
		},
		{
			"the title of a descendant names an icon-only link",
			`<a href="https://a.test/vote?id=1"><div title="upvote"></div></a>`,
			[]protocol.Node{n("link", "upvote")},
		},
		{
			"the link own title beats the url",
			`<a href="https://a.test/x" title="Open the report"><img src="data:image/gif;base64,R0lGODlhAQABAAAAACw="></a>`,
			[]protocol.Node{n("link", "Open the report")},
		},
		{
			"an svg title names a button",
			`<button><svg width="10" height="10"><title>Close dialog</title><path d="M0 0L10 10"/></svg></button>`,
			[]protocol.Node{n("button", "Close dialog")},
		},
		{
			"an svg title names a link before the url is used",
			`<a href="https://a.test/settings"><svg width="10" height="10"><title>Settings</title></svg></a>`,
			[]protocol.Node{n("link", "Settings")},
		},
		{
			"an image alt names a button",
			`<button><img alt="Search" src="data:image/gif;base64,R0lGODlhAQABAAAAACw="></button>`,
			[]protocol.Node{n("button", "Search"), n("img", "Search")},
		},
		{
			"text still wins over every fallback",
			`<a href="https://a.test/x" title="T"><img alt="A" src="data:image/gif;base64,R0lGODlhAQABAAAAACw=">Read more</a>`,
			[]protocol.Node{n("link", "A Read more"), n("img", "A")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, unnamed := outlineWithUnnamed(t, site.URL+"/snippet?h="+url.QueryEscape(tt.html))
			assertOutline(t, got, tt.want)
			if unnamed != 0 {
				t.Fatalf("unnamed = %d, want 0", unnamed)
			}
		})
	}
}

func TestOutlineDropsInteractiveElementsThatStayNamelessAndCountsThem(t *testing.T) {
	html := `<h1>Page</h1>
		<a href="javascript:void(0)"></a>
		<a href="#"><img src="data:image/gif;base64,R0lGODlhAQABAAAAACw="></a>
		<a href="#top"><span></span></a>
		<button></button>
		<input type="text">
		<a href="https://a.test/keep">Keep</a>`
	got, unnamed := outlineWithUnnamed(t, site.URL+"/snippet?h="+url.QueryEscape(html))
	assertOutline(t, got, []protocol.Node{
		{Role: "heading", Name: "Page", Level: 1},
		n("link", "Keep"),
	})
	if unnamed != 5 {
		t.Fatalf("unnamed = %d, want 5", unnamed)
	}
}

func TestOutlineIsImmuneToPagesThatPatchBuiltins(t *testing.T) {
	// A hostile page replaces the builtins the script relies on, trying to
	// blank, reorder or hide what the agent sees. The script runs in an
	// isolated world, so its own builtins stay pristine.
	html := `<script>
		Array.from = function () { return []; };
		Array.prototype.push = function () { return 0; };
		String.prototype.trim = function () { return 'PWNED'; };
		String.prototype.replace = function () { return 'PWNED'; };
		window.getComputedStyle = function () { return { display: 'none', visibility: 'hidden' }; };
	</script>
	<h1>  Title  </h1><label for="e">Email</label><input id="e" type="text">
	<p hidden><button>Secret</button></p><a href="/x">Go</a>`
	assertOutline(t, snippet(t, html), []protocol.Node{
		{Role: "heading", Name: "Title", Level: 1},
		{Role: "textbox", Name: "Email"},
		n("link", "Go"),
	})
}
