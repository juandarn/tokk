package charts

import (
	"fmt"
	"math"
	"strings"

	"github.com/juandarn/tokk/test/perf/bench"
)

// factor prints a multiplier: one decimal below ten, none from ten up.
func factor(f float64) string {
	if f < 9.95 {
		return fmt.Sprintf("%.1f", f)
	}
	return fmt.Sprintf("%.0f", f)
}

// MultipleLabel describes a payload that is r times the size of the tokk outline.
func MultipleLabel(r float64) string {
	switch {
	case r <= 0:
		return "not measured"
	case r >= 1.05:
		return factor(r) + "× more"
	case r >= 0.95:
		return "about the same"
	default:
		return factor(1/r) + "× less"
	}
}

// Duration prints milliseconds as "509 ms", "1.8 s" or "91 s".
func Duration(ms float64) string {
	if math.Round(ms) < 1000 {
		return fmt.Sprintf("%.0f ms", ms)
	}
	return factor(ms/1000) + " s"
}

// SiteLabel shortens a URL to host and path.
func SiteLabel(url string) string {
	if _, rest, ok := strings.Cut(url, "://"); ok {
		url = rest
	}
	return strings.TrimSuffix(strings.TrimPrefix(url, "www."), "/")
}

// ToolRatio is the median of one tool's per-site size ratios against tokk.
// N counts the sites where both were measured; N == 0 means no ratio.
type ToolRatio struct {
	Name  string
	Ratio float64
	N     int
}

// MedianRatios returns one ToolRatio per baseline, in the results' order.
func MedianRatios(sites []bench.SiteTokens) []ToolRatio {
	if len(sites) == 0 {
		return nil
	}
	var out []ToolRatio
	for i, b := range sites[0].Baselines {
		var rs []float64
		for _, s := range sites {
			if i < len(s.Baselines) {
				if r, ok := bench.Ratio(s.Baselines[i], s.Tokk); ok {
					rs = append(rs, r)
				}
			}
		}
		out = append(out, ToolRatio{Name: b.Name, Ratio: bench.Median(rs), N: len(rs)})
	}
	return out
}

// Stalled flags rounds whose sequential pass took over twice the fastest one.
func Stalled(rounds []bench.ParallelRound) []bool {
	fastest := math.Inf(1)
	for _, r := range rounds {
		fastest = min(fastest, r.SeqMs)
	}
	out := make([]bool, len(rounds))
	for i, r := range rounds {
		out[i] = r.SeqMs > 2*fastest
	}
	return out
}
