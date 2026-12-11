package main

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/go-rod/rod/lib/launcher"

	"github.com/juandarn/tokk/internal/protocol"
)

// rawRequest sends one line to the daemon socket and decodes the answer.
func rawRequest(t *testing.T, sock, line string) protocol.Response {
	t.Helper()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
	var resp protocol.Response
	if err := protocol.Decode(bufio.NewReader(c), &resp); err != nil {
		t.Fatalf("decode answer to %s: %v", line, err)
	}
	return resp
}

// TestEveryNonOKResponseCarriesADocumentedReason walks the error paths of the
// client and of a real daemon, and checks that each answer has a reason from
// the documented set and a message, and that the design document lists the set.
func TestEveryNonOKResponseCarriesADocumentedReason(t *testing.T) {
	seen := map[string]bool{}
	check := func(name, status, reason, message string, exit int) {
		t.Helper()
		if status == protocol.StatusOK {
			t.Errorf("%s: status is ok, want an error path", name)
			return
		}
		if reason == "" || !protocol.IsReason(reason) {
			t.Errorf("%s: reason %q is not in the documented set", name, reason)
		}
		if message == "" {
			t.Errorf("%s: empty message", name)
		}
		if exit != protocol.ExitCode(status) {
			t.Errorf("%s: exit %d does not match status %q", name, exit, status)
		}
		seen[reason] = true
	}

	// Client paths: the real binary, no daemon needed for most of them.
	dead := shortSock(t)
	bad := func(extraEnv string) func(sock string, args ...string) (int, string) {
		return func(sock string, args ...string) (int, string) {
			cmd := exec.Command(binary, args...)
			cmd.Env = append(os.Environ(), "TOKK_ADDR="+sock, "TOKK_NO_AUTOSTART=1")
			if extraEnv != "" {
				cmd.Env = append(cmd.Env, extraEnv)
			}
			out, err := cmd.Output()
			exit := 0
			if ee, ok := err.(*exec.ExitError); ok {
				exit = ee.ExitCode()
			}
			return exit, string(out)
		}
	}
	clientCases := []struct {
		name string
		env  string
		sock string
		args []string
	}{
		{"no arguments", "", dead, nil},
		{"unknown subcommand", "", dead, []string{"dance"}},
		{"daemon without run", "", dead, []string{"daemon"}},
		{"unknown flag", "", dead, []string{"read", "--bogus", "https://a.com"}},
		{"flag without value", "", dead, []string{"read", "https://a.com", "--mode"}},
		{"flag with a bad value", "", dead, []string{"read", "--page", "abc", "https://a.com"}},
		{"no url", "", dead, []string{"read"}},
		{"two urls", "", dead, []string{"read", "https://a.com", "https://b.com"}},
		{"unsupported mode", "", dead, []string{"read", "--mode", "actions", "https://a.com"}},
		{"unsupported format flag", "", dead, []string{"read", "--format", "xml", "https://a.com"}},
		{"unsupported format env", "TOKK_FORMAT=xml", dead, []string{"read", "https://a.com"}},
		{"page zero", "", dead, []string{"read", "--page", "0", "https://a.com"}},
		{"daemon not running", "", dead, []string{"read", "https://a.com"}},
		{"bad address", "", "tcp://127.0.0.1:1", []string{"read", "https://a.com"}},
		{"daemon hangs up", "", fakeDaemon(t, ""), []string{"read", "https://a.com"}},
		{"daemon sends garbage", "", fakeDaemon(t, "not json\n"), []string{"read", "https://a.com"}},
		{"daemon speaks v2", "", fakeDaemon(t, `{"v":2,"status":"ok"}`+"\n"), []string{"read", "https://a.com"}},
		{"daemon answers a status without a reason", "", fakeDaemon(t, `{"v":1,"status":"failed"}`+"\n"), []string{"read", "https://a.com"}},
	}
	for _, tc := range clientCases {
		exit, stdout := bad(tc.env)(tc.sock, tc.args...)
		var resp protocol.Response
		if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
			t.Errorf("%s: stdout is not one JSON document: %q", tc.name, stdout)
			continue
		}
		check(tc.name, resp.Status, resp.Reason, resp.Message, exit)
	}

	// Auto-start and stop paths: the real binary with a runtime dir of its own.
	{
		run := func(t *testing.T, r runDir, env []string, args ...string) (int, protocol.Response) {
			exit, stdout, _ := r.tokk(t, env, args...)
			return exit, decode(t, stdout)
		}
		r := newRunDir(t)
		os.Mkdir(r.dir, 0o700)
		os.WriteFile(r.sock, []byte("not a socket"), 0o600) // the daemon cannot start over it
		exit, resp := run(t, r, nil, "read", "https://a.com")
		check("autostart: daemon cannot start", resp.Status, resp.Reason, resp.Message, exit)

		r = newRunDir(t)
		exit, resp = run(t, r, []string{"TOKK_AUTOSTART_TIMEOUT=1ns"}, "read", "https://a.com")
		check("autostart: readiness timeout", resp.Status, resp.Reason, resp.Message, exit)

		r = newRunDir(t)
		exit, resp = run(t, r, nil, "daemon", "stop")
		check("stop: nothing running", resp.Status, resp.Reason, resp.Message, exit)

		r = newRunDir(t)
		os.Mkdir(r.dir, 0o700)
		sleeper := exec.Command("sleep", "60")
		if err := sleeper.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { sleeper.Process.Kill(); sleeper.Wait() }()
		held, err := os.OpenFile(r.pidFile(), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		held.WriteString(strconv.Itoa(sleeper.Process.Pid) + "\n")
		exit, resp = run(t, r, []string{"TOKK_STOP_TIMEOUT=300ms"}, "daemon", "stop")
		check("stop: daemon will not release the lock", resp.Status, resp.Reason, resp.Message, exit)
	}

	// Daemon paths: a real daemon and a real browser.
	if _, ok := launcher.LookPath(); ok {
		sock := shortSock(t)
		startDaemon(t, sock)
		site := httptest.NewServer(http.NotFoundHandler())
		defer site.Close()
		tlsSite := httptest.NewTLSServer(http.NotFoundHandler())
		defer tlsSite.Close()
		closed, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		refused := "http://" + closed.Addr().String() + "/"
		closed.Close()

		raw := []struct{ name, line string }{
			{"unknown command", `{"v":1,"cmd":"dance"}`},
			{"unsupported mode", `{"v":1,"cmd":"read","mode":"actions","url":"https://a.com"}`},
			{"missing url", `{"v":1,"cmd":"read","mode":"outline"}`},
			{"relative url", `{"v":1,"cmd":"read","mode":"outline","url":"/x"}`},
			{"file url", `{"v":1,"cmd":"read","mode":"outline","url":"file:///etc/passwd"}`},
			{"malformed json", `{nope`},
			{"version 2", `{"v":2,"cmd":"read"}`},
			{"page out of range", `{"v":1,"cmd":"read","mode":"outline","url":"` + site.URL + `","page":99}`},
			{"http 404", `{"v":1,"cmd":"read","mode":"outline","url":"` + site.URL + `/missing"}`},
			{"dns", `{"v":1,"cmd":"read","mode":"outline","url":"http://tokk-nx.invalid/"}`},
			{"connection refused", `{"v":1,"cmd":"read","mode":"outline","url":"` + refused + `"}`},
			{"untrusted tls", `{"v":1,"cmd":"read","mode":"outline","url":"` + tlsSite.URL + `"}`},
		}
		for _, r := range raw {
			resp := rawRequest(t, sock, r.line)
			exit := protocol.ExitCode(resp.Status)
			check(r.name, resp.Status, resp.Reason, resp.Message, exit)
		}
	}

	// Reasons that need a setup this test cannot make deterministic have their
	// own tests next to the code that produces them.
	elsewhere := map[string]string{
		"timeout":                 "internal/daemon TestReadOutlineTimesOutWithReasonTimeout",
		"response_too_large":      "internal/daemon TestServeFailsClearlyWhenTheResponseWouldExceedTheMessageLimit",
		"outline_failed":          "internal/daemon TestServeReportsAnUnclassifiedReaderFailureAsFailedOutlineFailed",
		"empty_message":           "internal/daemon TestServeAnswersAPeerThatClosesWithoutSendingAnything",
		"browser_relaunch_failed": "internal/daemon TestDaemonErrorWhenTheBrowserCannotBeRelaunched",
		"network_error":           "defensive default for an unclassified Chromium net error",
		"browser_unavailable":     "defensive: Chromium refused a context or page, or the daemon is shutting down",
	}
	if _, ok := launcher.LookPath(); ok {
		for _, code := range protocol.Reasons {
			if _, other := elsewhere[code]; !seen[code] && !other {
				t.Errorf("reason %q is in protocol.Reasons but no error path in this test or in the elsewhere list produces it", code)
			}
		}
	}

	design, err := os.ReadFile("../../docs/design.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range protocol.Reasons {
		if !strings.Contains(string(design), "`"+code+"`") {
			t.Errorf("reason %q is not documented in docs/design.md", code)
		}
	}
}
