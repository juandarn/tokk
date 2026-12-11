package daemon_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-rod/rod/lib/proto"
)

// tokk presents as the Chrome it drives: no emulated device and no spoofing.
func TestRequestsCarryTheIdentityOfTheInstalledChrome(t *testing.T) {
	if testBrowser == nil {
		t.Skip("no Chrome/Chromium found")
	}
	v, err := proto.BrowserGetVersion{}.Call(testBrowser.Rod())
	if err != nil {
		t.Fatal(err)
	}
	_, full, _ := strings.Cut(v.Product, "/")
	major, _, _ := strings.Cut(full, ".")

	headers := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			headers <- r.Header.Clone()
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><h1></h1><script>document.querySelector('h1').textContent = innerWidth + 'px'</script>`)
	}))
	defer srv.Close()

	exit, stdout, _ := readOutline(t, srv.URL+"/")
	if exit != 0 || !strings.Contains(stdout, `"name":"1280px"`) {
		t.Errorf("viewport width: exit=%d %s", exit, stdout)
	}
	h := <-headers
	if got := h.Get("User-Agent"); got != v.UserAgent {
		t.Errorf("User-Agent = %q, want the browser's own %q", got, v.UserAgent)
	}
	if got := h.Get("Sec-Ch-Ua"); !strings.Contains(got, `v="`+major+`"`) {
		t.Errorf("sec-ch-ua = %q, want brands of version %s", got, major)
	}
	if got := h.Get("Accept-Language"); got == "" || got == "en" {
		t.Errorf("Accept-Language = %q, want Chrome's own list", got)
	}
}
