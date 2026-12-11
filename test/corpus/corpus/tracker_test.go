package corpus

import (
	"reflect"
	"testing"
)

func mustTracker(t *testing.T, actions ...Action) *Tracker {
	t.Helper()
	tr, err := NewTracker(actions)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

var (
	loginA  = Action{Type: Login, Roles: []string{"link", "button"}, NameRegex: "sign in"}
	searchA = Action{Type: SearchInput, Roles: []string{"searchbox", "textbox"}, NameRegex: "search"}
	navA    = Action{Type: MainNav, Roles: []string{"link"}, NameRegex: "^(home|shop|help|about)$", MinCount: 3}
)

func TestTrackerTokensAreCumulativeAcrossPages(t *testing.T) {
	tr := mustTracker(t, searchA, loginA)
	done := tr.Add(Page{Index: 1, Tokens: 800, Entries: []Entry{{"searchbox", "Search"}, {"link", "Docs"}}})
	if done {
		t.Fatal("done after page 1 with login still missing")
	}
	done = tr.Add(Page{Index: 2, Tokens: 500, Entries: []Entry{{"link", "Sign in"}}})
	if !done {
		t.Fatal("expected done once both actions are found")
	}
	want := []ActionResult{
		{Type: SearchInput, Found: true, Page: 1, TokensToFind: 800, Matched: "searchbox: Search", Count: 1, Need: 1},
		{Type: Login, Found: true, Page: 2, TokensToFind: 1300, Matched: "link: Sign in", Count: 1, Need: 1},
	}
	if got := tr.Results(); !reflect.DeepEqual(got, want) {
		t.Fatalf("results\n got %+v\nwant %+v", got, want)
	}
	if tr.TotalTokens() != 1300 {
		t.Fatalf("TotalTokens = %d, want 1300", tr.TotalTokens())
	}
}

func TestTrackerNotFoundKeepsZeroFields(t *testing.T) {
	tr := mustTracker(t, loginA)
	if tr.Add(Page{Index: 1, Tokens: 100, Entries: []Entry{{"link", "Docs"}}}) {
		t.Fatal("unexpected done")
	}
	want := []ActionResult{{Type: Login, Need: 1}}
	if got := tr.Results(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestTrackerCountsDistinctNamesAcrossPages(t *testing.T) {
	tr := mustTracker(t, navA)
	tr.Add(Page{Index: 1, Tokens: 100, Entries: []Entry{{"link", "Home"}, {"link", "home"}, {"link", "Shop"}}})
	if got := tr.Results()[0]; got.Found || got.Count != 2 {
		t.Fatalf("after page 1: %+v (duplicates must not count)", got)
	}
	tr.Add(Page{Index: 2, Tokens: 60, Entries: []Entry{{"link", "Help"}}})
	got := tr.Results()[0]
	if !got.Found || got.Page != 2 || got.TokensToFind != 160 || got.Count != 3 || got.Matched != "link: Home; link: Shop; link: Help" {
		t.Fatalf("after page 2: %+v", got)
	}
}

func TestTrackerFoundIsSticky(t *testing.T) {
	tr := mustTracker(t, loginA, searchA)
	tr.Add(Page{Index: 1, Tokens: 10, Entries: []Entry{{"link", "Sign in"}}})
	tr.Add(Page{Index: 2, Tokens: 10, Entries: []Entry{{"link", "Sign in again"}}})
	got := tr.Results()[0]
	if got.Page != 1 || got.TokensToFind != 10 || got.Matched != "link: Sign in" {
		t.Fatalf("first find was overwritten: %+v", got)
	}
}

func TestTrackerUnnamedAndInteractiveCounts(t *testing.T) {
	tr := mustTracker(t, loginA)
	tr.Add(Page{Index: 1, Tokens: 10, Unnamed: 7, Entries: []Entry{
		{"link", "a"}, {"button", "b"}, {"heading", "h"}, {"navigation", ""}, {"textbox", "t"},
	}})
	tr.Add(Page{Index: 2, Tokens: 10, Unnamed: 7, Entries: []Entry{{"checkbox", "c"}}})
	if got := tr.NamedInteractive(); got != 4 {
		t.Fatalf("NamedInteractive = %d, want 4", got)
	}
	if got := tr.Unnamed(); got != 7 {
		t.Fatalf("Unnamed = %d, want 7 (document-wide, not summed per page)", got)
	}
}
