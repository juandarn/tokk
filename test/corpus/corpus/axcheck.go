package corpus

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// AXNode is a node of Chrome's accessibility tree (Accessibility.getFullAXTree).
type AXNode struct {
	ID       string `json:"id"`
	ParentID string `json:"parent,omitempty"`
	Role     string `json:"role"`
	Name     string `json:"name,omitempty"`
	Ignored  bool   `json:"ignored,omitempty"`
}

// AXStatus says how Chrome's accessibility tree exposes an expected action.
type AXStatus string

const (
	AXFound         AXStatus = "ax_ok"      // exposed with an expected role and name
	AXMissingStatus AXStatus = "ax_missing" // visible and clickable, but not exposed with an expected role
	AXAbsent        AXStatus = "absent"     // not on the page at all
)

const maxMissingNameLen = 60

// ClassifyAction checks one action against the AX tree. clickable is called
// lazily, only for wrong-role nodes whose name matches, to decide whether the
// text is a real control (cursor/handler based) rather than prose.
func ClassifyAction(nodes []AXNode, a Action, clickable func(AXNode) bool) (AXStatus, string, error) {
	m, err := NewMatcher(a)
	if err != nil {
		return AXAbsent, "", err
	}
	seen := map[string]bool{}
	var first string
	for _, n := range nodes {
		if n.Ignored || n.Name == "" || !m.RoleOK(n.Role) || !m.MatchName(n.Name) {
			continue
		}
		key := strings.ToLower(normalize(n.Name))
		if seen[key] {
			continue
		}
		seen[key] = true
		if first == "" {
			first = label(n.Role, n.Name)
		}
	}
	if len(seen) >= a.Need() {
		return AXFound, first, nil
	}
	if a.Need() > 1 {
		return AXAbsent, "", nil
	}
	byID := index(nodes)
	for _, n := range nodes {
		if n.Ignored || n.Name == "" || m.RoleOK(n.Role) || utf8.RuneCountInString(n.Name) > maxMissingNameLen {
			continue
		}
		if exposedOrHeadline(n, byID) {
			continue
		}
		if m.MatchName(n.Name) && clickable(n) {
			return AXMissingStatus, label(n.Role, n.Name), nil
		}
	}
	return AXAbsent, "", nil
}

func index(nodes []AXNode) map[string]AXNode {
	byID := make(map[string]AXNode, len(nodes))
	for _, n := range nodes {
		byID[n.ID] = n
	}
	return byID
}

// exposedOrHeadline reports whether n is, or sits inside, a control the AX tree
// already exposes (so nothing is missing) or a heading (prose, not an action).
func exposedOrHeadline(n AXNode, byID map[string]AXNode) bool {
	for i := 0; i < 64; i++ {
		if interactiveRoles[n.Role] || n.Role == "heading" || n.Role == "menuitemcheckbox" || n.Role == "menuitemradio" || n.Role == "treeitem" {
			return true
		}
		p, ok := byID[n.ParentID]
		if !ok {
			return false
		}
		n = p
	}
	return false
}

const maxNavNameLen = 40

// NavLinkNames returns up to limit distinct short link names found under a
// navigation or banner landmark, in tree order.
func NavLinkNames(nodes []AXNode, limit int) []string {
	byID := index(nodes)
	inNav := func(n AXNode) bool {
		for i := 0; i < 64 && n.ParentID != ""; i++ {
			p, ok := byID[n.ParentID]
			if !ok {
				return false
			}
			if p.Role == "navigation" || p.Role == "banner" {
				return true
			}
			n = p
		}
		return false
	}
	var out []string
	seen := map[string]bool{}
	for _, n := range nodes {
		if len(out) >= limit {
			break
		}
		name := normalize(n.Name)
		if n.Ignored || n.Role != "link" || name == "" || utf8.RuneCountInString(name) > maxNavNameLen {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] || !inNav(n) {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	return out
}

// NavAction builds the main_nav action from the link names found in the AX tree.
func NavAction(names []string) Action {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = regexp.QuoteMeta(n)
	}
	return Action{Type: MainNav, Roles: []string{"link"}, NameRegex: "^(" + strings.Join(q, "|") + ")$", MinCount: 3}
}
