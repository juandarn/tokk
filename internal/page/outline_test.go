package page

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/protocol"
)

func newBrowser(t *testing.T) *rod.Browser {
	t.Helper()
	bin, ok := launcher.LookPath()
	if !ok {
		t.Skip("no Chrome/Chromium found")
	}
	u, err := launcher.New().Bin(bin).Headless(true).Leakless(false).Launch()
	if err != nil {
		t.Fatal(err)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func fixtureServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.FileServer(http.Dir("../../test/fixtures")))
	t.Cleanup(srv.Close)
	if _, err := os.Stat("../../test/fixtures/shop.html"); err != nil {
		t.Fatal(err)
	}
	return srv
}

func has(nodes []protocol.Node, role, name string) bool {
	for _, n := range nodes {
		if n.Role == role && n.Name == name {
			return true
		}
	}
	return false
}

func TestOutlineShopFixture(t *testing.T) {
	b := newBrowser(t)
	srv := fixtureServer(t)
	p, err := b.Page(proto.TargetCreateTarget{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Navigate(srv.URL + "/shop.html"); err != nil {
		t.Fatal(err)
	}
	if err := p.WaitLoad(); err != nil {
		t.Fatal(err)
	}
	nodes, err := Outline(p)
	if err != nil {
		t.Fatal(err)
	}

	want := []struct{ role, name string }{
		{"navigation", "Main"},
		{"link", "Home"},
		{"main", ""},
		{"heading", "Summer Sale"},
		{"searchbox", "Search products"},
		{"textbox", "Email address"},
		{"button", "Add to cart"},
		{"button", "Pay now"},
		{"img", "Product photo"},
		{"button", "Shadow buy"},
	}
	for _, w := range want {
		if !has(nodes, w.role, w.name) {
			t.Errorf("missing %s %q in %+v", w.role, w.name, nodes)
		}
	}
	for _, hidden := range []string{"Secret hidden", "Aria hidden", "Attr hidden", "Invisible"} {
		if has(nodes, "button", hidden) {
			t.Errorf("hidden node %q leaked", hidden)
		}
	}
	// Document order: heading comes before the buttons.
	idx := func(role, name string) int {
		for i, n := range nodes {
			if n.Role == role && n.Name == name {
				return i
			}
		}
		return -1
	}
	if !(idx("heading", "Summer Sale") < idx("button", "Add to cart") && idx("button", "Add to cart") < idx("button", "Shadow buy")) {
		t.Errorf("outline not in document order: %+v", nodes)
	}
	for _, n := range nodes {
		if n.Role == "heading" && n.Level != 1 {
			t.Errorf("heading level = %d, want 1", n.Level)
		}
	}
}
