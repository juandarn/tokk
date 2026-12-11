package daemon_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/launcher"

	"github.com/juandarn/tokk/internal/client"
	"github.com/juandarn/tokk/internal/daemon"
	"github.com/juandarn/tokk/internal/socket"
)

var (
	site        *httptest.Server
	sockAddr    string // empty when there is no Chrome
	testBrowser *daemon.Browser
	hang        = make(chan struct{}) // closed at exit to release /hang handlers
	hangEntered = make(chan struct{}, 1)
	onceEntered = make(chan struct{}, 1)
	onceCalls   atomic.Int32 // reset by the test that uses /once
	orderHits   atomic.Int32 // requests that reached /order
)

// TestMain starts a real Chromium behind a daemon on a temp socket, once for
// the package. Without a local Chrome the end-to-end tests are skipped.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) != "" {
		ownBrowser()
		return
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir("../../test/fixtures")))
	mux.HandleFunc("/snippet", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<!doctype html><html><body>%s</body></html>", r.URL.Query().Get("h"))
	})
	mux.HandleFunc("/status/", func(w http.ResponseWriter, r *http.Request) {
		code, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/status/"))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(code)
		if r.URL.Query().Get("body") != "" {
			fmt.Fprint(w, "<!doctype html><h1>Custom error page</h1>")
		}
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusFound)
	})
	mux.HandleFunc("/hang", func(w http.ResponseWriter, r *http.Request) {
		select {
		case hangEntered <- struct{}{}:
		default:
		}
		<-hang
	})
	// /once blocks the first request it gets until the browser goes away, and
	// serves every later one normally.
	mux.HandleFunc("/once", func(w http.ResponseWriter, r *http.Request) {
		if onceCalls.Add(1) == 1 {
			onceEntered <- struct{}{}
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><h1>Back</h1>")
	})
	mux.HandleFunc("/links", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><body>")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(w, `<a href="/p/%d">Link %d</a>`, i, i)
		}
		fmt.Fprint(w, "</body>")
	})
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<!doctype html><title>Results</title><h1>Results for %s</h1>", html.EscapeString(r.URL.Query().Get("q")))
	})
	// A slow answer, so a step that does not wait for it misses its effect.
	mux.HandleFunc("/slow-data", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(900 * time.Millisecond)
		fmt.Fprint(w, "data")
	})
	// /order is the irreversible endpoint: every hit is counted so tests can
	// prove a denied step never reached it.
	mux.HandleFunc("/order", func(w http.ResponseWriter, r *http.Request) {
		orderHits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><h1>Order placed</h1>")
	})
	site = httptest.NewServer(mux)

	code := 0
	if _, ok := launcher.LookPath(); !ok {
		code = m.Run()
	} else {
		dir, err := os.MkdirTemp("/tmp", "tk")
		if err != nil {
			panic(err)
		}
		sockAddr = filepath.Join(dir, "tokk.sock")
		br, err := daemon.NewBrowser()
		if err != nil {
			panic(err)
		}
		testBrowser = br
		l, err := socket.Listen(sockAddr)
		if err != nil {
			panic(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); _ = daemon.New(br, daemon.WithMaxSessions(1000)).Serve(ctx, l) }() // tests leave sessions open
		code = m.Run()
		cancel()
		<-done
		_ = br.Close()
		os.RemoveAll(dir)
	}
	close(hang)
	site.Close()
	os.Exit(code)
}

// readOutline runs the real client against the real daemon and browser.
func readOutline(t *testing.T, target string, extra ...string) (exit int, stdout, stderr string) {
	t.Helper()
	if sockAddr == "" {
		t.Skip("no Chrome/Chromium found")
	}
	var out, errb bytes.Buffer
	env := func(k string) string {
		if k == "TOKK_ADDR" {
			return sockAddr
		}
		return ""
	}
	exit = client.Run(append([]string{"read", "--mode", "outline"}, append(extra, target)...), env, &out, &errb)
	return exit, out.String(), errb.String()
}

func snippetURL(html string) string { return site.URL + "/snippet?h=" + url.QueryEscape(html) }

func TestReadOutlineShopFixtureExactOutput(t *testing.T) {
	target := site.URL + "/shop.html"
	exit, stdout, stderr := readOutline(t, target)
	want := `{"v":1,"status":"ok","url":"` + target + `","outline":[` +
		`{"role":"navigation","name":"Main"},{"role":"link","name":"Home"},{"role":"main"},` +
		`{"role":"heading","name":"Summer Sale","level":1},{"role":"searchbox","name":"Search products"},` +
		`{"role":"textbox","name":"Email address"},{"role":"button","name":"Add to cart"},{"role":"button","name":"Pay now"},` +
		`{"role":"img","name":"Product photo"},{"role":"button","name":"Shadow buy"}],"tokens":92}` + "\n"
	if exit != 0 || stdout != want || stderr != "" {
		t.Fatalf("exit=%d\n stdout=%s\nwant   =%s\n stderr=%q", exit, stdout, want, stderr)
	}
}

func TestReadOutlineEmptyPageIsAnEmptyArray(t *testing.T) {
	target := snippetURL("")
	exit, stdout, stderr := readOutline(t, target)
	want := `{"v":1,"status":"ok","url":"` + target + `","outline":[],"tokens":0}` + "\n"
	if exit != 0 || stdout != want || stderr != "" {
		t.Fatalf("exit=%d stdout=%s want=%s stderr=%q", exit, stdout, want, stderr)
	}
}

func TestReadOutlineNamesIconLinksAndCountsTheDroppedOnes(t *testing.T) {
	target := snippetURL(`<a href="https://news.ycombinator.com/"><img src="data:image/gif;base64,R0lGODlhAQABAAAAACw="></a>` +
		`<a href="javascript:void(0)"></a><button></button><a href="https://a.test/x">Go</a>`)
	exit, stdout, stderr := readOutline(t, target)
	want := `{"v":1,"status":"ok","url":"` + target + `","outline":[{"role":"link","name":"news.ycombinator.com/"},{"role":"link","name":"Go"}],"tokens":19,"unnamed":2}` + "\n"
	if exit != 0 || stdout != want || stderr != "" {
		t.Fatalf("exit=%d\n stdout=%s\nwant   =%s\n stderr=%q", exit, stdout, want, stderr)
	}
}

func TestReadOutlineDoesNotShareCookiesBetweenRequests(t *testing.T) {
	// The page prints document.cookie into a heading, then sets a cookie. A
	// second read must still see none: each request has its own context.
	page := snippetURL(`<h1 id="c"></h1><script>document.getElementById('c').textContent = document.cookie || 'none'; document.cookie = 'session=secret; path=/'</script>`)
	for i := 1; i <= 2; i++ {
		_, stdout, _ := readOutline(t, page)
		if !strings.Contains(stdout, `"outline":[{"role":"heading","name":"none","level":1}]`) {
			t.Fatalf("read %d leaked state: %s", i, stdout)
		}
	}
}

func closedPortURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u := "http://" + l.Addr().String() + "/"
	l.Close() // nothing listens there now: connection refused
	return u
}

func failedJSON(reason, message, url string) string {
	return fmt.Sprintf(`{"v":1,"status":"failed","reason":%q,"message":%q,"url":%q}`+"\n", reason, message, url)
}

func TestReadOutlineNavigationFailuresAreFailedWithAReason(t *testing.T) {
	tlsSite := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tlsSite.Close()
	closed := closedPortURL(t)
	tests := []struct {
		name       string
		target     string
		wantReason string
		wantMsg    string
		wantURL    string // final URL reported; the requested one when nothing was served
	}{
		{"404 with a body is no longer ok", site.URL + "/status/404?body=1", "http_404", "main document answered HTTP 404", site.URL + "/status/404?body=1"},
		{"500 with an empty body", site.URL + "/status/500", "http_500", "main document answered HTTP 500", site.URL + "/status/500"},
		{"redirect to a 404 reports the final url", site.URL + "/redirect?to=/status/404?body=1", "http_404", "main document answered HTTP 404", site.URL + "/status/404?body=1"},
		{"connection refused", closed, "connection_refused", "navigation failed: net::ERR_CONNECTION_REFUSED", closed},
		{"dns", "http://tokk-nx.invalid/", "dns", "navigation failed: net::ERR_NAME_NOT_RESOLVED", "http://tokk-nx.invalid/"},
		{"untrusted tls certificate", tlsSite.URL + "/", "tls", "navigation failed: net::ERR_CERT_AUTHORITY_INVALID", tlsSite.URL + "/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exit, stdout, stderr := readOutline(t, tt.target)
			if want := failedJSON(tt.wantReason, tt.wantMsg, tt.wantURL); exit != 1 || stdout != want {
				t.Fatalf("exit=%d\n stdout=%s\nwant   =%s", exit, stdout, want)
			}
			if want := "tokk: failed: " + tt.wantMsg + "\n"; stderr != want {
				t.Fatalf("stderr = %q, want %q", stderr, want)
			}
		})
	}
}

func linksJSON(from, to int) string {
	var parts []string
	for i := from; i <= to; i++ {
		parts = append(parts, fmt.Sprintf(`{"role":"link","name":"Link %d"}`, i))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestReadOutlineOf5000LinksIsCappedAtSixtyAndPageable(t *testing.T) {
	target := site.URL + "/links?n=5000"
	tests := []struct {
		name  string
		extra []string
		tail  string
		want  string // outline array
		exit  int
	}{
		{"page 1 by default", nil, `"tokens":493,"truncated":true,"page":1,"pages":84,"next_page":2`, linksJSON(1, 60), 0},
		{"page 2", []string{"--page", "2"}, `"tokens":500,"truncated":true,"page":2,"pages":84,"next_page":3`, linksJSON(61, 120), 0},
		{"last page", []string{"--page", "84"}, `"tokens":175,"truncated":false,"page":84,"pages":84`, linksJSON(4981, 5000), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exit, stdout, stderr := readOutline(t, target, tt.extra...)
			want := `{"v":1,"status":"ok","url":"` + target + `","outline":` + tt.want + `,` + tt.tail + "}\n"
			if exit != tt.exit || stdout != want || stderr != "" {
				t.Fatalf("exit=%d stdout=%.300s...\nwant   =%.300s...\n stderr=%q", exit, stdout, want, stderr)
			}
		})
	}
	exit, stdout, _ := readOutline(t, target, "--page", "85")
	if want := `{"v":1,"status":"invalid_input","reason":"bad_page","message":"page 85 is out of range; valid: 1-84"}` + "\n"; exit != 2 || stdout != want {
		t.Fatalf("exit=%d stdout=%s", exit, stdout)
	}
}

func TestReadOutlineFollowsARedirectAndReportsTheFinalURL(t *testing.T) {
	exit, stdout, stderr := readOutline(t, site.URL+"/redirect?to=/snippet?h=%253Ch1%253EHi%253C/h1%253E")
	want := `{"v":1,"status":"ok","url":"` + site.URL + `/snippet?h=%3Ch1%3EHi%3C/h1%3E","outline":[{"role":"heading","name":"Hi","level":1}],"tokens":10}` + "\n"
	if exit != 0 || stdout != want || stderr != "" {
		t.Fatalf("exit=%d\n stdout=%s\nwant   =%s\n stderr=%q", exit, stdout, want, stderr)
	}
}

func TestReadOutlineTimesOutWithReasonTimeout(t *testing.T) {
	testBrowser.SetNavTimeout(time.Second)
	t.Cleanup(func() { testBrowser.SetNavTimeout(30 * time.Second) })
	target := site.URL + "/hang"
	exit, stdout, stderr := readOutline(t, target)
	want := failedJSON("timeout", "page did not load within 1s", target)
	if exit != 1 || stdout != want || stderr != "tokk: failed: page did not load within 1s\n" {
		t.Fatalf("exit=%d\n stdout=%s\nwant   =%s\n stderr=%q", exit, stdout, want, stderr)
	}
}

func kill(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
}

func TestReadSucceedsAfterTheBrowserIsKilledBetweenReads(t *testing.T) {
	target := site.URL + "/shop.html"
	exit, before, _ := readOutline(t, target)
	if exit != 0 {
		t.Fatalf("first read exit=%d %s", exit, before)
	}
	oldPID := testBrowser.PID()
	kill(t, oldPID)

	exit, after, stderr := readOutline(t, target)
	if exit != 0 || after != before || stderr != "" {
		t.Fatalf("read after kill: exit=%d stderr=%q\n got =%s\nwant=%s", exit, stderr, after, before)
	}
	if newPID := testBrowser.PID(); newPID == oldPID {
		t.Fatalf("browser was not relaunched, pid still %d", oldPID)
	}
}

func TestReadSucceedsWhenTheBrowserDiesMidRequest(t *testing.T) {
	target := site.URL + "/once"
	onceCalls.Store(0)
	type result struct {
		exit           int
		stdout, stderr string
	}
	done := make(chan result, 1)
	go func() {
		exit, stdout, stderr := readOutline(t, target)
		done <- result{exit, stdout, stderr}
	}()
	select {
	case <-onceEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("the request never reached the page")
	}
	oldPID := testBrowser.PID()
	kill(t, oldPID)
	select {
	case r := <-done:
		want := `{"v":1,"status":"ok","url":"` + target + `","outline":[{"role":"heading","name":"Back","level":1}],"tokens":11}` + "\n"
		if r.exit != 0 || r.stdout != want || r.stderr != "" {
			t.Fatalf("exit=%d\n stdout=%s\nwant   =%s\n stderr=%q", r.exit, r.stdout, want, r.stderr)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the request did not recover from the browser dying")
	}
	if testBrowser.PID() == oldPID {
		t.Fatal("browser was not relaunched")
	}
}

func TestOutlineStopsWhenTheRequestContextIsCancelled(t *testing.T) {
	if testBrowser == nil {
		t.Skip("no Chrome/Chromium found")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct{ err error }
	done := make(chan result, 1)
	go func() {
		_, err := testBrowser.Outline(ctx, site.URL+"/hang")
		done <- result{err}
	}()
	select {
	case <-hangEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("the request never reached the page")
	}
	cancel()
	select {
	case r := <-done:
		if r.err == nil {
			t.Fatal("Outline succeeded after its context was cancelled")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Outline ignored the cancelled request context")
	}
}

func TestDaemonErrorWhenTheBrowserCannotBeRelaunched(t *testing.T) {
	if testBrowser == nil {
		t.Skip("no Chrome/Chromium found")
	}
	br, err := daemon.NewBrowser()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = br.Close() })
	dir, err := os.MkdirTemp("/tmp", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "tokk.sock")
	l, err := socket.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- daemon.New(br).Serve(context.Background(), l) }()

	br.FailRelaunch(errors.New("chrome binary vanished"))
	kill(t, br.PID())

	var out, errb bytes.Buffer
	env := func(k string) string {
		if k == "TOKK_ADDR" {
			return sock
		}
		return ""
	}
	exit := client.Run([]string{"read", site.URL + "/shop.html"}, env, &out, &errb)
	want := `{"v":1,"status":"daemon_error","reason":"browser_relaunch_failed","message":"browser died and could not be relaunched: launch browser: chrome binary vanished","url":"` + site.URL + `/shop.html"}` + "\n"
	if exit != 6 || out.String() != want {
		t.Fatalf("exit=%d\n stdout=%s\nwant   =%s", exit, out.String(), want)
	}
	select {
	case err := <-served:
		if !errors.Is(err, daemon.ErrFatal) {
			t.Fatalf("Serve returned %v, want ErrFatal so the process exits non-zero", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("daemon kept serving after an unrecoverable browser failure")
	}
}

func TestCloseStopsChromiumGracefullyAndLeavesNoProcess(t *testing.T) {
	if testBrowser == nil {
		t.Skip("no Chrome/Chromium found")
	}
	br, err := daemon.NewBrowser()
	if err != nil {
		t.Fatal(err)
	}
	pid := br.PID()
	kills := daemon.ForcedKills()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := br.Close(); err != nil {
			t.Logf("close: %v", err) // the browser may already be tearing down
		}
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second): // hang detector only
		t.Fatal("Close did not return")
	}
	if got := daemon.ForcedKills(); got != kills {
		t.Fatal("Close fell back to Kill; it must close over CDP")
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Fatalf("chromium pid %d is still alive after Close", pid)
	}
}

func TestReadOutlineRejectsNonHTTPSchemeWithoutOpeningTheBrowser(t *testing.T) {
	exit, stdout, _ := readOutline(t, "file:///etc/passwd")
	want := `{"v":1,"status":"invalid_input","reason":"unsupported_scheme","message":"url must be an absolute http or https URL"}` + "\n"
	if exit != 2 || stdout != want {
		t.Fatalf("exit=%d stdout=%s", exit, stdout)
	}
}
