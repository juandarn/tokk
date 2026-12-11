package corpus

import (
	"strings"
	"testing"
)

func fixtureReport() Report {
	rs := fixtureResults()
	return Report{
		Meta:    Meta{Date: "2026-12-10", TokkSHA: "02a22e3", Command: "go run ./test/corpus/cmd/tokk-eval", Concurrency: 3},
		Summary: Aggregate(rs),
		Sites:   rs,
	}
}

func TestRenderMarkdownStructure(t *testing.T) {
	md := RenderMarkdown(fixtureReport(), 2)
	lines := strings.Split(md, "\n")
	if lines[0] != "# tokk eval corpus results" {
		t.Fatalf("first line %q", lines[0])
	}
	if !strings.Contains(md, "```\ngo run ./test/corpus/cmd/tokk-eval\n```") {
		t.Fatalf("reproduce command missing:\n%s", md)
	}
	for _, want := range []string{
		"| Metric | Value |",
		"| Action recall (all sites) | 50.0% (3/6) |",
		"| Action recall (sites that returned a page) | 75.0% (3/4) |",
		"| Median tokens-to-find | 300 |",
		"| Sites failing | 25.0% (1/4) |",
		"| Sites partial | 1 |",
		"| Type | Actions | Found | Recall | Median tokens |",
		"| login | 4 | 3 | 75.0% | 300 |",
		"| cart | 1 | 0 | 0.0% | - |",
		"| ax_missing actions | 1 | 0 | 0.0% | - |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in:\n%s", want, md)
		}
	}
	i := strings.Index(md, "## Worst sites")
	if i < 0 {
		t.Fatal("no worst section")
	}
	worst := md[i:]
	if strings.Count(worst, "\n| ") != 3 { // header + 2 rows; the separator starts with "|-"
		t.Fatalf("worst table rows:\n%s", worst)
	}
	if !strings.Contains(worst, "| c |") || !strings.Contains(worst, "failed: timeout") {
		t.Fatalf("site c missing:\n%s", worst)
	}
}

func TestRenderMarkdownDeterministicTypeOrder(t *testing.T) {
	a := RenderMarkdown(fixtureReport(), 10)
	b := RenderMarkdown(fixtureReport(), 10)
	if a != b {
		t.Fatal("render is not deterministic")
	}
	if strings.Index(a, "| search_input |") > strings.Index(a, "| login |") {
		t.Fatal("types must follow the vocabulary order")
	}
}

func TestResultFileName(t *testing.T) {
	if got := ResultFileName("2026-12-10", "02a22e3"); got != "2026-12-10-02a22e3.json" {
		t.Fatal(got)
	}
}
