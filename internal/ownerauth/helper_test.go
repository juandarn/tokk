package ownerauth

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

var fakeHelperPath string

func TestMain(m *testing.M) {
	code := func() int {
		dir, err := os.MkdirTemp("", "ownerauth-fake")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer os.RemoveAll(dir)
		fakeHelperPath = filepath.Join(dir, "fakehelper")
		out, err := exec.Command("go", "build", "-o", fakeHelperPath, "./testdata/fakehelper").CombinedOutput()
		if err != nil {
			fmt.Fprintf(os.Stderr, "build fake helper: %v\n%s", err, out)
			return 1
		}
		return m.Run()
	}()
	os.Exit(code)
}

func newFake(mode string, opts ...Option) Approver {
	opts = append([]Option{WithEnv([]string{"FAKE_MODE=" + mode})}, opts...)
	return NewHelperApprover(fakeHelperPath, opts...)
}

func TestApproveScriptedOutcomes(t *testing.T) {
	tests := []struct {
		name string
		mode string
		want Result
	}{
		{"approved", "approved", Result{Approved, "ok"}},
		{"denied", "denied", Result{Denied, "user cancel"}},
		{"timeout", "timeout", Result{Timeout, "timed out"}},
		{"unavailable", "unavailable", Result{Unavailable, "LAError -1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newFake(tt.mode).Approve(context.Background(), "Pay now", 3*time.Second)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestApproveFailsClosed(t *testing.T) {
	tests := []struct {
		name string
		mode string
	}{
		{"garbage output", "garbage"},
		{"empty output", "empty"},
		{"two result lines", "two_lines"},
		{"unsupported version", "bad_version"},
		{"unknown result value", "unknown_result"},
		{"approved with denial exit code", "approved_wrong_exit"},
		{"denied with zero exit code", "denied_exit0"},
		{"crash without output", "crash"},
		{"crash after printing approved", "crash_after_approved"},
		{"oversized output", "huge"},
		{"approved padded past the output cap", "approved_padded"},
		{"unknown fake mode", "no_such_mode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newFake(tt.mode).Approve(context.Background(), "Pay now", 3*time.Second)
			if err == nil {
				t.Fatal("expected an error")
			}
			if got.Outcome != Unavailable {
				t.Fatalf("outcome = %q, want unavailable (fail closed)", got.Outcome)
			}
			if got.Detail == "" {
				t.Fatal("detail must explain the failure")
			}
		})
	}
}

func TestApproveHelperMissing(t *testing.T) {
	a := NewHelperApprover(filepath.Join(t.TempDir(), "nope"))
	got, err := a.Approve(context.Background(), "Pay now", time.Second)
	if err == nil || got.Outcome != Unavailable {
		t.Fatalf("got %+v, %v; want unavailable and an error", got, err)
	}
}

func TestApproveHelperNotExecutable(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tokk-approve")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewHelperApprover(p).Approve(context.Background(), "Pay now", time.Second)
	if err == nil || got.Outcome != Unavailable {
		t.Fatalf("got %+v, %v; want unavailable and an error", got, err)
	}
}

func TestApproveRejectsBadInputWithoutRunningHelper(t *testing.T) {
	tests := []struct {
		name    string
		reason  string
		timeout time.Duration
	}{
		{"empty reason", "", time.Second},
		{"blank reason", "   ", time.Second},
		{"control char in reason", "a\x00b", time.Second},
		{"newline in reason", "a\nb", time.Second},
		{"invalid utf8", "a\xffb", time.Second},
		{"zero timeout", "Pay now", 0},
		{"negative timeout", "Pay now", -time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The path does not exist: a helper run would give a different detail.
			a := NewHelperApprover("/nonexistent/helper")
			got, err := a.Approve(context.Background(), tt.reason, tt.timeout)
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("err = %v, want ErrInvalidInput", err)
			}
			if got.Outcome != Unavailable {
				t.Fatalf("outcome = %q, want unavailable", got.Outcome)
			}
		})
	}
}

func TestApprovePassesReasonAndTimeoutAsArgs(t *testing.T) {
	tests := []struct {
		name    string
		reason  string
		timeout time.Duration
		want    string
	}{
		{"whole seconds", "Pay now", 3 * time.Second, "--reason|Pay now|--timeout|3"},
		{"fractional seconds", "Pay now", 1500 * time.Millisecond, "--reason|Pay now|--timeout|1.5"},
		{"reason that looks like a flag", "--timeout 99", 2 * time.Second, "--reason|--timeout 99|--timeout|2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newFake("echo_args").Approve(context.Background(), tt.reason, tt.timeout)
			if err != nil {
				t.Fatal(err)
			}
			if got.Outcome != Denied || got.Detail != tt.want {
				t.Fatalf("got %+v, want denied with detail %q", got, tt.want)
			}
		})
	}
}

// readyWriter signals once the fake helper printed "ready" on stderr, meaning
// its signal handler is installed. This avoids sleeping before cancelling.
func readyStderr(t *testing.T) (io.Writer, <-chan struct{}) {
	t.Helper()
	pr, pw := io.Pipe()
	ready := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		closed := false
		for sc.Scan() {
			if sc.Text() == "ready" && !closed {
				close(ready)
				closed = true
			}
		}
	}()
	t.Cleanup(func() { pw.Close() })
	return pw, ready
}

func approveAsync(a Approver, ctx context.Context, timeout time.Duration) <-chan struct {
	res Result
	err error
} {
	ch := make(chan struct {
		res Result
		err error
	}, 1)
	go func() {
		r, err := a.Approve(ctx, "Pay now", timeout)
		ch <- struct {
			res Result
			err error
		}{r, err}
	}()
	return ch
}

func waitResult(t *testing.T, ch <-chan struct {
	res Result
	err error
}) (Result, error) {
	t.Helper()
	select {
	case r := <-ch:
		return r.res, r.err
	case <-time.After(10 * time.Second):
		t.Fatal("Approve did not return: helper was not stopped")
		return Result{}, nil
	}
}

func TestApproveContextCancelSendsSIGTERM(t *testing.T) {
	stderr, ready := readyStderr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// A long kill grace proves the helper stopped from SIGTERM, not SIGKILL.
	a := newFake("hang", WithStderr(stderr), WithKillGrace(time.Minute))
	ch := approveAsync(a, ctx, time.Minute)
	<-ready
	cancel()
	got, err := waitResult(t, ch)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got.Outcome != Cancelled {
		t.Fatalf("outcome = %q, want cancelled", got.Outcome)
	}
}

func TestApproveContextCancelKillsStubbornHelper(t *testing.T) {
	stderr, ready := readyStderr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := newFake("stubborn", WithStderr(stderr), WithKillGrace(50*time.Millisecond))
	ch := approveAsync(a, ctx, time.Minute)
	<-ready
	cancel()
	got, err := waitResult(t, ch)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got.Outcome != Cancelled {
		t.Fatalf("outcome = %q, want cancelled", got.Outcome)
	}
}

func TestApproveCancelNeverReturnsApproved(t *testing.T) {
	stderr, ready := readyStderr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := newFake("hang_then_approve_on_term", WithStderr(stderr), WithKillGrace(time.Minute))
	ch := approveAsync(a, ctx, time.Minute)
	<-ready
	cancel()
	got, _ := waitResult(t, ch)
	if got.Outcome == Approved {
		t.Fatal("an approval that races with cancellation must not count")
	}
	if got.Outcome != Cancelled {
		t.Fatalf("outcome = %q, want cancelled", got.Outcome)
	}
}

func TestApproveAlreadyCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := newFake("approved").Approve(ctx, "Pay now", time.Second)
	if !errors.Is(err, context.Canceled) || got.Outcome != Cancelled {
		t.Fatalf("got %+v, %v; want cancelled and context.Canceled", got, err)
	}
}

func TestApproveKillsHelperThatOverrunsItsOwnTimeout(t *testing.T) {
	// The helper is told 100ms and hangs ignoring SIGTERM. The approver must
	// not trust it to honor the timeout: it stops it after timeout + slack.
	a := newFake("stubborn", WithDeadlineSlack(50*time.Millisecond), WithKillGrace(50*time.Millisecond))
	got, err := a.Approve(context.Background(), "Pay now", 100*time.Millisecond)
	if err == nil {
		t.Fatal("expected an error")
	}
	if got.Outcome != Unavailable {
		t.Fatalf("outcome = %q, want unavailable (fail closed)", got.Outcome)
	}
}

func TestApproveDoesNotLeakHelperProcess(t *testing.T) {
	stderr, ready := readyStderr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := newFake("stubborn", WithStderr(stderr), WithKillGrace(20*time.Millisecond))
	ch := approveAsync(a, ctx, time.Minute)
	<-ready
	cancel()
	waitResult(t, ch)
	// Approve returning means Wait reaped the child; a second call must work.
	got, err := newFake("approved").Approve(context.Background(), "Pay now", time.Second)
	if err != nil || got.Outcome != Approved {
		t.Fatalf("approver unusable after a kill: %+v, %v", got, err)
	}
}
