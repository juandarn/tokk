package bench

import "testing"

func TestPercentileNearestRank(t *testing.T) {
	ten := []float64{50, 10, 90, 20, 80, 30, 70, 40, 60, 100}
	tests := []struct {
		name string
		in   []float64
		p    float64
		want float64
	}{
		{"p50 of ten is the 5th value", ten, 50, 50},
		{"p95 of ten is the 10th value", ten, 95, 100},
		{"p0 clamps to the first value", ten, 0, 10},
		{"p100 is the max", ten, 100, 100},
		{"single sample", []float64{7}, 95, 7},
		{"two samples p50 is the lower", []float64{9, 3}, 50, 3},
		{"empty is zero", nil, 50, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Percentile(tt.in, tt.p); got != tt.want {
				t.Fatalf("Percentile(%v, %v) = %v, want %v", tt.in, tt.p, got, tt.want)
			}
		})
	}
}

func TestPercentileDoesNotMutateInput(t *testing.T) {
	in := []float64{3, 1, 2}
	Percentile(in, 50)
	if in[0] != 3 || in[1] != 1 || in[2] != 2 {
		t.Fatalf("input was reordered: %v", in)
	}
}

func TestSummarize(t *testing.T) {
	got := Summarize([]float64{300, 100, 200, 400})
	want := Stats{N: 4, P50: 200, P95: 400, Max: 400}
	if got != want {
		t.Fatalf("Summarize = %+v, want %+v", got, want)
	}
	if z := Summarize(nil); z != (Stats{}) {
		t.Fatalf("Summarize(nil) = %+v, want zero", z)
	}
}

func TestMedian(t *testing.T) {
	tests := []struct {
		in   []float64
		want float64
	}{
		{[]float64{3, 1, 2}, 2},
		{[]float64{4, 1, 3, 2}, 2.5},
		{nil, 0},
	}
	for _, tt := range tests {
		if got := Median(tt.in); got != tt.want {
			t.Fatalf("Median(%v) = %v, want %v", tt.in, got, tt.want)
		}
	}
}
