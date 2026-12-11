package corpus

import (
	"reflect"
	"testing"
)

func TestMedian(t *testing.T) {
	tests := []struct {
		in   []int
		want float64
	}{
		{nil, 0},
		{[]int{5}, 5},
		{[]int{9, 1, 5}, 5},
		{[]int{4, 1, 3, 2}, 2.5},
	}
	for _, tt := range tests {
		if got := Median(tt.in); got != tt.want {
			t.Errorf("Median(%v) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func fixtureResults() []SiteResult {
	return []SiteResult{
		{ID: "a", Status: StatusOK, PagesRead: 1, PagesTotal: 1, Unnamed: 1, NamedInteractive: 9, Actions: []ActionResult{
			{Type: Login, Found: true, TokensToFind: 100, Need: 1},
			{Type: Cart, Found: false, Need: 1, AXMissing: true},
		}},
		{ID: "b", Status: StatusPartial, PagesRead: 1, PagesTotal: 3, Unnamed: 10, NamedInteractive: 10, Actions: []ActionResult{
			{Type: Login, Found: true, TokensToFind: 300, Need: 1},
		}},
		{ID: "c", Status: StatusFailed, Reason: "timeout", Actions: []ActionResult{
			{Type: Login, Need: 1},
			{Type: SearchInput, Need: 1},
		}},
		{ID: "d", Status: StatusOK, PagesRead: 2, PagesTotal: 2, Unnamed: 0, NamedInteractive: 20, Actions: []ActionResult{
			{Type: Login, Found: true, TokensToFind: 500, Need: 1},
		}},
	}
}

func TestAggregate(t *testing.T) {
	s := Aggregate(fixtureResults())
	if s.Sites != 4 || s.Failed != 1 || s.Partial != 1 || s.FailedPct != 25 {
		t.Fatalf("site counts: %+v", s)
	}
	if s.Actions != 6 || s.Found != 3 || s.Recall != 0.5 {
		t.Fatalf("overall: %+v", s)
	}
	// Ok and partial sites only: 4 actions, 3 found.
	if s.RecallReachable != 0.75 {
		t.Fatalf("RecallReachable = %v, want 0.75", s.RecallReachable)
	}
	wantType := map[string]TypeStat{
		Login:       {Total: 4, Found: 3, Recall: 0.75, MedianTokens: 300},
		Cart:        {Total: 1, Found: 0, Recall: 0, MedianTokens: 0},
		SearchInput: {Total: 1, Found: 0, Recall: 0, MedianTokens: 0},
	}
	if !reflect.DeepEqual(s.PerType, wantType) {
		t.Fatalf("per type\n got %+v\nwant %+v", s.PerType, wantType)
	}
	if s.MedianTokens != 300 {
		t.Fatalf("MedianTokens = %v", s.MedianTokens)
	}
	if s.AXMissing != (AXMissingStat{Total: 1, Found: 0}) {
		t.Fatalf("AXMissing = %+v", s.AXMissing)
	}
	// Sites that returned a page (a, b, d): unnamed 11 of 11 + 39 named.
	wantAll := float64(1+10+0) / float64((1+10+0)+(9+10+20))
	if s.UnnamedRatioAll != wantAll {
		t.Fatalf("UnnamedRatioAll = %v, want %v", s.UnnamedRatioAll, wantAll)
	}
	// Fully read sites only (a, d).
	if want := 1.0 / float64(1+9+20); s.UnnamedRatioFull != want || s.FullyRead != 2 {
		t.Fatalf("UnnamedRatioFull = %v FullyRead %d", s.UnnamedRatioFull, s.FullyRead)
	}
}

func TestAggregateEmpty(t *testing.T) {
	s := Aggregate(nil)
	if s.Sites != 0 || s.Recall != 0 || s.FailedPct != 0 || s.MedianTokens != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestWorstSites(t *testing.T) {
	rs := fixtureResults()
	worst := WorstSites(rs, 2)
	if len(worst) != 2 || worst[0].ID != "c" {
		t.Fatalf("%+v", ids(worst))
	}
	// a has recall 0.5; b and d have 1.0.
	if worst[1].ID != "a" {
		t.Fatalf("second worst = %s, want a", worst[1].ID)
	}
	if got := WorstSites(rs, 10); len(got) != 4 {
		t.Fatalf("n larger than sites must return all, got %d", len(got))
	}
}

func ids(rs []SiteResult) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return out
}

func TestWhy(t *testing.T) {
	failed := SiteResult{Status: StatusFailed, Reason: "timeout", Message: "page did not load within 30s"}
	if got := Why(failed); got != "failed: timeout (page did not load within 30s)" {
		t.Fatalf("%q", got)
	}
	missed := SiteResult{Status: StatusOK, PagesRead: 3, PagesTotal: 3, Unnamed: 5, NamedInteractive: 5, Actions: []ActionResult{
		{Type: Login, Found: true},
		{Type: Cart, AXMissing: true},
		{Type: SearchInput},
	}}
	want := "missed cart (ax_missing), search_input; all 3 pages read; 50% of interactive elements unnamed"
	if got := Why(missed); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	capped := SiteResult{Status: StatusOK, PagesRead: 10, PagesTotal: 14, Actions: []ActionResult{{Type: Login}}}
	if got := Why(capped); got != "missed login; stopped at 10 of 14 pages" {
		t.Fatalf("%q", got)
	}
	partial := SiteResult{Status: StatusPartial, Reason: "timeout", PagesRead: 1, PagesTotal: 3, Actions: []ActionResult{{Type: Login}}}
	if got := Why(partial); got != "missed login; page 2 failed: timeout; stopped at 1 of 3 pages" {
		t.Fatalf("%q", got)
	}
}
