package daemon

import (
	"errors"

	"github.com/go-rod/rod"
)

// chromeProc is not implemented on Windows: passing the debugging pipe to
// Chromium needs inherited handles, which exec.Cmd.ExtraFiles does not do.
type chromeProc struct{}

func (*chromeProc) PID() int { return 0 }
func (*chromeProc) Kill()    {}
func (*chromeProc) Cleanup() {}

func launchWindow() (*chromeProc, *rod.Browser, error) { return launchChromium() }

func launchChromium() (*chromeProc, *rod.Browser, error) {
	return nil, nil, errors.New("launch browser: not supported on Windows yet")
}
