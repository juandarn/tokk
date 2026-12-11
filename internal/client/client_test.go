package client

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juandarn/tokk/internal/daemon"
	"github.com/juandarn/tokk/internal/protocol"
	"github.com/juandarn/tokk/internal/socket"
)

type fakeReader struct{ nodes []protocol.Node }

func (f fakeReader) Outline(context.Context, string) ([]protocol.Node, error) { return f.nodes, nil }

func run(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(args, func(k string) string { return env[k] }, &out, &errb)
	return code, out.String(), errb.String()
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

func TestInvalidInput(t *testing.T) {
	env := map[string]string{"TOKK_ADDR": "/nonexistent/tokk.sock"}
	tests := []struct {
		name string
		args []string
	}{
		{"no args", nil},
		{"unknown subcommand", []string{"dance"}},
		{"unknown flag", []string{"read", "--bogus", "https://a.com"}},
		{"missing url", []string{"read", "--mode", "outline"}},
		{"extra arg", []string{"read", "--mode", "outline", "https://a.com", "extra"}},
		{"bad mode", []string{"read", "--mode", "actions", "https://a.com"}},
		{"bad format", []string{"read", "--format", "xml", "https://a.com"}},
		{"daemon without run", []string{"daemon"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := run(t, env, tt.args...)
			if code != 2 {
				t.Fatalf("exit %d, want 2", code)
			}
			var resp protocol.Response
			if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
				t.Fatalf("stdout not JSON: %q", stdout)
			}
			if resp.Status != protocol.StatusInvalidInput || resp.V != 1 || resp.Error == "" {
				t.Errorf("response %+v", resp)
			}
			if stderr == "" {
				t.Error("expected diagnostic on stderr")
			}
		})
	}
}

func TestNoDaemonExits6(t *testing.T) {
	env := map[string]string{"TOKK_ADDR": shortSock(t)}
	code, stdout, stderr := run(t, env, "read", "--mode", "outline", "https://a.com")
	if code != 6 {
		t.Fatalf("exit %d, want 6", code)
	}
	var resp protocol.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil || resp.Status != protocol.StatusDaemonError {
		t.Fatalf("stdout %q err %v", stdout, err)
	}
	if stderr == "" {
		t.Error("expected diagnostic on stderr")
	}
}

func TestVersionAndHelp(t *testing.T) {
	for _, flag := range []string{"--version", "-h", "--help"} {
		code, stdout, _ := run(t, nil, flag)
		if code != 0 || strings.TrimSpace(stdout) == "" {
			t.Errorf("%s: exit %d stdout %q", flag, code, stdout)
		}
	}
}

func TestReadAgainstDaemon(t *testing.T) {
	path := shortSock(t)
	l, err := socket.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = daemon.New(fakeReader{nodes: []protocol.Node{{Role: "button", Name: "Pay now"}}}).Serve(ctx, l)
	}()
	t.Cleanup(func() { cancel(); <-done })

	// --format and flags may come after the URL, per the design.
	code, stdout, _ := run(t, map[string]string{"TOKK_ADDR": path}, "read", "https://a.com/", "--mode", "outline", "--format", "json")
	if code != 0 {
		t.Fatalf("exit %d stdout %s", code, stdout)
	}
	var resp protocol.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status != "ok" || len(resp.Outline) != 1 || resp.Outline[0].Name != "Pay now" {
		t.Fatalf("response %+v", resp)
	}
	if strings.Count(strings.TrimSpace(stdout), "\n") != 0 {
		t.Errorf("stdout must be a single JSON line: %q", stdout)
	}
}
