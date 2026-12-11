package ownerauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxOutput        = 64 << 10
	maxDetail        = 256
	defaultKillGrace = 2 * time.Second
	defaultSlack     = 5 * time.Second
	protocolVersion  = 1
)

// Exit codes of the helper, matching the exit codes in docs/design.md.
const (
	exitApproved    = 0
	exitDenied      = 3
	exitUnavailable = 10
)

// Option configures a helper Approver.
type Option func(*helperApprover)

// WithEnv adds KEY=VALUE entries to the helper environment.
func WithEnv(env []string) Option { return func(h *helperApprover) { h.env = env } }

// WithStderr sends the helper diagnostics to w. By default they are dropped.
func WithStderr(w io.Writer) Option { return func(h *helperApprover) { h.stderr = w } }

// WithKillGrace sets how long a helper gets after SIGTERM before SIGKILL.
func WithKillGrace(d time.Duration) Option { return func(h *helperApprover) { h.killGrace = d } }

// WithDeadlineSlack sets how long past the approval timeout the helper may run
// before it is stopped. The helper enforces the timeout itself; this is the
// backstop for a helper that does not.
func WithDeadlineSlack(d time.Duration) Option { return func(h *helperApprover) { h.slack = d } }

type helperApprover struct {
	path      string
	env       []string
	stderr    io.Writer
	killGrace time.Duration
	slack     time.Duration
}

// NewHelperApprover returns an Approver that runs the helper binary at path.
func NewHelperApprover(path string, opts ...Option) Approver {
	h := &helperApprover{path: path, killGrace: defaultKillGrace, slack: defaultSlack}
	for _, o := range opts {
		o(h)
	}
	return h
}

type helperOutput struct {
	V      int    `json:"v"`
	Result string `json:"result"`
	Detail string `json:"detail"`
}

func (h *helperApprover) Approve(ctx context.Context, reason string, timeout time.Duration) (Result, error) {
	if err := validateReason(reason); err != nil {
		return failClosed("invalid reason"), fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if timeout <= 0 {
		return failClosed("invalid timeout"), fmt.Errorf("%w: timeout must be positive", ErrInvalidInput)
	}
	if err := ctx.Err(); err != nil {
		return Result{Outcome: Cancelled, Detail: "cancelled before start"}, err
	}

	cmd := exec.Command(h.path, "--reason", reason, "--timeout", strconv.FormatFloat(timeout.Seconds(), 'f', -1, 64))
	cmd.Env = append(os.Environ(), h.env...)
	out := &limitedBuffer{max: maxOutput}
	cmd.Stdout = out
	cmd.Stderr = h.stderr
	cmd.WaitDelay = h.killGrace
	if err := cmd.Start(); err != nil {
		return failClosed("cannot start helper"), fmt.Errorf("ownerauth: start helper: %w", err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(timeout + h.slack)
	defer timer.Stop()

	select {
	case waitErr := <-done:
		if err := ctx.Err(); err != nil {
			return Result{Outcome: Cancelled, Detail: "cancelled"}, err
		}
		return classify(waitErr, out)
	case <-ctx.Done():
		h.stop(cmd, done)
		return Result{Outcome: Cancelled, Detail: "cancelled"}, ctx.Err()
	case <-timer.C:
		h.stop(cmd, done)
		return failClosed("helper exceeded its deadline"), errors.New("ownerauth: helper exceeded its deadline")
	}
}

// stop asks the helper to close its dialog with SIGTERM, then kills it, and
// returns once the process is reaped.
func (h *helperApprover) stop(cmd *exec.Cmd, done <-chan error) {
	_ = cmd.Process.Signal(syscall.SIGTERM)
	grace := time.NewTimer(h.killGrace)
	defer grace.Stop()
	select {
	case <-done:
	case <-grace.C:
		_ = cmd.Process.Kill()
		<-done
	}
}

func classify(waitErr error, out *limitedBuffer) (Result, error) {
	code := exitApproved
	if waitErr != nil {
		var ee *exec.ExitError
		if !errors.As(waitErr, &ee) || ee.ExitCode() < 0 {
			return failClosed("helper did not exit cleanly"), fmt.Errorf("ownerauth: helper: %w", waitErr)
		}
		code = ee.ExitCode()
	}
	if out.overflow {
		return failClosed("helper output too large"), errors.New("ownerauth: helper output too large")
	}
	line := strings.TrimSuffix(out.buf.String(), "\n")
	if line == "" || strings.Contains(line, "\n") {
		return failClosed("helper output is not exactly one line"), fmt.Errorf("ownerauth: helper output is not one line (exit %d)", code)
	}
	var o helperOutput
	if err := json.Unmarshal([]byte(line), &o); err != nil {
		return failClosed("helper output is not valid JSON"), fmt.Errorf("ownerauth: parse helper output: %w", err)
	}
	if o.V != protocolVersion {
		return failClosed("unsupported helper protocol version"), fmt.Errorf("ownerauth: helper protocol v%d", o.V)
	}
	var want int
	res := Outcome(o.Result)
	switch res {
	case Approved:
		want = exitApproved
	case Denied, Timeout:
		want = exitDenied
	case Unavailable:
		want = exitUnavailable
	default:
		return failClosed("unexpected helper result"), fmt.Errorf("ownerauth: unexpected helper result %q", o.Result)
	}
	if code != want {
		return failClosed("helper result and exit code disagree"), fmt.Errorf("ownerauth: result %q with exit code %d", o.Result, code)
	}
	return Result{Outcome: res, Detail: cleanDetail(o.Detail)}, nil
}

func failClosed(detail string) Result { return Result{Outcome: Unavailable, Detail: detail} }

func validateReason(s string) error {
	if strings.TrimSpace(s) == "" {
		return errors.New("empty")
	}
	if !utf8.ValidString(s) {
		return errors.New("not valid UTF-8")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return errors.New("contains a control character")
		}
	}
	return nil
}

func cleanDetail(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if len(s) > maxDetail {
		s = strings.ToValidUTF8(s[:maxDetail], "")
	}
	return s
}

// limitedBuffer keeps at most max bytes and records whether it had to drop
// any. It never returns an error so the helper never blocks on a full pipe.
type limitedBuffer struct {
	buf      bytes.Buffer
	max      int
	overflow bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if room := l.max - l.buf.Len(); n > room {
		l.overflow = true
		p = p[:room]
	}
	l.buf.Write(p)
	return n, nil
}
