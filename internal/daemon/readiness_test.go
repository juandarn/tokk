package daemon_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// readinessRoutes serves the pages that stress the readiness rule. /stuck-asset
// answers only when the browser gives the request up or the tests end.
func readinessRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/stuck-asset", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-hang:
		case <-r.Context().Done():
		}
	})
	pages := map[string]string{
		// A subresource that never finishes keeps load from firing.
		"endless-asset": `<h1>Shop</h1><img src="/stuck-asset">`,
		// A parser-blocking script that never returns keeps DOMContentLoaded from firing.
		"blocking-script": `<h1>Above</h1><script src="/stuck-asset"></script><h1>Below</h1>`,
		// A blank document that renders after the page already looks quiet.
		"late-render": `<script>setTimeout(() => { document.body.innerHTML = '<h1>Rendered late</h1>' }, 1500)</script>`,
		// A client-rendered page that needs longer than both caps: only the budget ends the wait.
		"slow-render": `<script>setTimeout(() => { document.body.innerHTML = '<h1>Rendered slowly</h1>' }, 8000)</script>`,
		// Normal sites keep a request open and a ticker running after load.
		"long-poll": `<h1>Chat</h1><button>Send</button><script>addEventListener('load', () => fetch('/stuck-asset'))</script>`,
		"ticker":    `<h1>Prices</h1><button>Later</button><div id="t"></div><script>setInterval(() => { t.textContent = performance.now() }, 50)</script>`,
		"blank":     ``,
		"hidden":    `<div></div>`,
		"text-only": `<p>This page has plenty of plain text and nothing an outline can name at all.</p>`,
		"to-blank":  `<h1>Menu</h1><a href="/ready/blank">Go</a>`,
	}
	mux.HandleFunc("/ready/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<!doctype html><html><body>%s", pages[strings.TrimPrefix(r.URL.Path, "/ready/")])
	})
}

const notSettledHint = `"hint":"The page was still loading when it was read, so parts may be missing. If something you need is not there, read again with a larger --timeout (for example --timeout 60) or add a wait step for the text you expect.",`
const notSettled = `"notes":["page_not_settled"],` + notSettledHint

// readOK is the exact stdout of a one page read.
func readOK(url, notes, outline string) string {
	return fmt.Sprintf(`{"v":1,"status":"ok","url":%q,%s"outline":%s,"tokens":%d}`+"\n", url, notes, outline, len(outline)/4)
}

func TestReadReturnsWhatLoadedWhenThePageNeverSettles(t *testing.T) {
	above := `[{"role":"heading","name":"Above","level":1}]`
	tests := []struct {
		name, path, notes, outline string
		extra                      []string
	}{
		{"endless subresource", "/ready/endless-asset", notSettled, `[{"role":"heading","name":"Shop","level":1}]`, nil},
		{"parser blocking script", "/ready/blocking-script", notSettled, above, nil},
		{"budget ends after the commit", "/ready/blocking-script", notSettled, above, []string{"--timeout", "2"}},
		{"renders after a delay", "/ready/late-render", "", `[{"role":"heading","name":"Rendered late","level":1}]`, nil},
		{"renders after both caps", "/ready/slow-render", "", `[{"role":"heading","name":"Rendered slowly","level":1}]`, nil},
		{"long poll is not unsettled", "/ready/long-poll", "", `[{"role":"heading","name":"Chat","level":1},{"role":"button","name":"Send"}]`, nil},
		{"ticker is not unsettled", "/ready/ticker", "", `[{"role":"heading","name":"Prices","level":1},{"role":"button","name":"Later"}]`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := site.URL + tt.path
			exit, stdout, stderr := readOutline(t, target, tt.extra...)
			if want := readOK(target, tt.notes, tt.outline); exit != 0 || stdout != want || stderr != "" {
				t.Fatalf("exit=%d\n stdout=%s\nwant   =%s\n stderr=%q", exit, stdout, want, stderr)
			}
		})
	}
}

// The caps are what bound a read, so each page has a ceiling well under the 30 s budget.
func TestTheCapsThatApplyAreTheOnlyOnesPaid(t *testing.T) {
	tests := []struct {
		path string
		max  time.Duration
	}{
		{"/ready/ticker", 4 * time.Second},           // quiet despite the ticker
		{"/ready/endless-asset", 8 * time.Second},    // ready at DOMContentLoaded, then the settle cap
		{"/ready/blocking-script", 15 * time.Second}, // the ready cap, then the settle cap
	}
	for _, tt := range tests {
		start := time.Now()
		exit, stdout, _ := readOutline(t, site.URL+tt.path)
		if d := time.Since(start); exit != 0 || d > tt.max {
			t.Fatalf("%s: exit=%d after %s: %s", tt.path, exit, d, stdout)
		}
	}
}

func TestReadNeverReturnsAnEmptyOutlineAsOK(t *testing.T) {
	tests := []struct{ path, reason, message string }{
		{"/ready/blank", "empty_page", "the document has no content"},
		{"/ready/hidden", "not_rendered", "the page has elements but nothing visible was rendered"},
		{"/ready/text-only", "no_outline", "the page has visible text but nothing the outline can name"},
	}
	for _, tt := range tests {
		t.Run(tt.reason, func(t *testing.T) {
			target := site.URL + tt.path
			exit, stdout, stderr := readOutline(t, target, "--timeout", "2")
			want := failedJSON(tt.reason, tt.message, target)
			if exit != 1 || stdout != want || stderr != "tokk: failed: "+tt.message+"\n" {
				t.Fatalf("exit=%d\n stdout=%s\nwant   =%s\n stderr=%q", exit, stdout, want, stderr)
			}
			id := openSession(t)
			exit, stdout, _ = tokk(t, "read", "-s", id, "--mode", "outline", "--timeout", "2", target)
			want = fmt.Sprintf(`{"v":1,"status":"failed","reason":%q,"message":%q,"url":%q,"session":%q}`+"\n", tt.reason, tt.message, target, id)
			if exit != 1 || stdout != want {
				t.Fatalf("session: exit=%d\n stdout=%s\nwant   =%s", exit, stdout, want)
			}
		})
	}
}

func TestSessionReadAndActGotoFollowTheSameReadinessRule(t *testing.T) {
	target := site.URL + "/ready/blocking-script"
	outline := `[{"role":"heading","name":"Above","level":1}]`

	id := openSession(t)
	exit, stdout, _ := tokk(t, "read", "-s", id, "--mode", "outline", "--timeout", "2", target)
	want := fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"url":%q,%s"outline":%s,"tokens":%d}`+"\n", id, target, notSettled, outline, len(outline)/4)
	if exit != 0 || stdout != want {
		t.Fatalf("read -s: exit=%d\n stdout=%s\nwant   =%s", exit, stdout, want)
	}

	tests := []struct {
		name, step string
		extra      []string
	}{
		{"act budget", fmt.Sprintf(`[{"goto":%q}]`, target), []string{"--timeout", "2"}},
		{"step timeout", fmt.Sprintf(`[{"goto":%q,"timeout":2000}]`, target), nil},
		{"ready cap", fmt.Sprintf(`[{"goto":%q}]`, target), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := openSession(t)
			exit, stdout := act(t, id, tt.step, tt.extra...)
			wantAct(t, exit, stdout, 0, fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"change":"outline","steps":%s,"notes":["page_not_settled"],`+notSettledHint+`"truncated":false,"page":{"url":%q,"outline":%s}}`,
				id, okSteps("goto"), target, outline))
		})
	}
}

func TestAClickOnAPageWithALongPollIsSettled(t *testing.T) {
	id := enter(t, "/ready/long-poll")
	exit, stdout := act(t, id, `[{"click":"Send"}]`)
	wantAct(t, exit, stdout, 0, diffOK(id, okSteps("click"), site.URL+"/ready/long-poll", `[]`))
}

func TestActThatEndsOnAnEmptyPageIsNotOK(t *testing.T) {
	blank := site.URL + "/ready/blank"
	id := openSession(t)
	exit, stdout := act(t, id, "["+gotoStep("/ready/blank")+"]", "--timeout", "2")
	wantAct(t, exit, stdout, 1, fmt.Sprintf(`{"v":1,"status":"failed","reason":"empty_page","message":"the document has no content","session":%q,"change":"outline","steps":%s,"notes":[],"truncated":false,"page":{"url":%q,"outline":[]}}`,
		id, okSteps("goto"), blank))

	// A click that ran must not read as "nothing happened": the act is partial.
	id = enter(t, "/ready/to-blank")
	exit, stdout = act(t, id, `[{"click":"Go"}]`, "--timeout", "4")
	wantAct(t, exit, stdout, 8, fmt.Sprintf(`{"v":1,"status":"partial","reason":"empty_page","message":"the document has no content","session":%q,"change":"outline","steps":%s,"notes":[],"truncated":false,"page":{"url":%q,"outline":[]}}`,
		id, okSteps("click"), blank))
}

func TestReadTimeoutFlagIsValidated(t *testing.T) {
	tests := []struct{ value, message string }{
		{"0", "timeout must be a positive number of seconds"},
		{"301", "timeout must be between 1 ms and 5m0s"},
	}
	for _, tt := range tests {
		exit, stdout, _ := readOutline(t, site.URL+"/shop.html", "--timeout", tt.value)
		want := fmt.Sprintf(`{"v":1,"status":"invalid_input","reason":"bad_timeout","message":%q}`+"\n", tt.message)
		if exit != 2 || stdout != want {
			t.Fatalf("%s: exit=%d stdout=%s want=%s", tt.value, exit, stdout, want)
		}
	}
}
