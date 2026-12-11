package daemon_test

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/daemon"
)

const helperEnv = "TOKK_TEST_BROWSER_OWNER"

// ownBrowser is the child process of the daemon-death test: it launches a
// Chromium, reports its PID and waits to be killed.
func ownBrowser() {
	br, err := daemon.NewBrowser()
	if err != nil {
		panic(err)
	}
	fmt.Println(br.PID())
	time.Sleep(time.Minute)
}

func TestChromiumCommandLineIsHardened(t *testing.T) {
	if testBrowser == nil {
		t.Skip("no Chrome/Chromium found")
	}
	out, err := exec.Command("ps", "-ww", "-o", "command=", "-p", strconv.Itoa(testBrowser.PID())).Output()
	if err != nil {
		t.Fatal(err)
	}
	cmdline := string(out)
	if !strings.Contains(cmdline, "--remote-debugging-pipe") {
		t.Errorf("missing --remote-debugging-pipe: %s", cmdline)
	}
	for _, banned := range []string{
		"--remote-debugging-port",
		"site-per-process",
		"--disable-site-isolation-trials",
		"--disable-popup-blocking",
		"--enable-automation",
	} {
		if strings.Contains(cmdline, banned) {
			t.Errorf("command line contains %s", banned)
		}
	}
}

func TestCrossSiteIframeGetsItsOwnTarget(t *testing.T) {
	if testBrowser == nil {
		t.Skip("no Chrome/Chromium found")
	}
	child := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!doctype html><button>Pay</button>")
	}))
	defer child.Close()
	// localhost and 127.0.0.1 are different sites.
	childURL := strings.Replace(child.URL, "127.0.0.1", "localhost", 1) + "/"
	parent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<!doctype html><iframe src="%s"></iframe>`, childURL)
	}))
	defer parent.Close()

	b := testBrowser.Rod()
	p, err := b.Page(proto.TargetCreateTarget{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	tp := p.Timeout(30 * time.Second)
	if err := tp.Navigate(parent.URL); err != nil {
		t.Fatal(err)
	}
	if err := tp.WaitLoad(); err != nil {
		t.Fatal(err)
	}
	res, err := proto.TargetGetTargets{}.Call(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, ti := range res.TargetInfos {
		if ti.Type == "iframe" && ti.URL == childURL {
			return
		}
	}
	t.Fatalf("no iframe target for %s", childURL)
}

func TestChromiumExitsWhenTheDaemonIsKilled(t *testing.T) {
	if testBrowser == nil {
		t.Skip("no Chrome/Chromium found")
	}
	owner := exec.Command(os.Args[0])
	owner.Env = append(os.Environ(), helperEnv+"=1")
	stdout, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Process.Kill(); _ = owner.Wait() }()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("chromium pid %d outlived its killed daemon", pid)
		}
	}
}
