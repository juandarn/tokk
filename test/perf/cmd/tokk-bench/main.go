// Command tokk-bench measures `tokk read` latency, payload size, parallelism
// and memory against a real daemon and writes raw JSON plus RESULTS.md.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/juandarn/tokk/internal/daemon"
	"github.com/juandarn/tokk/test/perf/bench"
)

var defaultSites = []string{
	"https://example.com/",
	"https://news.ycombinator.com/",
	"https://en.wikipedia.org/wiki/Barranquilla",
	"https://github.com/juandarn/tokk",
	"https://www.mercadolibre.com.co/",
	"https://www.avianca.com/",
	"https://www.bbc.com/mundo",
	"https://developer.mozilla.org/",
}

const maxPages = 40

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "tokk-bench:", err)
		os.Exit(1)
	}
}

func run() error {
	sitesFlag := flag.String("sites", strings.Join(defaultSites, ","), "comma-separated URLs")
	warm := flag.Int("warm", 10, "warm reads per site")
	rounds := flag.Int("rounds", 3, "sequential-vs-concurrent rounds")
	skipExt := flag.Bool("skip-external", false, "skip Playwright MCP and agent-browser")
	outDir := flag.String("out", "test/perf", "output directory (results/ and RESULTS.md go here, relative to the repo root)")
	flag.Parse()
	sites := strings.Split(*sitesFlag, ",")

	root, err := gitOut(".", "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("find repo root: %w", err)
	}
	sha, _ := gitOut(root, "rev-parse", "--short", "HEAD")
	dirtyOut, _ := gitOut(root, "status", "--porcelain", "--", ".", ":!test/perf/results", ":!test/perf/RESULTS.md")
	res := bench.Result{
		Date:               time.Now().Format("2006-01-02"),
		Commit:             sha,
		Dirty:              dirtyOut != "",
		Command:            reproduceCommand(*sitesFlag, *warm, *rounds, *skipExt),
		WarmReads:          *warm,
		MaxConcurrentReads: daemon.DefaultConfig().MaxConcurrent,
		Machine:            machineInfo(),
	}

	tmp, err := os.MkdirTemp("", "tokkbin")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "tokk")
	build := exec.Command("go", "build", "-o", bin, "./cmd/tokk")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("build tokk: %v\n%s", err, out)
	}

	d, err := startDaemon(bin)
	if err != nil {
		return err
	}
	var stopOnce sync.Once
	stopDaemon := func() {
		stopOnce.Do(func() {
			if n := d.stop(); n > 0 {
				res.Notes = append(res.Notes, fmt.Sprintf("%d orphaned Chrome processes from the daemon tree had to be killed after shutdown.", n))
			}
		})
	}
	defer stopDaemon()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() { <-sig; stopDaemon(); os.Exit(130) }()

	time.Sleep(2 * time.Second)
	if res.Memory.Idle, err = d.snapshot(); err != nil {
		return err
	}
	logf("daemon pid %d ready, idle RSS %s MB", d.pid(), mbs(res.Memory.Idle.TotalKB()))

	// Latency: cold pass over every site, then warm rounds interleaved so no
	// site is hit eleven times in a row.
	res.Latency = make([]bench.SiteResult, len(sites))
	for i, u := range sites {
		res.Latency[i].URL = u
		res.Latency[i].Cold, _, _ = tokkRead(bin, d.sock, u, 0)
		logf("cold %s: %.0f ms %s", u, res.Latency[i].Cold.Ms, res.Latency[i].Cold.Outcome())
	}
	for w := 0; w < *warm; w++ {
		for i, u := range sites {
			s, _, _ := tokkRead(bin, d.sock, u, 0)
			res.Latency[i].Warm = append(res.Latency[i].Warm, s)
		}
		logf("warm round %d/%d done", w+1, *warm)
	}

	// Parallelism and memory.
	for r := 0; r < *rounds; r++ {
		round := bench.ParallelRound{}
		start := time.Now()
		for _, u := range sites {
			s, _, _ := tokkRead(bin, d.sock, u, 0)
			round.SeqStatus = append(round.SeqStatus, s.Outcome())
		}
		round.SeqMs = ms(time.Since(start))
		if r == 0 {
			if res.Memory.AfterSeq, err = d.snapshot(); err != nil {
				return err
			}
		}

		stopPeak := make(chan struct{})
		peakDone := make(chan bench.TreeMem, 1)
		go samplePeak(d, stopPeak, peakDone)
		outcomes := make([]string, len(sites))
		var wg sync.WaitGroup
		start = time.Now()
		for i, u := range sites {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s, _, _ := tokkRead(bin, d.sock, u, 0)
				outcomes[i] = s.Outcome()
			}()
		}
		wg.Wait()
		round.ParMs = ms(time.Since(start))
		close(stopPeak)
		if peak := <-peakDone; peak.TotalKB() > res.Memory.PeakParallel.TotalKB() {
			res.Memory.PeakParallel = peak
		}
		round.ParStatus = outcomes
		res.Parallel = append(res.Parallel, round)
		logf("round %d: sequential %.0f ms, concurrent %.0f ms (%.2fx)", r+1, round.SeqMs, round.ParMs, round.Speedup())
	}

	// Tokk payloads (all pages) while the daemon is still up.
	res.Tokens = make([]bench.SiteTokens, len(sites))
	for i, u := range sites {
		res.Tokens[i] = tokkPayload(bin, d.sock, u)
		logf("tokk payload %s: %d tokens over %d pages", u, res.Tokens[i].Tokk.Tokens, res.Tokens[i].Pages)
	}
	stopDaemon()

	measureBaselines(&res, sites, *skipExt)
	res.Notes = append(res.Notes, notes(res)...)

	resDir := filepath.Join(root, *outDir, "results")
	if err := os.MkdirAll(resDir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	jsonPath := filepath.Join(resDir, fmt.Sprintf("%s-%s.json", res.Date, res.Commit))
	if err := os.WriteFile(jsonPath, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	mdPath := filepath.Join(root, *outDir, "RESULTS.md")
	if err := os.WriteFile(mdPath, []byte(bench.Markdown(res)), 0o644); err != nil {
		return err
	}
	logf("wrote %s and %s", jsonPath, mdPath)
	return nil
}

func logf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func mbs(kb int) string { return strconv.FormatFloat(float64(kb)/1024, 'f', 1, 64) }

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// samplePeak polls the daemon tree every 100 ms and reports the largest total.
func samplePeak(d *daemonProc, stop <-chan struct{}, done chan<- bench.TreeMem) {
	var peak bench.TreeMem
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-stop:
			done <- peak
			return
		case <-t.C:
			if m, err := d.snapshot(); err == nil && m.TotalKB() > peak.TotalKB() {
				peak = m
			}
		}
	}
}

// tokkPayload sizes the stdout of every outline page of url.
func tokkPayload(bin, sock, url string) bench.SiteTokens {
	st := bench.SiteTokens{URL: url, Pages: 1}
	total := 0
	for page := 1; page <= maxPages; page++ {
		s, rep, out := tokkRead(bin, sock, url, page)
		if s.Outcome() != "ok" && s.Reason != "bad_page" { // one retry, recorded, for transient daemon or network failures
			first := s.Outcome()
			s, rep, out = tokkRead(bin, sock, url, page)
			st.Note = strings.TrimSpace(st.Note + fmt.Sprintf(" page %d retried once after %s (second try: %s).", page, first, s.Outcome()))
		}
		if page > 1 && s.Reason == "bad_page" { // the outline shrank between reads; keep what was read
			st.Pages = page - 1
			st.Note = strings.TrimSpace(st.Note + fmt.Sprintf(" outline page count changed between reads; summed %d pages.", page-1))
			break
		}
		if s.Outcome() != "ok" {
			why := fmt.Sprintf("page %d: %s %s", page, s.Outcome(), s.Message)
			st.Tokk = bench.NotMeasured("tokk", why)
			if page == 1 {
				st.Page1 = st.Tokk
			}
			return st
		}
		total += len(out)
		if page == 1 {
			st.Page1 = bench.NewMeasure("tokk page 1", len(out))
			st.Pages = max(rep.Pages, 1)
		}
		if page >= st.Pages {
			break
		}
	}
	st.Tokk = bench.NewMeasure("tokk", total)
	return st
}

func measureBaselines(res *bench.Result, sites []string, skipExt bool) {
	cdp, cdpErr := newCDPBaselines()
	if cdpErr != nil {
		res.NotMeasured = append(res.NotMeasured, fmt.Sprintf("raw HTML, CDP AX tree, innerText: %v", cdpErr))
	} else {
		defer cdp.close()
	}

	var pw *playwrightSession
	var ab *agentBrowser
	switch {
	case skipExt:
		res.NotMeasured = append(res.NotMeasured, "Playwright MCP and agent-browser: skipped with -skip-external")
	default:
		if _, err := exec.LookPath("npx"); err != nil {
			res.NotMeasured = append(res.NotMeasured, "Playwright MCP and agent-browser: npx not found")
			break
		}
		var why string
		if pw, why = startPlaywright(); pw == nil {
			res.NotMeasured = append(res.NotMeasured, namePlaywright+": "+why)
		} else {
			defer pw.c.close()
			res.Notes = append(res.Notes, fmt.Sprintf("Playwright MCP server version %s (npx @playwright/mcp@latest --headless --isolated --browser chrome), tool browser_snapshot after browser_navigate; payload is the tool's full text result.", pw.version))
		}
		ab = &agentBrowser{session: "tokk-bench-" + strconv.Itoa(os.Getpid())}
		defer ab.close()
	}

	for i, u := range sites {
		var bs []bench.Measure
		if cdp != nil {
			bs = cdp.measure(u)
		} else {
			why := fmt.Sprintf("%v", cdpErr)
			bs = []bench.Measure{bench.NotMeasured(nameHTML, why), bench.NotMeasured(nameAX, why), bench.NotMeasured(nameInnerText, why)}
		}
		if !skipExt {
			if pw != nil {
				bs = append(bs, pw.snapshot(u))
			} else {
				bs = append(bs, bench.NotMeasured(namePlaywright, "server did not start"))
			}
			if ab != nil {
				bs = append(bs, ab.snapshots(u)...)
			}
		}
		res.Tokens[i].Baselines = bs
		logf("baselines %s done", u)
	}
	if ab != nil {
		ab.close()
	}
}

// notes lists methodology facts and every not-measured cell so none is silent.
func notes(res bench.Result) []string {
	n := []string{
		"Cold means the first read of that URL after the daemon started. Chrome itself starts with the daemon, so browser spawn time is not in any latency number. Each read uses a fresh incognito context, so there is no shared HTTP cache between reads; cold vs. warm differs only by DNS, TLS session and server/CDN state.",
		"Latency is wall time of the `tokk read` client process (spawn, socket round trip, page load, outline). Warm reads are interleaved across sites, not back to back per site.",
		fmt.Sprintf("The daemon admits %d concurrent reads (daemon.MaxConcurrentReads); with %d concurrent clients the rest queue, so the speedup ceiling is about %d.", res.MaxConcurrentReads, len(res.Latency), res.MaxConcurrentReads),
		"Memory is RSS from `ps`: shared pages are counted once per process, so the Chrome sum overstates unique memory. Peak is the largest total seen by 100 ms polling during the concurrent passes.",
		"tokk payload is the JSON stdout of `tokk read --mode outline --format json`, summed over every outline page (60 entries per page); page 1 alone is in the raw JSON. Baselines come from a separate headless Chrome, loaded to the same load event tokk waits for, with HTTP errors recorded as not measured.",
		"Tokens are bytes / 4 everywhere. This is a rough estimator, not a real tokenizer.",
		"Every `--page N` request makes the daemon load the URL again and cut page N from a fresh outline (server dispatch calls Outline per request), so reading a P-page outline costs P page loads and the outline can change between pages.",
		"Round-to-round variance is high (real network, third-party sites); read the per-round rows, not just the median. A round with one slow site dominates both the sequential and the concurrent wall time.",
		"Sites can serve different content to different clients: where Playwright MCP or agent-browser return a few dozen tokens while tokk or the raw HTML return thousands for the same URL, that tool most likely received a bot challenge or interstitial. This was not verified by looking at the pages.",
	}
	for _, s := range res.Tokens {
		if s.Note != "" {
			n = append(n, fmt.Sprintf("tokk payload for %s: %s.", s.URL, s.Note))
		}
		if !s.Tokk.Measured() {
			n = append(n, fmt.Sprintf("tokk payload for %s not measured: %s", s.URL, s.Tokk.Err))
		}
		for _, b := range s.Baselines {
			if !b.Measured() {
				n = append(n, fmt.Sprintf("%s for %s not measured: %s", b.Name, s.URL, b.Err))
			}
		}
	}
	for _, l := range res.Latency {
		for _, smp := range append([]bench.Sample{l.Cold}, l.Warm...) {
			if smp.Outcome() != "ok" {
				n = append(n, fmt.Sprintf("read failures exist for %s, first: %s (%s)", l.URL, smp.Outcome(), smp.Message))
				break
			}
		}
	}
	return n
}

func reproduceCommand(sites string, warm, rounds int, skipExt bool) string {
	parts := []string{"go run ./test/perf/cmd/tokk-bench", fmt.Sprintf("-warm %d", warm), fmt.Sprintf("-rounds %d", rounds)}
	if sites != strings.Join(defaultSites, ",") {
		parts = append(parts, fmt.Sprintf("-sites %q", sites))
	}
	if skipExt {
		parts = append(parts, "-skip-external")
	}
	return strings.Join(parts, " ")
}

func machineInfo() bench.Machine {
	sh := func(name string, args ...string) string {
		out, err := exec.Command(name, args...).Output()
		if err != nil {
			return "unknown"
		}
		return strings.TrimSpace(string(out))
	}
	memGB := 0
	if b, err := strconv.ParseInt(sh("sysctl", "-n", "hw.memsize"), 10, 64); err == nil {
		memGB = int(b >> 30)
	}
	chrome := "unknown"
	for _, p := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "google-chrome", "chromium"} {
		if out := sh(p, "--version"); out != "unknown" {
			chrome = out
			break
		}
	}
	return bench.Machine{
		Chip:    sh("sysctl", "-n", "machdep.cpu.brand_string"),
		MacOS:   sh("sw_vers", "-productVersion"),
		Chrome:  chrome,
		Go:      runtime.Version(),
		NumCPU:  runtime.NumCPU(),
		MemGB:   memGB,
		Network: "uncontrolled public internet from the host machine: no throttling, no pinned DNS or CDN edge, other apps share the link. Absolute latency varies run to run; compare ratios.",
	}
}
