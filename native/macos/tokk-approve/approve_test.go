//go:build darwin

package tokkapprove

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var helperPath string

// TestMain builds the helper once. Only non-interactive paths are tested: no
// test may open a real LocalAuthentication dialog.
func TestMain(m *testing.M) {
	code := func() int {
		if _, err := exec.LookPath("swiftc"); err != nil {
			fmt.Fprintln(os.Stderr, "swiftc not found, skipping tokk-approve tests")
			return 0
		}
		dir, err := os.MkdirTemp("", "tokk-approve")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer os.RemoveAll(dir)
		helperPath = filepath.Join(dir, "tokk-approve")
		out, err := exec.Command("swiftc", "-O", "-o", helperPath, "main.swift").CombinedOutput()
		if err != nil {
			fmt.Fprintf(os.Stderr, "swiftc: %v\n%s", err, out)
			return 1
		}
		return m.Run()
	}()
	os.Exit(code)
}

type run struct {
	stdout string
	stderr string
	exit   int
}

func start(t *testing.T, env []string, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, helperPath, args...)
	cmd.Env = append(os.Environ(), env...)
	return cmd
}

func execute(t *testing.T, env []string, args ...string) run {
	t.Helper()
	cmd := start(t, env, args...)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run helper: %v", err)
	}
	return run{so.String(), se.String(), code}
}

type reply struct {
	V      int    `json:"v"`
	Result string `json:"result"`
	Detail string `json:"detail"`
}

func oneJSONLine(t *testing.T, stdout string) reply {
	t.Helper()
	if !strings.HasSuffix(stdout, "\n") || strings.Count(stdout, "\n") != 1 {
		t.Fatalf("stdout must be exactly one line, got %q", stdout)
	}
	var r reply
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		t.Fatalf("stdout is not JSON: %q: %v", stdout, err)
	}
	if r.V != 1 {
		t.Fatalf("v = %d, want 1", r.V)
	}
	return r
}

func TestHelp(t *testing.T) {
	for _, flag := range []string{"--help", "-h"} {
		t.Run(flag, func(t *testing.T) {
			r := execute(t, nil, flag)
			if r.exit != 0 {
				t.Fatalf("exit = %d, want 0", r.exit)
			}
			if !strings.Contains(r.stdout, "Usage: tokk-approve --reason") || !strings.Contains(r.stdout, "--timeout") {
				t.Fatalf("usage missing: %q", r.stdout)
			}
		})
	}
}

func TestInvalidArgsExit2WithJSON(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"no args", nil},
		{"missing timeout", []string{"--reason", "Pay now"}},
		{"missing reason", []string{"--timeout", "3"}},
		{"reason without value", []string{"--timeout", "3", "--reason"}},
		{"timeout without value", []string{"--reason", "Pay now", "--timeout"}},
		{"timeout not a number", []string{"--reason", "Pay now", "--timeout", "abc"}},
		{"timeout nan", []string{"--reason", "Pay now", "--timeout", "nan"}},
		{"timeout inf", []string{"--reason", "Pay now", "--timeout", "inf"}},
		{"timeout zero", []string{"--reason", "Pay now", "--timeout", "0"}},
		{"timeout negative", []string{"--reason", "Pay now", "--timeout", "-1"}},
		{"timeout too large", []string{"--reason", "Pay now", "--timeout", "99999"}},
		{"empty reason", []string{"--reason", "", "--timeout", "3"}},
		{"reason only control chars", []string{"--reason", "\x01\x02\x1b", "--timeout", "3"}},
		{"reason only whitespace", []string{"--reason", " \n\t ", "--timeout", "3"}},
		{"unknown flag", []string{"--reason", "Pay now", "--timeout", "3", "--yes"}},
		{"positional argument", []string{"--reason", "Pay now", "--timeout", "3", "extra"}},
		{"duplicate reason", []string{"--reason", "a", "--reason", "b", "--timeout", "3"}},
		{"duplicate timeout", []string{"--reason", "a", "--timeout", "3", "--timeout", "4"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := execute(t, []string{"TOKK_APPROVE_DRY_UNAVAILABLE=1"}, tt.args...)
			if r.exit != 2 {
				t.Fatalf("exit = %d, want 2 (stdout %q)", r.exit, r.stdout)
			}
			got := oneJSONLine(t, r.stdout)
			if got.Result != "invalid_input" || got.Detail == "" {
				t.Fatalf("got %+v, want invalid_input with a detail", got)
			}
		})
	}
}

func TestReasonIsSanitized(t *testing.T) {
	tests := []struct {
		name   string
		reason string
		want   string
	}{
		{"plain", "Pay now", "Pay now"},
		{"newline and tab become spaces", "a\nb\tc", "a b c"},
		{"other control chars dropped", "a\x07b\x1b[31mc", "ab[31mc"},
		{"bidi override dropped", "a‮b", "ab"},
		{"whitespace collapsed and trimmed", "  lots   of    space ", "lots of space"},
		{"capped at 200 characters", strings.Repeat("x", 300), strings.Repeat("x", 200)},
		{"cap counts characters not bytes", strings.Repeat("é", 250), strings.Repeat("é", 200)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := execute(t, []string{"TOKK_APPROVE_DRY_UNAVAILABLE=1"}, "--reason", tt.reason, "--timeout", "1")
			got := oneJSONLine(t, r.stdout)
			_, after, ok := strings.Cut(got.Detail, "reason=")
			if !ok {
				t.Fatalf("dry-run detail must show the sanitized reason, got %q", got.Detail)
			}
			if after != tt.want {
				t.Fatalf("sanitized reason = %q, want %q", after, tt.want)
			}
		})
	}
}

func TestDryUnavailable(t *testing.T) {
	r := execute(t, []string{"TOKK_APPROVE_DRY_UNAVAILABLE=1"}, "--reason", "Pay now", "--timeout", "1")
	if r.exit != 10 {
		t.Fatalf("exit = %d, want 10", r.exit)
	}
	got := oneJSONLine(t, r.stdout)
	if got.Result != "unavailable" || got.Detail == "" {
		t.Fatalf("got %+v", got)
	}
}

func TestTimeoutClosesDialogAndReportsTimeout(t *testing.T) {
	begin := time.Now()
	r := execute(t, []string{"TOKK_APPROVE_DRY_HANG=1"}, "--reason", "Pay now", "--timeout", "1")
	if r.exit != 3 {
		t.Fatalf("exit = %d, want 3", r.exit)
	}
	if got := oneJSONLine(t, r.stdout); got.Result != "timeout" {
		t.Fatalf("got %+v, want timeout", got)
	}
	if el := time.Since(begin); el > 10*time.Second {
		t.Fatalf("took %v, the timeout was not enforced", el)
	}
}

func TestSIGTERMInvalidatesAndReportsCancelled(t *testing.T) {
	cmd := start(t, []string{"TOKK_APPROVE_DRY_HANG=1"}, "--reason", "Pay now", "--timeout", "600")
	var so bytes.Buffer
	cmd.Stdout = &so
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// "ready" means the signal handler is installed: no sleep needed.
	if sc := bufio.NewScanner(stderr); !sc.Scan() || sc.Text() != "ready" {
		t.Fatalf("helper did not report ready: %q", sc.Text())
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 143 {
		t.Fatalf("exit = %v, want 143", err)
	}
	if got := oneJSONLine(t, so.String()); got.Result != "cancelled" {
		t.Fatalf("got %+v, want cancelled", got)
	}
	if strings.TrimSpace(so.String()) != `{"v":1,"result":"cancelled"}` {
		t.Fatalf("cancelled line must be exactly the contract, got %q", so.String())
	}
}
