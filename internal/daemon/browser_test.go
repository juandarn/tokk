package daemon_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-rod/rod/lib/launcher"

	"github.com/juandarn/tokk/internal/client"
	"github.com/juandarn/tokk/internal/daemon"
	"github.com/juandarn/tokk/internal/protocol"
	"github.com/juandarn/tokk/internal/socket"
)

// End to end: real Chromium, in-process daemon on a temp socket, real client.
func TestEndToEndReadOutline(t *testing.T) {
	if _, ok := launcher.LookPath(); !ok {
		t.Skip("no Chrome/Chromium found")
	}
	site := httptest.NewServer(http.FileServer(http.Dir("../../test/fixtures")))
	defer site.Close()

	dir, err := os.MkdirTemp("/tmp", "tk")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "tokk.sock")

	br, err := daemon.NewBrowser()
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	l, err := socket.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = daemon.New(br).Serve(ctx, l) }()
	defer func() { cancel(); <-done }()

	var out, errb bytes.Buffer
	env := func(k string) string {
		if k == "TOKK_ADDR" {
			return sock
		}
		return ""
	}
	url := site.URL + "/shop.html"
	code := client.Run([]string{"read", "--mode", "outline", url}, env, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d stdout %s stderr %s", code, out.String(), errb.String())
	}
	var resp protocol.Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status != "ok" || resp.URL != url || resp.Tokens <= 0 {
		t.Fatalf("response %+v", resp)
	}
	found := map[string]bool{}
	for _, n := range resp.Outline {
		found[n.Role+"|"+n.Name] = true
	}
	for _, k := range []string{"button|Add to cart", "button|Pay now", "button|Shadow buy", "heading|Summer Sale", "textbox|Email address"} {
		if !found[k] {
			t.Errorf("missing %s in %+v", k, resp.Outline)
		}
	}
	if found["button|Secret hidden"] {
		t.Error("hidden button leaked")
	}

	// A second read reuses the same browser.
	code = client.Run([]string{"read", "--mode", "outline", url}, env, &bytes.Buffer{}, &errb)
	if code != 0 {
		t.Fatalf("second read exit %d", code)
	}
}
