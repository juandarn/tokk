package protocol

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestEncodeExactWireFormat(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{
			"read request",
			Request{V: 1, Cmd: "read", Mode: "outline", URL: "https://example.com"},
			`{"v":1,"cmd":"read","mode":"outline","url":"https://example.com"}` + "\n",
		},
		{
			"ok response with outline and heading level",
			Response{V: 1, Status: StatusOK, URL: "u", Outline: []Node{{Role: "heading", Name: "Hi", Level: 2}, {Role: "main"}}, Tokens: 7},
			`{"v":1,"status":"ok","url":"u","outline":[{"role":"heading","name":"Hi","level":2},{"role":"main"}],"tokens":7}` + "\n",
		},
		{
			"ok response with an empty outline is [] and tokens 0, never null or absent",
			Response{V: 1, Status: StatusOK, URL: "u"},
			`{"v":1,"status":"ok","url":"u","outline":[],"tokens":0}` + "\n",
		},
		{
			"ok response with a nil outline slice is also []",
			Response{V: 1, Status: StatusOK, URL: "u", Outline: nil},
			`{"v":1,"status":"ok","url":"u","outline":[],"tokens":0}` + "\n",
		},
		{
			"error response carries no outline",
			Response{V: 1, Status: StatusInvalidInput, Reason: "unknown_flag", Message: "bad"},
			`{"v":1,"status":"invalid_input","reason":"unknown_flag","message":"bad"}` + "\n",
		},
		{
			"unnamed count follows tokens and is omitted when zero",
			Response{V: 1, Status: StatusOK, URL: "u", Outline: []Node{{Role: "main"}}, Tokens: 4, Unnamed: 3},
			`{"v":1,"status":"ok","url":"u","outline":[{"role":"main"}],"tokens":4,"unnamed":3}` + "\n",
		},
		{
			"first of several pages is truncated and points at the next one",
			Response{V: 1, Status: StatusOK, URL: "u", Outline: []Node{{Role: "main"}}, Tokens: 4, Truncated: true, Page: 1, Pages: 3, NextPage: 2},
			`{"v":1,"status":"ok","url":"u","outline":[{"role":"main"}],"tokens":4,"truncated":true,"page":1,"pages":3,"next_page":2}` + "\n",
		},
		{
			"last page says truncated false and has no next page",
			Response{V: 1, Status: StatusOK, URL: "u", Outline: []Node{{Role: "main"}}, Tokens: 4, Page: 3, Pages: 3},
			`{"v":1,"status":"ok","url":"u","outline":[{"role":"main"}],"tokens":4,"truncated":false,"page":3,"pages":3}` + "\n",
		},
		{
			"page request",
			Request{V: 1, Cmd: "read", Mode: "outline", URL: "u", Page: 2},
			`{"v":1,"cmd":"read","mode":"outline","url":"u","page":2}` + "\n",
		},
		{
			"text request carries the query and the budget",
			Request{V: 1, Cmd: "read", Mode: "text", URL: "u", Query: "cancel policy", Budget: 600},
			`{"v":1,"cmd":"read","mode":"text","url":"u","query":"cancel policy","budget":600}` + "\n",
		},
		{
			"text view always says whether it was cut",
			Response{V: 1, Status: StatusOK, Session: "s_1", URL: "u", Text: "x\n", Tokens: 1, Shown: 3, Total: 9, Truncated: true},
			`{"v":1,"status":"ok","session":"s_1","url":"u","text":"x\n","tokens":1,"shown":3,"total":9,"truncated":true}` + "\n",
		},
		{
			"text view that fits",
			Response{V: 1, Status: StatusOK, URL: "u", Text: "x\n", Tokens: 1, Shown: 2, Total: 2},
			`{"v":1,"status":"ok","url":"u","text":"x\n","tokens":1,"shown":2,"total":2,"truncated":false}` + "\n",
		},
		{
			"failed response keeps the final url after the reason and message",
			Response{V: 1, Status: StatusFailed, Reason: "http_404", Message: "main document answered 404", URL: "https://a.com/x"},
			`{"v":1,"status":"failed","reason":"http_404","message":"main document answered 404","url":"https://a.com/x"}` + "\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := Encode(&buf, tt.in); err != nil {
				t.Fatal(err)
			}
			if got := buf.String(); got != tt.want {
				t.Fatalf("\n got: %s want: %s", got, tt.want)
			}
		})
	}
}

func TestDecodeRoundTripsEveryField(t *testing.T) {
	var buf bytes.Buffer
	in := Response{V: 1, Status: StatusOK, URL: "u", Outline: []Node{{Role: "heading", Name: "Hi", Level: 3}}, Tokens: 5}
	if err := Encode(&buf, in); err != nil {
		t.Fatal(err)
	}
	var out Response
	if err := Decode(&buf, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("got %+v want %+v", out, in)
	}
}

func TestDecodeRequest(t *testing.T) {
	var r Request
	if err := Decode(strings.NewReader(`{"v":1,"cmd":"read","mode":"outline","url":"https://a.com"}`), &r); err != nil {
		t.Fatal(err)
	}
	want := Request{V: 1, Cmd: "read", Mode: "outline", URL: "https://a.com"}
	if r != want {
		t.Fatalf("got %+v want %+v", r, want)
	}
}

func TestDecodeDoesNotWaitForEOF(t *testing.T) {
	// The peer keeps the connection open waiting for the reply, so Decode must
	// return after one complete document.
	pr, pw := io.Pipe()
	defer pw.Close()
	go pw.Write([]byte(`{"v":1,"cmd":"read"}` + "\n"))
	var r Request
	if err := Decode(pr, &r); err != nil {
		t.Fatal(err)
	}
	if r.Cmd != "read" {
		t.Fatalf("got %+v", r)
	}
}

func TestDecodeRejectsWithExactReason(t *testing.T) {
	tests := []struct {
		name, in, wantErr string
	}{
		{"empty input", "", "empty message"},
		{"malformed json", "{not json", "malformed message"},
		{"wrong version", `{"v":2,"cmd":"read"}`, "unsupported protocol version 2"},
		{"missing version", `{"cmd":"read"}`, "unsupported protocol version 0"},
		{"wrong field type", `{"v":1,"cmd":5}`, "malformed message"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r Request
			err := Decode(strings.NewReader(tt.in), &r)
			if err == nil || !strings.HasPrefix(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want prefix %q", err, tt.wantErr)
			}
		})
	}
}

func TestDecodeIgnoresUnknownFieldsBothWays(t *testing.T) {
	var r Request
	if err := Decode(strings.NewReader(`{"v":1,"cmd":"read","mode":"outline","url":"https://a.com","future":{"x":[1]}}`), &r); err != nil {
		t.Fatalf("request with an unknown field: %v", err)
	}
	if want := (Request{V: 1, Cmd: "read", Mode: "outline", URL: "https://a.com"}); r != want {
		t.Fatalf("got %+v want %+v", r, want)
	}
	var resp Response
	if err := Decode(strings.NewReader(`{"v":1,"status":"ok","url":"u","outline":[{"role":"main","extra":true}],"tokens":1,"cursor":"abc"}`), &resp); err != nil {
		t.Fatalf("response with an unknown field: %v", err)
	}
	if want := (Response{V: 1, Status: StatusOK, URL: "u", Outline: []Node{{Role: "main"}}, Tokens: 1}); !reflect.DeepEqual(resp, want) {
		t.Fatalf("got %+v want %+v", resp, want)
	}
}

func TestDecodeErrorsCarryAReason(t *testing.T) {
	tests := []struct{ name, in, wantReason, wantMsg string }{
		{"empty", "", "empty_message", "empty message"},
		{"malformed", "{nope", "malformed_message", "malformed message: invalid character 'n' looking for beginning of object key string"},
		{"v2 is rejected", `{"v":2,"cmd":"read"}`, "version_mismatch", "unsupported protocol version 2"},
		{"missing v", `{"cmd":"read"}`, "version_mismatch", "unsupported protocol version 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r Request
			err := Decode(strings.NewReader(tt.in), &r)
			var pe *Error
			if !errors.As(err, &pe) || pe.Reason != tt.wantReason || pe.Message != tt.wantMsg {
				t.Fatalf("err = %#v, want reason %q message %q", err, tt.wantReason, tt.wantMsg)
			}
		})
	}
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func TestDecodeKeepsTransportErrorsApartFromMalformedMessages(t *testing.T) {
	boom := errors.New("boom")
	var r Request
	err := Decode(failingReader{boom}, &r)
	var pe *Error
	if errors.As(err, &pe) || !errors.Is(err, boom) || err.Error() != "read message: boom" {
		t.Fatalf("err = %#v", err)
	}
	// A message cut off mid-document is the peer's fault, not a transport error.
	err = Decode(strings.NewReader(`{"v":1,"cmd":"re`), &r)
	if !errors.As(err, &pe) || pe.Reason != "malformed_message" {
		t.Fatalf("truncated message: %#v", err)
	}
}

func TestIsReason(t *testing.T) {
	for _, r := range []string{"dns", "connection_refused", "not_running", "unknown_flag", "http_404", "http_500", "http_599"} {
		if !IsReason(r) {
			t.Errorf("IsReason(%q) = false", r)
		}
	}
	for _, r := range []string{"", "boom", "http_", "http_200", "http_600", "http_4o4", "DNS"} {
		if IsReason(r) {
			t.Errorf("IsReason(%q) = true", r)
		}
	}
}

func TestExitCodeFollowsTheDesignTable(t *testing.T) {
	tests := []struct {
		status string
		want   int
	}{
		{StatusOK, 0},
		{StatusFailed, 1},
		{StatusInvalidInput, 2},
		{StatusDaemonError, 6},
		{"not_a_known_status", 1},
	}
	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			if got := ExitCode(tt.status); got != tt.want {
				t.Fatalf("ExitCode(%q) = %d, want %d", tt.status, got, tt.want)
			}
		})
	}
}
