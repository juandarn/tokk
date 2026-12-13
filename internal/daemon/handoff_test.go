package daemon_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/go-rod/rod"
)

// handoffRoutes serves a page behind a captcha form: a click in the form sets
// the cookie that opens the page.
func handoffRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/vault", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if c, err := r.Cookie("pass"); err == nil && c.Value == "1" {
			fmt.Fprint(w, "<!doctype html><h1>Members area</h1><button>Open</button>")
			return
		}
		fmt.Fprint(w, `<!doctype html><h1>Prove it</h1><form method="post" action="/vault/solve"><div class="cf-turnstile"></div><button>I am human</button></form>`)
	})
	mux.HandleFunc("/vault/solve", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "pass", Value: "1", Path: "/"})
		http.Redirect(w, r, "/vault", http.StatusSeeOther)
	})
}

func handoffJSON(id, state, url, message string) string {
	return fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"handoff":%q,"url":%q,"message":%q}`+"\n", id, state, url, message)
}

func handoffOpenMessage(id string) string {
	return "A visible Chrome window is open at the session's URL. The owner solves the wall there, then you run `tokk handoff done -s " + id + "`. " +
		"Until then read and act on this session return busy with reason handoff."
}

const handoffDoneMessage = "The window is closed and its cookies are in the session, which loaded the window's final URL. " +
	"Refs from before are stale: read the session again."

// humanWindow runs the hand-off windows of the test as headless Chrome and
// returns the channel their pages arrive on, so the test can play the owner.
func humanWindow(t *testing.T) <-chan *rod.Page {
	t.Helper()
	if testBrowser == nil {
		t.Skip("no Chrome/Chromium found")
	}
	pages := make(chan *rod.Page, 4)
	testBrowser.HandoffForTest(func(p *rod.Page) { pages <- p })
	t.Cleanup(func() { testBrowser.HandoffForTest(nil) })
	return pages
}

func TestHandoffLetsTheOwnerSolveACaptchaAndTheSessionContinues(t *testing.T) {
	pages := humanWindow(t)
	id := openSession(t)
	exit, stdout := act(t, id, "["+gotoStep("/vault")+"]")
	if r := result(t, stdout); exit != 1 || r.Reason != "wall" || r.Kind != "captcha" {
		t.Fatalf("before the hand-off: exit=%d %s", exit, stdout)
	}

	exit, stdout, stderr := tokk(t, "handoff", "-s", id)
	if want := handoffJSON(id, "open", site.URL+"/vault", handoffOpenMessage(id)); exit != 0 || stdout != want || stderr != "" {
		t.Fatalf("open: exit=%d\n stdout=%s\nwant   =%s\n stderr=%q", exit, stdout, want, stderr)
	}

	busy := "session " + id + " is in a hand-off: the owner is working in the visible window. Wait for `tokk handoff done -s " + id + "`."
	for name, args := range map[string][]string{
		"read": {"read", "-s", id, "--mode", "outline"},
		"act":  {"act", "-s", id, `[{"wait":"Members area"}]`},
	} {
		exit, stdout, _ := tokk(t, args...)
		if r := result(t, stdout); exit != 9 || r.Status != "busy" || r.Reason != "handoff" || r.Message != busy || r.Session != id {
			t.Fatalf("%s during the hand-off: exit=%d %s", name, exit, stdout)
		}
	}

	// The owner presses the button in the visible window.
	var p *rod.Page
	select {
	case p = <-pages:
	case <-time.After(10 * time.Second):
		t.Fatal("the hand-off window never opened")
	}
	wait := p.MustWaitNavigation()
	p.MustElement("button").MustClick()
	wait()
	p.MustWaitStable()

	exit, stdout, stderr = tokk(t, "handoff", "done", "-s", id)
	if want := handoffJSON(id, "done", site.URL+"/vault", handoffDoneMessage); exit != 0 || stdout != want || stderr != "" {
		t.Fatalf("done: exit=%d\n stdout=%s\nwant   =%s\n stderr=%q", exit, stdout, want, stderr)
	}
	exit, stdout, _ = tokk(t, "read", "-s", id, "--mode", "outline")
	want := fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"url":%q,"outline":[{"role":"heading","name":"Members area","level":1},{"role":"button","name":"Open"}],"tokens":%d}`+"\n",
		id, site.URL+"/vault", len(`[{"role":"heading","name":"Members area","level":1},{"role":"button","name":"Open"}]`)/4)
	if exit != 0 || stdout != want {
		t.Fatalf("after the hand-off: exit=%d\n stdout=%s\nwant   =%s", exit, stdout, want)
	}
}

func TestHandoffDoneWithTheWallStillUpReportsTheWall(t *testing.T) {
	humanWindow(t)
	id := openSession(t)
	act(t, id, "["+gotoStep("/vault")+"]")
	if exit, stdout, _ := tokk(t, "handoff", "-s", id); exit != 0 {
		t.Fatalf("open: %s", stdout)
	}
	exit, stdout, _ := tokk(t, "handoff", "done", "-s", id)
	if r := result(t, stdout); exit != 1 || r.Reason != "wall" || r.Kind != "captcha" || r.URL != site.URL+"/vault" {
		t.Fatalf("done without solving: exit=%d %s", exit, stdout)
	}
	// The hand-off is over either way.
	exit, stdout, _ = tokk(t, "handoff", "done", "-s", id)
	if r := result(t, stdout); exit != 2 || r.Reason != "no_handoff" {
		t.Fatalf("second done: exit=%d %s", exit, stdout)
	}
}

func TestHandoffCancelLeavesTheSessionAsItWas(t *testing.T) {
	humanWindow(t)
	id := openSession(t)
	act(t, id, "["+gotoStep("/vault")+"]")
	tokk(t, "handoff", "-s", id)
	exit, stdout, _ := tokk(t, "handoff", "cancel", "-s", id)
	want := handoffJSON(id, "cancelled", site.URL+"/vault", "The window is closed and the session is unchanged.")
	if exit != 0 || stdout != want {
		t.Fatalf("cancel: exit=%d\n stdout=%s\nwant   =%s", exit, stdout, want)
	}
	exit, stdout, _ = tokk(t, "read", "-s", id, "--mode", "outline")
	if r := result(t, stdout); exit != 0 || len(r.Outline) == 0 || r.Outline[0].Name != "Prove it" {
		t.Fatalf("read after cancel: exit=%d %s", exit, stdout)
	}
}

func TestHandoffClosingTheSessionClosesTheWindowAndBadCallsAreRefused(t *testing.T) {
	pages := humanWindow(t)
	id := openSession(t)
	act(t, id, "["+gotoStep("/vault")+"]")
	tokk(t, "handoff", "-s", id)
	p := <-pages
	if exit, stdout, _ := tokk(t, "handoff", "-s", id); exit != 9 || result(t, stdout).Reason != "handoff" {
		t.Fatalf("second open: exit=%d %s", exit, stdout)
	}
	if exit, stdout, _ := tokk(t, "session", "close", id); exit != 0 {
		t.Fatalf("close: exit=%d %s", exit, stdout)
	}
	select {
	case <-p.GetContext().Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the hand-off window outlived its session")
	}
	for name, tc := range map[string]struct {
		args   []string
		exit   int
		reason string
	}{
		"unknown session":   {[]string{"handoff", "-s", "s_deadbeef"}, 5, "session_not_found"},
		"no session":        {[]string{"handoff"}, 2, "missing_session"},
		"unknown operation": {[]string{"handoff", "dance", "-s", id}, 2, "unknown_subcommand"},
		"done without open": {[]string{"handoff", "done", "-s", openSession(t)}, 2, "no_handoff"},
	} {
		exit, stdout, _ := tokk(t, tc.args...)
		if r := result(t, stdout); exit != tc.exit || r.Reason != tc.reason {
			t.Fatalf("%s: exit=%d %s", name, exit, stdout)
		}
	}
}
