package corpus

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// TypeStat is the per action type breakdown.
type TypeStat struct {
	Total        int     `json:"total"`
	Found        int     `json:"found"`
	Recall       float64 `json:"recall"`
	MedianTokens float64 `json:"median_tokens"`
}

// AXMissingStat covers the hard cases the AX tree itself does not expose.
type AXMissingStat struct {
	Total int `json:"total"`
	Found int `json:"found"`
}

// Summary holds the headline metrics.
type Summary struct {
	Sites     int     `json:"sites"`
	Failed    int     `json:"failed"`
	Partial   int     `json:"partial"`
	FailedPct float64 `json:"failed_pct"`

	Actions int     `json:"actions"`
	Found   int     `json:"found"`
	Recall  float64 `json:"recall"`

	// Recall over sites that returned at least one page.
	ReachableActions int     `json:"reachable_actions"`
	ReachableFound   int     `json:"reachable_found"`
	RecallReachable  float64 `json:"recall_reachable"`

	MedianTokens float64             `json:"median_tokens_to_find"`
	PerType      map[string]TypeStat `json:"per_type"`
	AXMissing    AXMissingStat       `json:"ax_missing"`

	// Unnamed interactive ratio: unnamed / (unnamed + named interactive seen).
	// "All" covers every site that returned a page, and overstates the ratio
	// where reading stopped early; "Full" covers only fully read outlines.
	UnnamedRatioAll  float64 `json:"unnamed_ratio_all"`
	UnnamedRatioFull float64 `json:"unnamed_ratio_full"`
	FullyRead        int     `json:"fully_read_sites"`
}

// Median returns the median of xs (mean of the middle pair when even).
func Median(xs []int) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	if len(s)%2 == 1 {
		return float64(s[len(s)/2])
	}
	return float64(s[len(s)/2-1]+s[len(s)/2]) / 2
}

func ratio(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return float64(n) / float64(d)
}

// Aggregate computes the headline metrics. Failed sites count as misses.
func Aggregate(rs []SiteResult) Summary {
	s := Summary{Sites: len(rs), PerType: map[string]TypeStat{}}
	var allTokens []int
	perTokens := map[string][]int{}
	var unnamedAll, namedAll, unnamedFull, namedFull int
	for _, r := range rs {
		switch r.Status {
		case StatusFailed:
			s.Failed++
		case StatusPartial:
			s.Partial++
		}
		reachable := r.Status != StatusFailed
		if reachable {
			unnamedAll += r.Unnamed
			namedAll += r.NamedInteractive
			if r.Status == StatusOK && r.PagesRead >= r.PagesTotal {
				s.FullyRead++
				unnamedFull += r.Unnamed
				namedFull += r.NamedInteractive
			}
		}
		for _, a := range r.Actions {
			ts := s.PerType[a.Type]
			ts.Total++
			s.Actions++
			if reachable {
				s.ReachableActions++
			}
			if a.AXMissing {
				s.AXMissing.Total++
			}
			if a.Found {
				ts.Found++
				s.Found++
				if reachable {
					s.ReachableFound++
				}
				if a.AXMissing {
					s.AXMissing.Found++
				}
				allTokens = append(allTokens, a.TokensToFind)
				perTokens[a.Type] = append(perTokens[a.Type], a.TokensToFind)
			}
			s.PerType[a.Type] = ts
		}
	}
	for typ, ts := range s.PerType {
		ts.Recall = ratio(ts.Found, ts.Total)
		ts.MedianTokens = Median(perTokens[typ])
		s.PerType[typ] = ts
	}
	s.FailedPct = 100 * ratio(s.Failed, s.Sites)
	s.Recall = ratio(s.Found, s.Actions)
	s.RecallReachable = ratio(s.ReachableFound, s.ReachableActions)
	s.MedianTokens = Median(allTokens)
	s.UnnamedRatioAll = ratio(unnamedAll, unnamedAll+namedAll)
	s.UnnamedRatioFull = ratio(unnamedFull, unnamedFull+namedFull)
	return s
}

func siteRecall(r SiteResult) float64 {
	found := 0
	for _, a := range r.Actions {
		if a.Found {
			found++
		}
	}
	return ratio(found, len(r.Actions))
}

// WorstSites ranks sites worst first: failed, then lowest recall, then
// partial reads, then the most tokens spent, then ID.
func WorstSites(rs []SiteResult, n int) []SiteResult {
	out := slices.Clone(rs)
	rank := func(r SiteResult) int {
		switch r.Status {
		case StatusFailed:
			return 0
		case StatusPartial:
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Status == StatusFailed) != (b.Status == StatusFailed) {
			return a.Status == StatusFailed
		}
		if ra, rb := siteRecall(a), siteRecall(b); ra != rb {
			return ra < rb
		}
		if ka, kb := rank(a), rank(b); ka != kb {
			return ka < kb
		}
		if a.TotalTokens != b.TotalTokens {
			return a.TotalTokens > b.TotalTokens
		}
		return a.ID < b.ID
	})
	if n < len(out) {
		out = out[:n]
	}
	return out
}

// Why explains in one line why a site scored the way it did.
func Why(r SiteResult) string {
	if r.Status == StatusFailed {
		if r.Message != "" {
			return fmt.Sprintf("failed: %s (%s)", r.Reason, r.Message)
		}
		return "failed: " + r.Reason
	}
	var missed []string
	for _, a := range r.Actions {
		if a.Found {
			continue
		}
		m := a.Type
		if a.AXMissing {
			m += " (ax_missing)"
		}
		missed = append(missed, m)
	}
	var parts []string
	if len(missed) > 0 {
		parts = append(parts, "missed "+strings.Join(missed, ", "))
	} else {
		parts = append(parts, "all actions found")
	}
	if r.Status == StatusPartial {
		parts = append(parts, fmt.Sprintf("page %d failed: %s", r.PagesRead+1, r.Reason))
	}
	switch {
	case r.PagesRead < r.PagesTotal:
		parts = append(parts, fmt.Sprintf("stopped at %d of %d pages", r.PagesRead, r.PagesTotal))
	case r.PagesTotal > 1 && len(missed) > 0:
		parts = append(parts, fmt.Sprintf("all %d pages read", r.PagesTotal))
	}
	if u := ratio(r.Unnamed, r.Unnamed+r.NamedInteractive); u >= 0.2 {
		parts = append(parts, fmt.Sprintf("%.0f%% of interactive elements unnamed", 100*u))
	}
	return strings.Join(parts, "; ")
}
