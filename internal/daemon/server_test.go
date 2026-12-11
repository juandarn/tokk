package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/juandarn/tokk/internal/protocol"
	"github.com/juandarn/tokk/internal/socket"
)

type fakeReader struct {
	nodes []protocol.Node
	err   error
	got   string
}

func (f *fakeReader) Outline(_ context.Context, url string) ([]protocol.Node, error) {
	f.got = url
	return f.nodes, f.err
}

func startServer(t *testing.T, r Reader) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "tokk.sock")
	l, err := socket.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = New(r).Serve(ctx, l) }()
	t.Cleanup(func() { cancel(); <-done })
	return path
}

func roundTrip(t *testing.T, path string, req protocol.Request) protocol.Response {
	t.Helper()
	c, err := socket.Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := protocol.Encode(c, req); err != nil {
		t.Fatal(err)
	}
	var resp protocol.Response
	if err := protocol.Decode(c, &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestServeReadOutline(t *testing.T) {
	f := &fakeReader{nodes: []protocol.Node{{Role: "button", Name: "Pay now"}}}
	path := startServer(t, f)
	resp := roundTrip(t, path, protocol.Request{V: 1, Cmd: "read", Mode: "outline", URL: "https://example.com/"})
	if resp.Status != protocol.StatusOK || resp.V != 1 {
		t.Fatalf("unexpected response %+v", resp)
	}
	if len(resp.Outline) != 1 || resp.Outline[0].Name != "Pay now" {
		t.Fatalf("outline %+v", resp.Outline)
	}
	if resp.Tokens <= 0 {
		t.Errorf("tokens = %d, want > 0", resp.Tokens)
	}
	if resp.URL != "https://example.com/" || f.got != resp.URL {
		t.Errorf("url %q reader got %q", resp.URL, f.got)
	}
}

func TestServeRejects(t *testing.T) {
	tests := []struct {
		name string
		req  protocol.Request
		want string
	}{
		{"unknown command", protocol.Request{V: 1, Cmd: "dance"}, protocol.StatusInvalidInput},
		{"unsupported mode", protocol.Request{V: 1, Cmd: "read", Mode: "actions", URL: "https://a.com"}, protocol.StatusInvalidInput},
		{"missing url", protocol.Request{V: 1, Cmd: "read", Mode: "outline"}, protocol.StatusInvalidInput},
		{"file scheme", protocol.Request{V: 1, Cmd: "read", Mode: "outline", URL: "file:///etc/passwd"}, protocol.StatusInvalidInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := startServer(t, &fakeReader{})
			resp := roundTrip(t, path, tt.req)
			if resp.Status != tt.want || resp.Error == "" {
				t.Fatalf("got %+v", resp)
			}
		})
	}
}

func TestServeReaderFailure(t *testing.T) {
	path := startServer(t, &fakeReader{err: errors.New("boom")})
	resp := roundTrip(t, path, protocol.Request{V: 1, Cmd: "read", Mode: "outline", URL: "https://a.com"})
	if resp.Status != protocol.StatusFailed || resp.Error == "" {
		t.Fatalf("got %+v", resp)
	}
}

func TestServeBadJSON(t *testing.T) {
	path := startServer(t, &fakeReader{})
	c, err := socket.Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("{nope\n")); err != nil {
		t.Fatal(err)
	}
	var resp protocol.Response
	if err := protocol.Decode(c, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status != protocol.StatusInvalidInput {
		t.Fatalf("got %+v", resp)
	}
}
