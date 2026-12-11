package corpus

import "strings"

// Page is one page of a tokk outline response.
type Page struct {
	Index     int // 1-based
	Pages     int // total pages; 0 when the outline fits one page
	Tokens    int
	Unnamed   int // document-wide count reported by tokk
	LatencyMS int64
	Entries   []Entry
}

// ActionResult is the outcome of one expected action.
type ActionResult struct {
	Type         string `json:"type"`
	Found        bool   `json:"found"`
	Page         int    `json:"page,omitempty"`
	TokensToFind int    `json:"tokens_to_find,omitempty"`
	Matched      string `json:"matched,omitempty"`
	Count        int    `json:"count"`
	Need         int    `json:"need"`
	AXMissing    bool   `json:"ax_missing,omitempty"`
}

var interactiveRoles = map[string]bool{
	"button": true, "link": true, "textbox": true, "searchbox": true, "checkbox": true,
	"radio": true, "combobox": true, "listbox": true, "slider": true, "spinbutton": true,
	"switch": true, "tab": true, "menuitem": true, "option": true,
}

type trackedAction struct {
	action  Action
	m       *Matcher
	seen    map[string]bool
	labels  []string
	result  ActionResult
	settled bool
}

// Tracker accounts for pages as they are read: cumulative tokens, when each
// action is first satisfied, and interactive-element counts.
type Tracker struct {
	items       []*trackedAction
	tokens      int
	unnamed     int
	named       int
	unsatisfied int
}

// NewTracker prepares one matcher per action.
func NewTracker(actions []Action) (*Tracker, error) {
	t := &Tracker{}
	for _, a := range actions {
		m, err := NewMatcher(a)
		if err != nil {
			return nil, err
		}
		t.items = append(t.items, &trackedAction{
			action: a, m: m, seen: map[string]bool{},
			result: ActionResult{Type: a.Type, Need: a.Need(), AXMissing: a.AXMissing},
		})
	}
	t.unsatisfied = len(t.items)
	return t, nil
}

// Add accounts for the next page and reports whether every action is found.
func (t *Tracker) Add(p Page) bool {
	t.tokens += p.Tokens
	t.unnamed = p.Unnamed
	for _, e := range p.Entries {
		if interactiveRoles[e.Role] && strings.TrimSpace(e.Name) != "" {
			t.named++
		}
	}
	for _, it := range t.items {
		if it.settled {
			continue
		}
		for _, e := range p.Entries {
			if !it.m.Match(e) {
				continue
			}
			key := strings.ToLower(normalize(e.Name))
			if it.seen[key] {
				continue
			}
			it.seen[key] = true
			it.labels = append(it.labels, label(e.Role, e.Name))
			it.result.Count++
			if it.result.Count >= it.result.Need {
				it.settled = true
				it.result.Found = true
				it.result.Page = p.Index
				it.result.TokensToFind = t.tokens
				it.result.Matched = strings.Join(it.labels, "; ")
				t.unsatisfied--
				break
			}
		}
	}
	return t.unsatisfied == 0
}

// Results returns one result per action, in input order.
func (t *Tracker) Results() []ActionResult {
	out := make([]ActionResult, len(t.items))
	for i, it := range t.items {
		out[i] = it.result
	}
	return out
}

// TotalTokens is the sum of tokens over all pages added.
func (t *Tracker) TotalTokens() int { return t.tokens }

// Unnamed is tokk's document-wide count of dropped nameless interactive elements.
func (t *Tracker) Unnamed() int { return t.unnamed }

// NamedInteractive counts named interactive entries over the pages added.
func (t *Tracker) NamedInteractive() int { return t.named }
