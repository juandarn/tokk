package corpus

import (
	"fmt"
	"sort"
	"strings"
)

// Meta describes one evaluation run.
type Meta struct {
	Date        string `json:"date"`
	TokkSHA     string `json:"tokk_sha"`
	TokkVersion string `json:"tokk_version,omitempty"`
	Chrome      string `json:"chrome,omitempty"`
	Command     string `json:"command"`
	Concurrency int    `json:"concurrency"`
	MaxPages    int    `json:"max_pages"`
	TrancoList  string `json:"tranco_list,omitempty"`
}

// Report is the content of results/<date>-<sha>.json.
type Report struct {
	Meta    Meta         `json:"meta"`
	Summary Summary      `json:"summary"`
	Sites   []SiteResult `json:"sites"`
}

// ResultFileName is the results file name for a run.
func ResultFileName(date, sha string) string { return date + "-" + sha + ".json" }

func pct(f float64) string { return fmt.Sprintf("%.1f%%", 100*f) }

func tokens(f float64, ok bool) string {
	switch {
	case !ok:
		return "-"
	case f == float64(int(f)):
		return fmt.Sprintf("%d", int(f))
	}
	return fmt.Sprintf("%.1f", f)
}

func esc(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ") }

// RenderMarkdown renders RESULTS.md. worstN limits the worst-sites table.
func RenderMarkdown(r Report, worstN int) string {
	var b strings.Builder
	s := r.Summary
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# tokk eval corpus results\n\n")
	w("Reproduce:\n\n```\n%s\n```\n\n", r.Meta.Command)
	w("Run %s against tokk `%s`", r.Meta.Date, r.Meta.TokkSHA)
	if r.Meta.TokkVersion != "" {
		w(" (%s)", r.Meta.TokkVersion)
	}
	w(", %d sites, up to %d pages each, %d sites at a time.", s.Sites, r.Meta.MaxPages, r.Meta.Concurrency)
	if r.Meta.Chrome != "" {
		w(" Browser: %s.", r.Meta.Chrome)
	}
	if r.Meta.TrancoList != "" {
		w(" Tranco list %s.", r.Meta.TrancoList)
	}
	w("\n\n## Headline\n\n| Metric | Value |\n|---|---|\n")
	w("| Action recall (all sites) | %s (%d/%d) |\n", pct(s.Recall), s.Found, s.Actions)
	w("| Action recall (sites that returned a page) | %s (%d/%d) |\n", pct(s.RecallReachable), s.ReachableFound, s.ReachableActions)
	w("| Median tokens-to-find | %s |\n", tokens(s.MedianTokens, s.Found > 0))
	w("| Sites failing | %.1f%% (%d/%d) |\n", s.FailedPct, s.Failed, s.Sites)
	w("| Sites partial | %d |\n", s.Partial)
	w("| Unnamed interactive ratio (fully read sites, %d) | %s |\n", s.FullyRead, pct(s.UnnamedRatioFull))
	w("| Unnamed interactive ratio (all sites, upper bound) | %s |\n", pct(s.UnnamedRatioAll))

	w("\n## By action type\n\n| Type | Actions | Found | Recall | Median tokens |\n|---|---|---|---|---|\n")
	for _, typ := range ActionTypes {
		ts, ok := s.PerType[typ]
		if !ok {
			continue
		}
		w("| %s | %d | %d | %s | %s |\n", typ, ts.Total, ts.Found, pct(ts.Recall), tokens(ts.MedianTokens, ts.Found > 0))
	}
	w("| ax_missing actions | %d | %d | %s | - |\n", s.AXMissing.Total, s.AXMissing.Found, pct(ratio(s.AXMissing.Found, s.AXMissing.Total)))

	reasons := map[string]int{}
	for _, sr := range r.Sites {
		if sr.Reason != "" {
			reasons[fmt.Sprintf("%s (%s)", sr.Reason, sr.Status)]++
		}
	}
	if len(reasons) > 0 {
		keys := make([]string, 0, len(reasons))
		for k := range reasons {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		w("\n## Failures by reason\n\n| Reason | Sites |\n|---|---|\n")
		for _, k := range keys {
			w("| %s | %d |\n", k, reasons[k])
		}
	}

	w("\n## All sites\n\n| Site | Status | Found | Pages read | Tokens | Latency p1 (ms) |\n|---|---|---|---|---|---|\n")
	for _, sr := range r.Sites {
		found := 0
		for _, a := range sr.Actions {
			if a.Found {
				found++
			}
		}
		lat := "-"
		if len(sr.PageStats) > 0 {
			lat = fmt.Sprintf("%d", sr.PageStats[0].LatencyMS)
		}
		w("| %s | %s | %d/%d | %d/%d | %d | %s |\n", sr.ID, sr.Status, found, len(sr.Actions), sr.PagesRead, sr.PagesTotal, sr.TotalTokens, lat)
	}

	w("\n## Worst sites\n\n| Site | Recall | Why |\n|---|---|---|\n")
	for _, sr := range WorstSites(r.Sites, worstN) {
		found := 0
		for _, a := range sr.Actions {
			if a.Found {
				found++
			}
		}
		w("| %s | %d/%d | %s |\n", sr.ID, found, len(sr.Actions), esc(Why(sr)))
	}
	return b.String()
}
