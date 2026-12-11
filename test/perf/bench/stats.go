// Package bench holds the pure parts of the tokk benchmark: statistics, the
// token estimator, process-tree memory sums and result rendering.
package bench

import (
	"math"
	"sort"
)

// Stats summarizes a latency series in milliseconds.
type Stats struct {
	N   int
	P50 float64
	P95 float64
	Max float64
}

// Percentile returns the nearest-rank percentile p (0-100) of xs. It does not
// reorder xs and returns 0 for an empty series.
func Percentile(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	rank := int(math.Ceil(p / 100 * float64(len(s))))
	rank = min(max(rank, 1), len(s))
	return s[rank-1]
}

// Summarize computes count, p50, p95 and max of xs.
func Summarize(xs []float64) Stats {
	if len(xs) == 0 {
		return Stats{}
	}
	return Stats{N: len(xs), P50: Percentile(xs, 50), P95: Percentile(xs, 95), Max: Percentile(xs, 100)}
}

// Median returns the middle value of xs, averaging the two middle values of
// an even-length series. It returns 0 for an empty series.
func Median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}
