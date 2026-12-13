package act

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseBuildsExactSteps(t *testing.T) {
	enter, _ := LookupKey("Enter")
	tests := []struct {
		name string
		in   string
		want Step
	}{
		{"goto", `[{"goto":"https://a.com/x"}]`, Step{Kind: Goto, URL: "https://a.com/x"}},
		{"goto with its own timeout", `[{"goto":"https://a.com","timeout":900}]`, Step{Kind: Goto, URL: "https://a.com", TimeoutMS: 900}},
		{"goto a root-relative href from the text view", `[{"goto":"/search?q=x"}]`, Step{Kind: Goto, URL: "/search?q=x"}},
		{"click a ref", `[{"click":"@12"}]`, Step{Kind: Click, Target: Target{Ref: 12}}},
		{"type into a ref", `[{"type":["@3","Juan"]}]`, Step{Kind: Type, Target: Target{Ref: 3}, Text: "Juan"}},
		{"a name that only looks like a ref stays a name", `[{"click":"@0x"}]`, Step{Kind: Click, Target: Target{Name: "@0x"}}},
		{"wait for text that starts with @", `[{"wait":"@5 left"}]`, Step{Kind: Wait, Text: "@5 left"}},
		{"wait for text that is exactly a ref", `[{"wait":"@5"}]`, Step{Kind: Wait, Text: "@5"}},
		{"click by name", `[{"click":"Add to cart"}]`, Step{Kind: Click, Target: Target{Name: "Add to cart"}}},
		{"click by role and name, role lower-cased", `[{"click":{"role":"Button","name":"Add"}}]`, Step{Kind: Click, Target: Target{Role: "button", Name: "Add"}}},
		{"click with nth", `[{"click":{"role":"button","name":"Add","nth":2}}]`, Step{Kind: Click, Target: Target{Role: "button", Name: "Add", Nth: 2}}},
		{"type replaces by default", `[{"type":["Name","Juan"]}]`, Step{Kind: Type, Target: Target{Name: "Name"}, Text: "Juan"}},
		{"type with append and keys", `[{"type":[{"role":"textbox","name":"Name"},"x"],"append":true,"keys":true}]`, Step{Kind: Type, Target: Target{Role: "textbox", Name: "Name"}, Text: "x", Append: true, Keys: true}},
		{"select", `[{"select":["Guests","4"]}]`, Step{Kind: Select, Target: Target{Name: "Guests"}, Text: "4"}},
		{"press", `[{"press":"Enter"}]`, Step{Kind: Press, KeyName: "Enter", Key: enter}},
		{"wait for text", `[{"wait":"Booking confirmed"}]`, Step{Kind: Wait, Text: "Booking confirmed"}},
		{"wait for a role and name with a cap", `[{"wait":{"role":"button","name":"Ready"},"timeout":250}]`, Step{Kind: Wait, Target: Target{Role: "button", Name: "Ready"}, TimeoutMS: 250}},
		{"irreversible flag", `[{"click":"Pay","irreversible":true}]`, Step{Kind: Click, Target: Target{Name: "Pay"}, Irreversible: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.in)
			if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], tt.want) {
				t.Fatalf("Parse = %+v, %v\nwant %+v", got, err, tt.want)
			}
		})
	}
}

func TestParseReportsTheStepAndTheReason(t *testing.T) {
	tests := []struct {
		in, reason, mentions string
	}{
		{`[{"goto":"//evil.test/x"}]`, "invalid_url", "absolute"},
		{`[{"goto":"x/y"}]`, "invalid_url", "absolute"},
		{`[{"click":"a"},{"click":"b"},{"jump":1}]`, "unknown_step", "step 2"},
		{`[{"click":"a"},{"scroll":"down"}]`, "unsupported_step", "step 1"},
		{`[{"click":{"name":"a","nth":0}}]`, "bad_step", "nth"},
		{`[{"wait":{"name":"a"}}]`, "bad_step", "wait takes"},
		{`[{"click":"a","timeout":10}]`, "bad_step", "timeout"},
		{`[{"wait":"a","timeout":0}]`, "bad_step", "timeout"},
		{`[{"click":"a"}] []`, "bad_steps", "extra data"},
		{`[{"click":"  "}]`, "bad_step", "empty"},
		{`[{"press":"Ab"}]`, "unknown_key", "valid:"},
		{`[1]`, "bad_step", "JSON object"},
		{`[{"click":"a","irreversible":"yes"}]`, "bad_step", "irreversible"},
		{`[{"click":{"name":"a","who":1}}]`, "bad_step", "target"},
		{"[" + strings.Repeat(`{"press":"Tab"},`, MaxSteps) + `{"press":"Tab"}]`, "bad_steps", "limit"},
	}
	for _, tt := range tests {
		t.Run(tt.reason+" "+tt.mentions, func(t *testing.T) {
			_, err := Parse(tt.in)
			if err == nil || err.Reason != tt.reason || !strings.Contains(err.Message, tt.mentions) {
				t.Fatalf("Parse(%s) = %v, want %s mentioning %q", tt.in, err, tt.reason, tt.mentions)
			}
		})
	}
}

func TestLookupKey(t *testing.T) {
	for _, name := range []string{"Enter", "Tab", "Escape", "Backspace", "Delete", "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Home", "End", "PageUp", "PageDown", "Space", "a", "Z", "7", "ñ"} {
		if _, ok := LookupKey(name); !ok {
			t.Errorf("%q should be a key", name)
		}
	}
	for _, name := range []string{"", "enter", "Ctrl+A", "Hyper"} {
		if _, ok := LookupKey(name); ok {
			t.Errorf("%q should not be a key", name)
		}
	}
	if k := CharKey("a"); k.Code != "KeyA" || k.VK != 'A' || k.Text != "a" {
		t.Errorf("CharKey(a) = %+v", k)
	}
	if k := CharKey("7"); k.Code != "Digit7" || k.VK != '7' {
		t.Errorf("CharKey(7) = %+v", k)
	}
}
