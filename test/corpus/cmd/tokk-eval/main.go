// Command tokk-eval runs the real tokk daemon and CLI over the corpus and
// writes results/<date>-<sha>.json and RESULTS.md.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/juandarn/tokk/test/corpus/corpus"
)

const reproduce = "go run ./test/corpus/cmd/tokk-eval -dir test/corpus"

type cliReader struct {
	bin  string
	addr string
}

// Read runs one `tokk read` and parses its JSON.
func (r cliReader) Read(ctx context.Context, url string, page int) (corpus.Page, *corpus.Failure) {
	args := []string{"read", "--mode", "outline", "--format", "json"}
	if page > 1 {
		args = append(args, "--page", strconv.Itoa(page))
	}
	args = append(args, url)
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.bin, args...)
	// The evaluator owns the daemon: an auto-started one would outlive the run.
	cmd.Env = append(os.Environ(), "TOKK_ADDR="+r.addr, "TOKK_NO_AUTOSTART=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	err := cmd.Run()
	ms := time.Since(start).Milliseconds()
	p, fail := corpus.ParseResponse(stdout.Bytes(), ms)
	if fail != nil && fail.Reason == "bad_output" {
		if ctx.Err() != nil {
			return p, &corpus.Failure{Reason: "eval_timeout", Message: "tokk read did not answer within 100s"}
		}
		fail.Message = strings.TrimSpace(fmt.Sprintf("%v %s", err, stderr.String()))
	}
	return p, fail
}

func main() {
	dir := flag.String("dir", "test/corpus", "corpus directory")
	tokk := flag.String("tokk", "", "tokk binary (default: build ./cmd/tokk of the current checkout)")
	conc := flag.Int("conc", 3, "sites evaluated at a time (max 4)")
	maxPages := flag.Int("max-pages", 10, "pages read per site")
	only := flag.String("only", "", "comma separated site ids (debug; writes nothing)")
	flag.Parse()
	if *conc < 1 || *conc > 4 {
		fatal(fmt.Errorf("-conc must be 1..4"))
	}

	var sf corpus.SitesFile
	mustRead(filepath.Join(*dir, "sites.json"), &sf)
	var af corpus.ActionsFile
	mustRead(filepath.Join(*dir, "actions.json"), &af)
	actions := map[string][]corpus.Action{}
	for _, s := range af.Sites {
		actions[s.ID] = s.Actions
	}

	root := gitOut("rev-parse", "--show-toplevel")
	sha := gitOut("rev-parse", "--short", "HEAD")
	if gitOut("status", "--porcelain", "--", "cmd", "internal", "go.mod", "go.sum") != "" {
		sha += "-dirty"
	}

	work, err := os.MkdirTemp("", "tokk-eval-")
	fatal(err)
	defer os.RemoveAll(work)
	bin := *tokk
	if bin == "" {
		bin = filepath.Join(work, "tokk")
		build := exec.Command("go", "build", "-o", bin, "./cmd/tokk")
		build.Dir, build.Stderr = root, os.Stderr
		fatal(build.Run())
	}
	version, _ := exec.Command(bin, "--version").Output()

	sock := filepath.Join(work, "d.sock")
	stop := startDaemon(bin, sock)
	defer stop()

	reader := cliReader{bin: bin, addr: sock}
	var todo []corpus.Site
	for _, s := range sf.Sites {
		if *only == "" || slices.Contains(strings.Split(*only, ","), s.ID) {
			todo = append(todo, s)
		}
	}
	results := make([]corpus.SiteResult, len(todo))
	var wg sync.WaitGroup
	sem := make(chan struct{}, *conc)
	for i, s := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = corpus.RunSite(context.Background(), reader, s, actions[s.ID], *maxPages)
			r := results[i]
			found := 0
			for _, a := range r.Actions {
				if a.Found {
					found++
				}
			}
			fmt.Fprintf(os.Stderr, "%-16s %-7s %d/%d found, %d pages, %d tokens %s\n", s.ID, r.Status, found, len(r.Actions), r.PagesRead, r.TotalTokens, r.Reason)
			time.Sleep(500 * time.Millisecond) // politeness gap per worker
		}()
	}
	wg.Wait()
	if *only != "" {
		return
	}

	date := time.Now().UTC().Format("2006-01-02")
	rep := corpus.Report{
		Meta: corpus.Meta{
			Date: date, TokkSHA: sha, TokkVersion: strings.TrimSpace(string(version)), Chrome: af.Chrome,
			Command: reproduce, Concurrency: *conc, MaxPages: *maxPages, TrancoList: sf.Source.TrancoListID,
		},
		Summary: corpus.Aggregate(results),
		Sites:   results,
	}
	resDir := filepath.Join(*dir, "results")
	fatal(os.MkdirAll(resDir, 0o755))
	b, err := json.MarshalIndent(rep, "", "  ")
	fatal(err)
	fatal(os.WriteFile(filepath.Join(resDir, corpus.ResultFileName(date, sha)), append(b, '\n'), 0o644))
	fatal(os.WriteFile(filepath.Join(*dir, "RESULTS.md"), []byte(corpus.RenderMarkdown(rep, 10)), 0o644))
	fmt.Fprintf(os.Stderr, "recall %.1f%%, failed %d/%d\n", 100*rep.Summary.Recall, rep.Summary.Failed, rep.Summary.Sites)
}

// startDaemon runs `tokk daemon run` on sock and returns a stop function that
// signals that PID (never pkill) and waits for it.
func startDaemon(bin, sock string) func() {
	cmd := exec.Command(bin, "daemon", "run")
	cmd.Env = append(os.Environ(), "TOKK_ADDR="+sock)
	var log bytes.Buffer
	cmd.Stderr = &log
	fatal(cmd.Start())
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	stop := func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	cleanups = append(cleanups, stop)
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if c, err := net.Dial("unix", sock); err == nil {
			c.Close()
			return stop
		}
		select {
		case <-done:
			fatal(fmt.Errorf("daemon exited early: %s", log.String()))
		case <-time.After(200 * time.Millisecond):
		}
	}
	stop()
	fatal(fmt.Errorf("daemon did not listen on %s: %s", sock, log.String()))
	return nil
}

func gitOut(args ...string) string {
	out, err := exec.Command("git", args...).Output()
	fatal(err)
	return strings.TrimSpace(string(out))
}

func mustRead(path string, v any) {
	b, err := os.ReadFile(path)
	fatal(err)
	fatal(json.Unmarshal(b, v))
}

var cleanups []func() // run before exit so a failure never orphans the daemon

func fatal(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "tokk-eval:", err)
		for _, c := range cleanups {
			c()
		}
		os.Exit(1)
	}
}
