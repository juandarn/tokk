// Package protocol defines the wire format between the tokk client and daemon:
// one JSON request and one JSON response per connection, both with "v":1.
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Version is the schema version carried by every payload.
const Version = 1

// Statuses and their exit codes (design section 3).
const (
	StatusOK           = "ok"
	StatusFailed       = "failed"
	StatusInvalidInput = "invalid_input"
	StatusDaemonError  = "daemon_error"
)

// Request is sent by the client.
type Request struct {
	V    int    `json:"v"`
	Cmd  string `json:"cmd"`
	Mode string `json:"mode,omitempty"`
	URL  string `json:"url,omitempty"`
}

// Node is one outline entry. Name is untrusted page data.
type Node struct {
	Role  string `json:"role"`
	Name  string `json:"name,omitempty"`
	Level int    `json:"level,omitempty"`
}

// Response is returned by the daemon and printed by the client.
type Response struct {
	V       int    `json:"v"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
	URL     string `json:"url,omitempty"`
	Outline []Node `json:"outline,omitempty"`
	Tokens  int    `json:"tokens,omitempty"`
}

// MarshalJSON makes a successful response always carry "outline" (never null
// or absent, even when empty) and "tokens". Error responses omit both.
func (r Response) MarshalJSON() ([]byte, error) {
	if r.Status != StatusOK {
		type plain Response
		return json.Marshal(plain(r))
	}
	nodes := r.Outline
	if nodes == nil {
		nodes = []Node{}
	}
	return json.Marshal(struct {
		V       int    `json:"v"`
		Status  string `json:"status"`
		URL     string `json:"url,omitempty"`
		Outline []Node `json:"outline"`
		Tokens  int    `json:"tokens"`
	}{r.V, r.Status, r.URL, nodes, r.Tokens})
}

// Encode writes v as a single JSON document followed by a newline.
func Encode(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

// Decode reads exactly one JSON document into v, rejecting unknown fields and
// any version other than 1. v must be *Request or *Response.
func Decode(r io.Reader, v any) error {
	// Decode a single value without waiting for EOF, so a peer that keeps the
	// connection open for the reply is not blocked.
	dec := json.NewDecoder(io.LimitReader(r, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("empty message")
		}
		return fmt.Errorf("malformed message: %w", err)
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
		return fmt.Errorf("unsupported protocol version %d", ver)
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
