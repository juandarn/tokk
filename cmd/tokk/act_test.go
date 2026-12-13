package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-rod/rod/lib/launcher"

	"github.com/juandarn/tokk/internal/protocol"
)

func TestDaemonRefusesABadConfigFile(t *testing.T) {
	tests := []struct{ name, body, want string }{
		{"max_concurrent below 1", `{"max_concurrent":0}`, "max_concurrent must be 1 or greater"},
		{"not json", `{nope`, "parse"},
		{"bad ttl", `{"session_ttl":"soon"}`, "session_ttl"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "tokk"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "tokk", "config.json"), []byte(tt.body), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(binary, "daemon", "run")
			cmd.Env = append(os.Environ(), "TOKK_ADDR="+shortSock(t), "XDG_CONFIG_HOME="+dir)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			err := cmd.Run()
			ee, ok := err.(*exec.ExitError)
			if !ok || ee.ExitCode() != 2 || !strings.Contains(stderr.String(), tt.want) {
				t.Fatalf("err=%v stderr=%q, want exit 2 mentioning %q", err, stderr.String(), tt.want)
			}
		})
	}
}

func TestSessionFlowThroughTheRealBinary(t *testing.T) {
	if _, ok := launcher.LookPath(); !ok {
		t.Skip("no Chrome/Chromium found")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><body><h1>Hello</h1><label><input type="checkbox"> Agree</label></body>`)
	}))
	defer site.Close()
	sock := shortSock(t)
	startDaemon(t, sock)

	_, stdout, _ := tokk(t, sock, "session", "open")
	var open protocol.Response
	if err := json.Unmarshal([]byte(stdout), &open); err != nil || open.Session == "" {
		t.Fatalf("session open: %q", stdout)
	}
	id := open.Session

	// The steps come from a file, from stdin, and from the argument.
	file := filepath.Join(t.TempDir(), "steps.json")
	if err := os.WriteFile(file, []byte(fmt.Sprintf(`[{"goto":%q}]`, site.URL)), 0o600); err != nil {
		t.Fatal(err)
	}
	exit, stdout, stderr := tokk(t, sock, "act", "-s", id, "--steps", "@"+file)
	want := fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"change":"outline","steps":[{"i":0,"step":"goto","status":"ok"}],"notes":[],"truncated":false,"page":{"url":%q,"outline":[{"role":"heading","name":"Hello","level":1},{"role":"checkbox","name":"Agree"}]}}`+"\n", id, site.URL+"/")
	if exit != 0 || stdout != want || stderr != "" {
		t.Fatalf("@file: exit=%d\n stdout=%q\nwant   =%q\n stderr=%q", exit, stdout, want, stderr)
	}

	cmd := exec.Command(binary, "act", "-s", id, "--steps", "-")
	cmd.Env = append(os.Environ(), "TOKK_ADDR="+sock)
	cmd.Stdin = strings.NewReader(`[{"click":"Agree"}]`)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("stdin: %v", err)
	}
	want = fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"change":"diff","steps":[{"i":0,"step":"click","status":"ok"}],"notes":[],"truncated":false,"page":{"url":%q,"diff":[{"op":"~","role":"checkbox","name":"Agree","state":"checked"}]}}`+"\n", id, site.URL+"/")
	if out.String() != want {
		t.Fatalf("stdin:\n got %q\nwant %q", out.String(), want)
	}

	// "@@" escapes a literal leading "@": it is not a file, so it is not JSON.
	exit, stdout, _ = tokk(t, sock, "act", "-s", id, "--steps", "@@[]")
	if exit != 2 || !strings.Contains(stdout, `"reason":"bad_steps"`) {
		t.Fatalf("@@: exit=%d %s", exit, stdout)
	}

	exit, stdout, _ = tokk(t, sock, "act", "-s", id, `[{"click":"Agree"},{"click":"Nope"}]`)
	if exit != 8 || !strings.Contains(stdout, `"status":"partial","reason":"target_not_found"`) {
		t.Fatalf("partial: exit=%d %s", exit, stdout)
	}

	exit, stdout, _ = tokk(t, sock, "read", "-s", id, "--mode", "outline", "--format", "text")
	if exit != 0 || stdout != "heading[1] \"Hello\"\ncheckbox \"Agree\"\n" {
		t.Fatalf("read -s: exit=%d %q", exit, stdout)
	}
	if exit, stdout, _ = tokk(t, sock, "session", "close", id); exit != 0 {
		t.Fatalf("close: %s", stdout)
	}
	if exit, _, _ = tokk(t, sock, "read", "-s", id); exit != 5 {
		t.Fatalf("read of a closed session: exit=%d", exit)
	}
}
