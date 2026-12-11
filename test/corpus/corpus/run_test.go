package corpus

import (
	"context"
	"reflect"
	"testing"
)

type fakeReader struct {
	pages []Page
	fail  map[int]*Failure
	calls []int
}

func (f *fakeReader) Read(_ context.Context, _ string, n int) (Page, *Failure) {
	f.calls = append(f.calls, n)
	if fl := f.fail[n]; fl != nil {
		return Page{}, fl
	}
	return f.pages[n-1], nil
}

func site() Site { return Site{ID: "x", URL: "https://x.test/"} }

func TestRunSiteStopsWhenAllFound(t *testing.T) {
	r := &fakeReader{pages: []Page{
		{Index: 1, Pages: 3, Tokens: 100, Entries: []Entry{{"link", "Sign in"}}},
		{Index: 2, Pages: 3, Tokens: 100},
	}}
	res := RunSite(context.Background(), r, site(), []Action{loginA}, 10)
	if res.Status != StatusOK || !reflect.DeepEqual(r.calls, []int{1}) {
		t.Fatalf("status %q calls %v", res.Status, r.calls)
	}
	if res.PagesRead != 1 || res.PagesTotal != 3 || res.TotalTokens != 100 {
		t.Fatalf("accounting: %+v", res)
	}
}

func TestRunSiteReadsUntilPagesExhausted(t *testing.T) {
	r := &fakeReader{pages: []Page{
		{Index: 1, Pages: 2, Tokens: 100, LatencyMS: 900},
		{Index: 2, Pages: 2, Tokens: 40, LatencyMS: 700},
	}}
	res := RunSite(context.Background(), r, site(), []Action{loginA}, 10)
	if !reflect.DeepEqual(r.calls, []int{1, 2}) {
		t.Fatalf("calls %v", r.calls)
	}
	if res.Actions[0].Found || res.PagesRead != 2 || res.TotalTokens != 140 {
		t.Fatalf("%+v", res)
	}
	if !reflect.DeepEqual(res.PageStats, []PageStat{{Index: 1, Tokens: 100, LatencyMS: 900}, {Index: 2, Tokens: 40, LatencyMS: 700}}) {
		t.Fatalf("page stats %+v", res.PageStats)
	}
}

func TestRunSiteCapsPages(t *testing.T) {
	var pages []Page
	for i := 1; i <= 12; i++ {
		pages = append(pages, Page{Index: i, Pages: 12, Tokens: 1})
	}
	r := &fakeReader{pages: pages}
	res := RunSite(context.Background(), r, site(), []Action{loginA}, 10)
	if res.PagesRead != 10 || len(r.calls) != 10 || res.PagesTotal != 12 {
		t.Fatalf("read %d pages, calls %v, total %d", res.PagesRead, r.calls, res.PagesTotal)
	}
}

func TestRunSiteFirstPageFailureIsFailed(t *testing.T) {
	r := &fakeReader{fail: map[int]*Failure{1: {Reason: "timeout", Message: "page did not load within 30s"}}}
	res := RunSite(context.Background(), r, site(), []Action{loginA, searchA}, 10)
	if res.Status != StatusFailed || res.Reason != "timeout" || res.Message != "page did not load within 30s" {
		t.Fatalf("%+v", res)
	}
	if len(res.Actions) != 2 || res.Actions[0].Found || res.Actions[1].Found {
		t.Fatalf("failed sites must still list every action as not found: %+v", res.Actions)
	}
}

func TestRunSiteLaterFailureIsPartialAndKeepsFinds(t *testing.T) {
	r := &fakeReader{
		pages: []Page{{Index: 1, Pages: 3, Tokens: 100, Entries: []Entry{{"link", "Sign in"}}}},
		fail:  map[int]*Failure{2: {Reason: "http_503", Message: "main document answered HTTP 503"}},
	}
	res := RunSite(context.Background(), r, site(), []Action{loginA, searchA}, 10)
	if res.Status != StatusPartial || res.Reason != "http_503" {
		t.Fatalf("%+v", res)
	}
	if !res.Actions[0].Found || res.Actions[1].Found {
		t.Fatalf("%+v", res.Actions)
	}
}

func TestRunSiteSinglePageOutlineHasNoPagesField(t *testing.T) {
	r := &fakeReader{pages: []Page{{Index: 1, Pages: 0, Tokens: 50}}}
	res := RunSite(context.Background(), r, site(), []Action{loginA}, 10)
	if res.PagesTotal != 1 || res.PagesRead != 1 || len(r.calls) != 1 {
		t.Fatalf("%+v calls %v", res, r.calls)
	}
}
