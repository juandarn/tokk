package charts

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/juandarn/tokk/test/perf/bench"
)

// Theme is one color scheme. Accent is used for tokk and nothing else.
type Theme struct{ Suffix, BG, Ink, Muted, Hair, Bar, Accent string }

// The README's light and dark schemes.
var (
	Light = Theme{Suffix: "", BG: "#FBFBFC", Ink: "#1B1F24", Muted: "#57606A", Hair: "#D0D7DE", Bar: "#8C959F", Accent: "#E8590C"}
	Dark  = Theme{Suffix: "-dark", BG: "#0D1117", Ink: "#E6EDF3", Muted: "#8B949E", Hair: "#30363D", Bar: "#6E7681", Accent: "#E8590C"}
)

// Type scale and frame.
const (
	titleSize = 20.0
	bodySize  = 13.0
	smallSize = 11.0
	width     = 880.0
	margin    = 24.0
	footnote  = "bytes/4 token estimate; see test/perf/RESULTS.md"
)

// Render draws the three charts, keyed by file name.
func Render(r bench.Result, t Theme) map[string]string {
	return map[string]string{
		"tokens" + t.Suffix + ".svg":   tokensChart(r, t),
		"latency" + t.Suffix + ".svg":  latencyChart(r, t),
		"parallel" + t.Suffix + ".svg": parallelChart(r, t),
	}
}

func meta(r bench.Result) string {
	chrome := strings.TrimPrefix(r.Machine.Chrome, "Google Chrome ")
	major, _, _ := strings.Cut(chrome, ".")
	return fmt.Sprintf("%s · macOS %s · Chrome %s · %s", r.Machine.Chip, r.Machine.MacOS, major, r.Date)
}

func header(c *canvas, t Theme, r bench.Result, title, subtitle string) {
	c.text("title", title, titleSize, margin, 36, t.Ink, start)
	c.text("regular", subtitle, bodySize, margin, 58, t.Muted, start)
	c.text("regular", meta(r), smallSize, margin, 76, t.Muted, start)
}

// TokensTitle states the takeaway of the token chart.
func TokensTitle(r bench.Result) string {
	for _, tr := range MedianRatios(r.Tokens) {
		if tr.Name == "Playwright MCP snapshot" && tr.Ratio >= 1.05 {
			return "tokk's outline is " + factor(tr.Ratio) + "× smaller than a Playwright MCP snapshot"
		}
	}
	return "Size of one page as each tool hands it to a model"
}

func tokensChart(r bench.Result, t Theme) string {
	var rows []ToolRatio
	for _, tr := range MedianRatios(r.Tokens) {
		if tr.N > 0 {
			rows = append(rows, tr)
		}
	}
	rows = append(rows, ToolRatio{Name: "tokk outline", Ratio: 1})
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Ratio > rows[j].Ratio })

	const top, rowH, x0, x1 = 100.0, 32.0, 244.0, 764.0
	bottom := top + rowH*float64(len(rows))
	c := newCanvas(width, bottom+62)
	title := TokensTitle(r)
	header(c, t, r, title, "Tokens for the same page relative to the tokk outline: median of per-site ratios, log scale")

	lo, hi := 0.1, 10.0
	for _, row := range rows {
		for row.Ratio > hi {
			hi *= 10
		}
		for row.Ratio < lo*2 {
			lo /= 10
		}
	}
	s := LogScale{Min: lo, Max: hi, X0: x0, X1: x1}
	for v := lo; v <= hi*1.001; v *= 10 {
		c.line(s.Pos(v), top, s.Pos(v), bottom, 1, t.Hair)
		c.text("regular", fmt.Sprintf("%g×", math.Round(v*1000)/1000), smallSize, s.Pos(v), bottom+16, t.Muted, middle)
	}
	one := s.Pos(1)
	for i, row := range rows {
		mid := top + rowH*float64(i) + rowH/2
		if row.Name == "tokk outline" {
			c.text("bold", row.Name, bodySize, x0-44, mid+4.5, t.Ink, end)
			c.rect(one-3, mid-9, 6, 18, 2, t.Accent)
			c.text("bold", "1× (baseline)", bodySize, one+12, mid+4.5, t.Ink, start)
			continue
		}
		c.text("regular", row.Name, bodySize, x0-44, mid+4.5, t.Ink, end)
		c.text("regular", fmt.Sprintf("n=%d", row.N), smallSize, x0-12, mid+4, t.Muted, end)
		x := s.Pos(row.Ratio)
		c.rect(min(x, one), mid-8, math.Abs(x-one), 16, 2, t.Bar)
		if row.Ratio >= 1 {
			label := MultipleLabel(row.Ratio)
			c.rect(x+4, mid-10, Faces()["regular"].Width(label, bodySize)+8, 20, 0, t.BG) // keeps gridlines off the label
			c.text("regular", label, bodySize, x+8, mid+4.5, t.Ink, start)
		} else {
			c.text("regular", MultipleLabel(row.Ratio), bodySize, x-8, mid+4.5, t.Ink, end)
		}
	}
	c.line(one, top, one, bottom, 1, t.Muted)
	c.text("regular", footnote, smallSize, margin, bottom+44, t.Muted, start)
	return c.svg(title, t.BG)
}

type siteStat struct {
	label string
	cold  bench.Sample
	warm  bench.Stats
}

func siteStats(r bench.Result) []siteStat {
	var out []siteStat
	for _, l := range r.Latency {
		var ok []float64
		for _, w := range l.Warm {
			if w.Outcome() == "ok" {
				ok = append(ok, w.Ms)
			}
		}
		out = append(out, siteStat{label: SiteLabel(l.URL), cold: l.Cold, warm: bench.Summarize(ok)})
	}
	return out
}

// LatencyTitle states the range of median warm reads across sites.
func LatencyTitle(r bench.Result) string {
	var p50 []float64
	for _, s := range siteStats(r) {
		if s.warm.N > 0 {
			p50 = append(p50, s.warm.P50)
		}
	}
	if len(p50) == 0 {
		return "No warm read succeeded"
	}
	return fmt.Sprintf("A warm read takes %s to %s at the median, by site", Duration(slices.Min(p50)), Duration(slices.Max(p50)))
}

func latencyChart(r bench.Result, t Theme) string {
	stats := siteStats(r)
	const top, rowH, x0, x1, colP50, colP95 = 132.0, 30.0, 268.0, 724.0, 792.0, 856.0
	bottom := top + rowH*float64(len(stats))
	c := newCanvas(width, bottom+62)
	title := LatencyTitle(r)
	header(c, t, r, title, fmt.Sprintf("Wall time of one tokk read: cold read and %d warm reads per site, log scale", r.WarmReads))

	// Legend.
	ly := 100.0
	c.circle(margin+5, ly-4, 5, t.Accent, t.BG, 0)
	x := margin + 16
	x += c.text("regular", "warm p50", smallSize, x, ly, t.Ink, start) + 20
	c.line(x, ly-4, x+18, ly-4, 2, t.Bar)
	c.line(x+18, ly-9, x+18, ly+1, 2, t.Bar)
	x += 26
	x += c.text("regular", "up to warm p95", smallSize, x, ly, t.Ink, start) + 20
	c.circle(x+5, ly-4, 4.5, "none", t.Ink, 1.5)
	c.text("regular", "cold (first read)", smallSize, x+16, ly, t.Ink, start)
	c.text("regular", "p50", smallSize, colP50, top-8, t.Muted, end)
	c.text("regular", "p95", smallSize, colP95, top-8, t.Muted, end)

	lo, hi := math.Inf(1), 0.0
	for _, s := range stats {
		for _, v := range []float64{s.cold.Ms, s.warm.P50, s.warm.P95} {
			if v > 0 {
				lo, hi = min(lo, v), max(hi, v)
			}
		}
	}
	ticks := []float64{100, 250, 500, 1000, 2000, 5000, 10000, 20000, 50000, 100000}
	first, last := 0, len(ticks)-1
	for first < len(ticks)-1 && ticks[first+1] <= lo*0.95 {
		first++
	}
	for last > 0 && ticks[last-1] >= hi*1.05 {
		last--
	}
	sc := LogScale{Min: ticks[first], Max: ticks[last], X0: x0, X1: x1}
	for _, v := range ticks[first : last+1] {
		c.line(sc.Pos(v), top, sc.Pos(v), bottom, 1, t.Hair)
		label := Duration(v)
		label = strings.Replace(label, ".0 s", " s", 1)
		c.text("regular", label, smallSize, sc.Pos(v), bottom+16, t.Muted, middle)
	}
	for i, s := range stats {
		mid := top + rowH*float64(i) + rowH/2
		c.text("regular", s.label, bodySize, x0-16, mid+4.5, t.Ink, end)
		p50, p95 := "failed", "failed"
		if s.warm.N > 0 {
			p50, p95 = Duration(s.warm.P50), Duration(s.warm.P95)
			a, b := sc.Pos(s.warm.P50), sc.Pos(s.warm.P95)
			c.line(a, mid, b, mid, 2, t.Bar)
			c.line(b, mid-6, b, mid+6, 2, t.Bar)
			c.circle(a, mid, 6, t.Accent, t.BG, 2)
		}
		if s.cold.Outcome() == "ok" {
			c.circle(sc.Pos(s.cold.Ms), mid, 4.5, "none", t.Ink, 1.5)
		}
		c.text("regular", p50, bodySize, colP50, mid+4.5, t.Ink, end)
		c.text("regular", p95, bodySize, colP95, mid+4.5, t.Muted, end)
	}
	c.text("regular", footnote, smallSize, margin, bottom+44, t.Muted, start)
	return c.svg(title, t.BG)
}

// ParallelTitle states the speedup range across rounds.
func ParallelTitle(r bench.Result) string {
	var sp []float64
	for _, p := range r.Parallel {
		sp = append(sp, p.Speedup())
	}
	if len(sp) == 0 || slices.Min(sp) < 1.05 {
		return "Reading sites at once was not consistently faster than one by one"
	}
	span := factor(slices.Min(sp))
	if hi := factor(slices.Max(sp)); hi != span {
		span += "–" + hi
	}
	return fmt.Sprintf("Reading %d sites at once was %s× faster than one by one", len(r.Latency), span)
}

func parallelChart(r bench.Result, t Theme) string {
	const top, groupH, barH, x0, x1 = 120.0, 50.0, 16.0, 112.0, 744.0
	bottom := top + groupH*float64(len(r.Parallel))
	stalled := Stalled(r.Parallel)
	anyStall := slices.Contains(stalled, true)
	height := bottom + 62
	if anyStall {
		height += 18
	}
	c := newCanvas(width, height)
	title := ParallelTitle(r)
	header(c, t, r, title, fmt.Sprintf("Wall time to read all %d sites, per round; the daemon runs at most %d reads at once", len(r.Latency), r.MaxConcurrentReads))

	c.rect(margin, 91, 10, 10, 2, t.Bar)
	x := margin + 16
	x += c.text("regular", "one by one", smallSize, x, 100, t.Ink, start) + 20
	c.rect(x, 91, 10, 10, 2, t.Accent)
	c.text("regular", "all at once", smallSize, x+16, 100, t.Ink, start)

	maxMs := 1.0
	for _, p := range r.Parallel {
		maxMs = max(maxMs, p.SeqMs, p.ParMs)
	}
	ticks := NiceTicks(maxMs, 5)
	sc := LinearScale{Max: ticks[len(ticks)-1], X0: x0, X1: x1}
	for _, v := range ticks {
		c.line(sc.Pos(v), top, sc.Pos(v), bottom, 1, t.Hair)
		c.text("regular", fmt.Sprintf("%g s", v/1000), smallSize, sc.Pos(v), bottom+16, t.Muted, middle)
	}
	for i, p := range r.Parallel {
		y := top + groupH*float64(i) + (groupH-2*barH-2)/2
		label := fmt.Sprintf("Round %d", i+1)
		if stalled[i] {
			label += " *"
		}
		c.text("regular", label, bodySize, x0-16, y+barH+5.5, t.Ink, end)
		c.rect(x0, y, sc.Pos(p.SeqMs)-x0, barH, 2, t.Bar)
		c.text("regular", Duration(p.SeqMs), bodySize, sc.Pos(p.SeqMs)+8, y+12.5, t.Ink, start)
		c.rect(x0, y+barH+2, sc.Pos(p.ParMs)-x0, barH, 2, t.Accent)
		c.text("regular", Duration(p.ParMs), bodySize, sc.Pos(p.ParMs)+8, y+barH+14.5, t.Ink, start)
		c.text("bold", MultipleSpeed(p.Speedup()), bodySize, width-margin, y+barH+5.5, t.Ink, end)
	}
	fy := bottom + 44
	if anyStall {
		c.text("regular", "* sequential pass over 2× the fastest round: site or network stalls, treat these times with caution", smallSize, margin, fy, t.Muted, start)
		fy += 18
	}
	c.text("regular", footnote, smallSize, margin, fy, t.Muted, start)
	return c.svg(title, t.BG)
}

// MultipleSpeed labels a sequential-over-concurrent wall time ratio.
func MultipleSpeed(r float64) string {
	switch {
	case r >= 1.05:
		return factor(r) + "× faster"
	case r >= 0.95:
		return "no change"
	default:
		return factor(1/r) + "× slower"
	}
}
