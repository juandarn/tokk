package protocol

import (
	"bytes"
	"strings"
	"testing"
)

func TestRequestRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	in := Request{V: 1, Cmd: "read", Mode: "outline", URL: "https://example.com"}
	if err := Encode(&buf, in); err != nil {
		t.Fatal(err)
	}
	var out Request
	if err := Decode(&buf, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("got %+v want %+v", out, in)
	}
}

func TestResponseRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	in := Response{V: 1, Status: StatusOK, URL: "u", Outline: []Node{{Role: "button", Name: "Pay"}}, Tokens: 3}
	if err := Encode(&buf, in); err != nil {
		t.Fatal(err)
	}
	var out Response
	if err := Decode(&buf, &out); err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusOK || len(out.Outline) != 1 || out.Outline[0].Name != "Pay" || out.Tokens != 3 {
		t.Fatalf("unexpected %+v", out)
	}
}

func TestDecodeRejects(t *testing.T) {
	tests := []struct {
		name, in string
	}{
		{"empty", ""},
		{"malformed", "{not json"},
		{"wrong version", `{"v":2,"cmd":"read"}`},
		{"missing version", `{"cmd":"read"}`},
		{"unknown field", `{"v":1,"cmd":"read","bogus":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r Request
			if err := Decode(strings.NewReader(tt.in), &r); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestExitCode(t *testing.T) {
	tests := map[string]int{
		StatusOK: 0, StatusFailed: 1, StatusInvalidInput: 2, StatusDaemonError: 6, "weird": 1,
	}
	for status, want := range tests {
		if got := ExitCode(status); got != want {
			t.Errorf("%s: got %d want %d", status, got, want)
		}
	}
}
