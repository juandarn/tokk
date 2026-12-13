package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juandarn/tokk/internal/protocol"
	"github.com/juandarn/tokk/internal/socket"
)

// fakeReader stands in for the browser, which is a process boundary here.
type fakeReader struct {
	nodes   []protocol.Node
	err     error
	final   string // final URL after redirects; defaults to the requested one
	errURL  string // URL reported together with err
	unnamed int    // dropped nameless interactive elements
	calls   []string
}

func (f *fakeReader) Text(ctx context.Context, url string) (Result, error) {
	return f.Outline(ctx, url)
}

func (f *fakeReader) Outline(_ context.Context, url string) (Result, error) {
	f.calls = append(f.calls, url)
	if f.final != "" {
		url = f.final
	}
	if f.err != nil {
		return Result{URL: f.errURL}, f.err
	}
	return Result{URL: url, Nodes: f.nodes, Unnamed: f.unnamed}, nil
}

func sockPath(t *testing.T) string {
	t.Helper()
	// Unix socket paths are limited to ~104 bytes on macOS; t.TempDir is too long.
	dir, err := os.MkdirTemp("/tmp", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "tokk.sock")
}

func startServer(t *testing.T, r Reader) string {
	t.Helper()
	path := sockPath(t)
	l, err := socket.Listen(path) // returns once the socket accepts connections
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = New(r).Serve(ctx, l) }()
	t.Cleanup(func() { cancel(); <-done })
	return path
}

func send(t *testing.T, path string, raw string) protocol.Response {
	t.Helper()
	c, err := socket.Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte(raw + "\n")); err != nil {
		t.Fatal(err)
	}
	var resp protocol.Response
	if err := protocol.Decode(c, &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return resp
}

// slowReader answers only after the connection deadline has passed.
type slowReader struct{ after <-chan time.Time }

func (r slowReader) Outline(_ context.Context, url string) (Result, error) {
	<-r.after
	return Result{URL: url, Nodes: []protocol.Node{{Role: "main"}}}, nil
}

func (r slowReader) Text(ctx context.Context, url string) (Result, error) {
	return r.Outline(ctx, url)
}

func TestServeAnswersARequestThatOutlivesTheConnectionDeadline(t *testing.T) {
	path := sockPath(t)
	l, err := socket.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s := New(slowReader{time.After(300 * time.Millisecond)})
	s.connTimeout = 100 * time.Millisecond
	go func() { defer close(done); _ = s.Serve(ctx, l) }()
	t.Cleanup(func() { cancel(); <-done })
	got := send(t, path, `{"v":1,"cmd":"read","mode":"outline","url":"https://example.com/"}`)
	if got.Status != "ok" {
		t.Fatalf("got %+v", got)
	}
}

func TestServeReadOutlineReturnsTheReaderOutline(t *testing.T) {
	f := &fakeReader{nodes: []protocol.Node{{Role: "button", Name: "Pay now"}, {Role: "heading", Name: "Hi", Level: 1}}}
	path := startServer(t, f)
	got := send(t, path, `{"v":1,"cmd":"read","mode":"outline","url":"https://example.com/p"}`)
	want := protocol.Response{
		V: 1, Status: "ok", URL: "https://example.com/p",
		Outline: []protocol.Node{{Role: "button", Name: "Pay now"}, {Role: "heading", Name: "Hi", Level: 1}},
		// len(`[{"role":"button","name":"Pay now"},{"role":"heading","name":"Hi","level":1}]`) = 78 -> 19
		Tokens: 19,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
	if !reflect.DeepEqual(f.calls, []string{"https://example.com/p"}) {
		t.Fatalf("reader calls = %v", f.calls)
	}
}

func TestServeEmptyOutlineIsAnEmptyListWithZeroTokens(t *testing.T) {
	path := startServer(t, &fakeReader{nodes: nil})
	got := send(t, path, `{"v":1,"cmd":"read","mode":"outline","url":"http://a.test/"}`)
	want := protocol.Response{V: 1, Status: "ok", URL: "http://a.test/", Outline: []protocol.Node{}, Tokens: 0}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %#v\nwant %#v", got, want)
	}
}

func TestServeRejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		wantReason string
		wantErr    string
	}{
		{"unknown command", `{"v":1,"cmd":"dance"}`, "unknown_command", `unknown command "dance"; valid: read`},
		{"missing command", `{"v":1}`, "unknown_command", `unknown command ""; valid: read`},
		{"unsupported mode", `{"v":1,"cmd":"read","mode":"actions","url":"https://a.com"}`, "unsupported_mode", `unsupported mode "actions"; valid: text, outline`},
		{"missing mode", `{"v":1,"cmd":"read","url":"https://a.com"}`, "unsupported_mode", `unsupported mode ""; valid: text, outline`},
		{"missing url", `{"v":1,"cmd":"read","mode":"outline"}`, "missing_url", "url must be an absolute http or https URL"},
		{"relative url", `{"v":1,"cmd":"read","mode":"outline","url":"/shop"}`, "invalid_url", "url must be an absolute http or https URL"},
		{"file scheme", `{"v":1,"cmd":"read","mode":"outline","url":"file:///etc/passwd"}`, "unsupported_scheme", "url must be an absolute http or https URL"},
		{"javascript scheme", `{"v":1,"cmd":"read","mode":"outline","url":"javascript:alert(1)"}`, "unsupported_scheme", "url must be an absolute http or https URL"},
		{"malformed json", `{nope`, "malformed_message", "malformed message: invalid character 'n' looking for beginning of object key string"},
		{"wrong protocol version", `{"v":2,"cmd":"read","mode":"outline","url":"https://a.com"}`, "version_mismatch", "unsupported protocol version 2"},
		{"missing protocol version", `{"cmd":"read","mode":"outline","url":"https://a.com"}`, "version_mismatch", "unsupported protocol version 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeReader{}
			path := startServer(t, f)
			got := send(t, path, tt.raw)
			want := protocol.Response{V: 1, Status: "invalid_input", Reason: tt.wantReason, Message: tt.wantErr}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("\n got %+v\nwant %+v", got, want)
			}
			if len(f.calls) != 0 {
				t.Fatalf("browser must not be touched for an invalid request, calls = %v", f.calls)
			}
		})
	}
}

func TestServeAnswersAPeerThatClosesWithoutSendingAnything(t *testing.T) {
	path := startServer(t, &fakeReader{})
	c, err := socket.Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.(*net.UnixConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	var got protocol.Response
	if err := protocol.Decode(c, &got); err != nil {
		t.Fatal(err)
	}
	want := protocol.Response{V: 1, Status: "invalid_input", Reason: "empty_message", Message: "empty message"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
}

func TestServeReportsTheFinalURLAndTheReaderReasonOnFailure(t *testing.T) {
	ok := startServer(t, &fakeReader{final: "https://a.com/landing", nodes: []protocol.Node{{Role: "main"}}})
	got := send(t, ok, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com/old"}`)
	want := protocol.Response{V: 1, Status: "ok", URL: "https://a.com/landing", Outline: []protocol.Node{{Role: "main"}}, Tokens: 4}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
	bad := startServer(t, &fakeReader{
		err:    &protocol.Error{Reason: "http_404", Message: "main document answered HTTP 404"},
		errURL: "https://a.com/gone",
	})
	got = send(t, bad, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com/old"}`)
	want = protocol.Response{V: 1, Status: "failed", Reason: "http_404", Message: "main document answered HTTP 404", URL: "https://a.com/gone"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
}

func links(from, to int) []protocol.Node {
	var out []protocol.Node
	for i := from; i <= to; i++ {
		out = append(out, protocol.Node{Role: "link", Name: fmt.Sprintf("Link %d", i)})
	}
	return out
}

func TestServeCapsTheOutlineAtSixtyEntriesAndPaginates(t *testing.T) {
	path := startServer(t, &fakeReader{nodes: links(1, 130)})
	tests := []struct {
		name string
		raw  string
		want protocol.Response
	}{
		{
			"default is page 1",
			`{"v":1,"cmd":"read","mode":"outline","url":"https://a.com"}`,
			protocol.Response{V: 1, Status: "ok", URL: "https://a.com", Outline: links(1, 60), Tokens: 493, Truncated: true, Page: 1, Pages: 3, NextPage: 2},
		},
		{
			"page 2",
			`{"v":1,"cmd":"read","mode":"outline","url":"https://a.com","page":2}`,
			protocol.Response{V: 1, Status: "ok", URL: "https://a.com", Outline: links(61, 120), Tokens: 500, Truncated: true, Page: 2, Pages: 3, NextPage: 3},
		},
		{
			"last page is not truncated and has no next page",
			`{"v":1,"cmd":"read","mode":"outline","url":"https://a.com","page":3}`,
			protocol.Response{V: 1, Status: "ok", URL: "https://a.com", Outline: links(121, 130), Tokens: 85, Page: 3, Pages: 3},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := send(t, path, tt.raw); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("\n got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestServeReportsTheUnnamedCountOnEveryPage(t *testing.T) {
	path := startServer(t, &fakeReader{nodes: links(1, 70), unnamed: 7})
	for page, wantLen := range map[int]int{1: 60, 2: 10} {
		got := send(t, path, fmt.Sprintf(`{"v":1,"cmd":"read","mode":"outline","url":"https://a.com","page":%d}`, page))
		if got.Unnamed != 7 || len(got.Outline) != wantLen {
			t.Fatalf("page %d: unnamed=%d len=%d", page, got.Unnamed, len(got.Outline))
		}
	}
}

func TestServeSixtyEntriesFitOnePageAndSixtyOneDoNot(t *testing.T) {
	one := send(t, startServer(t, &fakeReader{nodes: links(1, 60)}), `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com"}`)
	if len(one.Outline) != 60 || one.Truncated || one.Page != 0 || one.Pages != 0 || one.NextPage != 0 {
		t.Fatalf("60 entries: len=%d truncated=%v page=%d pages=%d next=%d", len(one.Outline), one.Truncated, one.Page, one.Pages, one.NextPage)
	}
	two := send(t, startServer(t, &fakeReader{nodes: links(1, 61)}), `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com"}`)
	if len(two.Outline) != 60 || !two.Truncated || two.Pages != 2 || two.NextPage != 2 {
		t.Fatalf("61 entries: len=%d truncated=%v pages=%d next=%d", len(two.Outline), two.Truncated, two.Pages, two.NextPage)
	}
}

func TestServeRejectsAPageOutsideTheOutline(t *testing.T) {
	tests := []struct{ name, nodes, page, wantMsg string }{
		{"past the last page", "130", "4", "page 4 is out of range; valid: 1-3"},
		{"page 2 of a one-page outline", "60", "2", "page 2 is out of range; valid: 1-1"},
		{"negative", "130", "-1", "page must be 1 or greater, got -1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, _ := strconv.Atoi(tt.nodes)
			path := startServer(t, &fakeReader{nodes: links(1, n)})
			got := send(t, path, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com","page":`+tt.page+`}`)
			want := protocol.Response{V: 1, Status: "invalid_input", Reason: "bad_page", Message: tt.wantMsg}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestServeFailsClearlyWhenTheResponseWouldExceedTheMessageLimit(t *testing.T) {
	huge := []protocol.Node{{Role: "link", Name: strings.Repeat("x", protocol.MaxMessage)}}
	path := startServer(t, &fakeReader{nodes: huge})
	got := send(t, path, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com"}`)
	// 1048576 name bytes plus 98 bytes of JSON envelope and newline.
	want := protocol.Response{
		V: 1, Status: "failed", Reason: "response_too_large", URL: "https://a.com",
		Message: "response is 1048674 bytes, over the 1048576 byte limit; request a later page or a smaller page",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
	if again := send(t, path, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com"}`); again.Reason != "response_too_large" {
		t.Fatalf("daemon must keep serving: %+v", again)
	}
}

func TestServeAnswersDaemonErrorAndStopsOnAFatalReaderError(t *testing.T) {
	fatal := &fatalError{pe: &protocol.Error{Reason: "browser_relaunch_failed", Message: "browser died and could not be relaunched: boom"}}
	f := &fakeReader{err: fatal, errURL: "https://a.com/x"}
	path := sockPath(t)
	l, err := socket.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- New(f).Serve(context.Background(), l) }()

	got := send(t, path, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com/x"}`)
	want := protocol.Response{V: 1, Status: "daemon_error", Reason: "browser_relaunch_failed", Message: "browser died and could not be relaunched: boom", URL: "https://a.com/x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
	select {
	case err := <-served:
		if !errors.Is(err, ErrFatal) || err.Error() != "browser died and could not be relaunched: boom" {
			t.Fatalf("Serve returned %v, want a fatal error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve kept running after a fatal reader error")
	}
	if _, err := socket.Dial(path); err == nil {
		t.Fatal("socket still accepts connections after a fatal error")
	}
}

func TestServeAcceptsUnknownRequestFields(t *testing.T) {
	f := &fakeReader{nodes: []protocol.Node{{Role: "main"}}}
	path := startServer(t, f)
	got := send(t, path, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com","extra":{"x":1}}`)
	want := protocol.Response{V: 1, Status: "ok", URL: "https://a.com", Outline: []protocol.Node{{Role: "main"}}, Tokens: 4}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
}

func TestServeReportsAnUnclassifiedReaderFailureAsFailedOutlineFailed(t *testing.T) {
	path := startServer(t, &fakeReader{err: errors.New("outline script: boom")})
	got := send(t, path, `{"v":1,"cmd":"read","mode":"outline","url":"http://127.0.0.1:1/"}`)
	want := protocol.Response{V: 1, Status: "failed", Reason: "outline_failed", Message: "outline script: boom"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
}

func TestServeKeepsServingAfterABadRequest(t *testing.T) {
	path := startServer(t, &fakeReader{nodes: []protocol.Node{{Role: "main"}}})
	if got := send(t, path, `{garbage`); got.Status != "invalid_input" {
		t.Fatalf("bad request status = %q", got.Status)
	}
	got := send(t, path, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com"}`)
	if got.Status != "ok" || len(got.Outline) != 1 {
		t.Fatalf("daemon did not recover: %+v", got)
	}
}

func TestServeStopsWhenContextIsCancelled(t *testing.T) {
	path := sockPath(t)
	l, err := socket.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- New(&fakeReader{}).Serve(ctx, l) }()
	cancel()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("Serve returned %v, want nil on shutdown", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
	if _, err := socket.Dial(path); err == nil {
		t.Fatal("socket still accepts connections after shutdown")
	}
}
