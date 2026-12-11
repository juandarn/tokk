package corpus

import (
	"reflect"
	"testing"
)

func TestClassifyAction(t *testing.T) {
	nodes := []AXNode{
		{ID: "1", Role: "link", Name: "Sign in"},
		{ID: "2", Role: "StaticText", Name: "Cart"},
		{ID: "3", Role: "link", Name: "Help", Ignored: true},
		{ID: "4", Role: "generic", Name: "Search"},
		{ID: "5", Role: "heading", Name: "Cart facts"},
	}
	clickable := func(n AXNode) bool { return n.ID == "2" }
	tests := []struct {
		name    string
		action  Action
		want    AXStatus
		example string
	}{
		{"role and name present", Action{Type: Login, Roles: []string{"link"}, NameRegex: "sign in"}, AXFound, "link: Sign in"},
		{"clickable text with the wrong role is ax_missing", Action{Type: Cart, Roles: []string{"link", "button"}, NameRegex: "^cart$"}, AXMissingStatus, "StaticText: Cart"},
		{"ignored nodes do not count", Action{Type: Login, Roles: []string{"link"}, NameRegex: "^help$"}, AXAbsent, ""},
		{"non clickable wrong role is absent", Action{Type: SearchInput, Roles: []string{"searchbox"}, NameRegex: "search"}, AXAbsent, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ex, err := ClassifyAction(nodes, tt.action, clickable)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want || ex != tt.example {
				t.Fatalf("got %q %q, want %q %q", got, ex, tt.want, tt.example)
			}
		})
	}
}

func TestClassifyActionIgnoresExposedControlsAndHeadlines(t *testing.T) {
	search := Action{Type: SearchInput, Roles: []string{"searchbox", "textbox", "combobox"}, NameRegex: "search"}
	tests := []struct {
		name  string
		nodes []AXNode
		want  AXStatus
	}{
		{"search button that opens a box", []AXNode{{ID: "1", Role: "button", Name: "Search"}}, AXAbsent},
		{"search link", []AXNode{{ID: "1", Role: "link", Name: "Search documentation"}}, AXAbsent},
		{"search tab", []AXNode{{ID: "1", Role: "tab", Name: "Popular searches"}}, AXAbsent},
		{"text inside an exposed button", []AXNode{
			{ID: "1", Role: "button"}, {ID: "2", ParentID: "1", Role: "generic"}, {ID: "3", ParentID: "2", Role: "StaticText", Name: "Search"},
		}, AXAbsent},
		{"headline", []AXNode{{ID: "1", Role: "heading", Name: "Elephants join search for water"}}, AXAbsent},
		{"headline text boxes", []AXNode{
			{ID: "1", Role: "heading"}, {ID: "2", ParentID: "1", Role: "StaticText", Name: "Elephants join search for"},
			{ID: "3", ParentID: "2", Role: "InlineTextBox", Name: "Elephants join search for"},
		}, AXAbsent},
		{"clickable div stays ax_missing", []AXNode{
			{ID: "1", Role: "generic"}, {ID: "2", ParentID: "1", Role: "StaticText", Name: "Search"},
		}, AXMissingStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ex, err := ClassifyAction(tt.nodes, search, func(AXNode) bool { return true })
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("got %q (%s), want %q", got, ex, tt.want)
			}
		})
	}
}

func TestClassifyActionMinCount(t *testing.T) {
	nodes := []AXNode{
		{ID: "1", Role: "link", Name: "Home"}, {ID: "2", Role: "link", Name: "Shop"},
	}
	a := Action{Type: MainNav, Roles: []string{"link"}, NameRegex: "^(home|shop|help)$", MinCount: 3}
	got, _, _ := ClassifyAction(nodes, a, func(AXNode) bool { return false })
	if got != AXAbsent {
		t.Fatalf("2 of 3 links must not satisfy min_count 3, got %q", got)
	}
}

func TestNavLinkNames(t *testing.T) {
	nodes := []AXNode{
		{ID: "n", Role: "navigation"},
		{ID: "l1", ParentID: "n", Role: "link", Name: "Home"},
		{ID: "g", ParentID: "n", Role: "generic"},
		{ID: "l2", ParentID: "g", Role: "link", Name: "Shop"},
		{ID: "l3", ParentID: "g", Role: "link", Name: "home"},
		{ID: "l4", ParentID: "g", Role: "link", Name: "A very long link name that would be a paragraph rather than a menu item"},
		{ID: "x", Role: "main"},
		{ID: "l5", ParentID: "x", Role: "link", Name: "Outside"},
		{ID: "b", Role: "banner"},
		{ID: "l6", ParentID: "b", Role: "link", Name: "Docs"},
	}
	got := NavLinkNames(nodes, 10)
	want := []string{"Home", "Shop", "Docs"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if got := NavLinkNames(nodes, 2); len(got) != 2 {
		t.Fatalf("limit ignored: %v", got)
	}
}

func TestNavAction(t *testing.T) {
	a := NavAction([]string{"Home", "Shop (new)", "Ayuda"})
	if a.Type != MainNav || a.MinCount != 3 || !reflect.DeepEqual(a.Roles, []string{"link"}) {
		t.Fatalf("%+v", a)
	}
	if a.NameRegex != `^(Home|Shop \(new\)|Ayuda)$` {
		t.Fatalf("regex %q", a.NameRegex)
	}
	m, err := NewMatcher(a)
	if err != nil || !m.Match(Entry{"link", "shop (NEW)"}) {
		t.Fatalf("nav regex must match escaped names: %v", err)
	}
}
