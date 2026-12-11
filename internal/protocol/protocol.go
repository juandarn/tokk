// Package protocol defines the wire format between the tokk client and daemon:
// one JSON request and one JSON response per connection, both with "v":1.
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Version is the schema version carried by every payload.
const Version = 1

// MaxMessage is the largest message either side reads or writes, in bytes.
const MaxMessage = 1 << 20

// Statuses and their exit codes (design section 3).
const (
	StatusOK           = "ok"
	StatusFailed       = "failed"
	StatusInvalidInput = "invalid_input"
	StatusDaemonError  = "daemon_error"
)

// Reason codes. Every non-ok response carries exactly one of these (or
// "http_<status>", see IsReason) in "reason", next to a human "message".
// Keep this list in step with the reason table in docs/design.md.
const (
	// failed
	ReasonDNS                = "dns"
	ReasonConnectionRefused  = "connection_refused"
	ReasonTLS                = "tls"
	ReasonTimeout            = "timeout"
	ReasonNetworkError       = "network_error"
	ReasonResponseTooLarge   = "response_too_large"
	ReasonBrowserUnavailable = "browser_unavailable"
	ReasonOutlineFailed      = "outline_failed"

	// invalid_input
	ReasonMissingSubcommand = "missing_subcommand"
	ReasonUnknownSubcommand = "unknown_subcommand"
	ReasonUsage             = "usage"
	ReasonUnknownFlag       = "unknown_flag"
	ReasonMissingFlagValue  = "missing_flag_value"
	ReasonBadFlagValue      = "bad_flag_value"
	ReasonMissingURL        = "missing_url"
	ReasonTooManyURLs       = "too_many_urls"
	ReasonInvalidURL        = "invalid_url"
	ReasonUnsupportedScheme = "unsupported_scheme"
	ReasonUnknownCommand    = "unknown_command"
	ReasonUnsupportedMode   = "unsupported_mode"
	ReasonUnsupportedFormat = "unsupported_format"
	ReasonBadPage           = "bad_page"
	ReasonEmptyMessage      = "empty_message"
	ReasonMalformedMessage  = "malformed_message"

	// daemon_error (version_mismatch is also used for invalid_input when the
	// daemon rejects a request)
	ReasonNotRunning            = "not_running"
	ReasonNoReply               = "no_reply"
	ReasonBadReply              = "bad_reply"
	ReasonVersionMismatch       = "version_mismatch"
	ReasonBrowserRelaunchFailed = "browser_relaunch_failed"
	ReasonBadAddress            = "bad_address"
	ReasonAutostartFailed       = "autostart_failed"
	ReasonStopFailed            = "stop_failed"
)

// Reasons lists every fixed reason code. http_<status> codes are matched by
// IsReason instead of being listed.
var Reasons = []string{
	ReasonDNS, ReasonConnectionRefused, ReasonTLS, ReasonTimeout, ReasonNetworkError,
	ReasonResponseTooLarge, ReasonBrowserUnavailable, ReasonOutlineFailed,
	ReasonMissingSubcommand, ReasonUnknownSubcommand, ReasonUsage, ReasonUnknownFlag,
	ReasonMissingFlagValue, ReasonBadFlagValue, ReasonMissingURL, ReasonTooManyURLs,
	ReasonInvalidURL, ReasonUnsupportedScheme, ReasonUnknownCommand, ReasonUnsupportedMode,
	ReasonUnsupportedFormat, ReasonBadPage, ReasonEmptyMessage, ReasonMalformedMessage,
	ReasonNotRunning, ReasonNoReply, ReasonBadReply, ReasonVersionMismatch,
	ReasonBrowserRelaunchFailed, ReasonBadAddress, ReasonAutostartFailed, ReasonStopFailed,
}

// IsReason reports whether r is a documented reason code: one of Reasons or
// http_<status> with a status from 400 to 599.
func IsReason(r string) bool {
	for _, k := range Reasons {
		if r == k {
			return true
		}
	}
	if s, ok := strings.CutPrefix(r, "http_"); ok {
		n, err := strconv.Atoi(s)
		return err == nil && strconv.Itoa(n) == s && n >= 400 && n <= 599
	}
	return false
}

// Error is a protocol-level failure with a machine-readable reason.
type Error struct {
	Reason  string
	Message string
}

func (e *Error) Error() string { return e.Message }

// Request is sent by the client.
type Request struct {
	V    int    `json:"v"`
	Cmd  string `json:"cmd"`
	Mode string `json:"mode,omitempty"`
	URL  string `json:"url,omitempty"`
	Page int    `json:"page,omitempty"` // 1-based; 0 means the first page
}

// Node is one outline entry. Name is untrusted page data.
type Node struct {
	Role  string `json:"role"`
	Name  string `json:"name,omitempty"`
	Level int    `json:"level,omitempty"`
}

// Response is returned by the daemon and printed by the client. Every
// response with a status other than ok carries a Reason and a Message.
type Response struct {
	V       int    `json:"v"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	URL     string `json:"url,omitempty"`
	Outline []Node `json:"outline,omitempty"`
	Tokens  int    `json:"tokens,omitempty"`
	// Unnamed counts interactive elements dropped because they have no name.
	Unnamed int `json:"unnamed,omitempty"`

	// Paging, present only when the outline spans more than one page.
	Truncated bool `json:"truncated,omitempty"`
	Page      int  `json:"page,omitempty"`
	Pages     int  `json:"pages,omitempty"`
	NextPage  int  `json:"next_page,omitempty"`
}

// MarshalJSON makes a successful response always carry "outline" (never null
// or absent, even when empty) and "tokens"; paging fields appear only when
// Pages > 1, with "truncated" always explicit. Error responses omit all of it.
func (r Response) MarshalJSON() ([]byte, error) {
	if r.Status != StatusOK {
		type plain Response
		return json.Marshal(plain(r))
	}
	nodes := r.Outline
	if nodes == nil {
		nodes = []Node{}
	}
	out := struct {
		V         int    `json:"v"`
		Status    string `json:"status"`
		URL       string `json:"url,omitempty"`
		Outline   []Node `json:"outline"`
		Tokens    int    `json:"tokens"`
		Unnamed   int    `json:"unnamed,omitempty"`
		Truncated *bool  `json:"truncated,omitempty"`
		Page      int    `json:"page,omitempty"`
		Pages     int    `json:"pages,omitempty"`
		NextPage  int    `json:"next_page,omitempty"`
	}{V: r.V, Status: r.Status, URL: r.URL, Outline: nodes, Tokens: r.Tokens, Unnamed: r.Unnamed}
	if r.Pages > 1 {
		out.Truncated, out.Page, out.Pages, out.NextPage = &r.Truncated, r.Page, r.Pages, r.NextPage
	}
	return json.Marshal(out)
}

// Encode writes v as a single JSON document followed by a newline.
func Encode(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

// Decode reads one JSON document into v and rejects any version other than 1.
// Unknown fields are ignored (additive changes stay compatible). v is *Request
// or *Response; failures are *Error.
func Decode(r io.Reader, v any) error {
	// Decode a single value without waiting for EOF, so a peer that keeps the
	// connection open for the reply is not blocked.
	dec := json.NewDecoder(io.LimitReader(r, MaxMessage))
	if err := dec.Decode(v); err != nil {
		var syn *json.SyntaxError
		var typ *json.UnmarshalTypeError
		switch {
		case errors.Is(err, io.EOF):
			return &Error{ReasonEmptyMessage, "empty message"}
		case errors.As(err, &syn), errors.As(err, &typ), errors.Is(err, io.ErrUnexpectedEOF):
			return &Error{ReasonMalformedMessage, fmt.Sprintf("malformed message: %v", err)}
		}
		return fmt.Errorf("read message: %w", err) // transport failure, not the peer's content
	}
	var ver int
	switch m := v.(type) {
	case *Request:
		ver = m.V
	case *Response:
		ver = m.V
	default:
		return fmt.Errorf("unsupported target %T", v)
	}
	if ver != Version {
		return &Error{ReasonVersionMismatch, fmt.Sprintf("unsupported protocol version %d", ver)}
	}
	return nil
}

// ExitCode maps a status to the process exit code.
func ExitCode(status string) int {
	switch status {
	case StatusOK:
		return 0
	case StatusInvalidInput:
		return 2
	case StatusDaemonError:
		return 6
	default:
		return 1
	}
}
