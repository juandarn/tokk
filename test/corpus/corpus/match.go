package corpus

import (
	"fmt"
	"regexp"
	"strings"
)

// Matcher tests entries (or bare names) against one Action.
type Matcher struct {
	re    *regexp.Regexp
	roles map[string]bool
}

// NewMatcher compiles the action's name regex case-insensitively.
func NewMatcher(a Action) (*Matcher, error) {
	re, err := regexp.Compile("(?i)" + a.NameRegex)
	if err != nil {
		return nil, fmt.Errorf("action %s: name_regex %q: %w", a.Type, a.NameRegex, err)
	}
	m := &Matcher{re: re, roles: map[string]bool{}}
	for _, r := range a.Roles {
		m.roles[r] = true
	}
	return m, nil
}

// normalize collapses whitespace runs.
func normalize(s string) string { return strings.Join(strings.Fields(s), " ") }

// RoleOK reports whether role is one the action accepts (no roles = any).
func (m *Matcher) RoleOK(role string) bool { return len(m.roles) == 0 || m.roles[role] }

// MatchName tests the name only.
func (m *Matcher) MatchName(name string) bool { return m.re.MatchString(normalize(name)) }

// Match tests role and name.
func (m *Matcher) Match(e Entry) bool { return m.RoleOK(e.Role) && m.MatchName(e.Name) }

// label renders an entry as "role: name".
func label(role, name string) string { return role + ": " + normalize(name) }
