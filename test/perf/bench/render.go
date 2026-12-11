package bench

import (
	"fmt"
	"sort"
	"strings"
)

func table(header []string, align []string, rows [][]string) string {
	var b strings.Builder
	b.WriteString("| " + strings.Join(header, " | ") + " |\n")
	b.WriteString("|" + strings.Join(align, "|") + "|\n")
	for _, r := range rows {
		b.WriteString("| " + strings.Join(r, " | ") + " |\n")
	}
	return b.String()
}

func ms(v float64) string { return fmt.Sprintf("%.0f", v) }

// LatencyTable renders cold latency and warm p50/p95/max per site. Warm
// statistics cover successful reads only; failures are listed by outcome so
// none is hidden.
func LatencyTable(sites []SiteResult) string {
	var rows [][]string
	for _, s := range sites {
		cold := ms(s.Cold.Ms)
		if s.Cold.Outcome() != "ok" {
			cold += " (" + s.Cold.Outcome() + ")"
		}
		var okMs []float64
		fails := map[string]int{}
		if s.Cold.Outcome() != "ok" {
			fails[s.Cold.Outcome()]++
		}
		for _, w := range s.Warm {
			if w.Outcome() == "ok" {
				okMs = append(okMs, w.Ms)
			} else {
				fails[w.Outcome()]++
			}
		}
		st := Summarize(okMs)
		p50, p95, mx := "n/a", "n/a", "n/a"
		if st.N > 0 {
			p50, p95, mx = ms(st.P50), ms(st.P95), ms(st.Max)
		}
		failCell := "none"
		if len(fails) > 0 {
			keys := make([]string, 0, len(fails))
			for k := range fails {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			parts := make([]string, len(keys))
			for i, k := range keys {
				parts[i] = fmt.Sprintf("%s x%d", k, fails[k])
			}
			failCell = strings.Join(parts, ", ")
		}
		rows = append(rows, []string{s.URL, cold, fmt.Sprintf("%d/%d", st.N, len(s.Warm)), p50, p95, mx, failCell})
	}
	return table(
		[]string{"Site", "Cold ms", "Warm ok/N", "p50 ms", "p95 ms", "max ms", "Failures"},
		[]string{"---", "---:", "---:", "---:", "---:", "---:", "---"}, rows)
}

// TokensTable renders approximate tokens per payload with the ratio against
// the tokk outline in parentheses, plus the median ratio per baseline.
func TokensTable(sites []SiteTokens) string {
	if len(sites) == 0 {
		return ""
	}
	header := []string{"Site", "tokk (pages)"}
	align := []string{"---", "---:"}
	for _, b := range sites[0].Baselines {
		header = append(header, b.Name)
		align = append(align, "---:")
	}
	var rows [][]string
	ratios := make([][]float64, len(sites[0].Baselines))
	for _, s := range sites {
		tokk := "n/m"
		if s.Tokk.Measured() {
			tokk = fmt.Sprintf("%d (%d)", s.Tokk.Tokens, s.Pages)
		}
		row := []string{s.URL, tokk}
		for i, b := range s.Baselines {
			if !b.Measured() {
				row = append(row, "n/m")
				continue
			}
			if r, ok := Ratio(b, s.Tokk); ok {
				row = append(row, fmt.Sprintf("%d (%.1fx)", b.Tokens, r))
				ratios[i] = append(ratios[i], r)
			} else {
				row = append(row, fmt.Sprintf("%d (n/a)", b.Tokens))
			}
		}
		rows = append(rows, row)
	}
	med := []string{"median ratio", ""}
	for _, rs := range ratios {
		if len(rs) == 0 {
			med = append(med, "n/m")
		} else {
			med = append(med, fmt.Sprintf("%.1fx", Median(rs)))
		}
	}
	rows = append(rows, med)
	return table(header, align, rows)
}

// ParallelTable renders each sequential-vs-concurrent round and the median.
func ParallelTable(rounds []ParallelRound) string {
	var rows [][]string
	var seq, par, sp []float64
	for i, r := range rounds {
		rows = append(rows, []string{fmt.Sprint(i + 1), ms(r.SeqMs), ms(r.ParMs), fmt.Sprintf("%.2fx", r.Speedup())})
		seq, par, sp = append(seq, r.SeqMs), append(par, r.ParMs), append(sp, r.Speedup())
	}
	rows = append(rows, []string{"median", ms(Median(seq)), ms(Median(par)), fmt.Sprintf("%.2fx", Median(sp))})
	return table(
		[]string{"Round", "Sequential ms", "Concurrent ms", "Speedup"},
		[]string{"---:", "---:", "---:", "---:"}, rows)
}

func mb(kb int) string { return fmt.Sprintf("%.1f", float64(kb)/1024) }

// MemoryTable renders daemon and Chrome RSS at idle, after the sequential
// pass and at the peak of the parallel pass.
func MemoryTable(m Memory) string {
	row := func(name string, t TreeMem) []string {
		return []string{name, mb(t.RootKB), mb(t.ChildrenKB), fmt.Sprint(t.Children), mb(t.TotalKB())}
	}
	return table(
		[]string{"Phase", "Daemon RSS MB", "Chrome RSS MB", "Chrome procs", "Total MB"},
		[]string{"---", "---:", "---:", "---:", "---:"},
		[][]string{
			row("idle", m.Idle),
			row("after sequential pass", m.AfterSeq),
			row("peak during parallel pass", m.PeakParallel),
		})
}
