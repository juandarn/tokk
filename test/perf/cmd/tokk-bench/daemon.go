package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/juandarn/tokk/test/perf/bench"
)

// daemonProc is a real `tokk daemon run` bound to a private socket.
type daemonProc struct {
	cmd     *exec.Cmd
	dir     string
	sock    string
	logPath string
	seen    map[int]bool // every descendant PID observed, for leftover cleanup
	done    chan error
}

func startDaemon(bin string) (*daemonProc, error) {
	dir, err := os.MkdirTemp("", "tokkb")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	sock := filepath.Join(dir, "tokk.sock")
	if len(sock) > 100 {
		return nil, fmt.Errorf("socket path too long (%d): %s", len(sock), sock)
	}
	logPath := filepath.Join(dir, "daemon.log")
	logf, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	cmd := exec.Command(bin, "daemon", "run")
	cmd.Env = append(os.Environ(), "TOKK_ADDR="+sock)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	d := &daemonProc{cmd: cmd, dir: dir, sock: sock, logPath: logPath, seen: map[int]bool{}, done: make(chan error, 1)}
	go func() { d.done <- cmd.Wait() }()

	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-d.done:
			return nil, fmt.Errorf("daemon exited during startup: %v\n%s", err, d.log())
		default:
		}
		if strings.Contains(d.log(), "listening on") {
			return d, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	d.stop()
	return nil, fmt.Errorf("daemon not ready after 60s\n%s", d.log())
}

func (d *daemonProc) log() string {
	b, _ := os.ReadFile(d.logPath)
	return string(b)
}

func (d *daemonProc) pid() int { return d.cmd.Process.Pid }

// snapshot reads the process table and returns the daemon tree memory,
// remembering every descendant PID for cleanup.
func (d *daemonProc) snapshot() (bench.TreeMem, error) {
	procs, err := psTable()
	if err != nil {
		return bench.TreeMem{}, err
	}
	for _, p := range bench.Descendants(procs, d.pid()) {
		d.seen[p] = true
	}
	return bench.TreeRSS(procs, d.pid()), nil
}

func psTable() ([]bench.Proc, error) {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,rss=").Output()
	if err != nil {
		return nil, err
	}
	return bench.ParsePS(string(out))
}

// stop terminates the daemon by PID (SIGTERM, then SIGKILL on that PID only)
// and removes only leftover descendants it saw that were orphaned. It returns
// how many leftovers it had to kill.
func (d *daemonProc) stop() (leftovers int) {
	_ = syscall.Kill(d.pid(), syscall.SIGTERM)
	select {
	case <-d.done:
	case <-time.After(20 * time.Second):
		_ = syscall.Kill(d.pid(), syscall.SIGKILL)
		<-d.done
	}
	time.Sleep(500 * time.Millisecond)
	if procs, err := psTable(); err == nil {
		for _, p := range procs {
			if d.seen[p.PID] && p.PPID == 1 { // orphaned by the daemon's exit
				_ = syscall.Kill(p.PID, syscall.SIGKILL)
				leftovers++
			}
		}
	}
	_ = os.RemoveAll(d.dir)
	return leftovers
}
