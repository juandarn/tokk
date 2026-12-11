package bench

import "testing"

func TestApproxTokens(t *testing.T) {
	tests := []struct{ bytes, want int }{{0, 0}, {3, 0}, {4, 1}, {7, 1}, {8, 2}, {1000, 250}}
	for _, tt := range tests {
		if got := ApproxTokens(tt.bytes); got != tt.want {
			t.Fatalf("ApproxTokens(%d) = %d, want %d", tt.bytes, got, tt.want)
		}
	}
}

func TestNewMeasure(t *testing.T) {
	m := NewMeasure("html", 4001)
	if m.Name != "html" || m.Bytes != 4001 || m.Tokens != 1000 || m.Err != "" {
		t.Fatalf("NewMeasure = %+v", m)
	}
	n := NotMeasured("playwright-mcp", "npx missing")
	if n.Err != "npx missing" || n.Tokens != 0 || n.Measured() {
		t.Fatalf("NotMeasured = %+v", n)
	}
}

func TestRatio(t *testing.T) {
	tokk := NewMeasure("tokk", 400)
	base := NewMeasure("html", 4000)
	if r, ok := Ratio(base, tokk); !ok || r != 10 {
		t.Fatalf("Ratio = %v, %v; want 10, true", r, ok)
	}
	if _, ok := Ratio(NotMeasured("x", "why"), tokk); ok {
		t.Fatal("ratio with an unmeasured baseline must be unavailable")
	}
	if _, ok := Ratio(base, NotMeasured("tokk", "failed")); ok {
		t.Fatal("ratio with an unmeasured tokk payload must be unavailable")
	}
	if _, ok := Ratio(base, NewMeasure("tokk", 2)); ok {
		t.Fatal("ratio against a zero-token payload must be unavailable")
	}
}
