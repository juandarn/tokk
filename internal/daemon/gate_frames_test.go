package daemon_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/juandarn/tokk/internal/daemon"
	"github.com/juandarn/tokk/internal/page"
	"github.com/juandarn/tokk/internal/socket"
)

func TestAFrameTheGateCannotInspectFailsTheStepClosedWithAReason(t *testing.T) {
	if sockAddr == "" {
		t.Skip("no Chrome/Chromium found")
	}
	br, err := daemon.NewBrowser() // the daemon's own flags keep site isolation on
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = br.Close() })
	sock := sockAddrFor(t)
	l, err := socket.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	serveOn(t, daemon.New(br), l)

	id := openSessionOn(t, sock)
	tokkOn(t, sock, "act", "-s", id, fmt.Sprintf(`[{"goto":%q}]`, site.URL+"/gate-tiny-frame.html"))
	if !br.HasIframeTarget() {
		t.Fatal("the fixture frame is not out of process: the test proves nothing")
	}
	page.SetAttachFault(errors.New("no session for the frame"))
	t.Cleanup(func() { page.SetAttachFault(nil) })
	before := orderHits.Load()
	exit, stdout, _ := tokkOn(t, sock, "act", "-s", id, `[{"click":"Continue"}]`)
	r := result(t, stdout)
	if exit != 1 || r.Status != "failed" || !strings.Contains(r.Message, "classifying the step") || orderHits.Load() != before {
		t.Fatalf("exit=%d hits=%d, want a failed step naming the classification that never ran: %s", exit, orderHits.Load()-before, stdout)
	}
}

func TestTheGateCoversACardFieldInASameProcessFrame(t *testing.T) {
	before := orderHits.Load()
	id := openSession(t)
	html := `<section><iframe srcdoc='<input autocomplete="cc-number">'></iframe><button type="button" onclick="fetch('/order')">Continue</button></section>`
	act(t, id, fmt.Sprintf(`[{"goto":%q}]`, snippetURL(html)))
	exit, stdout := act(t, id, `[{"click":"Continue"}]`)
	if r := result(t, stdout); exit != 3 || r.Reason != "approval_not_implemented" || orderHits.Load() != before {
		t.Fatalf("exit=%d, want denied: %s", exit, stdout)
	}
}
