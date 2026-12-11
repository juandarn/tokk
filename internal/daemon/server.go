// Package daemon serves tokk requests over a Unix socket and owns the browser.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sync"
	"time"

	"github.com/juandarn/tokk/internal/protocol"
)

// Reader produces page outlines. The production implementation drives
// Chromium; tests use fakes.
type Reader interface {
	Outline(ctx context.Context, url string) (Result, error)
}

// Result is a successful read: the final URL after redirects and the nodes.
// On failure Outline still sets URL to the best URL known (may be empty).
type Result struct {
	URL   string
	Nodes []protocol.Node
}

// Server handles one request per connection.
type Server struct {
	reader Reader
}

// New returns a Server backed by r.
func New(r Reader) *Server { return &Server{reader: r} }

const connTimeout = 60 * time.Second

// Serve accepts connections on l until ctx is cancelled, then closes l and
// waits for in-flight requests.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	go func() { <-ctx.Done(); l.Close() }()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.handle(ctx, c)
		}()
	}
}

func (s *Server) handle(ctx context.Context, c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(connTimeout))
	var req protocol.Request
	var resp protocol.Response
	if err := protocol.Decode(c, &req); err != nil {
		var pe *protocol.Error
		reason := protocol.ReasonMalformedMessage
		if errors.As(err, &pe) {
			reason = pe.Reason
		}
		resp = fail(protocol.StatusInvalidInput, reason, err.Error())
	} else {
		resp = s.dispatch(ctx, req)
	}
	_ = protocol.Encode(c, resp)
}

func fail(status, reason, msg string) protocol.Response {
	return protocol.Response{V: protocol.Version, Status: status, Reason: reason, Message: msg}
}

const badURL = "url must be an absolute http or https URL"

func (s *Server) dispatch(ctx context.Context, req protocol.Request) protocol.Response {
	if req.Cmd != "read" {
		return fail(protocol.StatusInvalidInput, protocol.ReasonUnknownCommand, fmt.Sprintf("unknown command %q; valid: read", req.Cmd))
	}
	if req.Mode != "outline" {
		return fail(protocol.StatusInvalidInput, protocol.ReasonUnsupportedMode, fmt.Sprintf("unsupported mode %q; valid: outline", req.Mode))
	}
	if req.URL == "" {
		return fail(protocol.StatusInvalidInput, protocol.ReasonMissingURL, badURL)
	}
	u, err := url.Parse(req.URL)
	switch {
	case err != nil || u.Scheme == "":
		return fail(protocol.StatusInvalidInput, protocol.ReasonInvalidURL, badURL)
	case u.Scheme != "http" && u.Scheme != "https":
		return fail(protocol.StatusInvalidInput, protocol.ReasonUnsupportedScheme, badURL)
	case u.Host == "":
		return fail(protocol.StatusInvalidInput, protocol.ReasonInvalidURL, badURL)
	}
	res, err := s.reader.Outline(ctx, req.URL)
	if err != nil {
		resp := fail(protocol.StatusFailed, protocol.ReasonOutlineFailed, err.Error())
		var pe *protocol.Error
		if errors.As(err, &pe) {
			resp.Reason, resp.Message = pe.Reason, pe.Message
		}
		resp.URL = res.URL
		return resp
	}
	nodes := res.Nodes
	if nodes == nil {
		nodes = []protocol.Node{}
	}
	payload, _ := json.Marshal(nodes)
	return protocol.Response{
		V: protocol.Version, Status: protocol.StatusOK, URL: res.URL,
		Outline: nodes, Tokens: len(payload) / 4,
	}
}
