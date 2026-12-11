package socket

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shortDir is a private temp dir with a path short enough for a Unix socket
// (macOS limits them to about 104 bytes, which long test names exceed).
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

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
	path := filepath.Join(shortDir(t), "tokk.sock")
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
	path := filepath.Join(shortDir(t), "tokk.sock")
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := Listen(path); err == nil {
		t.Fatal("expected error: daemon already running")
	}
}

func TestListenNeverDeletesWhatIsNotAnIdleSocketOfOurs(t *testing.T) {
	t.Run("regular file", func(t *testing.T) {
		path := filepath.Join(shortDir(t), "tokk.sock")
		if err := os.WriteFile(path, []byte("precious"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Listen(path)
		if err == nil || err.Error() != path+" exists and is not a socket; refusing to remove it" {
			t.Fatalf("err = %v", err)
		}
		if b, rerr := os.ReadFile(path); rerr != nil || string(b) != "precious" {
			t.Fatalf("file was touched: %q %v", b, rerr)
		}
	})
	t.Run("directory", func(t *testing.T) {
		path := filepath.Join(shortDir(t), "tokk.sock")
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := Listen(path); err == nil || err.Error() != path+" exists and is not a socket; refusing to remove it" {
			t.Fatalf("err = %v", err)
		}
		if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
			t.Fatalf("directory was removed: %v", err)
		}
	})
	t.Run("symlink to a file", func(t *testing.T) {
		dir := shortDir(t)
		target := filepath.Join(dir, "target")
		if err := os.WriteFile(target, []byte("precious"), 0o600); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "tokk.sock")
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		if _, err := Listen(path); err == nil || err.Error() != path+" exists and is not a socket; refusing to remove it" {
			t.Fatalf("err = %v", err)
		}
		if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("symlink was removed: %v", err)
		}
		if b, _ := os.ReadFile(target); string(b) != "precious" {
			t.Fatalf("target was touched: %q", b)
		}
	})
	t.Run("idle socket owned by someone else", func(t *testing.T) {
		path := filepath.Join(shortDir(t), "tokk.sock")
		l, err := Listen(path)
		if err != nil {
			t.Fatal(err)
		}
		l.(interface{ SetUnlinkOnClose(bool) }).SetUnlinkOnClose(false)
		l.Close()
		real := currentUID
		currentUID = func() int { return real() + 1 }
		t.Cleanup(func() { currentUID = real })
		err = removeStale(path)
		if err == nil || err.Error() != path+" is owned by another user; refusing to remove it" {
			t.Fatalf("err = %v", err)
		}
		if _, serr := os.Lstat(path); serr != nil {
			t.Fatalf("foreign socket was removed: %v", serr)
		}
	})
}

func TestListenRequiresAPrivateOwnedDirectory(t *testing.T) {
	t.Run("existing 0755 directory", func(t *testing.T) {
		dir := shortDir(t)
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := Listen(filepath.Join(dir, "tokk.sock"))
		if err == nil || err.Error() != "socket directory "+dir+" has mode 755, want 700" {
			t.Fatalf("err = %v", err)
		}
		if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o755 {
			t.Fatalf("directory mode was changed to %o", fi.Mode().Perm())
		}
	})
	t.Run("symlinked directory", func(t *testing.T) {
		real := shortDir(t)
		link := filepath.Join(shortDir(t), "link")
		if err := os.Symlink(real, link); err != nil {
			t.Fatal(err)
		}
		_, err := Listen(filepath.Join(link, "tokk.sock"))
		if err == nil || err.Error() != "socket directory "+link+" is not a directory" {
			t.Fatalf("err = %v", err)
		}
		if _, serr := os.Lstat(filepath.Join(real, "tokk.sock")); serr == nil {
			t.Fatal("a socket was created through the symlink")
		}
	})
	t.Run("directory owned by someone else", func(t *testing.T) {
		dir := shortDir(t)
		real := currentUID
		currentUID = func() int { return real() + 1 }
		t.Cleanup(func() { currentUID = real })
		_, err := Listen(filepath.Join(dir, "tokk.sock"))
		if err == nil || err.Error() != "socket directory "+dir+" is not owned by the current user" {
			t.Fatalf("err = %v", err)
		}
	})
}
