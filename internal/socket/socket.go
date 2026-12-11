// Package socket resolves, creates and dials the tokk Unix socket.
package socket

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Path returns the socket path. TOKK_ADDR (unix:///path or a plain path)
// overrides the default $TMPDIR/tokk-<uid>/tokk.sock.
func Path(getenv func(string) string) (string, error) {
	if a := getenv("TOKK_ADDR"); a != "" {
		switch {
		case strings.HasPrefix(a, "unix://"):
			return strings.TrimPrefix(a, "unix://"), nil
		case strings.Contains(a, "://"):
			return "", fmt.Errorf("unsupported TOKK_ADDR %q: only unix sockets are supported", a)
		default:
			return a, nil
		}
	}
	tmp := getenv("TMPDIR")
	if tmp == "" {
		tmp = os.TempDir()
	}
	return filepath.Join(tmp, fmt.Sprintf("tokk-%d", os.Getuid()), "tokk.sock"), nil
}

// Listen creates the socket directory (0700) and listens on path with mode
// 0600. A stale socket file left by a dead daemon is replaced; a live one is
// an error.
func Listen(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := checkDir(dir); err != nil {
		return nil, err
	}
	if err := removeStale(path); err != nil {
		return nil, err
	}
	// The 0700 directory keeps the socket private between bind and chmod.
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

var currentUID = os.Getuid

// CheckDir reports whether dir is a safe runtime directory: a real directory
// (not a symlink), owned by the current user, with mode exactly 0700.
func CheckDir(dir string) error { return checkDir(dir) }

// checkDir requires dir to be a real directory (not a symlink), owned by the
// current user, with mode exactly 0700.
func checkDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	switch {
	case !fi.IsDir():
		return fmt.Errorf("socket directory %s is not a directory", dir)
	case !ownedByCurrentUser(fi):
		return fmt.Errorf("socket directory %s is not owned by the current user", dir)
	case fi.Mode().Perm() != 0o700:
		return fmt.Errorf("socket directory %s has mode %o, want 700", dir, fi.Mode().Perm())
	}
	return nil
}

// removeStale deletes path only if it is a socket owned by the current user
// that nobody is accepting connections on; anything else is an error.
func removeStale(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case fi.Mode()&os.ModeSocket == 0:
		return fmt.Errorf("%s exists and is not a socket; refusing to remove it", path)
	case !ownedByCurrentUser(fi):
		return fmt.Errorf("%s is owned by another user; refusing to remove it", path)
	}
	if c, derr := net.DialTimeout("unix", path, time.Second); derr == nil {
		c.Close()
		return fmt.Errorf("daemon already running on %s", path)
	}
	return os.Remove(path)
}

// Dial connects to the daemon socket.
func Dial(path string) (net.Conn, error) {
	return net.DialTimeout("unix", path, 2*time.Second)
}
