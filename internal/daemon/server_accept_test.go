package daemon

import (
	"context"
	"errors"
	"net"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/juandarn/tokk/internal/protocol"
	"github.com/juandarn/tokk/internal/socket"
)

type acceptResult struct {
	c   net.Conn
	err error
}

// scriptedListener plays back a fixed sequence of Accept results, then blocks
// until it is closed.
type scriptedListener struct {
	accepts chan acceptResult
	closed  chan struct{}
	once    sync.Once
}

func newScriptedListener() *scriptedListener {
	return &scriptedListener{accepts: make(chan acceptResult, 8), closed: make(chan struct{})}
}

func (l *scriptedListener) Accept() (net.Conn, error) {
	select {
	case r := <-l.accepts:
		return r.c, r.err
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *scriptedListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *scriptedListener) Addr() net.Addr { return &net.UnixAddr{Name: "scripted", Net: "unix"} }

type tempErr struct{}

func (tempErr) Error() string   { return "accept: too many open files" }
func (tempErr) Temporary() bool { return true }
func (tempErr) Timeout() bool   { return false }

func TestServeRetriesTemporaryAcceptErrors(t *testing.T) {
	l := newScriptedListener()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- New(&fakeReader{nodes: []protocol.Node{{Role: "main"}}}).Serve(ctx, l) }()

	l.accepts <- acceptResult{err: tempErr{}}
	l.accepts <- acceptResult{err: tempErr{}}
	srv, cli := net.Pipe()
	defer cli.Close()
	l.accepts <- acceptResult{c: srv}
	go cli.Write([]byte(`{"v":1,"cmd":"read","mode":"outline","url":"https://a.com"}` + "\n"))

	var got protocol.Response
	decoded := make(chan error, 1)
	go func() { decoded <- protocol.Decode(cli, &got) }()
	select {
	case err := <-decoded:
		if err != nil {
			t.Fatal(err)
		}
	case serr := <-done:
		t.Fatalf("Serve gave up on a temporary Accept error: %v", serr)
	}
	want := protocol.Response{V: 1, Status: "ok", URL: "https://a.com", Outline: []protocol.Node{{Role: "main"}}, Tokens: 4}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Serve returned %v after shutdown, want nil", err)
	}
}

func TestServeReturnsPermanentAcceptErrorsWithoutLeakingItsWatcher(t *testing.T) {
	before := serveGoroutines()
	l := newScriptedListener()
	boom := errors.New("accept: boom")
	l.accepts <- acceptResult{err: boom}
	// The context is never cancelled: Serve must clean up after itself.
	if err := New(&fakeReader{}).Serve(context.Background(), l); !errors.Is(err, boom) {
		t.Fatalf("Serve = %v, want %v", err, boom)
	}
	// The shared test daemon keeps its own Serve goroutines; only new ones count.
	if after := serveGoroutines(); after > before {
		t.Fatalf("Serve left %d goroutine(s) alive (%d before, %d after)", after-before, before, after)
	}
}

func serveGoroutines() int {
	buf := make([]byte, 1<<22)
	return strings.Count(string(buf[:runtime.Stack(buf, true)]), "(*Server).Serve.func")
}

// gate is a Reader that blocks every read until release is closed and records
// how many reads run at once.
type gate struct {
	entered chan struct{}
	release chan struct{}
	running atomic.Int32
	max     atomic.Int32
}

func (g *gate) Text(ctx context.Context, url string) (Result, error) { return g.Outline(ctx, url) }

func (g *gate) Outline(_ context.Context, url string) (Result, error) {
	n := g.running.Add(1)
	for {
		m := g.max.Load()
		if n <= m || g.max.CompareAndSwap(m, n) {
			break
		}
	}
	g.entered <- struct{}{}
	<-g.release
	g.running.Add(-1)
	return Result{URL: url}, nil
}

// waitFor receives from ch, failing instead of hanging when nothing arrives.
func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestServeBoundsConcurrentReadsByTheConfiguredCap(t *testing.T) {
	tests := []struct {
		name     string
		opts     []Option
		requests int
		want     int
	}{
		{"default is 8", nil, 11, 8},
		{"max_concurrent 2", []Option{WithMaxConcurrent(2)}, 5, 2},
		{"max_concurrent 1 serialises", []Option{WithMaxConcurrent(1)}, 3, 1},
		{"zero falls back to the default", []Option{WithMaxConcurrent(0)}, 11, 8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { runGatedReads(t, tt.requests, tt.want, tt.opts...) })
	}
}

func runGatedReads(t *testing.T, requests, limit int, opts ...Option) {
	g := &gate{entered: make(chan struct{}, requests), release: make(chan struct{})}
	queued := make(chan struct{}, requests)
	s := New(g, opts...)
	s.onQueue = func() { queued <- struct{}{} }

	path := sockPath(t)
	l, err := socket.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() { defer close(served); _ = s.Serve(ctx, l) }()
	t.Cleanup(func() { cancel(); <-served })
	var once sync.Once
	releaseAll := func() { once.Do(func() { close(g.release) }) }
	t.Cleanup(releaseAll) // runs first, so a failed run does not hang Serve's drain

	statuses := make(chan string, requests)
	for i := 0; i < requests; i++ {
		go func() {
			c, err := socket.Dial(path)
			if err != nil {
				statuses <- "dial: " + err.Error()
				return
			}
			defer c.Close()
			protocol.Encode(c, protocol.Request{V: 1, Cmd: "read", Mode: "outline", URL: "https://a.com"})
			var resp protocol.Response
			if err := protocol.Decode(c, &resp); err != nil {
				statuses <- "decode: " + err.Error()
				return
			}
			statuses <- resp.Status
		}()
	}
	// limit reads are inside the reader and the rest wait for a slot.
	for i := 0; i < limit; i++ {
		waitFor(t, g.entered, "a read to enter the reader")
	}
	for i := 0; i < requests-limit; i++ {
		waitFor(t, queued, "a read to queue for a slot")
	}
	if got := g.running.Load(); got != int32(limit) {
		t.Fatalf("running reads = %d, want %d", got, limit)
	}
	releaseAll()
	for i := 0; i < requests; i++ {
		if st := <-statuses; st != "ok" {
			t.Fatalf("request %d: %s", i, st)
		}
	}
	if got := g.max.Load(); got != int32(limit) {
		t.Fatalf("peak concurrent reads = %d, want %d", got, limit)
	}
}
