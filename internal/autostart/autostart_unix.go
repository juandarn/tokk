//go:build unix

package autostart

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/juandarn/tokk/internal/protocol"
	"github.com/juandarn/tokk/internal/socket"
)

const maxBackoff = 200 * time.Millisecond

// tryLock takes a non-blocking exclusive flock.
func tryLock(f *os.File) bool {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

// lockUntil polls tryLock with a growing delay until deadline.
func lockUntil(f *os.File, deadline time.Time) bool {
	for delay := 2 * time.Millisecond; ; delay = min(delay*2, maxBackoff) {
		if tryLock(f) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(delay)
	}
}

// HoldPID is called by the daemon: it takes the exclusive lock on the pid
// file and writes its PID there. The lock, not the PID, proves a daemon is
// alive, so a recycled PID is never signalled. release removes the file.
func HoldPID(path string) (release func(), err error) {
	for {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return nil, err
		}
		if !tryLock(f) {
			f.Close()
			return nil, fmt.Errorf("pid file %s is locked by another daemon", path)
		}
		// A previous holder unlinks the file before it unlocks; locking that
		// orphaned inode would hide this daemon from `daemon stop`.
		fi, ferr := f.Stat()
		pi, perr := os.Stat(path)
		if ferr != nil || perr != nil || !os.SameFile(fi, pi) {
			f.Close()
			continue
		}
		if err := f.Truncate(0); err != nil {
			f.Close()
			return nil, err
		}
		if _, err := f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0); err != nil {
			f.Close()
			return nil, err
		}
		return func() { os.Remove(path); f.Close() }, nil
	}
}

func startFailed(format string, a ...any) *protocol.Error {
	return &protocol.Error{Reason: protocol.ReasonAutostartFailed, Message: fmt.Sprintf(format, a...)}
}

// Ensure starts `exe daemon run` detached and returns once the socket accepts
// a connection. Clients racing on a fresh directory queue on the lock file;
// the loser finds the daemon reachable once the winner releases it.
func Ensure(sock, exe string, timeout time.Duration) *protocol.Error {
	p := PathsFor(sock)
	if err := os.MkdirAll(p.Dir, 0o700); err != nil {
		return startFailed("cannot create runtime directory %s: %v", p.Dir, err)
	}
	if err := socket.CheckDir(p.Dir); err != nil {
		return startFailed("daemon not started: %v", err)
	}
	deadline := time.Now().Add(timeout)

	lock, err := os.OpenFile(p.Lock, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return startFailed("cannot open %s: %v", p.Lock, err)
	}
	defer lock.Close()
	if !lockUntil(lock, deadline) {
		return startFailed("daemon not ready within %s: another client is still starting it; log: %s", timeout, p.Log)
	}
	if reachable(sock) {
		return nil
	}

	logf, err := os.OpenFile(p.Log, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return startFailed("cannot open %s: %v", p.Log, err)
	}
	cmd := exec.Command(exe, "daemon", "run")
	cmd.Env = append(os.Environ(), "TOKK_ADDR="+sock)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	logf.Close()
	if err != nil {
		return startFailed("cannot start %s daemon run: %v; log: %s", exe, err, p.Log)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	for delay := 5 * time.Millisecond; ; delay = min(delay*2, maxBackoff) {
		if time.Now().After(deadline) {
			cmd.Process.Signal(syscall.SIGTERM)
			select { // do not leave a half-started daemon behind
			case <-exited:
			case <-time.After(5 * time.Second):
			}
			return startFailed("daemon not ready within %s; log: %s", timeout, p.Log)
		}
		if reachable(sock) {
			return nil
		}
		select {
		case err := <-exited:
			return startFailed("daemon exited while starting (%v); log: %s", err, p.Log)
		case <-time.After(delay):
		}
	}
}

func stopFailed(format string, a ...any) *protocol.Error {
	return &protocol.Error{Reason: protocol.ReasonStopFailed, Message: fmt.Sprintf(format, a...)}
}

// Stop sends SIGTERM to the daemon recorded in the pid file and waits until it
// has released the file's lock, which it does as it exits. When no daemon
// holds the lock the leftover pid file and dead socket are removed instead.
func Stop(sock string, timeout time.Duration) (int, *protocol.Error) {
	p := PathsFor(sock)
	notRunning := func(format string, a ...any) *protocol.Error {
		return &protocol.Error{Reason: protocol.ReasonNotRunning, Message: fmt.Sprintf(format, a...)}
	}
	f, err := os.OpenFile(p.Pid, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, notRunning("daemon not running: no pid file at %s", p.Pid)
	}
	if err != nil {
		return 0, stopFailed("cannot open %s: %v", p.Pid, err)
	}
	defer f.Close()

	if tryLock(f) {
		os.Remove(p.Pid)
		if fi, err := os.Lstat(sock); err == nil && fi.Mode()&os.ModeSocket != 0 && !reachable(sock) {
			os.Remove(sock)
		}
		return 0, notRunning("daemon not running: removed stale files in %s", p.Dir)
	}

	deadline := time.Now().Add(timeout)
	pid, err := readPID(p.Pid, deadline)
	if err != nil {
		return 0, stopFailed("cannot read the daemon PID from %s: %v", p.Pid, err)
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return pid, stopFailed("cannot signal daemon %d: %v", pid, err)
	}
	if !lockUntil(f, deadline) {
		return pid, stopFailed("daemon %d did not exit within %s", pid, timeout)
	}
	return pid, nil
}

// readPID tolerates the instant between a daemon taking the lock and writing
// its PID.
func readPID(path string, deadline time.Time) (int, error) {
	for delay := time.Millisecond; ; delay = min(delay*2, 50*time.Millisecond) {
		b, err := os.ReadFile(path)
		if err == nil {
			if pid, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && pid > 0 {
				return pid, nil
			}
			err = errors.New("no PID written yet")
		}
		if time.Now().After(deadline) {
			return 0, err
		}
		time.Sleep(delay)
	}
}
