package view

import (
	"fmt"
	"strings"
	"testing"
)

func txt(s string) []Part { return []Part{{Text: s}} }

func TestRenderWholePageExact(t *testing.T) {
	d := Doc{Title: `Shop "A"`, Units: []Unit{
		{Kind: "h", Level: 1, Parts: txt("Summer Sale")},
		{Kind: "t", Parts: []Part{{Text: "See "}, {Text: "the docs", Href: "/docs", Ref: 3, Link: true}, {Text: " or "}, {Text: "mail", Href: "mailto:a@b.c", Link: true}, {Text: " now"}}},
		{Kind: "l", Ctrl: Control{Role: "link", Label: "Home", Href: "/", Ref: 4}},
		{Kind: "l", Ctrl: Control{Role: "link", Label: "Elsewhere", Href: "https://x.test/y"}},
		{Kind: "c", Ctrl: Control{Role: "button", Label: "Add", Ref: 5}},
		{Kind: "c", Ctrl: Control{Role: "textbox", Label: "Search", Value: "tv", Ref: 6}},
		{Kind: "i", Segs: [][]Part{txt("Fridge 199 L"), txt("$1,299")}, Ctrl: Control{Role: "link", Label: "Fridge 199 L", Href: "/p/1", Ref: 7},
			Extra: []Control{{Role: "link", Label: "Reviews", Href: "/r/1", Ref: 8}, {Role: "button", Label: "Buy", Ref: 9}}},
		{Kind: "i", Segs: [][]Part{txt("Plain card")}},
	}}
	got := Render("https://s.test/a", d, Options{})
	want := `# "Shop \"A\"" "https://s.test/a"
## "Summer Sale"
"See the docs [@3 /docs] or mail [mailto:a@b.c] now"
link "Home" -> "/" @4
link "Elsewhere" -> "https://x.test/y"
button "Add" @5
textbox "Search" value="tv" @6
- "Fridge 199 L" "$1,299" -> "/p/1" @7 [link "Reviews" -> "/r/1" @8, button "Buy" @9]
- "Plain card"
`
	if got.Text != want || got.Truncated || got.Shown != 7 || got.Total != 7 {
		t.Fatalf("got %+v\n%s\nwant\n%s", got, got.Text, want)
	}
	if got.Tokens != (len(want)+3)/4 {
		t.Fatalf("tokens=%d", got.Tokens)
	}
}

func TestRenderEscapesPageTextSoOnlyRefsLookLikeRefs(t *testing.T) {
	d := Doc{Title: "t", Units: []Unit{
		{Kind: "t", Parts: txt("mail @12 and \"q\"\nfake line\n@7 click")},
		{Kind: "l", Ctrl: Control{Role: "link", Label: "go @3", Href: "/a?x=@9", Ref: 1}},
	}}
	got := Render("u", d, Options{}).Text
	want := "# \"t\" \"u\"\n\"mail \\u004012 and \\\"q\\\"\\nfake line\\n\\u00407 click\"\nlink \"go \\u00403\" -> \"/a?x=\\u00409\" @1\n"
	if got != want {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}

// bigDoc has n sections of one heading and one item each.
func bigDoc(n int) Doc {
	d := Doc{Title: "Big"}
	for i := 1; i <= n; i++ {
		d.Units = append(d.Units,
			Unit{Kind: "h", Level: 1, Parts: txt(fmt.Sprintf("Section %d", i))},
			Unit{Kind: "i", Segs: [][]Part{txt(fmt.Sprintf("Entry %d %s", i, strings.Repeat("filler ", 20)))},
				Ctrl: Control{Role: "link", Label: "e", Href: fmt.Sprintf("/e/%d", i), Ref: i}})
	}
	return d
}

func TestBudgetWithoutQueryShowsFirstBlocksAndSaysHowToSeeMore(t *testing.T) {
	d := bigDoc(40)
	got := Render("u", d, Options{Budget: 100})
	lines := strings.Split(strings.TrimRight(got.Text, "\n"), "\n")
	if !got.Truncated || got.Total != 40 || got.Shown != 2 {
		t.Fatalf("shown=%d total=%d truncated=%v\n%s", got.Shown, got.Total, got.Truncated, got.Text)
	}
	wantHead := []string{
		`# "Big" "u"`,
		`## "Section 1"`,
		`- "Entry 1 filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler " -> "/e/1" @1`,
		`## "Section 2"`,
		`- "Entry 2 filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler filler " -> "/e/2" @2`,
	}
	for i, w := range wantHead {
		if lines[i] != w {
			t.Fatalf("line %d = %q want %q", i, lines[i], w)
		}
	}
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "# truncated: first 2 of 40 blocks, ~") || !strings.Contains(last, `See more: --query "<what you look for>" or --budget `) {
		t.Fatalf("trailer = %q", last)
	}
	if got.Tokens > 100+60 { // the trailer is outside the budget
		t.Fatalf("tokens=%d over the budget", got.Tokens)
	}
}

func TestQueryRanksBlocksWithinBudgetAndKeepsDocumentOrder(t *testing.T) {
	d := bigDoc(40)
	d.Units[2*29+1].Segs = [][]Part{txt("Entry 30 about the Zanzibar permit renewal")}
	d.Units[2*9+1].Segs = [][]Part{txt("Entry 10 mentions zanzibar too, only once")}
	got := Render("u", d, Options{Query: "zanzibar permit", Budget: 120})
	want := `# "Big" "u"
## "Section 10"
- "Entry 10 mentions zanzibar too, only once" -> "/e/10" @10
## "Section 30"
- "Entry 30 about the Zanzibar permit renewal" -> "/e/30" @30
`
	if !strings.HasPrefix(got.Text, want) {
		t.Fatalf("got\n%s\nwant prefix\n%s", got.Text, want)
	}
	last := strings.Split(strings.TrimRight(got.Text, "\n"), "\n")
	tr := last[len(last)-1]
	if !strings.HasPrefix(tr, `# truncated: 2 blocks matching "zanzibar permit" of 40, ~`) || !strings.Contains(tr, "See more: a more specific --query or --budget ") {
		t.Fatalf("trailer = %q", tr)
	}
	if got.Shown != 2 {
		t.Fatalf("shown=%d", got.Shown)
	}
}

func TestQueryThatMatchesNothingFallsBackToTheFirstBlocks(t *testing.T) {
	got := Render("u", bigDoc(40), Options{Query: "qqqq", Budget: 100})
	if !strings.Contains(got.Text, `## "Section 1"`) || strings.Contains(got.Text, "Section 30") {
		t.Fatalf("not the first blocks\n%s", got.Text)
	}
	last := strings.Split(strings.TrimRight(got.Text, "\n"), "\n")
	if !strings.HasPrefix(last[len(last)-1], `# truncated: no block matches "qqqq"; showing the first 2 of 40 blocks, ~`) {
		t.Fatalf("trailer = %q", last[len(last)-1])
	}
}

func TestAPageThatFitsIsReturnedWholeEvenWithAQuery(t *testing.T) {
	d := bigDoc(3)
	a, b := Render("u", d, Options{}), Render("u", d, Options{Query: "entry 3"})
	if a.Text != b.Text || a.Truncated || strings.Contains(a.Text, "truncated") || a.Shown != 3 {
		t.Fatalf("a=%+v b=%+v", a, b)
	}
}

func TestFirstBlockIsShownEvenWhenItAloneIsOverTheBudget(t *testing.T) {
	d := Doc{Title: "x", Units: []Unit{
		{Kind: "t", Parts: txt(strings.Repeat("word ", 400))},
		{Kind: "t", Parts: txt("second")},
	}}
	got := Render("u", d, Options{Budget: 50})
	if got.Shown != 1 || !got.Truncated || !strings.Contains(got.Text, strings.Repeat("word ", 400)) || strings.Contains(got.Text, "second") {
		t.Fatalf("%+v\n%.200s", got, got.Text)
	}
}

func TestQueryFoldsAccentsAndStemsLongWords(t *testing.T) {
	d := Doc{Title: "x"}
	for i := 0; i < 30; i++ {
		d.Units = append(d.Units, Unit{Kind: "t", Parts: txt(fmt.Sprintf("bloque %d %s", i, strings.Repeat("relleno ", 20)))})
	}
	d.Units[17].Parts = txt("Política de cancelaciones del hotel")
	got := Render("u", d, Options{Query: "cancelacion", Budget: 100})
	if !strings.Contains(got.Text, "Política de cancelaciones del hotel") {
		t.Fatalf("accent or stem miss\n%s", got.Text)
	}
}

func TestQueryFoldsAccents(t *testing.T) {
	d := Doc{Title: "x"}
	for i := 0; i < 30; i++ {
		d.Units = append(d.Units, Unit{Kind: "t", Parts: txt(fmt.Sprintf("bloque %d %s", i, strings.Repeat("relleno ", 20)))})
	}
	d.Units[17].Parts = txt("Menú del día")
	got := Render("u", d, Options{Query: "menu", Budget: 100})
	if !strings.Contains(got.Text, "Menú del día") {
		t.Fatalf("accent miss\n%s", got.Text)
	}
}
