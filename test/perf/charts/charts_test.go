package charts

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/juandarn/tokk/test/perf/bench"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestLogScale(t *testing.T) {
	s := LogScale{Min: 1, Max: 100, X0: 10, X1: 210}
	for _, tt := range []struct{ v, want float64 }{{1, 10}, {10, 110}, {100, 210}, {0.5, 10}, {1000, 210}} {
		if got := s.Pos(tt.v); !near(got, tt.want) {
			t.Errorf("Pos(%v) = %v, want %v", tt.v, got, tt.want)
		}
	}
}

func TestLinearScale(t *testing.T) {
	s := LinearScale{Max: 200, X0: 100, X1: 500}
	for _, tt := range []struct{ v, want float64 }{{0, 100}, {50, 200}, {200, 500}, {-5, 100}, {900, 500}} {
		if got := s.Pos(tt.v); !near(got, tt.want) {
			t.Errorf("Pos(%v) = %v, want %v", tt.v, got, tt.want)
		}
	}
}

func TestNiceTicks(t *testing.T) {
	if got, want := NiceTicks(101000, 5), []float64{0, 25000, 50000, 75000, 100000, 125000}; !reflect.DeepEqual(got, want) {
		t.Errorf("NiceTicks = %v, want %v", got, want)
	}
	if got, want := NiceTicks(9, 5), []float64{0, 2, 4, 6, 8, 10}; !reflect.DeepEqual(got, want) {
		t.Errorf("NiceTicks = %v, want %v", got, want)
	}
}

func TestMultipleLabel(t *testing.T) {
	for _, tt := range []struct {
		r    float64
		want string
	}{
		{5.1, "5.1× more"}, {63.94, "64× more"}, {9.96, "10× more"}, {1.05, "1.1× more"},
		{1.0, "about the same"}, {0.96, "about the same"}, {0.9, "1.1× less"}, {0.5, "2.0× less"}, {0, "not measured"},
	} {
		if got := MultipleLabel(tt.r); got != tt.want {
			t.Errorf("MultipleLabel(%v) = %q, want %q", tt.r, got, tt.want)
		}
	}
}

func TestDuration(t *testing.T) {
	for _, tt := range []struct {
		ms   float64
		want string
	}{{509.4, "509 ms"}, {999.4, "999 ms"}, {999.6, "1.0 s"}, {1828, "1.8 s"}, {16654, "17 s"}, {90950, "91 s"}} {
		if got := Duration(tt.ms); got != tt.want {
			t.Errorf("Duration(%v) = %q, want %q", tt.ms, got, tt.want)
		}
	}
}

func TestSiteLabel(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.bbc.com/mundo": "bbc.com/mundo",
		"https://example.com/":      "example.com",
		"http://a.test/x/":          "a.test/x",
	} {
		if got := SiteLabel(in); got != want {
			t.Errorf("SiteLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMedianRatios(t *testing.T) {
	site := func(tokk bench.Measure, bs ...bench.Measure) bench.SiteTokens {
		return bench.SiteTokens{Tokk: tokk, Baselines: bs}
	}
	got := MedianRatios([]bench.SiteTokens{
		site(bench.NewMeasure("tokk", 400), bench.NewMeasure("a", 800), bench.NotMeasured("b", "x")),
		site(bench.NewMeasure("tokk", 400), bench.NewMeasure("a", 1600), bench.NotMeasured("b", "x")),
		site(bench.NotMeasured("tokk", "failed"), bench.NewMeasure("a", 999999), bench.NotMeasured("b", "x")),
	})
	want := []ToolRatio{{Name: "a", Ratio: 3, N: 2}, {Name: "b"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MedianRatios = %+v, want %+v", got, want)
	}
	if MedianRatios(nil) != nil {
		t.Fatal("no sites must give no ratios")
	}
}

func TestStalled(t *testing.T) {
	got := Stalled([]bench.ParallelRound{{SeqMs: 90000}, {SeqMs: 24000}, {SeqMs: 48000}})
	if want := []bool{true, false, false}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Stalled = %v, want %v", got, want)
	}
}

func TestTextWidthUsesAdvancesAndKerning(t *testing.T) {
	f := &Face{UPM: 1000, Glyphs: map[string]Glyph{"A": {Adv: 600, D: "M0 0Z"}, "V": {Adv: 600, D: "M0 0Z"}}, Kern: map[string]int{"AV": -100}}
	if got := f.Width("AV", 10); !near(got, 11) {
		t.Fatalf("Width = %v, want 11", got)
	}
}

func TestEmbeddedFacesCoverEveryRune(t *testing.T) {
	const used = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 .,:;-+/*()'×·–%=_|"
	for name, f := range Faces() {
		for _, r := range used {
			if _, ok := f.Glyphs[string(r)]; !ok {
				t.Errorf("face %s is missing %q", name, r)
			}
		}
	}
}

func sampleResult() bench.Result {
	ok := func(ms float64) bench.Sample { return bench.Sample{Ms: ms, Status: "ok"} }
	return bench.Result{
		Date:    "2026-12-10",
		Machine: bench.Machine{Chip: "Apple M5", MacOS: "26.5", Chrome: "Google Chrome 158.0.1.2"},
		Latency: []bench.SiteResult{{URL: "https://a.test/", Cold: ok(900), Warm: []bench.Sample{ok(500), ok(700)}}},
		Tokens: []bench.SiteTokens{{Tokk: bench.NewMeasure("tokk", 400), Baselines: []bench.Measure{
			bench.NewMeasure("Playwright MCP snapshot", 2000), bench.NewMeasure("innerText", 200)}}},
		Parallel: []bench.ParallelRound{{SeqMs: 8000, ParMs: 4000}},
	}
}

func TestRenderIsSelfContained(t *testing.T) {
	for _, theme := range []Theme{Light, Dark} {
		files := Render(sampleResult(), theme)
		if len(files) != 3 {
			t.Fatalf("got %d charts", len(files))
		}
		for name, svg := range files {
			if !strings.HasPrefix(svg, "<svg ") || !strings.Contains(svg, theme.BG) {
				t.Errorf("%s: not an svg on %s", name, theme.BG)
			}
			for _, banned := range []string{"<text", "font-family", "Gradient", "<filter", "http://www.google"} {
				if strings.Contains(svg, banned) {
					t.Errorf("%s contains %q", name, banned)
				}
			}
		}
	}
}

func TestTitlesComeFromData(t *testing.T) {
	r := sampleResult()
	if got, want := TokensTitle(r), "tokk's outline is 5.0× smaller than a Playwright MCP snapshot"; got != want {
		t.Errorf("TokensTitle = %q, want %q", got, want)
	}
	if got, want := LatencyTitle(r), "A warm read takes 500 ms to 500 ms at the median, by site"; got != want {
		t.Errorf("LatencyTitle = %q, want %q", got, want)
	}
	if got, want := ParallelTitle(r), "Reading 1 sites at once was 2.0× faster than one by one"; got != want {
		t.Errorf("ParallelTitle = %q, want %q", got, want)
	}
}
