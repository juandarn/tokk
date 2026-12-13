// Package protocol defines the wire format between the tokk client and daemon:
// one JSON request and one JSON response per connection, both with "v":1.
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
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
	StatusDenied       = "denied"
	StatusAmbiguous    = "ambiguous"
	StatusSessionError = "session_error"
	StatusDaemonError  = "daemon_error"
	StatusPartial      = "partial"
	StatusBusy         = "busy"
)

// Change kinds of an act result.
const (
	ChangeDiff    = "diff"
	ChangeOutline = "outline"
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
	ReasonWall               = "wall" // navigation ended on a captcha, login, verification or block; see Kind

	// failed (nothing to outline; partial when an act ran other steps)
	ReasonEmptyPage   = "empty_page"
	ReasonNotRendered = "not_rendered"
	ReasonNoOutline   = "no_outline"

	// failed (act steps; a failed step after others ran makes the act partial)
	ReasonTargetNotFound = "target_not_found"
	ReasonNotVisible     = "not_visible"
	ReasonDisabled       = "disabled"
	ReasonCovered        = "covered"
	ReasonNotStable      = "not_stable"
	ReasonNotEditable    = "not_editable"
	ReasonNotASelect     = "not_a_select"
	ReasonOptionNotFound = "option_not_found"
	ReasonOptionDisabled = "option_disabled"
	ReasonWaitTimeout    = "wait_timeout"
	ReasonStaleTarget    = "stale_target"

	// invalid_input (act payload and session commands)
	ReasonMissingSteps      = "missing_steps"
	ReasonUnreadablePayload = "unreadable_payload"
	ReasonBadSteps          = "bad_steps"
	ReasonEmptySteps        = "empty_steps"
	ReasonUnknownStep       = "unknown_step"
	ReasonUnsupportedStep   = "unsupported_step"
	ReasonBadStep           = "bad_step"
	ReasonUnknownKey        = "unknown_key"
	ReasonBadTimeout        = "bad_timeout"
	ReasonMissingSession    = "missing_session"

	// session_error, busy, ambiguous, denied
	ReasonSessionNotFound  = "session_not_found"
	ReasonSessionExpired   = "session_expired"
	ReasonSessionLimit     = "session_limit"
	ReasonSessionLost      = "session_lost"
	ReasonSessionBusy      = "session_busy"
	ReasonHandoff          = "handoff" // busy: the owner has the session in a visible window
	ReasonNoHandoff        = "no_handoff"
	ReasonAmbiguousTarget  = "ambiguous_target"
	ReasonApprovalNotReady = "approval_not_implemented"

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

// Wall kinds: the "kind" of a failure with reason "wall".
const (
	KindCaptcha      = "captcha"
	KindLogin        = "login"
	KindVerification = "verification"
	KindBlocked      = "blocked"
)

// Reasons lists every fixed reason code. http_<status> codes are matched by
// IsReason instead of being listed.
var Reasons = []string{
	ReasonDNS, ReasonConnectionRefused, ReasonTLS, ReasonTimeout, ReasonNetworkError,
	ReasonResponseTooLarge, ReasonBrowserUnavailable, ReasonOutlineFailed, ReasonWall,
	ReasonEmptyPage, ReasonNotRendered, ReasonNoOutline,
	ReasonMissingSubcommand, ReasonUnknownSubcommand, ReasonUsage, ReasonUnknownFlag,
	ReasonMissingFlagValue, ReasonBadFlagValue, ReasonMissingURL, ReasonTooManyURLs,
	ReasonInvalidURL, ReasonUnsupportedScheme, ReasonUnknownCommand, ReasonUnsupportedMode,
	ReasonUnsupportedFormat, ReasonBadPage, ReasonEmptyMessage, ReasonMalformedMessage,
	ReasonNotRunning, ReasonNoReply, ReasonBadReply, ReasonVersionMismatch,
	ReasonBrowserRelaunchFailed, ReasonBadAddress, ReasonAutostartFailed, ReasonStopFailed,
	ReasonTargetNotFound, ReasonNotVisible, ReasonDisabled, ReasonCovered, ReasonNotStable,
	ReasonNotEditable, ReasonNotASelect, ReasonOptionNotFound, ReasonOptionDisabled,
	ReasonWaitTimeout, ReasonStaleTarget,
	ReasonMissingSteps, ReasonUnreadablePayload, ReasonBadSteps, ReasonEmptySteps,
	ReasonUnknownStep, ReasonUnsupportedStep, ReasonBadStep, ReasonUnknownKey,
	ReasonBadTimeout, ReasonMissingSession,
	ReasonSessionNotFound, ReasonSessionExpired, ReasonSessionLimit, ReasonSessionLost,
	ReasonSessionBusy, ReasonHandoff, ReasonNoHandoff, ReasonAmbiguousTarget, ReasonApprovalNotReady,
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
	Kind    string // set with reason "wall"
}

func (e *Error) Error() string { return e.Message }

// Request is sent by the client.
type Request struct {
	V    int    `json:"v"`
	Cmd  string `json:"cmd"`
	Mode string `json:"mode,omitempty"`
	URL  string `json:"url,omitempty"`
	Page int    `json:"page,omitempty"` // 1-based; 0 means the first page

	// Query and Budget shape the text view: rank blocks by Query within Budget tokens.
	Query  string `json:"query,omitempty"`
	Budget int    `json:"budget,omitempty"`

	// Session commands and act. Op is open, close or list for Cmd "session",
	// and open, done or cancel for Cmd "handoff".
	Op        string  `json:"op,omitempty"`
	Session   string  `json:"session,omitempty"`
	Steps     RawJSON `json:"steps,omitempty"`
	TimeoutMS int     `json:"timeout_ms,omitempty"`
}

// RawJSON is a JSON document embedded as is. Unlike json.RawMessage it keeps
// Request comparable.
type RawJSON string

// MarshalJSON writes valid JSON unchanged and anything else as a JSON string,
// so the daemon can reject the text with a reason instead of the client
// failing to send it.
func (j RawJSON) MarshalJSON() ([]byte, error) {
	if j == "" {
		return []byte("null"), nil
	}
	if json.Valid([]byte(j)) {
		return []byte(j), nil
	}
	return json.Marshal(string(j))
}

// UnmarshalJSON keeps a document unchanged and unquotes a JSON string.
func (j *RawJSON) UnmarshalJSON(b []byte) error {
	var s string
	if len(b) > 0 && b[0] == '"' && json.Unmarshal(b, &s) == nil {
		*j = RawJSON(s)
		return nil
	}
	*j = RawJSON(b)
	return nil
}

// Node is one outline entry. Name is untrusted page data.
type Node struct {
	Role  string `json:"role"`
	Name  string `json:"name,omitempty"`
	Level int    `json:"level,omitempty"`
}

// NotePageNotSettled says the page was still loading or changing.
const NotePageNotSettled = "page_not_settled"

// HintPageNotSettled explains NotePageNotSettled to an agent that has never
// seen the code. It is fixed text, never derived from the page.
const HintPageNotSettled = "The page was still loading when it was read, so parts may be missing. " +
	"If something you need is not there, read again with a larger --timeout (for example --timeout 60) or add a wait step for the text you expect."

// hint is the plain-language line for the notes, or "" when none needs one.
func hint(notes []string) string {
	if slices.Contains(notes, NotePageNotSettled) {
		return HintPageNotSettled
	}
	return ""
}

// Response is returned by the daemon and printed by the client. Every
// response with a status other than ok carries a Reason and a Message.
type Response struct {
	V      int    `json:"v"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	// Kind refines reason "wall": captcha, login, verification or blocked.
	Kind    string `json:"kind,omitempty"`
	Message string `json:"message,omitempty"`
	URL     string `json:"url,omitempty"`
	Outline []Node `json:"outline,omitempty"`
	// Text is the text view of a page; Shown and Total count its blocks.
	Text   string `json:"text,omitempty"`
	Tokens int    `json:"tokens,omitempty"`
	Shown  int    `json:"shown,omitempty"`
	Total  int    `json:"total,omitempty"`
	// Unnamed counts interactive elements dropped because they have no name.
	Unnamed int `json:"unnamed,omitempty"`

	// Paging, present only when the outline spans more than one page.
	Truncated bool `json:"truncated,omitempty"`
	Page      int  `json:"page,omitempty"`
	Pages     int  `json:"pages,omitempty"`
	NextPage  int  `json:"next_page,omitempty"`

	// Sessions and act. Session is also set on a read of a session. A response
	// with Steps is an act result; one with Sessions is a session list; one
	// with only Session (and no URL or outline) is a session open or close.
	Session  string        `json:"session,omitempty"`
	Sessions []SessionInfo `json:"sessions,omitempty"`
	Change   string        `json:"change,omitempty"`
	Steps    []StepResult  `json:"steps,omitempty"`
	Notes    []string      `json:"notes,omitempty"`
	// Handoff is open, done or cancelled on the answer to a hand-off command.
	Handoff string `json:"handoff,omitempty"`
	// State is the act "page" object. Everything from the page goes in here.
	State *PageState `json:"-"`
}

// SessionInfo is one row of `session list`.
type SessionInfo struct {
	Session     string `json:"session"`
	URL         string `json:"url"`
	IdleSeconds int    `json:"idle_s"`
}

// StepResult is the outcome of one act step.
type StepResult struct {
	I       int    `json:"i"`
	Step    string `json:"step"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// DiffEntry is one change of the page since the end of the previous act.
// Op is "+" (added), "-" (removed) or "~" (changed). Untrusted page data.
type DiffEntry struct {
	Op    string `json:"op"`
	Role  string `json:"role"`
	Name  string `json:"name,omitempty"`
	State string `json:"state,omitempty"`
	Was   string `json:"was,omitempty"` // previous name when only the name changed
}

// Candidate is one element an ambiguous target could mean. Nth is its 1-based
// position among the elements with the same role and name, in document order.
type Candidate struct {
	Role string `json:"role"`
	Name string `json:"name"`
	Nth  int    `json:"nth"`
}

// PageState is the "page" object of an act result: everything that comes from
// the page, kept apart from the daemon's own fields. Untrusted.
type PageState struct {
	URL        string      `json:"url"`
	Diff       []DiffEntry `json:"diff,omitempty"`
	Outline    []Node      `json:"outline,omitempty"`
	Candidates []Candidate `json:"candidates,omitempty"`
	Closest    []string    `json:"closest,omitempty"`
	CoveredBy  string      `json:"covered_by,omitempty"`
}

// MarshalJSON picks the wire shape (act, session list, session open/close, or
// read). A successful read always carries "outline" and "tokens"; paging only
// when Pages > 1, then with "truncated" explicit.
func (r Response) MarshalJSON() ([]byte, error) {
	switch {
	case r.Steps != nil:
		return r.marshalAct()
	case r.Status == StatusOK && r.Handoff != "":
		return json.Marshal(struct {
			V       int    `json:"v"`
			Status  string `json:"status"`
			Session string `json:"session"`
			Handoff string `json:"handoff"`
			URL     string `json:"url"`
			Message string `json:"message"`
		}{r.V, r.Status, r.Session, r.Handoff, r.URL, r.Message})
	case r.Status == StatusOK && r.Sessions != nil:
		return json.Marshal(struct {
			V        int           `json:"v"`
			Status   string        `json:"status"`
			Sessions []SessionInfo `json:"sessions"`
		}{r.V, r.Status, r.Sessions})
	case r.Status == StatusOK && r.Session != "" && r.Outline == nil && r.URL == "":
		return json.Marshal(struct {
			V       int    `json:"v"`
			Status  string `json:"status"`
			Session string `json:"session"`
		}{r.V, r.Status, r.Session})
	}
	if r.Status != StatusOK {
		type plain Response
		return json.Marshal(struct {
			plain
			State *PageState `json:"page,omitempty"`
		}{plain(r), r.State})
	}
	if r.Text != "" {
		return json.Marshal(struct {
			V         int      `json:"v"`
			Status    string   `json:"status"`
			Session   string   `json:"session,omitempty"`
			URL       string   `json:"url,omitempty"`
			Notes     []string `json:"notes,omitempty"`
			Text      string   `json:"text"`
			Tokens    int      `json:"tokens"`
			Shown     int      `json:"shown"`
			Total     int      `json:"total"`
			Truncated bool     `json:"truncated"`
		}{r.V, r.Status, r.Session, r.URL, r.Notes, r.Text, r.Tokens, r.Shown, r.Total, r.Truncated})
	}
	nodes := r.Outline
	if nodes == nil {
		nodes = []Node{}
	}
	out := struct {
		V         int      `json:"v"`
		Status    string   `json:"status"`
		Session   string   `json:"session,omitempty"`
		URL       string   `json:"url,omitempty"`
		Notes     []string `json:"notes,omitempty"`
		Hint      string   `json:"hint,omitempty"`
		Outline   []Node   `json:"outline"`
		Tokens    int      `json:"tokens"`
		Unnamed   int      `json:"unnamed,omitempty"`
		Truncated *bool    `json:"truncated,omitempty"`
		Page      int      `json:"page,omitempty"`
		Pages     int      `json:"pages,omitempty"`
		NextPage  int      `json:"next_page,omitempty"`
	}{V: r.V, Status: r.Status, Session: r.Session, URL: r.URL, Notes: r.Notes, Hint: hint(r.Notes), Outline: nodes, Tokens: r.Tokens, Unnamed: r.Unnamed}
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
			return &Error{Reason: ReasonEmptyMessage, Message: "empty message"}
		case errors.As(err, &syn), errors.As(err, &typ), errors.Is(err, io.ErrUnexpectedEOF):
			return &Error{Reason: ReasonMalformedMessage, Message: fmt.Sprintf("malformed message: %v", err)}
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
		return &Error{Reason: ReasonVersionMismatch, Message: fmt.Sprintf("unsupported protocol version %d", ver)}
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
	case StatusDenied:
		return 3
	case StatusAmbiguous:
		return 4
	case StatusSessionError:
		return 5
	case StatusDaemonError:
		return 6
	case StatusPartial:
		return 8
	case StatusBusy:
		return 9
	default:
		return 1
	}
}
