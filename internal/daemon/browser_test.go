package daemon_test

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
)

// TestMain starts a real Chromium behind a daemon on a temp socket, once for
// the package. Without a local Chrome the end-to-end tests are skipped.
func TestMain(m *testing.M) {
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
	mux.HandleFunc("/hang", func(w http.ResponseWriter, r *http.Request) { <-hang })
	mux.HandleFunc("/links", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><body>")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(w, `<a href="/p/%d">Link %d</a>`, i, i)
		}
		fmt.Fprint(w, "</body>")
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
		go func() { defer close(done); _ = daemon.New(br).Serve(ctx, l) }()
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
func readOutline(t *testing.T, target string) (exit int, stdout, stderr string) {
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
	exit = client.Run([]string{"read", "--mode", "outline", target}, env, &out, &errb)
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

func TestReadOutlineRejectsNonHTTPSchemeWithoutOpeningTheBrowser(t *testing.T) {
	exit, stdout, _ := readOutline(t, "file:///etc/passwd")
	want := `{"v":1,"status":"invalid_input","reason":"unsupported_scheme","message":"url must be an absolute http or https URL"}` + "\n"
	if exit != 2 || stdout != want {
		t.Fatalf("exit=%d stdout=%s", exit, stdout)
	}
}
