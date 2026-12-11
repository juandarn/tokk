package client

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/juandarn/tokk/internal/protocol"
)

// Stdin is where a "-" payload is read from. Tests replace it.
var Stdin io.Reader = os.Stdin

// parseFlags parses fs over args, allowing flags before and after the
// positional arguments, and returns the positionals. A non-nil int means the
// command is done (help or a usage error already printed).
func parseFlags(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) ([]string, *int) {
	var pos []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			code := 0
			if !errors.Is(err, flag.ErrHelp) {
				code = invalid(stdout, stderr, flagReason(err), err.Error())
			} else {
				fmt.Fprint(stdout, usage)
			}
			return nil, &code
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		rest = fs.Args()[1:]
	}
}

// payload resolves a payload flag: "-" is stdin, "@file" a file, "@@" an
// escaped leading "@", anything else the literal text.
func payload(v string) (string, *protocol.Error) {
	switch {
	case v == "-":
		b, err := io.ReadAll(io.LimitReader(Stdin, protocol.MaxMessage))
		if err != nil {
			return "", &protocol.Error{Reason: protocol.ReasonUnreadablePayload, Message: fmt.Sprintf("cannot read steps from stdin: %v", err)}
		}
		return string(b), nil
	case strings.HasPrefix(v, "@@"):
		return v[1:], nil
	case strings.HasPrefix(v, "@"):
		b, err := os.ReadFile(v[1:])
		if err != nil {
			return "", &protocol.Error{Reason: protocol.ReasonUnreadablePayload, Message: fmt.Sprintf("cannot read steps from %s: %v", v[1:], err)}
		}
		return string(b), nil
	}
	return v, nil
}

func actCmd(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("act", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	session := fs.String("session", getenv("TOKK_SESSION"), "session to act on; a new one is opened when empty")
	fs.StringVar(session, "s", getenv("TOKK_SESSION"), "shortcut for --session")
	steps := fs.String("steps", "", "steps JSON, @file or - for stdin")
	timeout := fs.Float64("timeout", 0, "budget of the whole act in seconds (default 30)")
	format := fs.String("format", "", "output format: json or text (default: text on a terminal, else json)")
	pos, done := parseFlags(fs, args, stdout, stderr)
	if done != nil {
		return *done
	}
	if len(pos) > 1 || (len(pos) == 1 && *steps != "") {
		return invalid(stdout, stderr, protocol.ReasonUsage, "give the steps once, as the argument or with --steps")
	}
	raw := *steps
	if len(pos) == 1 {
		raw = pos[0]
	}
	if raw == "" {
		return invalid(stdout, stderr, protocol.ReasonMissingSteps, "act needs steps: a JSON array, @file or - for stdin")
	}
	outFormat, ferr := resolveFormat(*format, getenv("TOKK_FORMAT"), stdout)
	if ferr != "" {
		return invalid(stdout, stderr, protocol.ReasonUnsupportedFormat, ferr)
	}
	text, perr := payload(raw)
	if perr != nil {
		return invalid(stdout, stderr, perr.Reason, perr.Message)
	}
	if strings.TrimSpace(text) == "" {
		return invalid(stdout, stderr, protocol.ReasonMissingSteps, "the steps payload is empty")
	}
	timeoutSet := false
	fs.Visit(func(f *flag.Flag) { timeoutSet = timeoutSet || f.Name == "timeout" })
	secs := *timeout
	if !timeoutSet {
		if env := getenv("TOKK_TIMEOUT"); env != "" {
			v, err := strconv.ParseFloat(env, 64)
			if err != nil {
				return invalid(stdout, stderr, protocol.ReasonBadTimeout, fmt.Sprintf("TOKK_TIMEOUT must be a number of seconds, got %q", env))
			}
			secs, timeoutSet = v, true
		}
	}
	req := protocol.Request{V: protocol.Version, Cmd: "act", Session: *session, Steps: protocol.RawJSON(text)}
	deadline := callDeadline
	if timeoutSet {
		if secs <= 0 {
			return invalid(stdout, stderr, protocol.ReasonBadTimeout, "timeout must be a positive number of seconds")
		}
		req.TimeoutMS = int(secs * 1000)
		deadline = max(callDeadline, time.Duration(secs*float64(time.Second))+30*time.Second)
	}
	return exchange(req, deadline, getenv, outFormat, stdout, stderr)
}

func sessionCmd(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("session", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	format := fs.String("format", "", "output format: json or text (default: text on a terminal, else json)")
	pos, done := parseFlags(fs, args, stdout, stderr)
	if done != nil {
		return *done
	}
	if len(pos) == 0 {
		return invalid(stdout, stderr, protocol.ReasonMissingSubcommand, "missing subcommand; valid: open, close, list")
	}
	outFormat, ferr := resolveFormat(*format, getenv("TOKK_FORMAT"), stdout)
	if ferr != "" {
		return invalid(stdout, stderr, protocol.ReasonUnsupportedFormat, ferr)
	}
	req := protocol.Request{V: protocol.Version, Cmd: "session", Op: pos[0]}
	switch pos[0] {
	case "open", "list":
		if len(pos) > 1 {
			return invalid(stdout, stderr, protocol.ReasonUsage, "usage: tokk session "+pos[0])
		}
	case "close":
		if len(pos) > 2 {
			return invalid(stdout, stderr, protocol.ReasonUsage, "usage: tokk session close <id>")
		}
		if len(pos) == 2 {
			req.Session = pos[1]
		}
	default:
		return invalid(stdout, stderr, protocol.ReasonUnknownSubcommand, fmt.Sprintf("unknown subcommand %q; valid: open, close, list", pos[0]))
	}
	return exchange(req, callDeadline, getenv, outFormat, stdout, stderr)
}

// exchange sends req, prints the single JSON result (or its text form) and
// returns the exit code of its status.
func exchange(req protocol.Request, deadline time.Duration, getenv func(string) string, format string, stdout, stderr io.Writer) int {
	resp, err := call(getenv, req, deadline)
	if err != nil {
		fmt.Fprintf(stderr, "tokk: %s\n", err.Message)
		resp = protocol.Response{V: protocol.Version, Status: protocol.StatusDaemonError, Reason: err.Reason, Message: err.Message}
	} else if resp.Status != protocol.StatusOK {
		if resp.Reason == "" {
			resp.Reason = protocol.ReasonBadReply
			resp.Message = fmt.Sprintf("daemon answered status %q without a reason", resp.Status)
		}
		fmt.Fprintf(stderr, "tokk: %s: %s\n", resp.Status, resp.Message)
	}
	render(stdout, format, resp)
	return protocol.ExitCode(resp.Status)
}

// renderAct prints an act result as compact text.
func renderAct(w io.Writer, resp protocol.Response) {
	fmt.Fprintf(w, "%s session=%s change=%s\n", resp.Status, resp.Session, resp.Change)
	for _, s := range resp.Steps {
		if s.Reason != "" {
			fmt.Fprintf(w, "%d %s %s (%s)\n", s.I, s.Step, s.Status, s.Reason)
		} else {
			fmt.Fprintf(w, "%d %s %s\n", s.I, s.Step, s.Status)
		}
	}
	if st := resp.State; st != nil {
		fmt.Fprintf(w, "url %s\n", st.URL)
		for _, d := range st.Diff {
			fmt.Fprintf(w, "%s %s %q", d.Op, d.Role, d.Name)
			if d.Was != "" {
				fmt.Fprintf(w, " (was %q)", d.Was)
			}
			if d.State != "" {
				fmt.Fprintf(w, " [%s]", d.State)
			}
			fmt.Fprintln(w)
		}
		for _, n := range st.Outline {
			fmt.Fprintf(w, "%s %q\n", n.Role, n.Name)
		}
		for _, c := range st.Candidates {
			fmt.Fprintf(w, "candidate %s %q nth=%d\n", c.Role, c.Name, c.Nth)
		}
		for _, c := range st.Closest {
			fmt.Fprintf(w, "closest %q\n", c)
		}
	}
	if resp.Truncated {
		fmt.Fprintf(w, "# truncated: %d pages; next: --page %d\n", resp.Pages, resp.NextPage)
	}
}
