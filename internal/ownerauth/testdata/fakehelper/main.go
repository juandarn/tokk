// Command fakehelper stands in for the tokk-approve helper in tests.
// FAKE_MODE selects the scripted behavior.
package main

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	switch os.Getenv("FAKE_MODE") {
	case "approved":
		fmt.Println(`{"v":1,"result":"approved","detail":"ok"}`)
	case "denied":
		fmt.Println(`{"v":1,"result":"denied","detail":"user cancel"}`)
		os.Exit(3)
	case "timeout":
		fmt.Println(`{"v":1,"result":"timeout","detail":"timed out"}`)
		os.Exit(3)
	case "unavailable":
		fmt.Println(`{"v":1,"result":"unavailable","detail":"LAError -1"}`)
		os.Exit(10)
	case "garbage":
		fmt.Println("not json at all")
	case "empty":
	case "two_lines":
		fmt.Println(`{"v":1,"result":"denied"}`)
		fmt.Println(`{"v":1,"result":"approved"}`)
	case "bad_version":
		fmt.Println(`{"v":2,"result":"approved"}`)
	case "unknown_result":
		fmt.Println(`{"v":1,"result":"yes"}`)
	case "approved_wrong_exit":
		fmt.Println(`{"v":1,"result":"approved"}`)
		os.Exit(3)
	case "denied_exit0":
		fmt.Println(`{"v":1,"result":"denied"}`)
	case "crash":
		os.Exit(2)
	case "crash_after_approved":
		fmt.Println(`{"v":1,"result":"approved"}`)
		os.Exit(139)
	case "echo_args":
		fmt.Printf("{\"v\":1,\"result\":\"denied\",\"detail\":%q}\n", strings.Join(os.Args[1:], "|"))
		os.Exit(3)
	case "approved_padded": // valid JSON that only parses if the overflow is silently cut
		fmt.Print(`{"v":1,"result":"approved"}`, strings.Repeat(" ", 1<<20), "\n")
	case "huge":
		fmt.Print(strings.Repeat("x", 1<<20))
	case "hang": // exits cleanly on SIGTERM, like the real helper
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM)
		fmt.Fprintln(os.Stderr, "ready")
		<-ch
		fmt.Println(`{"v":1,"result":"cancelled"}`)
		os.Exit(143)
	case "stubborn": // ignores SIGTERM, must be killed
		signal.Ignore(syscall.SIGTERM)
		fmt.Fprintln(os.Stderr, "ready")
		time.Sleep(time.Hour) // select{} would trip Go's deadlock detector and exit
	case "hang_then_approve_on_term": // answers approved when told to stop
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM)
		fmt.Fprintln(os.Stderr, "ready")
		<-ch
		fmt.Println(`{"v":1,"result":"approved"}`)
	default:
		fmt.Fprintln(os.Stderr, "unknown FAKE_MODE")
		os.Exit(99)
	}
}
