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
	"strings"
	"testing"

	"github.com/go-rod/rod/lib/launcher"

	"github.com/juandarn/tokk/internal/client"
	"github.com/juandarn/tokk/internal/daemon"
	"github.com/juandarn/tokk/internal/socket"
)

var (
	site     *httptest.Server
	sockAddr string // empty when there is no Chrome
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

func TestReadOutlineUnreachableURLIsFailedExit1(t *testing.T) {
	// The design defines no dedicated status for navigation failures; the
	// generic failed (exit 1) is used, with a diagnostic naming the step.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + l.Addr().String() + "/"
	l.Close() // nothing listens there now: connection refused

	exit, stdout, stderr := readOutline(t, dead)
	if exit != 1 {
		t.Fatalf("exit = %d, want 1; stdout=%s", exit, stdout)
	}
	if !strings.HasPrefix(stdout, `{"v":1,"status":"failed","reason":"outline_failed","message":"navigate:`) || !strings.HasSuffix(stdout, "}\n") {
		t.Fatalf("stdout = %s", stdout)
	}
	if !strings.HasPrefix(stderr, "tokk: failed: navigate:") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestReadOutlineRejectsNonHTTPSchemeWithoutOpeningTheBrowser(t *testing.T) {
	exit, stdout, _ := readOutline(t, "file:///etc/passwd")
	want := `{"v":1,"status":"invalid_input","reason":"unsupported_scheme","message":"url must be an absolute http or https URL"}` + "\n"
	if exit != 2 || stdout != want {
		t.Fatalf("exit=%d stdout=%s", exit, stdout)
	}
}
