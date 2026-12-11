package bench

import (
	"strings"
	"testing"
)

func TestSampleOutcome(t *testing.T) {
	if got := (Sample{Status: "ok"}).Outcome(); got != "ok" {
		t.Fatalf("ok outcome = %q", got)
	}
	if got := (Sample{Status: "failed", Reason: "http_403"}).Outcome(); got != "http_403" {
		t.Fatalf("failed outcome = %q", got)
	}
	if got := (Sample{Status: "daemon_error"}).Outcome(); got != "daemon_error" {
		t.Fatalf("no-reason outcome = %q", got)
	}
}

func sampleSites() []SiteResult {
	ok := func(ms float64) Sample { return Sample{Ms: ms, Status: "ok"} }
	return []SiteResult{
		{
			URL:  "https://a.test/",
			Cold: ok(900),
			Warm: []Sample{ok(100), ok(200), ok(300), ok(400)},
		},
		{
			URL:  "https://b.test/",
			Cold: Sample{Ms: 50, Status: "failed", Reason: "http_403"},
			Warm: []Sample{{Ms: 40, Status: "failed", Reason: "http_403"}, ok(60)},
		},
	}
}

func TestLatencyTable(t *testing.T) {
	want := strings.Join([]string{
		"| Site | Cold ms | Warm ok/N | p50 ms | p95 ms | max ms | Failures |",
		"|---|---:|---:|---:|---:|---:|---|",
		"| https://a.test/ | 900 | 4/4 | 200 | 400 | 400 | none |",
		"| https://b.test/ | 50 (http_403) | 1/2 | 60 | 60 | 60 | http_403 x2 |",
		"",
	}, "\n")
	if got := LatencyTable(sampleSites()); got != want {
		t.Fatalf("LatencyTable:\n%s\nwant:\n%s", got, want)
	}
}

func TestTokensTable(t *testing.T) {
	site := func(url string, tokk Measure, bases ...Measure) SiteTokens {
		return SiteTokens{URL: url, Tokk: tokk, Pages: 2, Baselines: bases}
	}
	rows := []SiteTokens{
		site("https://a.test/", NewMeasure("tokk", 400),
			NewMeasure("html", 4000), NotMeasured("playwright-mcp", "x")),
		site("https://b.test/", NewMeasure("tokk", 800),
			NewMeasure("html", 8000), NotMeasured("playwright-mcp", "x")),
		site("https://c.test/", NotMeasured("tokk", "http_403"),
			NewMeasure("html", 100), NotMeasured("playwright-mcp", "x")),
	}
	want := strings.Join([]string{
		"| Site | tokk (pages) | html | playwright-mcp |",
		"|---|---:|---:|---:|",
		"| https://a.test/ | 100 (2) | 1000 (10.0x) | n/m |",
		"| https://b.test/ | 200 (2) | 2000 (10.0x) | n/m |",
		"| https://c.test/ | n/m | 25 (n/a) | n/m |",
		"| median ratio |  | 10.0x | n/m |",
		"",
	}, "\n")
	if got := TokensTable(rows); got != want {
		t.Fatalf("TokensTable:\n%s\nwant:\n%s", got, want)
	}
}

func TestParallelTable(t *testing.T) {
	rounds := []ParallelRound{{SeqMs: 8000, ParMs: 2000}, {SeqMs: 9000, ParMs: 3000}, {SeqMs: 10000, ParMs: 2500}}
	want := strings.Join([]string{
		"| Round | Sequential ms | Concurrent ms | Speedup |",
		"|---:|---:|---:|---:|",
		"| 1 | 8000 | 2000 | 4.00x |",
		"| 2 | 9000 | 3000 | 3.00x |",
		"| 3 | 10000 | 2500 | 4.00x |",
		"| median | 9000 | 2500 | 4.00x |",
		"",
	}, "\n")
	if got := ParallelTable(rounds); got != want {
		t.Fatalf("ParallelTable:\n%s\nwant:\n%s", got, want)
	}
}

func TestMemoryTable(t *testing.T) {
	m := Memory{
		Idle:         TreeMem{RootKB: 20480, ChildrenKB: 102400, Children: 5},
		AfterSeq:     TreeMem{RootKB: 30720, ChildrenKB: 204800, Children: 6},
		PeakParallel: TreeMem{RootKB: 40960, ChildrenKB: 512000, Children: 12},
	}
	want := strings.Join([]string{
		"| Phase | Daemon RSS MB | Chrome RSS MB | Chrome procs | Total MB |",
		"|---|---:|---:|---:|---:|",
		"| idle | 20.0 | 100.0 | 5 | 120.0 |",
		"| after sequential pass | 30.0 | 200.0 | 6 | 230.0 |",
		"| peak during parallel pass | 40.0 | 500.0 | 12 | 540.0 |",
		"",
	}, "\n")
	if got := MemoryTable(m); got != want {
		t.Fatalf("MemoryTable:\n%s\nwant:\n%s", got, want)
	}
}
