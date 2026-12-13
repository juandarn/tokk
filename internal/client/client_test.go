package client

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func run(env map[string]string, args ...string) (exit int, stdout, stderr string) {
	var out, errb bytes.Buffer
	// The test binary must never auto-start itself as a daemon.
	getenv := func(k string) string {
		if v, ok := env[k]; ok {
			return v
		}
		if k == "TOKK_NO_AUTOSTART" {
			return "1"
		}
		return ""
	}
	exit = Run(args, getenv, &out, &errb)
	return exit, out.String(), errb.String()
}

func shortSock(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "tokk.sock")
}

// fakeDaemon is a process-boundary fake: it accepts one connection, records
// the request line the client sent, and answers with a canned reply.
func fakeDaemon(t *testing.T, reply string) (sock string, request <-chan string) {
	t.Helper()
	sock = shortSock(t)
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	go func() {
		defer l.Close()
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		line, _ := bufio.NewReader(c).ReadString('\n')
		got <- line
		if reply != "" {
			c.Write([]byte(reply))
		}
	}()
	t.Cleanup(func() { l.Close() })
	return sock, got
}

func TestInvalidInputExitsTwoWithJSONOnStdoutAndDiagnosticOnStderr(t *testing.T) {
	const noDaemon = "/nonexistent/tokk.sock" // proves the daemon is never needed to reject bad input
	tests := []struct {
		name       string
		args       []string
		wantReason string
		wantErr    string
	}{
		{"no arguments", nil, "missing_subcommand", "missing subcommand; valid: read, act, session, daemon run"},
		{"unknown subcommand", []string{"dance"}, "unknown_subcommand", `unknown subcommand "dance"; valid: read, act, session, daemon run`},
		{"unknown flag", []string{"read", "--bogus", "https://a.com"}, "unknown_flag", "flag provided but not defined: -bogus"},
		{"unknown flag after the url", []string{"read", "https://a.com", "--bogus"}, "unknown_flag", "flag provided but not defined: -bogus"},
		{"missing url", []string{"read", "--mode", "outline"}, "missing_url", "expected exactly one URL argument"},
		{"two urls", []string{"read", "https://a.com", "https://b.com"}, "too_many_urls", "expected exactly one URL argument"},
		{"unsupported mode", []string{"read", "--mode", "actions", "https://a.com"}, "unsupported_mode", `unsupported mode "actions"; valid: text, outline`},
		{"unsupported format", []string{"read", "--format", "xml", "https://a.com"}, "unsupported_format", `unsupported format "xml"; valid: json, text`},
		{"daemon without run", []string{"daemon"}, "usage", "usage: tokk daemon run|stop"},
		{"mode flag without value", []string{"read", "https://a.com", "--mode"}, "missing_flag_value", "flag needs an argument: -mode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exit, stdout, stderr := run(map[string]string{"TOKK_ADDR": noDaemon}, tt.args...)
			quoted, _ := json.Marshal(tt.wantErr)
			wantOut := `{"v":1,"status":"invalid_input","reason":"` + tt.wantReason + `","message":` + string(quoted) + `}` + "\n"
			if exit != 2 || stdout != wantOut || stderr != "tokk: "+tt.wantErr+"\n" {
				t.Fatalf("exit=%d\n stdout=%q\nwant   =%q\n stderr=%q", exit, stdout, wantOut, stderr)
			}
		})
	}
}

func TestDaemonDownExitsSixAsDaemonError(t *testing.T) {
	missing := shortSock(t) // the path does not exist
	stale := shortSock(t)   // a socket file with nobody listening
	l, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()

	for name, sock := range map[string]string{"socket file missing": missing, "stale socket file": stale} {
		t.Run(name, func(t *testing.T) {
			exit, stdout, stderr := run(map[string]string{"TOKK_ADDR": sock}, "read", "--mode", "outline", "https://a.com")
			wantErr := "daemon not reachable at " + sock + " (start it with `tokk daemon run`): dial unix " + sock + ": connect: "
			if exit != 6 {
				t.Fatalf("exit = %d, want 6", exit)
			}
			if !bytes.HasPrefix([]byte(stdout), []byte(`{"v":1,"status":"daemon_error","reason":"not_running","message":"`+wantErr)) || stdout[len(stdout)-3:] != "\"}\n" {
				t.Fatalf("stdout = %q", stdout)
			}
			if !bytes.HasPrefix([]byte(stderr), []byte("tokk: "+wantErr)) {
				t.Fatalf("stderr = %q", stderr)
			}
		})
	}
}

func TestSendsExactlyOneVersionedRequest(t *testing.T) {
	sock, request := fakeDaemon(t, `{"v":1,"status":"ok","url":"https://a.com/x","outline":[],"tokens":0}`+"\n")
	exit, _, _ := run(map[string]string{"TOKK_ADDR": sock}, "read", "--mode", "outline", "https://a.com/x")
	if exit != 0 {
		t.Fatalf("exit = %d", exit)
	}
	if got, want := <-request, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com/x"}`+"\n"; got != want {
		t.Fatalf("request = %q, want %q", got, want)
	}
}

func TestExitCodeFollowsDaemonStatus(t *testing.T) {
	tests := []struct {
		name       string
		reply      string
		wantExit   int
		wantStdout string
		wantStderr string
	}{
		{
			"ok prints the response and exits 0",
			`{"v":1,"status":"ok","url":"u","outline":[{"role":"button","name":"Pay"}],"tokens":4}` + "\n",
			0,
			`{"v":1,"status":"ok","url":"u","outline":[{"role":"button","name":"Pay"}],"tokens":4}` + "\n",
			"",
		},
		{
			"failed exits 1",
			`{"v":1,"status":"failed","reason":"dns","message":"navigate: boom"}` + "\n",
			1,
			`{"v":1,"status":"failed","reason":"dns","message":"navigate: boom"}` + "\n",
			"tokk: failed: navigate: boom\n",
		},
		{
			"invalid_input from the daemon exits 2",
			`{"v":1,"status":"invalid_input","reason":"bad_page","message":"nope"}` + "\n",
			2,
			`{"v":1,"status":"invalid_input","reason":"bad_page","message":"nope"}` + "\n",
			"tokk: invalid_input: nope\n",
		},
		{
			"an unknown status is a failure, never success, and gets a reason",
			`{"v":1,"status":"mystery"}` + "\n",
			1,
			`{"v":1,"status":"mystery","reason":"bad_reply","message":"daemon answered status \"mystery\" without a reason"}` + "\n",
			"tokk: mystery: daemon answered status \"mystery\" without a reason\n",
		},
		{
			"a known non-ok status without a reason is completed by the client",
			`{"v":1,"status":"failed"}` + "\n",
			1,
			`{"v":1,"status":"failed","reason":"bad_reply","message":"daemon answered status \"failed\" without a reason"}` + "\n",
			"tokk: failed: daemon answered status \"failed\" without a reason\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sock, _ := fakeDaemon(t, tt.reply)
			exit, stdout, stderr := run(map[string]string{"TOKK_ADDR": sock}, "read", "https://a.com")
			if exit != tt.wantExit || stdout != tt.wantStdout || stderr != tt.wantStderr {
				t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
			}
		})
	}
}

func TestBrokenDaemonRepliesExitSix(t *testing.T) {
	tests := []struct{ name, reply, reason string }{
		{"daemon hangs up without replying", "", "no_reply"},
		{"daemon replies with garbage", "not json\n", "bad_reply"},
		{"daemon speaks another protocol version", `{"v":2,"status":"ok"}` + "\n", "version_mismatch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sock, _ := fakeDaemon(t, tt.reply)
			exit, stdout, stderr := run(map[string]string{"TOKK_ADDR": sock}, "read", "https://a.com")
			if exit != 6 || !bytes.HasPrefix([]byte(stdout), []byte(`{"v":1,"status":"daemon_error","reason":"`+tt.reason+`","message":"read response: `)) || stderr == "" {
				t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
			}
		})
	}
}

func TestSilentDaemonTimesOutWithExitSix(t *testing.T) {
	// The fake accepts and reads the request but never answers nor closes.
	sock := shortSock(t)
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		bufio.NewReader(c).ReadString('\n')
		<-release // hold the connection open without replying
	}()
	t.Cleanup(func() { close(release); l.Close() })
	old := callDeadline
	callDeadline = 200 * time.Millisecond
	t.Cleanup(func() { callDeadline = old })

	exit, stdout, stderr := run(map[string]string{"TOKK_ADDR": sock}, "read", "https://a.com")
	wantPrefix := `{"v":1,"status":"daemon_error","reason":"no_reply","message":"read response: read message: read unix `
	if exit != 6 || !strings.HasPrefix(stdout, wantPrefix) || !strings.HasSuffix(stdout, `: i/o timeout"}`+"\n") {
		t.Fatalf("exit=%d stdout=%q", exit, stdout)
	}
	if !strings.HasPrefix(stderr, "tokk: read response: read message: read unix ") {
		t.Fatalf("stderr=%q", stderr)
	}
}

func TestFlagsAreAcceptedBeforeAndAfterTheURL(t *testing.T) {
	argsets := map[string][]string{
		"flags first":       {"read", "--mode", "outline", "--format", "json", "https://a.com/"},
		"flags last":        {"read", "https://a.com/", "--mode", "outline", "--format", "json"},
		"flags around":      {"read", "--format", "json", "https://a.com/", "--mode", "outline"},
		"after double dash": {"read", "--mode", "outline", "--", "https://a.com/"},
	}
	for name, args := range argsets {
		t.Run(name, func(t *testing.T) {
			sock, request := fakeDaemon(t, `{"v":1,"status":"ok","outline":[],"tokens":0}`+"\n")
			exit, _, _ := run(map[string]string{"TOKK_ADDR": sock}, args...)
			if exit != 0 {
				t.Fatalf("exit = %d", exit)
			}
			if got, want := <-request, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com/"}`+"\n"; got != want {
				t.Fatalf("request = %q", got)
			}
		})
	}
}

func TestPageFlagIsSentAndValidated(t *testing.T) {
	sock, request := fakeDaemon(t, `{"v":1,"status":"ok","outline":[],"tokens":0}`+"\n")
	exit, _, _ := run(map[string]string{"TOKK_ADDR": sock}, "read", "--mode", "outline", "--page", "2", "https://a.com")
	if exit != 0 {
		t.Fatalf("exit = %d", exit)
	}
	if got, want := <-request, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com","page":2}`+"\n"; got != want {
		t.Fatalf("request = %q, want %q", got, want)
	}
	tests := []struct{ name, page, reason, msg string }{
		{"zero", "0", "bad_page", "page must be 1 or greater, got 0"},
		{"negative", "-3", "bad_page", "page must be 1 or greater, got -3"},
		{"not a number", "abc", "bad_flag_value", `invalid value "abc" for flag -page: parse error`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exit, stdout, stderr := run(map[string]string{"TOKK_ADDR": "/nonexistent/tokk.sock"}, "read", "--mode", "outline", "--page", tt.page, "https://a.com")
			quoted, _ := json.Marshal(tt.msg)
			want := `{"v":1,"status":"invalid_input","reason":"` + tt.reason + `","message":` + string(quoted) + `}` + "\n"
			if exit != 2 || stdout != want || stderr != "tokk: "+tt.msg+"\n" {
				t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
			}
		})
	}
}

func TestReadDefaultsToTheTextViewAndSendsQueryAndBudget(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"default", []string{"https://a.com"}, `{"v":1,"cmd":"read","mode":"text","url":"https://a.com"}`},
		{"query and budget", []string{"--query", "cancel policy", "--budget", "600", "https://a.com"}, `{"v":1,"cmd":"read","mode":"text","url":"https://a.com","query":"cancel policy","budget":600}`},
		{"explicit outline", []string{"--mode", "outline", "https://a.com"}, `{"v":1,"cmd":"read","mode":"outline","url":"https://a.com"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sock, request := fakeDaemon(t, `{"v":1,"status":"ok","text":"x","tokens":1}`+"\n")
			exit, _, _ := run(map[string]string{"TOKK_ADDR": sock}, append([]string{"read"}, tt.args...)...)
			if got := <-request; exit != 0 || got != tt.want+"\n" {
				t.Fatalf("exit=%d request = %q, want %q", exit, got, tt.want)
			}
		})
	}
}

func TestReadFlagsThatDoNotApplyToTheModeAreRejected(t *testing.T) {
	tests := []struct {
		name, reason, msg string
		args              []string
	}{
		{"page with the text view", "bad_page", "--page applies to the outline and diff views; the text view uses --query and --budget", []string{"--page", "2"}},
		{"query with outline", "bad_flag_value", "--query and --budget apply to the text view only", []string{"--mode", "outline", "--query", "x"}},
		{"budget with outline", "bad_flag_value", "--query and --budget apply to the text view only", []string{"--mode", "outline", "--budget", "100"}},
		{"zero budget", "bad_flag_value", "budget must be between 1 and 50000 tokens, got 0", []string{"--budget", "0"}},
		{"huge budget", "bad_flag_value", "budget must be between 1 and 50000 tokens, got 50001", []string{"--budget", "50001"}},
		{"budget not a number", "bad_flag_value", `invalid value "abc" for flag -budget: parse error`, []string{"--budget", "abc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exit, stdout, stderr := run(map[string]string{"TOKK_ADDR": "/nonexistent/tokk.sock"}, append(append([]string{"read"}, tt.args...), "https://a.com")...)
			quoted, _ := json.Marshal(tt.msg)
			want := `{"v":1,"status":"invalid_input","reason":"` + tt.reason + `","message":` + string(quoted) + `}` + "\n"
			if exit != 2 || stdout != want || stderr != "tokk: "+tt.msg+"\n" {
				t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
			}
		})
	}
}

func TestTextViewPrintsThePageTextAsIsInTextFormat(t *testing.T) {
	sock, _ := fakeDaemon(t, `{"v":1,"status":"ok","url":"u","text":"# \"T\" \"u\"\nlink \"A\" @1\n","tokens":9}`+"\n")
	exit, stdout, _ := run(map[string]string{"TOKK_ADDR": sock}, "read", "--format", "text", "https://a.com")
	if want := "# \"T\" \"u\"\nlink \"A\" @1\n"; exit != 0 || stdout != want {
		t.Fatalf("exit=%d stdout=%q want %q", exit, stdout, want)
	}
}

func TestTextFormatSaysWhereToContinueWhenTruncated(t *testing.T) {
	sock, _ := fakeDaemon(t, `{"v":1,"status":"ok","outline":[{"role":"link","name":"A"}],"tokens":9,"truncated":true,"page":1,"pages":84,"next_page":2}`+"\n")
	exit, stdout, _ := run(map[string]string{"TOKK_ADDR": sock}, "read", "--mode", "outline", "--format", "text", "https://a.com")
	if want := "link \"A\"\n# truncated: page 1 of 84; next: --page 2\n"; exit != 0 || stdout != want {
		t.Fatalf("exit=%d stdout=%q want %q", exit, stdout, want)
	}
}

func TestTextFormat(t *testing.T) {
	sock, _ := fakeDaemon(t, `{"v":1,"status":"ok","outline":[{"role":"heading","name":"Hi","level":1},{"role":"main"}],"tokens":9}`+"\n")
	exit, stdout, _ := run(map[string]string{"TOKK_ADDR": sock}, "read", "--mode", "outline", "--format", "text", "https://a.com")
	if want := "heading[1] \"Hi\"\nmain \"\"\n"; exit != 0 || stdout != want {
		t.Fatalf("exit=%d stdout=%q want %q", exit, stdout, want)
	}
}

func TestFormatPrecedenceFlagThenEnvThenTerminalDetection(t *testing.T) {
	const reply = `{"v":1,"status":"ok","url":"u","outline":[{"role":"main"}],"tokens":4}` + "\n"
	const asJSON = reply
	const asText = "main \"\"\n"
	tests := []struct {
		name string
		tty  bool
		env  string
		args []string
		want string
	}{
		{"not a terminal defaults to json", false, "", nil, asJSON},
		{"a terminal defaults to text", true, "", nil, asText},
		{"env text beats a non-terminal", false, "text", nil, asText},
		{"env json beats a terminal", true, "json", nil, asJSON},
		{"flag json beats env text", false, "text", []string{"--format", "json"}, asJSON},
		{"flag text beats env json on a terminal", true, "json", []string{"--format", "text"}, asText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := isTerminal
			isTerminal = func(io.Writer) bool { return tt.tty }
			t.Cleanup(func() { isTerminal = old })
			sock, _ := fakeDaemon(t, reply)
			args := append([]string{"read", "--mode", "outline"}, append(tt.args, "https://a.com")...)
			exit, stdout, _ := run(map[string]string{"TOKK_ADDR": sock, "TOKK_FORMAT": tt.env}, args...)
			if exit != 0 || stdout != tt.want {
				t.Fatalf("exit=%d stdout=%q want %q", exit, stdout, tt.want)
			}
		})
	}
}

func TestInvalidTokkFormatIsRejectedEvenWithoutAFlag(t *testing.T) {
	exit, stdout, stderr := run(map[string]string{"TOKK_ADDR": "/nonexistent/tokk.sock", "TOKK_FORMAT": "xml"}, "read", "https://a.com")
	msg := `unsupported TOKK_FORMAT "xml"; valid: json, text`
	want := `{"v":1,"status":"invalid_input","reason":"unsupported_format","message":` + `"unsupported TOKK_FORMAT \"xml\"; valid: json, text"}` + "\n"
	if exit != 2 || stdout != want || stderr != "tokk: "+msg+"\n" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
	}
}

func TestVersionAndHelp(t *testing.T) {
	exit, stdout, stderr := run(nil, "--version")
	if exit != 0 || stdout != "tokk 0.2.0-m2 (schema v1)\n" || stderr != "" {
		t.Fatalf("--version: exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
	}
	for _, args := range [][]string{{"-h"}, {"--help"}, {"read", "-h"}} {
		exit, stdout, stderr := run(nil, args...)
		if exit != 0 || stdout != usage || stderr != "" {
			t.Fatalf("%v: exit=%d stdout=%q stderr=%q", args, exit, stdout, stderr)
		}
	}
}
