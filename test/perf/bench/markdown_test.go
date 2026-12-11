package bench

import (
	"strings"
	"testing"
)

func TestMarkdownSections(t *testing.T) {
	r := Result{
		Date:               "2026-12-10",
		Commit:             "abc1234",
		Command:            "go run ./test/perf/cmd/tokk-bench -warm 10",
		Machine:            Machine{Chip: "Apple M5", MacOS: "26.5", Chrome: "Google Chrome 158", Go: "go1.26.5", NumCPU: 10, MemGB: 32, Network: "uncontrolled"},
		WarmReads:          10,
		MaxConcurrentReads: 4,
		Latency:            sampleSites(),
		Parallel:           []ParallelRound{{SeqMs: 8000, ParMs: 2000}},
		NotMeasured:        []string{"playwright-mcp: npx missing"},
		Notes:              []string{"cold means first read after daemon start"},
	}
	got := Markdown(r)
	for _, want := range []string{
		"# tokk read benchmark\n",
		"Run 2026-12-10 at commit `abc1234`.",
		"```sh\ngo run ./test/perf/cmd/tokk-bench -warm 10\n```",
		"- Chip: Apple M5\n",
		"- Chrome: Google Chrome 158\n",
		"## Latency\n",
		LatencyTable(r.Latency),
		"## Parallelism\n",
		"daemon allows 4 concurrent reads",
		ParallelTable(r.Parallel),
		"## Memory\n",
		"## Not measured\n",
		"- playwright-mcp: npx missing\n",
		"- cold means first read after daemon start\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Markdown missing %q in:\n%s", want, got)
		}
	}
}

func TestMarkdownDirtyCommit(t *testing.T) {
	got := Markdown(Result{Date: "d", Commit: "abc", Dirty: true})
	if !strings.Contains(got, "at commit `abc` (uncommitted changes).") {
		t.Fatalf("dirty marker missing:\n%s", got)
	}
}
