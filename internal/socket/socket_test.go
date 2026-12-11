package socket

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPath(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want func(p string) bool
	}{
		{"override unix url", map[string]string{"TOKK_ADDR": "unix:///tmp/x/tokk.sock"}, func(p string) bool { return p == "/tmp/x/tokk.sock" }},
		{"override plain path", map[string]string{"TOKK_ADDR": "/tmp/y.sock"}, func(p string) bool { return p == "/tmp/y.sock" }},
		{"default under TMPDIR", map[string]string{"TMPDIR": "/var/t"}, func(p string) bool {
			return strings.HasPrefix(p, "/var/t/tokk-") && strings.HasSuffix(p, "/tokk.sock")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Path(func(k string) string { return tt.env[k] })
			if err != nil {
				t.Fatal(err)
			}
			if !tt.want(p) {
				t.Fatalf("unexpected path %q", p)
			}
		})
	}
}

func TestPathRejectsTCP(t *testing.T) {
	if _, err := Path(func(k string) string {
		if k == "TOKK_ADDR" {
			return "tcp://127.0.0.1:1"
		}
		return ""
	}); err == nil {
		t.Fatal("expected error for tcp address")
	}
}

func TestListenPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	path := filepath.Join(dir, "tokk.sock")
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %o, want 700", di.Mode().Perm())
	}
	si, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if si.Mode().Perm() != 0o600 {
		t.Errorf("socket mode %o, want 600", si.Mode().Perm())
	}
}

func TestListenReplacesStaleSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokk.sock")
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crashed daemon: the file stays but nobody listens.
	l.(interface{ SetUnlinkOnClose(bool) }).SetUnlinkOnClose(false)
	l.Close()
	l2, err := Listen(path)
	if err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	l2.Close()
}

func TestListenRefusesLiveSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokk.sock")
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := Listen(path); err == nil {
		t.Fatal("expected error: daemon already running")
	}
}
