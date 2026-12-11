// Package charts draws the benchmark SVGs shown in the README from one results
// file. Text is outlined from embedded Inter glyphs, so no system font is used.
package charts

import "math"

// LogScale maps [Min, Max] logarithmically onto [X0, X1], clamping outside.
type LogScale struct{ Min, Max, X0, X1 float64 }

// Pos returns the x coordinate of v.
func (s LogScale) Pos(v float64) float64 {
	v = min(max(v, s.Min), s.Max)
	return s.X0 + (s.X1-s.X0)*math.Log(v/s.Min)/math.Log(s.Max/s.Min)
}

// LinearScale maps [0, Max] onto [X0, X1], clamping outside.
type LinearScale struct{ Max, X0, X1 float64 }

// Pos returns the x coordinate of v.
func (s LinearScale) Pos(v float64) float64 {
	return s.X0 + (s.X1-s.X0)*min(max(v, 0), s.Max)/s.Max
}

// NiceTicks returns round tick values from 0 to at least maxV, about n steps.
func NiceTicks(maxV float64, n int) []float64 {
	raw := maxV / float64(n)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := 10 * mag
	for _, m := range []float64{1, 2, 2.5, 5} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	var ticks []float64
	for i := 0; ; i++ {
		v := float64(i) * step
		ticks = append(ticks, v)
		if v >= maxV {
			return ticks
		}
	}
}
