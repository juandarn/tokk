package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/launcher"

	"github.com/juandarn/tokk/internal/protocol"
)

// runDir is a fresh runtime directory that does not exist yet: the client
// must create it. Its cleanup stops any daemon by the PID in daemon.pid.
type runDir struct {
	dir, sock string
}

func newRunDir(t *testing.T) runDir {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "tk")
	if err != nil {
		t.Fatal(err)
	}
	r := runDir{dir: filepath.Join(base, "run"), sock: filepath.Join(base, "run", "tokk.sock")}
	t.Cleanup(func() {
		if pid, ok := r.pid(); ok && alive(pid) {
			syscall.Kill(pid, syscall.SIGTERM)
			waitDead(t, pid)
		}
		os.RemoveAll(base)
	})
	return r
}

func (r runDir) pidFile() string { return filepath.Join(r.dir, "daemon.pid") }
func (r runDir) logFile() string { return filepath.Join(r.dir, "daemon.log") }

func (r runDir) pid() (int, bool) {
	b, err := os.ReadFile(r.pidFile())
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid, err == nil
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// waitDead polls, with a growing delay and a hard bound, until pid is gone.
func waitDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for delay := time.Millisecond; alive(pid); delay = min(delay*2, 100*time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d is still alive", pid)
		}
		time.Sleep(delay)
	}
}

// tokkEnv runs the binary with autostart enabled unless env overrides it.
func (r runDir) tokk(t *testing.T, env []string, args ...string) (exit int, stdout, stderr string) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Env = append(os.Environ(), "TOKK_ADDR="+r.sock, "TOKK_NO_AUTOSTART=0")
	cmd.Env = append(cmd.Env, env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	var ee *exec.ExitError
	switch err := cmd.Run(); {
	case err == nil:
	case errors.As(err, &ee):
		exit = ee.ExitCode()
	default:
		t.Fatal(err)
	}
	return exit, out.String(), errb.String()
}

func needChrome(t *testing.T) {
	t.Helper()
	if _, ok := launcher.LookPath(); !ok {
		t.Skip("no Chrome/Chromium found")
	}
}

func fixtureSite(t *testing.T) (url, want string) {
	t.Helper()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><body><h1>Hello</h1><button>Go</button></body>`))
	}))
	t.Cleanup(site.Close)
	return site.URL, `{"v":1,"status":"ok","url":"` + site.URL + `/","outline":[{"role":"heading","name":"Hello","level":1},{"role":"button","name":"Go"}],"tokens":18}` + "\n"
}

func decode(t *testing.T, stdout string) protocol.Response {
	t.Helper()
	var resp protocol.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("stdout is not one JSON document: %q", stdout)
	}
	return resp
}

func TestFirstReadStartsADaemonThatStaysUntilStopped(t *testing.T) {
	needChrome(t)
	url, want := fixtureSite(t)
	r := newRunDir(t)

	exit, stdout, _ := r.tokk(t, nil, "read", "--mode", "outline", url)
	if exit != 0 || stdout != want {
		t.Fatalf("exit=%d\n stdout=%q\nwant   =%q", exit, stdout, want)
	}
	pid, ok := r.pid()
	if !ok || !alive(pid) {
		t.Fatalf("no live daemon left behind: pid=%d ok=%v", pid, ok)
	}
	if fi, err := os.Stat(r.dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("runtime dir: %v %v", fi, err)
	}
	if fi, err := os.Stat(r.logFile()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("daemon.log: %v %v", fi, err)
	}

	// A second read reuses the same daemon.
	if exit, stdout, _ := r.tokk(t, nil, "read", "--mode", "outline", url); exit != 0 || stdout != want {
		t.Fatalf("second read: exit=%d stdout=%q", exit, stdout)
	}
	if again, _ := r.pid(); again != pid {
		t.Fatalf("daemon changed from %d to %d", pid, again)
	}

	exit, stdout, _ = r.tokk(t, nil, "daemon", "stop")
	if resp := decode(t, stdout); exit != 0 || resp.Status != protocol.StatusOK {
		t.Fatalf("stop: exit=%d stdout=%q", exit, stdout)
	}
	if alive(pid) {
		t.Fatalf("daemon %d still alive after stop returned", pid)
	}
	for _, f := range []string{r.pidFile(), r.sock} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("%s left behind after stop: %v", f, err)
		}
	}
}

func TestOptOutKeepsTheNotRunningBehavior(t *testing.T) {
	r := newRunDir(t)
	exit, stdout, _ := r.tokk(t, []string{"TOKK_NO_AUTOSTART=1"}, "read", "https://a.com")
	resp := decode(t, stdout)
	if exit != 6 || resp.Reason != protocol.ReasonNotRunning {
		t.Fatalf("exit=%d stdout=%q", exit, stdout)
	}
	for _, f := range []string{r.dir, r.sock} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("opt-out still touched %s: %v", f, err)
		}
	}
}

func TestTwoClientsOnAFreshDirStartExactlyOneDaemon(t *testing.T) {
	needChrome(t)
	url, want := fixtureSite(t)
	r := newRunDir(t)

	const clients = 4
	var wg sync.WaitGroup
	type result struct {
		exit   int
		stdout string
	}
	results := make([]result, clients)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e, o, _ := r.tokk(t, nil, "read", "--mode", "outline", url)
			results[i] = result{e, o}
		}()
	}
	wg.Wait()
	for i, res := range results {
		if res.exit != 0 || res.stdout != want {
			t.Errorf("client %d: exit=%d stdout=%q", i, res.exit, res.stdout)
		}
	}
	logBytes, err := os.ReadFile(r.logFile())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(logBytes), "listening on"); got != 1 {
		t.Errorf("%d daemons reported listening, want exactly 1\nlog:\n%s", got, logBytes)
	}
	if strings.Contains(string(logBytes), "already running") || strings.Contains(string(logBytes), "address already in use") {
		t.Errorf("a second daemon tried to start\nlog:\n%s", logBytes)
	}
}

func TestStaleSocketFileIsReplaced(t *testing.T) {
	needChrome(t)
	url, want := fixtureSite(t)
	r := newRunDir(t)
	if err := os.Mkdir(r.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", r.sock)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close() // the file stays, nobody accepts: a crashed daemon's leftover
	if fi, err := os.Lstat(r.sock); err != nil || fi.Mode()&os.ModeSocket == 0 {
		t.Fatalf("setup: stale socket missing: %v %v", fi, err)
	}

	exit, stdout, _ := r.tokk(t, nil, "read", "--mode", "outline", url)
	if exit != 0 || stdout != want {
		t.Fatalf("exit=%d stdout=%q", exit, stdout)
	}
	if pid, ok := r.pid(); !ok || !alive(pid) {
		t.Fatalf("no live daemon after replacing the stale socket")
	}
}

func TestDaemonThatCannotStartIsAutostartFailedWithTheLogPath(t *testing.T) {
	r := newRunDir(t)
	if err := os.Mkdir(r.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A regular file where the socket should be: the daemon refuses to remove it and exits 1.
	if err := os.WriteFile(r.sock, []byte("not a socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	exit, stdout, _ := r.tokk(t, nil, "read", "https://a.com")
	resp := decode(t, stdout)
	if exit != 6 || resp.Status != protocol.StatusDaemonError || resp.Reason != protocol.ReasonAutostartFailed {
		t.Fatalf("exit=%d stdout=%q", exit, stdout)
	}
	if !strings.Contains(resp.Message, r.logFile()) {
		t.Errorf("message does not name the log %s: %q", r.logFile(), resp.Message)
	}
	logBytes, err := os.ReadFile(r.logFile())
	if err != nil || !strings.Contains(string(logBytes), "not a socket") {
		t.Errorf("the daemon's own error is not in the log: %q %v", logBytes, err)
	}
}

func TestRuntimeDirWithTheWrongModeIsAutostartFailed(t *testing.T) {
	r := newRunDir(t)
	if err := os.Mkdir(r.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(r.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	exit, stdout, _ := r.tokk(t, nil, "read", "https://a.com")
	resp := decode(t, stdout)
	if exit != 6 || resp.Reason != protocol.ReasonAutostartFailed || !strings.Contains(resp.Message, "755") {
		t.Fatalf("exit=%d stdout=%q", exit, stdout)
	}
	entries, _ := os.ReadDir(r.dir)
	if len(entries) != 0 {
		t.Errorf("wrote into a runtime dir that is not 0700: %v", entries)
	}
}

func TestReadinessTimeoutIsAutostartFailedAndLeavesNoDaemon(t *testing.T) {
	r := newRunDir(t)
	exit, stdout, _ := r.tokk(t, []string{"TOKK_AUTOSTART_TIMEOUT=1ns"}, "read", "https://a.com")
	resp := decode(t, stdout)
	if exit != 6 || resp.Reason != protocol.ReasonAutostartFailed || !strings.Contains(resp.Message, r.logFile()) {
		t.Fatalf("exit=%d stdout=%q", exit, stdout)
	}
	if c, err := net.Dial("unix", r.sock); err == nil {
		c.Close()
		t.Error("a daemon is still reachable after the client gave up")
	}
	if pid, ok := r.pid(); ok {
		waitDead(t, pid)
	}
}

func TestDaemonStopWhenNothingRuns(t *testing.T) {
	t.Run("no pid file", func(t *testing.T) {
		r := newRunDir(t)
		exit, stdout, _ := r.tokk(t, nil, "daemon", "stop")
		if resp := decode(t, stdout); exit != 6 || resp.Reason != protocol.ReasonNotRunning {
			t.Fatalf("exit=%d stdout=%q", exit, stdout)
		}
	})
	t.Run("stale pid file and socket are removed", func(t *testing.T) {
		r := newRunDir(t)
		if err := os.Mkdir(r.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		// PID of a process that has exited: nobody holds the pid file lock.
		dead := exec.Command("true")
		if err := dead.Run(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(r.pidFile(), []byte(strconv.Itoa(dead.Process.Pid)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		l, err := net.Listen("unix", r.sock)
		if err != nil {
			t.Fatal(err)
		}
		l.(*net.UnixListener).SetUnlinkOnClose(false)
		l.Close()

		exit, stdout, _ := r.tokk(t, nil, "daemon", "stop")
		if resp := decode(t, stdout); exit != 6 || resp.Reason != protocol.ReasonNotRunning {
			t.Fatalf("exit=%d stdout=%q", exit, stdout)
		}
		for _, f := range []string{r.pidFile(), r.sock} {
			if _, err := os.Stat(f); !os.IsNotExist(err) {
				t.Errorf("stale %s not removed: %v", f, err)
			}
		}
	})
}

func TestDaemonStopThatCannotStopIsStopFailed(t *testing.T) {
	r := newRunDir(t)
	if err := os.Mkdir(r.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A process that dies on SIGTERM, but whose pid file lock stays held by
	// this test: the "daemon" never releases it.
	sleeper := exec.Command("sleep", "60")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sleeper.Process.Kill(); sleeper.Wait() })
	f, err := os.OpenFile(r.pidFile(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	f.WriteString(strconv.Itoa(sleeper.Process.Pid) + "\n")

	exit, stdout, _ := r.tokk(t, []string{"TOKK_STOP_TIMEOUT=300ms"}, "daemon", "stop")
	if resp := decode(t, stdout); exit != 6 || resp.Reason != protocol.ReasonStopFailed {
		t.Fatalf("exit=%d stdout=%q", exit, stdout)
	}
}

func TestHelpMentionsTheAutoStartedDaemon(t *testing.T) {
	r := newRunDir(t)
	for _, args := range [][]string{{"--help"}, {"read", "-h"}} {
		exit, stdout, _ := r.tokk(t, nil, args...)
		if exit != 0 {
			t.Fatalf("%v: exit %d", args, exit)
		}
		for _, want := range []string{"starts automatically", "tokk daemon stop", "TOKK_NO_AUTOSTART=1"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("%v: help does not mention %q:\n%s", args, want, stdout)
			}
		}
	}
}
