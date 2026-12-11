package corpus

import "testing"

func TestMatcherMatch(t *testing.T) {
	tests := []struct {
		name   string
		action Action
		entry  Entry
		want   bool
	}{
		{"role and name match", Action{Type: Login, Roles: []string{"link", "button"}, NameRegex: "sign ?in"}, Entry{"link", "Sign in"}, true},
		{"case insensitive", Action{Type: Login, Roles: []string{"link"}, NameRegex: "sign in"}, Entry{"link", "SIGN IN"}, true},
		{"wrong role", Action{Type: Login, Roles: []string{"button"}, NameRegex: "sign in"}, Entry{"link", "Sign in"}, false},
		{"wrong name", Action{Type: Login, Roles: []string{"link"}, NameRegex: "sign in"}, Entry{"link", "Sign up"}, false},
		{"empty roles accept any role", Action{Type: Login, NameRegex: "sign in"}, Entry{"heading", "Sign in"}, true},
		{"unicode folding", Action{Type: Login, Roles: []string{"link"}, NameRegex: "iniciar sesión"}, Entry{"link", "INICIAR SESIÓN"}, true},
		{"cjk", Action{Type: Login, Roles: []string{"link"}, NameRegex: "登录"}, Entry{"link", "登录"}, true},
		{"whitespace collapsed", Action{Type: Login, Roles: []string{"link"}, NameRegex: "^sign in$"}, Entry{"link", "  Sign \n  in "}, true},
		{"anchored regex rejects substring", Action{Type: Login, Roles: []string{"link"}, NameRegex: "^sign in$"}, Entry{"link", "Sign in with Google"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := NewMatcher(tt.action)
			if err != nil {
				t.Fatal(err)
			}
			if got := m.Match(tt.entry); got != tt.want {
				t.Fatalf("Match(%+v) = %v, want %v", tt.entry, got, tt.want)
			}
		})
	}
}

func TestNewMatcherRejectsBadRegex(t *testing.T) {
	if _, err := NewMatcher(Action{Type: Login, NameRegex: "("}); err == nil {
		t.Fatal("expected error for invalid regex")
	}
}

func TestActionNeed(t *testing.T) {
	if got := (Action{}).Need(); got != 1 {
		t.Fatalf("default Need = %d, want 1", got)
	}
	if got := (Action{MinCount: 3}).Need(); got != 3 {
		t.Fatalf("Need = %d, want 3", got)
	}
}
