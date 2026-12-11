package protocol

import (
	"bytes"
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
			Response{V: 1, Status: StatusInvalidInput, Error: "bad"},
			`{"v":1,"status":"invalid_input","error":"bad"}` + "\n",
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
		{"unknown field", `{"v":1,"cmd":"read","bogus":1}`, "malformed message"},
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
