package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/juandarn/tokk/test/perf/bench"
)

// External snapshot tools. Each is invoked through npx and only counts when it
// runs with no interactive setup; otherwise the cause is recorded.
const (
	namePlaywright   = "Playwright MCP snapshot"
	nameAgentBrowser = "agent-browser snapshot"
	nameAgentBrowseI = "agent-browser snapshot -i"
)

// mcpClient is a minimal MCP stdio client (newline-delimited JSON-RPC).
type mcpClient struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	out   *bufio.Reader
	errb  *bytes.Buffer
	nextI int
}

func startMCP(args ...string) (*mcpClient, error) {
	cmd := exec.Command("npx", args...)
	errb := &bytes.Buffer{}
	cmd.Stderr = errb
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &mcpClient{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 1<<20), errb: errb}
	return c, nil
}

func (c *mcpClient) close() {
	_ = c.in.Close()
	// Kill the npx process group this client created (never pkill by name).
	_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}
}

func (c *mcpClient) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = c.in.Write(append(b, '\n'))
	return err
}

// call sends a request and waits for its response, skipping notifications.
func (c *mcpClient) call(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	c.nextI++
	id := c.nextI
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	type reply struct {
		raw json.RawMessage
		err error
	}
	ch := make(chan reply, 1)
	go func() {
		for {
			line, err := c.out.ReadBytes('\n')
			if err != nil {
				ch <- reply{nil, fmt.Errorf("read: %w (stderr: %s)", err, trim(c.errb.String()))}
				return
			}
			var msg struct {
				ID     *int            `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(line, &msg) != nil || msg.ID == nil || *msg.ID != id {
				continue
			}
			if msg.Error != nil {
				ch <- reply{nil, fmt.Errorf("rpc error: %s", msg.Error.Message)}
				return
			}
			ch <- reply{msg.Result, nil}
			return
		}
	}()
	select {
	case r := <-ch:
		return r.raw, r.err
	case <-time.After(timeout):
		return nil, fmt.Errorf("%s timed out after %s (stderr: %s)", method, timeout, trim(c.errb.String()))
	}
}

func trim(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

// toolText calls an MCP tool and returns the concatenated text content plus
// whether the tool flagged an error.
func (c *mcpClient) toolText(name string, args map[string]any, timeout time.Duration) (string, bool, error) {
	raw, err := c.call("tools/call", map[string]any{"name": name, "arguments": args}, timeout)
	if err != nil {
		return "", false, err
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", false, err
	}
	var sb strings.Builder
	for _, ct := range res.Content {
		if ct.Type == "text" {
			sb.WriteString(ct.Text)
		}
	}
	return sb.String(), res.IsError, nil
}

// playwrightSession starts @playwright/mcp headless against the installed
// Chrome and returns a function that sizes browser_snapshot for a URL.
type playwrightSession struct {
	c       *mcpClient
	version string
}

func startPlaywright() (*playwrightSession, string) {
	c, err := startMCP("-y", "@playwright/mcp@latest", "--headless", "--isolated", "--browser", "chrome")
	if err != nil {
		return nil, "could not start npx @playwright/mcp: " + err.Error()
	}
	raw, err := c.call("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "tokk-bench", "version": "0"},
	}, 180*time.Second)
	if err != nil {
		c.close()
		return nil, "Playwright MCP did not initialize: " + err.Error()
	}
	var init struct {
		ServerInfo struct {
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	_ = json.Unmarshal(raw, &init)
	if err := c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		c.close()
		return nil, "Playwright MCP initialized notification failed: " + err.Error()
	}
	return &playwrightSession{c: c, version: init.ServerInfo.Version}, ""
}

func (s *playwrightSession) snapshot(url string) bench.Measure {
	txt, isErr, err := s.c.toolText("browser_navigate", map[string]any{"url": url}, 90*time.Second)
	if err != nil {
		return bench.NotMeasured(namePlaywright, "browser_navigate: "+err.Error())
	}
	if isErr {
		return bench.NotMeasured(namePlaywright, "browser_navigate error: "+trim(txt))
	}
	txt, isErr, err = s.c.toolText("browser_snapshot", map[string]any{}, 90*time.Second)
	if err != nil {
		return bench.NotMeasured(namePlaywright, "browser_snapshot: "+err.Error())
	}
	if isErr {
		return bench.NotMeasured(namePlaywright, "browser_snapshot error: "+trim(txt))
	}
	return bench.NewMeasure(namePlaywright, len(txt))
}

// agentBrowser sizes `npx agent-browser snapshot` (and `-i`) in its own named
// session so no other agent-browser session is touched.
type agentBrowser struct {
	session string
}

func (a *agentBrowser) run(timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "npx", append([]string{"-y", "agent-browser"}, args...)...)
	cmd.Env = append(os.Environ(), "AGENT_BROWSER_SESSION="+a.session)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%v: %s", err, trim(errb.String()+out.String()))
	}
	return out.String(), nil
}

func (a *agentBrowser) snapshots(url string) []bench.Measure {
	names := []string{nameAgentBrowser, nameAgentBrowseI}
	fail := func(why string) []bench.Measure {
		return []bench.Measure{bench.NotMeasured(names[0], why), bench.NotMeasured(names[1], why)}
	}
	if _, err := a.run(120*time.Second, "open", url); err != nil {
		return fail("open: " + err.Error())
	}
	full, err := a.run(60*time.Second, "snapshot")
	if err != nil {
		return fail("snapshot: " + err.Error())
	}
	inter, ierr := a.run(60*time.Second, "snapshot", "-i")
	res := []bench.Measure{bench.NewMeasure(names[0], len(full)), {}}
	if ierr != nil {
		res[1] = bench.NotMeasured(names[1], "snapshot -i: "+ierr.Error())
	} else {
		res[1] = bench.NewMeasure(names[1], len(inter))
	}
	return res
}

func (a *agentBrowser) close() { _, _ = a.run(30*time.Second, "close") }
