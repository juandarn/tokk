// Package socket resolves, creates and dials the tokk Unix socket.
package socket

import (
	"fmt"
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
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(path); err == nil {
		if c, derr := net.DialTimeout("unix", path, time.Second); derr == nil {
			c.Close()
			return nil, fmt.Errorf("daemon already running on %s", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	// Restrict the mode at creation time so the socket is never briefly open.
	old := umask(0o177)
	l, err := net.Listen("unix", path)
	umask(old)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Dial connects to the daemon socket.
func Dial(path string) (net.Conn, error) {
	return net.DialTimeout("unix", path, 2*time.Second)
}
