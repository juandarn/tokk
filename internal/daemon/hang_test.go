package daemon_test

import (
	"fmt"
	"testing"
	"time"
)

// killedMidLoad kills the browser while run is inside a /hang load; the
// deadline is far under the request budget, so a hang fails the test.
func killedMidLoad(t *testing.T, run func() (int, string)) (int, string) {
	t.Helper()
	drain(hangEntered)
	type reply struct {
		exit   int
		stdout string
	}
	done := make(chan reply, 1)
	go func() {
		exit, stdout := run()
		done <- reply{exit, stdout}
	}()
	<-hangEntered
	kill(t, testBrowser.PID())
	select {
	case r := <-done:
		return r.exit, r.stdout
	case <-time.After(20 * time.Second):
		t.Fatal("the request was still blocked 20s after the browser died; its budget was 60s")
		return 0, ""
	}
}

func wantSessionLost(t *testing.T, exit int, stdout string) {
	t.Helper()
	if r := result(t, stdout); exit != 5 || r.Status != "session_error" || r.Reason != "session_lost" {
		t.Fatalf("exit=%d, want session_error/session_lost: %s", exit, stdout)
	}
}

func TestBrowserKilledInsideAClickedNavigationEndsTheActPromptly(t *testing.T) {
	page := snippetURL(fmt.Sprintf(`<button onclick="location.href='%s'">Go slow</button>`, site.URL+"/hang"))
	id := openSession(t)
	act(t, id, fmt.Sprintf(`[{"goto":%q}]`, page))
	exit, stdout := killedMidLoad(t, func() (int, string) {
		return act(t, id, `[{"click":"Go slow"}]`, "--timeout", "60")
	})
	wantSessionLost(t, exit, stdout)
}

func TestBrowserKilledInsideAPageLoadEndsASessionReadPromptly(t *testing.T) {
	id := enter(t, "/form.html")
	exit, stdout := killedMidLoad(t, func() (int, string) {
		exit, stdout, _ := tokk(t, "read", "--session", id, site.URL+"/hang")
		return exit, stdout
	})
	wantSessionLost(t, exit, stdout)
}
