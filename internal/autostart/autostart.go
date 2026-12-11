// Package autostart starts the daemon on first use and stops it, until launchd
// socket activation lands.
package autostart

import (
	"path/filepath"
	"time"

	"github.com/juandarn/tokk/internal/socket"
)

// DefaultTimeout bounds the wait for a started daemon to accept connections;
// the daemon listens before it launches the browser.
const DefaultTimeout = 15 * time.Second

// Paths are the files next to the socket, inside the 0700 runtime directory.
type Paths struct {
	Dir  string
	Sock string
	Pid  string // held with flock by the running daemon, holds its PID
	Log  string // stdout and stderr of an auto-started daemon
	Lock string // serializes clients that start a daemon
}

// PathsFor derives the runtime files from the socket path.
func PathsFor(sock string) Paths {
	dir := filepath.Dir(sock)
	return Paths{
		Dir:  dir,
		Sock: sock,
		Pid:  filepath.Join(dir, "daemon.pid"),
		Log:  filepath.Join(dir, "daemon.log"),
		Lock: filepath.Join(dir, "daemon.lock"),
	}
}

func reachable(sock string) bool {
	c, err := socket.Dial(sock)
	if err != nil {
		return false
	}
	c.Close()
	return true
}
