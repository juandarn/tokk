//go:build !windows

package daemon

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/launcher/flags"
)

// chromeProc is a Chromium driven over --remote-debugging-pipe, so no local
// process can reach its DevTools. rod's launcher only supports a TCP port.
// Chromium exits when the pipe closes, which covers a killed daemon.
type chromeProc struct {
	cmd    *exec.Cmd
	dir    string   // user data dir
	in     *os.File // commands to Chromium (its fd 3)
	out    *os.File // messages from Chromium (its fd 4)
	r      *bufio.Reader
	exited chan struct{}
}

// chromeArgs is rod's default flag set without the TCP port and without the
// flags that turn off site isolation, popup blocking or mark automation.
func chromeArgs(headless bool) (args []string, userDataDir string) {
	l := launcher.New().Headless(headless).
		Delete(flags.RemoteDebuggingPort).
		Delete("disable-site-isolation-trials").
		Delete("disable-popup-blocking").
		Delete("enable-automation").
		Set("disable-features", "TranslateUI").
		Set("window-size", "1280,800").
		Set("remote-debugging-pipe")
	return l.FormatArgs(), l.Get(flags.UserDataDir)
}

func startChrome(bin string, headless bool) (*chromeProc, error) {
	childIn, in, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer childIn.Close()
	out, childOut, err := os.Pipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	defer childOut.Close()

	args, dir := chromeArgs(headless)
	cmd := exec.Command(bin, args...)
	cmd.ExtraFiles = []*os.File{childIn, childOut} // fds 3 and 4
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	c := &chromeProc{cmd: cmd, dir: dir, in: in, out: out, r: bufio.NewReader(out), exited: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(c.exited) }()
	return c, nil
}

// Send and Read implement cdp.WebSocketable with NUL-delimited messages.
func (c *chromeProc) Send(data []byte) error {
	_, err := c.in.Write(append(data[:len(data):len(data)], 0))
	return err
}

func (c *chromeProc) Read() ([]byte, error) {
	msg, err := c.r.ReadBytes(0)
	if err != nil {
		return nil, err
	}
	return msg[:len(msg)-1], nil
}

func (c *chromeProc) PID() int { return c.cmd.Process.Pid }

// Kill ends the whole process group.
func (c *chromeProc) Kill() { _ = syscall.Kill(-c.PID(), syscall.SIGKILL) }

// Cleanup waits for Chromium to exit, then releases the pipe and the profile.
func (c *chromeProc) Cleanup() {
	<-c.exited
	c.in.Close()
	c.out.Close()
	_ = os.RemoveAll(c.dir)
}

// launchChromium starts Chromium. A locally installed Chrome is preferred;
// rod downloads Chromium only when none is found.
func launchChromium() (*chromeProc, *rod.Browser, error) { return launchChrome(true) }

// launchWindow starts a visible Chrome with a profile of its own, for a hand-off.
func launchWindow() (*chromeProc, *rod.Browser, error) { return launchChrome(false) }

func launchChrome(headless bool) (*chromeProc, *rod.Browser, error) {
	bin, ok := launcher.LookPath()
	if !ok {
		var err error
		if bin, err = launcher.NewBrowser().Get(); err != nil {
			return nil, nil, fmt.Errorf("download browser: %w", err)
		}
	}
	c, err := startChrome(bin, headless)
	if err != nil {
		return nil, nil, fmt.Errorf("launch browser: %w", err)
	}
	// rod emulates an old laptop by default (Chrome 114, no client hints).
	b := rod.New().NoDefaultDevice().Client(cdp.New().Start(c))
	if err := b.Connect(); err != nil {
		c.Kill()
		c.Cleanup()
		return nil, nil, fmt.Errorf("connect browser: %w", err)
	}
	// Every call derived from b ends when the process exits: a call sent after
	// rod's reader has stopped would otherwise never get an answer.
	life, died := context.WithCancel(context.Background())
	go func() { c.Cleanup(); died() }()
	return c, b.Context(life), nil
}
