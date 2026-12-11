package daemon_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juandarn/tokk/internal/client"
	"github.com/juandarn/tokk/internal/protocol"
)

// tokkOn runs the real client against the daemon listening on sock.
func tokkOn(t *testing.T, sock string, args ...string) (exit int, stdout, stderr string) {
	t.Helper()
	if sock == "" {
		t.Skip("no Chrome/Chromium found")
	}
	var out, errb bytes.Buffer
	env := func(k string) string {
		if k == "TOKK_ADDR" {
			return sock
		}
		return ""
	}
	exit = client.Run(args, env, &out, &errb)
	return exit, out.String(), errb.String()
}

// drain empties a signal channel left over from an earlier test.
func drain(ch chan struct{}) {
	select {
	case <-ch:
	default:
	}
}

// sockAddrFor returns a fresh socket path short enough for macOS.
func sockAddrFor(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "tokk.sock")
}

func tokk(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	return tokkOn(t, sockAddr, args...)
}

// openSession opens a session on the shared daemon and closes it with the test.
func openSession(t *testing.T) string {
	t.Helper()
	return openSessionOn(t, sockAddr)
}

func openSessionOn(t *testing.T, sock string) string {
	t.Helper()
	exit, stdout, stderr := tokkOn(t, sock, "session", "open")
	var resp protocol.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil || exit != 0 || resp.Session == "" {
		t.Fatalf("session open: exit=%d stdout=%q stderr=%q err=%v", exit, stdout, stderr, err)
	}
	t.Cleanup(func() { tokkOn(t, sock, "session", "close", resp.Session) })
	return resp.Session
}

// act runs `tokk act -s id steps`.
func act(t *testing.T, id, steps string, extra ...string) (exit int, stdout string) {
	t.Helper()
	args := append([]string{"act", "-s", id}, extra...)
	exit, stdout, _ = tokk(t, append(args, steps)...)
	return exit, stdout
}

// wantAct checks the exit code and the exact stdout of an act.
func wantAct(t *testing.T, exit int, stdout string, wantExit int, want string) {
	t.Helper()
	if exit != wantExit || stdout != want+"\n" {
		t.Fatalf("exit=%d (want %d)\n stdout=%s\nwant   =%s", exit, wantExit, strings.TrimSpace(stdout), want)
	}
}

func gotoStep(path string) string { return fmt.Sprintf(`{"goto":%q}`, site.URL+path) }

// enter runs a goto in a fresh session and returns the session id.
func enter(t *testing.T, path string) string {
	t.Helper()
	id := openSession(t)
	exit, stdout := act(t, id, "["+gotoStep(path)+"]")
	if exit != 0 {
		t.Fatalf("goto %s: exit=%d %s", path, exit, stdout)
	}
	return id
}

// fields decodes stdout into the generic shape so a test can look at one field.
func fields(t *testing.T, stdout string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(stdout), &m); err != nil {
		t.Fatalf("stdout is not one JSON document: %q", stdout)
	}
	return m
}

// okSteps is the steps array of an act whose steps all succeeded.
func okSteps(kinds ...string) string {
	parts := make([]string, len(kinds))
	for i, k := range kinds {
		parts[i] = fmt.Sprintf(`{"i":%d,"step":%q,"status":"ok"}`, i, k)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// diffOK is the exact JSON of an act that stayed on the page.
func diffOK(id, steps, url, diff string) string {
	return fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"change":"diff","steps":%s,"notes":[],"truncated":false,"page":{"url":%q,"diff":%s}}`, id, steps, url, diff)
}
