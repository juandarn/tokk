package client

import (
	"flag"
	"fmt"
	"io"

	"github.com/juandarn/tokk/internal/protocol"
)

// handoffCmd is `tokk handoff [open|done|cancel] -s SESSION`.
func handoffCmd(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("handoff", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	session := fs.String("session", getenv("TOKK_SESSION"), "session to hand to the owner")
	fs.StringVar(session, "s", getenv("TOKK_SESSION"), "shortcut for --session")
	format := fs.String("format", "", "output format: json or text (default: text on a terminal, else json)")
	pos, done := parseFlags(fs, args, stdout, stderr)
	if done != nil {
		return *done
	}
	op := "open"
	if len(pos) > 0 {
		op = pos[0]
	}
	switch {
	case len(pos) > 1:
		return invalid(stdout, stderr, protocol.ReasonUsage, "usage: tokk handoff [open|done|cancel] -s SESSION")
	case op != "open" && op != "done" && op != "cancel":
		return invalid(stdout, stderr, protocol.ReasonUnknownSubcommand, fmt.Sprintf("unknown subcommand %q; valid: open, done, cancel", op))
	case *session == "":
		return invalid(stdout, stderr, protocol.ReasonMissingSession, "handoff needs a session: -s SESSION")
	}
	outFormat, ferr := resolveFormat(*format, getenv("TOKK_FORMAT"), stdout)
	if ferr != "" {
		return invalid(stdout, stderr, protocol.ReasonUnsupportedFormat, ferr)
	}
	return exchange(protocol.Request{V: protocol.Version, Cmd: "handoff", Op: op, Session: *session}, callDeadline, getenv, outFormat, stdout, stderr)
}
