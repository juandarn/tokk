package daemon_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juandarn/tokk/internal/daemon"
	"github.com/juandarn/tokk/internal/protocol"
	"github.com/juandarn/tokk/internal/socket"
)

var sessionIDShape = regexp.MustCompile(`^s_[0-9a-f]{8}$`)

func TestSessionOpenCloseListExactJSON(t *testing.T) {
	exit, stdout, stderr := tokk(t, "session", "open")
	m := fields(t, stdout)
	id, _ := m["session"].(string)
	if exit != 0 || stderr != "" || !sessionIDShape.MatchString(id) {
		t.Fatalf("open: exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
	}
	if want := fmt.Sprintf(`{"v":1,"status":"ok","session":%q}`, id) + "\n"; stdout != want {
		t.Fatalf("open stdout = %q, want %q", stdout, want)
	}

	exit, stdout, _ = tokk(t, "session", "list")
	var list protocol.Response
	if err := json.Unmarshal([]byte(stdout), &list); err != nil || exit != 0 {
		t.Fatalf("list: exit=%d stdout=%q", exit, stdout)
	}
	var found *protocol.SessionInfo
	for i := range list.Sessions {
		if list.Sessions[i].Session == id {
			found = &list.Sessions[i]
		}
	}
	if found == nil || found.URL != "about:blank" {
		t.Fatalf("list does not show the new session at about:blank: %s", stdout)
	}

	exit, stdout, _ = tokk(t, "session", "close", id)
	if want := fmt.Sprintf(`{"v":1,"status":"ok","session":%q}`, id) + "\n"; exit != 0 || stdout != want {
		t.Fatalf("close: exit=%d stdout=%q want %q", exit, stdout, want)
	}
	_, stdout, _ = tokk(t, "session", "list")
	if strings.Contains(stdout, id) {
		t.Fatalf("closed session still listed: %s", stdout)
	}

	exit, stdout, _ = tokk(t, "session", "close", id)
	want := fmt.Sprintf(`{"v":1,"status":"session_error","reason":"session_not_found","message":"session %s does not exist or is closed","session":%q}`, id, id) + "\n"
	if exit != 5 || stdout != want {
		t.Fatalf("closing twice: exit=%d\n stdout=%q\nwant   =%q", exit, stdout, want)
	}
}

func TestSessionCommandsRejectBadUsage(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"close without an id", []string{"session", "close"}, `{"v":1,"status":"invalid_input","reason":"missing_session","message":"session close needs a session id"}`},
		{"no operation", []string{"session"}, `{"v":1,"status":"invalid_input","reason":"missing_subcommand","message":"missing subcommand; valid: open, close, list"}`},
		{"unknown operation", []string{"session", "dance"}, `{"v":1,"status":"invalid_input","reason":"unknown_subcommand","message":"unknown subcommand \"dance\"; valid: open, close, list"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exit, stdout, _ := tokk(t, tt.args...)
			if exit != 2 || stdout != tt.want+"\n" {
				t.Fatalf("exit=%d\n stdout=%q\nwant   =%q", exit, stdout, tt.want)
			}
		})
	}
}

// snippetSteps builds a goto to a page that prints document.cookie into a
// heading and then sets a cookie, so a second load shows what persisted.
func cookiePage() string {
	return snippetURL(`<h1 id="c"></h1><script>document.getElementById('c').textContent = document.cookie || 'none'; document.cookie = 'session=secret; path=/'</script>`)
}

func TestSessionsKeepCookiesAndAreIsolatedFromEachOther(t *testing.T) {
	a, b := openSession(t), openSession(t)
	step := fmt.Sprintf(`[{"goto":%q}]`, cookiePage())
	heading := func(id string) string {
		t.Helper()
		_, stdout := act(t, id, step)
		var r protocol.Response
		if err := json.Unmarshal([]byte(stdout), &r); err != nil || r.State == nil || len(r.State.Outline) != 1 {
			t.Fatalf("act on %s: %s", id, stdout)
		}
		return r.State.Outline[0].Name
	}
	if got := heading(a); got != "none" {
		t.Fatalf("first load in A = %q, want none", got)
	}
	if got := heading(a); got != "session=secret" {
		t.Fatalf("second load in A = %q, want the cookie to persist", got)
	}
	if got := heading(b); got != "none" {
		t.Fatalf("first load in B = %q: the sessions share cookies", got)
	}
	// A throwaway read never sees a session's cookies either.
	if _, stdout, _ := readOutline(t, cookiePage()); !strings.Contains(stdout, `"name":"none"`) {
		t.Fatalf("throwaway read saw a session cookie: %s", stdout)
	}
}

func TestReadInASessionShowsTheCurrentPageAndAcceptsAURL(t *testing.T) {
	id := enter(t, "/form.html")
	exit, stdout, _ := tokk(t, "read", "-s", id, "--mode", "outline")
	if exit != 0 || !strings.HasPrefix(stdout, fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"url":%q,"outline":[{"role":"main"},{"role":"heading","name":"Booking","level":1}`, id, site.URL+"/form.html")) {
		t.Fatalf("read -s: exit=%d %s", exit, stdout)
	}
	exit, stdout, _ = tokk(t, "read", "--session", id, "--mode", "outline", site.URL+"/overlay.html")
	if exit != 0 || !strings.Contains(stdout, `"url":"`+site.URL+`/overlay.html"`) || !strings.Contains(stdout, `{"role":"button","name":"Behind"}`) {
		t.Fatalf("read -s with a URL: exit=%d %s", exit, stdout)
	}
	// The session now sits on that page.
	_, stdout, _ = tokk(t, "session", "list")
	if !strings.Contains(stdout, `"url":"`+site.URL+`/overlay.html"`) {
		t.Fatalf("list does not show the current URL: %s", stdout)
	}
}

func TestReadAndActOnAnUnknownSessionAreSessionErrors(t *testing.T) {
	for _, args := range [][]string{
		{"read", "-s", "s_deadbeef", "--mode", "outline"},
		{"act", "-s", "s_deadbeef", `[{"goto":"` + site.URL + `/form.html"}]`},
	} {
		exit, stdout, _ := tokk(t, args...)
		want := `{"v":1,"status":"session_error","reason":"session_not_found","message":"session s_deadbeef does not exist or is closed","session":"s_deadbeef"}` + "\n"
		if exit != 5 || stdout != want {
			t.Fatalf("%v: exit=%d stdout=%q", args, exit, stdout)
		}
	}
}

func TestActWithoutASessionOpensOneAndReturnsItsId(t *testing.T) {
	exit, stdout, _ := tokk(t, "act", `[{"goto":"`+site.URL+`/buttons.html"}]`)
	var r protocol.Response
	if err := json.Unmarshal([]byte(stdout), &r); err != nil || exit != 0 || !sessionIDShape.MatchString(r.Session) {
		t.Fatalf("exit=%d stdout=%s", exit, stdout)
	}
	t.Cleanup(func() { tokk(t, "session", "close", r.Session) })
	if r.Change != protocol.ChangeOutline || r.State.URL != site.URL+"/buttons.html" {
		t.Fatalf("unexpected result: %s", stdout)
	}
	// The session is still there for the next call.
	exit, stdout = act(t, r.Session, `[{"click":"Go to booking"}]`)
	if exit != 0 {
		t.Fatalf("second act: exit=%d %s", exit, stdout)
	}
}

// serverWithClock runs a second daemon over the shared browser, with a fake
// clock and the given options, and returns its socket and a way to advance time.
func serverWithClock(t *testing.T, opts ...daemon.Option) (sock string, advance func(time.Duration), s *daemon.Server) {
	t.Helper()
	if sockAddr == "" {
		t.Skip("no Chrome/Chromium found")
	}
	var mu sync.Mutex
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s = daemon.New(testBrowser, opts...)
	s.SetClock(func() time.Time { mu.Lock(); defer mu.Unlock(); return now })
	sock = sockAddrFor(t)
	l, err := socket.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	serveOn(t, s, l)
	return sock, func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }, s
}

// serveOn runs s on l until the test ends.
func serveOn(t *testing.T, s *daemon.Server, l net.Listener) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = s.Serve(ctx, l) }()
	t.Cleanup(func() { cancel(); <-done })
}

func TestIdleSessionsCloseAfterTheTTLAndSaySo(t *testing.T) {
	sock, advance, srv := serverWithClock(t, daemon.WithSessionTTL(10*time.Minute))
	sweep := srv.Sweep
	id := openSessionOn(t, sock)

	advance(9 * time.Minute)
	sweep()
	_, stdout, _ := tokkOn(t, sock, "session", "list")
	if want := fmt.Sprintf(`{"v":1,"status":"ok","sessions":[{"session":%q,"url":"about:blank","idle_s":540}]}`, id) + "\n"; stdout != want {
		t.Fatalf("before the TTL: %q want %q", stdout, want)
	}

	// Using the session resets its idle time.
	if exit, out, _ := tokkOn(t, sock, "read", "-s", id, "--mode", "diff"); exit != 0 {
		t.Fatalf("read: %s", out)
	}
	advance(9 * time.Minute)
	sweep()
	_, stdout, _ = tokkOn(t, sock, "session", "list")
	if !strings.Contains(stdout, id) || !strings.Contains(stdout, `"idle_s":540`) {
		t.Fatalf("a used session must survive: %s", stdout)
	}

	advance(2 * time.Minute) // 11 minutes idle
	sweep()
	_, stdout, _ = tokkOn(t, sock, "session", "list")
	if stdout != `{"v":1,"status":"ok","sessions":[]}`+"\n" {
		t.Fatalf("after the TTL: %q", stdout)
	}
	exit, stdout, _ := tokkOn(t, sock, "read", "-s", id, "--mode", "outline")
	want := fmt.Sprintf(`{"v":1,"status":"session_error","reason":"session_expired","message":"session %s was closed after 10m0s idle","session":%q}`, id, id) + "\n"
	if exit != 5 || stdout != want {
		t.Fatalf("expired: exit=%d\n stdout=%q\nwant   =%q", exit, stdout, want)
	}
}

func TestAnExpiredSessionIsRefusedEvenBeforeTheSweepRuns(t *testing.T) {
	sock, advance, _ := serverWithClock(t, daemon.WithSessionTTL(time.Minute))
	id := openSessionOn(t, sock)
	advance(59 * time.Second)
	if exit, stdout, _ := tokkOn(t, sock, "read", "-s", id, "--mode", "diff"); exit != 0 {
		t.Fatalf("one second inside the TTL the session must work: exit=%d %s", exit, stdout)
	}
	advance(time.Minute) // the read reset the clock: exactly the TTL idle
	exit, stdout, _ := tokkOn(t, sock, "act", "-s", id, `[{"goto":"`+site.URL+`/form.html"}]`)
	if exit != 5 || !strings.Contains(stdout, `"reason":"session_expired"`) {
		t.Fatalf("exit=%d %s", exit, stdout)
	}
}

func TestSessionCap(t *testing.T) {
	sock, _, _ := serverWithClock(t, daemon.WithMaxSessions(2))
	a := openSessionOn(t, sock)
	openSessionOn(t, sock)
	exit, stdout, _ := tokkOn(t, sock, "session", "open")
	want := `{"v":1,"status":"session_error","reason":"session_limit","message":"2 sessions are open, the limit; close one first"}` + "\n"
	if exit != 5 || stdout != want {
		t.Fatalf("exit=%d\n stdout=%q\nwant   =%q", exit, stdout, want)
	}
	tokkOn(t, sock, "session", "close", a)
	if exit, stdout, _ := tokkOn(t, sock, "session", "open"); exit != 0 {
		t.Fatalf("a freed slot must be reusable: %s", stdout)
	}
}

func TestSecondActOnABusySessionIsBusy(t *testing.T) {
	id := openSession(t)
	drain(hangEntered)
	first := make(chan string, 1)
	go func() {
		_, stdout := act(t, id, fmt.Sprintf(`[{"goto":%q}]`, site.URL+"/hang"), "--timeout", "20")
		first <- stdout
	}()
	<-hangEntered // the first act is now inside the page load

	want := fmt.Sprintf(`{"v":1,"status":"busy","reason":"session_busy","message":"session %s already has an act or read in progress","session":%q}`, id, id) + "\n"
	for _, args := range [][]string{
		{"act", "-s", id, `[{"goto":"` + site.URL + `/form.html"}]`},
		{"read", "-s", id},
	} {
		exit, stdout, _ := tokk(t, args...)
		if exit != 9 || stdout != want {
			t.Fatalf("%v: exit=%d\n stdout=%q\nwant   =%q", args[:1], exit, stdout, want)
		}
	}
	// A different session is not blocked.
	other := enter(t, "/form.html")
	if exit, stdout := act(t, other, `[{"click":"Subscribe"}]`); exit != 0 {
		t.Fatalf("another session must not be busy: %s", stdout)
	}
	// Closing the busy session ends the hung navigation.
	tokk(t, "session", "close", id)
	select {
	case <-first:
	case <-time.After(30 * time.Second):
		t.Fatal("the first act never returned after its session closed")
	}
}

func TestEveryOperationCountsAgainstMaxConcurrent(t *testing.T) {
	sock, _, srv := serverWithClock(t, daemon.WithMaxConcurrent(1))
	id := openSessionOn(t, sock)
	other := openSessionOn(t, sock)
	queued := make(chan struct{}, 1)
	srv.SetOnQueue(func() { queued <- struct{}{} })
	drain(hangEntered)
	hung := make(chan struct{})
	go func() {
		defer close(hung)
		tokkOn(t, sock, "act", "-s", id, "--timeout", "20", fmt.Sprintf(`[{"goto":%q}]`, site.URL+"/hang"))
	}()
	<-hangEntered
	second := make(chan string, 1)
	go func() {
		_, stdout, _ := tokkOn(t, sock, "act", "-s", other, fmt.Sprintf(`[{"goto":%q}]`, site.URL+"/form.html"))
		second <- stdout
	}()
	<-queued // the second act is waiting for the only slot
	select {
	case out := <-second:
		t.Fatalf("a second operation ran with max_concurrent=1: %s", out)
	default:
	}
	tokkOn(t, sock, "session", "close", id)
	<-hung
	select {
	case out := <-second:
		if !strings.Contains(out, `"status":"ok"`) {
			t.Fatalf("queued act failed: %s", out)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("queued act never ran after the slot freed")
	}
}
