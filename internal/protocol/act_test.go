package protocol

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestExitCodesOfTheActStatuses(t *testing.T) {
	tests := map[string]int{
		StatusOK:           0,
		StatusFailed:       1,
		StatusInvalidInput: 2,
		StatusDenied:       3,
		StatusAmbiguous:    4,
		StatusSessionError: 5,
		StatusDaemonError:  6,
		StatusPartial:      8,
		StatusBusy:         9,
	}
	for status, want := range tests {
		if got := ExitCode(status); got != want {
			t.Errorf("ExitCode(%q) = %d, want %d", status, got, want)
		}
	}
}

func TestStatusNamesMatchTheDesignTable(t *testing.T) {
	want := map[string]string{
		StatusDenied: "denied", StatusAmbiguous: "ambiguous", StatusSessionError: "session_error",
		StatusPartial: "partial", StatusBusy: "busy",
	}
	for got, name := range want {
		if got != name {
			t.Errorf("status constant is %q, want %q", got, name)
		}
	}
}

func TestNewReasonsAreDocumentedAndRecognised(t *testing.T) {
	for _, r := range []string{
		"target_not_found", "not_visible", "disabled", "covered", "not_stable", "not_editable",
		"not_a_select", "option_not_found", "option_disabled", "wait_timeout", "stale_target",
		"missing_steps", "unreadable_payload", "bad_steps", "empty_steps", "unknown_step",
		"unsupported_step", "bad_step", "unknown_key", "bad_timeout", "missing_session",
		"session_not_found", "session_expired", "session_limit", "session_lost",
		"session_busy", "ambiguous_target", "approval_not_implemented",
	} {
		if !IsReason(r) {
			t.Errorf("IsReason(%q) = false", r)
		}
	}
}

func TestEncodeSessionAndActShapesExactly(t *testing.T) {
	tests := []struct {
		name string
		in   Response
		want string
	}{
		{
			"session open",
			Response{V: 1, Status: StatusOK, Session: "s_1"},
			`{"v":1,"status":"ok","session":"s_1"}` + "\n",
		},
		{
			"session list",
			Response{V: 1, Status: StatusOK, Sessions: []SessionInfo{{Session: "s_1", URL: "http://a/", IdleSeconds: 12}}},
			`{"v":1,"status":"ok","sessions":[{"session":"s_1","url":"http://a/","idle_s":12}]}` + "\n",
		},
		{
			"empty session list is [] never null",
			Response{V: 1, Status: StatusOK, Sessions: []SessionInfo{}},
			`{"v":1,"status":"ok","sessions":[]}` + "\n",
		},
		{
			"act that stayed on the page returns a diff",
			Response{V: 1, Status: StatusOK, Session: "s_1", Change: ChangeDiff,
				Steps: []StepResult{{I: 0, Step: "click", Status: StatusOK}},
				State: &PageState{URL: "http://a/", Diff: []DiffEntry{
					{Op: "+", Role: "button", Name: "Done"},
					{Op: "~", Role: "textbox", Name: "Name", State: "value=Juan"},
					{Op: "~", Role: "button", Name: "Added", Was: "Add"},
					{Op: "-", Role: "link", Name: "Old"},
				}}},
			`{"v":1,"status":"ok","session":"s_1","change":"diff","steps":[{"i":0,"step":"click","status":"ok"}],"notes":[],"truncated":false,` +
				`"page":{"url":"http://a/","diff":[{"op":"+","role":"button","name":"Done"},{"op":"~","role":"textbox","name":"Name","state":"value=Juan"},` +
				`{"op":"~","role":"button","name":"Added","was":"Add"},{"op":"-","role":"link","name":"Old"}]}}` + "\n",
		},
		{
			"an empty diff is [] not absent",
			Response{V: 1, Status: StatusOK, Session: "s_1", Change: ChangeDiff,
				Steps: []StepResult{{I: 0, Step: "wait", Status: StatusOK}}, State: &PageState{URL: "u"}},
			`{"v":1,"status":"ok","session":"s_1","change":"diff","steps":[{"i":0,"step":"wait","status":"ok"}],"notes":[],"truncated":false,"page":{"url":"u","diff":[]}}` + "\n",
		},
		{
			"act that navigated returns the outline, paged",
			Response{V: 1, Status: StatusOK, Session: "s_1", Change: ChangeOutline, Notes: []string{"page_not_settled"},
				Steps:     []StepResult{{I: 0, Step: "goto", Status: StatusOK}},
				Truncated: true, Pages: 2, NextPage: 2,
				State: &PageState{URL: "u", Outline: []Node{{Role: "main"}}}},
			`{"v":1,"status":"ok","session":"s_1","change":"outline","steps":[{"i":0,"step":"goto","status":"ok"}],"notes":["page_not_settled"],"hint":"The page was still loading when it was read, so parts may be missing. If something you need is not there, read again with a larger --timeout (for example --timeout 60) or add a wait step for the text you expect.","truncated":true,"pages":2,"next_page":2,` +
				`"page":{"url":"u","outline":[{"role":"main"}]}}` + "\n",
		},
		{
			"failed step carries reason on the step and on the response",
			Response{V: 1, Status: StatusFailed, Reason: "covered", Message: "m", Session: "s_1", Change: ChangeDiff,
				Steps: []StepResult{{I: 0, Step: "click", Status: StatusFailed, Reason: "covered", Message: "m"}},
				State: &PageState{URL: "u", CoveredBy: "div"}},
			`{"v":1,"status":"failed","reason":"covered","message":"m","session":"s_1","change":"diff","steps":[{"i":0,"step":"click","status":"failed","reason":"covered","message":"m"}],` +
				`"notes":[],"truncated":false,"page":{"url":"u","diff":[],"covered_by":"div"}}` + "\n",
		},
		{
			"ambiguous lists its candidates inside page",
			Response{V: 1, Status: StatusAmbiguous, Reason: "ambiguous_target", Message: "m", Session: "s_1", Change: ChangeDiff,
				Steps: []StepResult{{I: 0, Step: "click", Status: StatusAmbiguous, Reason: "ambiguous_target", Message: "m"}},
				State: &PageState{URL: "u", Candidates: []Candidate{{Role: "button", Name: "Add", Nth: 1}, {Role: "button", Name: "Add", Nth: 2}}}},
			`{"v":1,"status":"ambiguous","reason":"ambiguous_target","message":"m","session":"s_1","change":"diff","steps":[{"i":0,"step":"click","status":"ambiguous","reason":"ambiguous_target","message":"m"}],` +
				`"notes":[],"truncated":false,"page":{"url":"u","diff":[],"candidates":[{"role":"button","name":"Add","nth":1},{"role":"button","name":"Add","nth":2}]}}` + "\n",
		},
		{
			"session error before any step has no steps",
			Response{V: 1, Status: StatusSessionError, Reason: "session_not_found", Message: "m", Session: "s_9"},
			`{"v":1,"status":"session_error","reason":"session_not_found","message":"m","session":"s_9"}` + "\n",
		},
		{
			"read of a session still has the outline shape plus the session id",
			Response{V: 1, Status: StatusOK, Session: "s_1", URL: "u", Outline: []Node{{Role: "main"}}, Tokens: 4},
			`{"v":1,"status":"ok","session":"s_1","url":"u","outline":[{"role":"main"}],"tokens":4}` + "\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			if err := Encode(&b, tt.in); err != nil {
				t.Fatal(err)
			}
			if b.String() != tt.want {
				t.Fatalf("got  %s\nwant %s", b.String(), tt.want)
			}
		})
	}
}

func TestActResponseRoundTripsThroughDecode(t *testing.T) {
	in := Response{V: 1, Status: StatusPartial, Reason: "disabled", Message: "m", Session: "s_1", Change: ChangeDiff,
		Notes: []string{}, Steps: []StepResult{{I: 0, Step: "goto", Status: StatusOK}, {I: 1, Step: "click", Status: StatusFailed, Reason: "disabled", Message: "m"}},
		State: &PageState{URL: "u", Diff: []DiffEntry{{Op: "+", Role: "button", Name: "X"}}, Closest: []string{"Add"}}}
	var b bytes.Buffer
	if err := Encode(&b, in); err != nil {
		t.Fatal(err)
	}
	var out Response
	if err := Decode(&b, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip changed the response:\n in=%+v\nout=%+v", in, out)
	}
}

func TestStepsThatAreNotJSONTravelAsAStringAndComeBackUnchanged(t *testing.T) {
	var b bytes.Buffer
	if err := Encode(&b, Request{V: 1, Cmd: "act", Steps: RawJSON(`not "json"`)}); err != nil {
		t.Fatal(err)
	}
	if want := `{"v":1,"cmd":"act","steps":"not \"json\""}` + "\n"; b.String() != want {
		t.Fatalf("got %s want %s", b.String(), want)
	}
	var req Request
	if err := Decode(&b, &req); err != nil || req.Steps != `not "json"` {
		t.Fatalf("Steps = %q, err %v", req.Steps, err)
	}
	b.Reset()
	_ = Encode(&b, Request{V: 1, Cmd: "act", Steps: RawJSON(`[{"click":"x"}]`)})
	req = Request{}
	if err := Decode(&b, &req); err != nil || req.Steps != `[{"click":"x"}]` {
		t.Fatalf("a valid document must survive unchanged: %q, %v", req.Steps, err)
	}
}

func TestActRequestEncodesSessionStepsAndTimeout(t *testing.T) {
	var b bytes.Buffer
	_ = Encode(&b, Request{V: 1, Cmd: "act", Session: "s_1", Steps: RawJSON(`[{"click":"Go"}]`), TimeoutMS: 5000})
	want := `{"v":1,"cmd":"act","session":"s_1","steps":[{"click":"Go"}],"timeout_ms":5000}` + "\n"
	if b.String() != want {
		t.Fatalf("got %s want %s", b.String(), want)
	}
	b.Reset()
	_ = Encode(&b, Request{V: 1, Cmd: "session", Op: "open"})
	if got, want := b.String(), `{"v":1,"cmd":"session","op":"open"}`+"\n"; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	if !strings.Contains(b.String(), `"op":"open"`) {
		t.Fatal("op missing")
	}
}
