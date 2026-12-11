package main

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/go-rod/rod/lib/launcher"
)

var binary string

// TestMain builds the real binary once; every test drives it as a user would.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tokk-bin")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "tokk")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func shortSock(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "tokk.sock")
}

func tokk(t *testing.T, sock string, args ...string) (exit int, stdout, stderr string) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Env = append(os.Environ(), "TOKK_ADDR="+sock, "TOKK_NO_AUTOSTART=1")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		exit = ee.ExitCode()
	default:
		t.Fatal(err)
	}
	return exit, out.String(), errb.String()
}

func TestBinaryExitCodes(t *testing.T) {
	sock := shortSock(t) // nothing listens here
	tests := []struct {
		name       string
		args       []string
		wantExit   int
		wantStdout string // exact, or prefix when it ends with "…"
	}{
		{"version", []string{"--version"}, 0, "tokk 0.2.0-m2 (schema v1)\n"},
		{"unknown subcommand", []string{"dance"}, 2, `{"v":1,"status":"invalid_input","reason":"unknown_subcommand","message":"unknown subcommand \"dance\"; valid: read, act, session, daemon run"}` + "\n"},
		{"unknown flag", []string{"read", "--bogus", "https://a.com"}, 2, `{"v":1,"status":"invalid_input","reason":"unknown_flag","message":"flag provided but not defined: -bogus"}` + "\n"},
		{"daemon without run", []string{"daemon"}, 2, `{"v":1,"status":"invalid_input","reason":"usage","message":"usage: tokk daemon run|stop"}` + "\n"},
		{"daemon run with extra argument", []string{"daemon", "run", "now"}, 2, `{"v":1,"status":"invalid_input","reason":"usage","message":"usage: tokk daemon run|stop"}` + "\n"},
		{"daemon stop with extra argument", []string{"daemon", "stop", "now"}, 2, `{"v":1,"status":"invalid_input","reason":"usage","message":"usage: tokk daemon run|stop"}` + "\n"},
		{"daemon down", []string{"read", "--mode", "outline", "https://a.com"}, 6, `{"v":1,"status":"daemon_error","reason":"not_running","message":"daemon not reachable at ` + sock + `…`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exit, stdout, _ := tokk(t, sock, tt.args...)
			prefix := strings.HasSuffix(tt.wantStdout, "…")
			ok := stdout == tt.wantStdout
			if prefix {
				ok = strings.HasPrefix(stdout, strings.TrimSuffix(tt.wantStdout, "…"))
			}
			if exit != tt.wantExit || !ok {
				t.Fatalf("exit=%d (want %d)\n stdout=%q\nwant   =%q", exit, tt.wantExit, stdout, tt.wantStdout)
			}
		})
	}
}

// startDaemon runs `tokk daemon run` and returns once it reports listening.
func startDaemon(t *testing.T, sock string) *exec.Cmd {
	t.Helper()
	return startDaemonEnv(t, sock, "XDG_CONFIG_HOME="+t.TempDir())
}

func startDaemonEnv(t *testing.T, sock string, env ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(binary, "daemon", "run")
	cmd.Env = append(append(os.Environ(), "TOKK_ADDR="+sock), env...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	})
	sc := bufio.NewScanner(stderr)
	for sc.Scan() { // blocks on the real readiness signal, no sleeping
		if strings.Contains(sc.Text(), "listening on "+sock) {
			go func() { // drain so the daemon never blocks on stderr
				for sc.Scan() {
				}
			}()
			return cmd
		}
	}
	t.Fatal("daemon exited before reporting it is listening")
	return nil
}

func TestDaemonLifecycleAndRead(t *testing.T) {
	if _, ok := launcher.LookPath(); !ok {
		t.Skip("no Chrome/Chromium found")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><body><h1>Hello</h1><button>Go</button><button hidden>No</button></body>`))
	}))
	defer site.Close()
	sock := shortSock(t)
	d := startDaemon(t, sock)

	info, err := os.Stat(sock)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("socket stat: %v %v", info, err)
	}

	exit, stdout, stderr := tokk(t, sock, "read", "--mode", "outline", site.URL)
	want := `{"v":1,"status":"ok","url":"` + site.URL + `/","outline":[{"role":"heading","name":"Hello","level":1},{"role":"button","name":"Go"}],"tokens":18}` + "\n"
	if exit != 0 || stdout != want || stderr != "" {
		t.Fatalf("exit=%d\n stdout=%q\nwant   =%q\n stderr=%q", exit, stdout, want, stderr)
	}

	// A second daemon on the same socket must refuse to start.
	exit, _, stderr = tokk(t, sock, "daemon", "run")
	if exit != 1 || !strings.Contains(stderr, "daemon already running on "+sock) {
		t.Fatalf("second daemon: exit=%d stderr=%q", exit, stderr)
	}

	// SIGTERM shuts down cleanly (exit 0) and removes the socket.
	if err := d.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := d.Wait(); err != nil {
		t.Fatalf("daemon exit after SIGTERM: %v", err)
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket not removed after shutdown: %v", err)
	}
	if exit, _, _ := tokk(t, sock, "read", "--mode", "outline", site.URL); exit != 6 {
		t.Fatalf("read after shutdown exit = %d, want 6", exit)
	}
}

// fakeDaemon answers every connection with reply, like a real daemon would.
func fakeDaemon(t *testing.T, reply string) string {
	t.Helper()
	sock := shortSock(t)
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			bufio.NewReader(c).ReadString('\n')
			c.Write([]byte(reply))
			c.Close()
		}
	}()
	return sock
}

func TestFormatFollowsTheTerminal(t *testing.T) {
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("no script(1) to allocate a pseudo-terminal")
	}
	sock := fakeDaemon(t, `{"v":1,"status":"ok","url":"u","outline":[{"role":"heading","name":"Hi","level":1}],"tokens":9}`+"\n")

	// Piped stdout: json.
	exit, stdout, _ := tokk(t, sock, "read", "https://a.com")
	if want := `{"v":1,"status":"ok","url":"u","outline":[{"role":"heading","name":"Hi","level":1}],"tokens":9}` + "\n"; exit != 0 || stdout != want {
		t.Fatalf("piped: exit=%d stdout=%q", exit, stdout)
	}

	// Real pseudo-terminal: text.
	args := []string{"-q", "/dev/null", binary, "read", "https://a.com"} // BSD/macOS syntax
	if runtime.GOOS == "linux" {
		args = []string{"-qec", binary + " read https://a.com", "/dev/null"}
	}
	cmd := exec.Command(script, args...)
	cmd.Env = append(os.Environ(), "TOKK_ADDR="+sock, "TOKK_NO_AUTOSTART=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("script: %v", err)
	}
	// script(1) echoes a "^D" for its closed stdin before the program output.
	if want := "heading[1] \"Hi\"\r\n"; !strings.HasSuffix(string(out), want) || strings.Contains(string(out), `{"v"`) {
		t.Fatalf("terminal: stdout=%q want suffix %q", out, want)
	}
}
