package corpus

import "testing"

func TestBuildActionDefaults(t *testing.T) {
	tests := []struct {
		typ   string
		role  string
		match []string
		miss  []string
	}{
		{Login, "link", []string{"Sign in", "Log In", "Iniciar sesión", "Entrar", "登录", "Войти", "Se connecter", "ログイン"}, []string{"Sign up", "Docs"}},
		{Signup, "button", []string{"Sign up", "Create account", "Crear cuenta", "Cadastre-se", "注册", "Get started"}, []string{"Sign in"}},
		{Cart, "link", []string{"Cart", "Shopping cart (2)", "Carrito", "Carrinho", "Panier", "Warenkorb", "Корзина"}, []string{"Carta de vinos"}},
		{SearchInput, "searchbox", []string{"Search", "Buscar en el sitio", "Pesquisar", "Suche", "搜索", "What can we help you find? suggestions appear below"}, []string{"Email"}},
		{SearchSubmit, "button", []string{"Search", "Buscar", "Google Search", "百度一下"}, []string{"Search the web for anything"}},
		{LanguageOrRegion, "button", []string{"Language", "Idioma", "Select your country", "English", "Español"}, []string{"Careers"}},
		{CookieConsent, "button", []string{"Accept all", "Aceptar cookies", "I agree", "Aceitar", "Alle akzeptieren"}, []string{"Reject all", "Cookie settings"}},
	}
	for _, tt := range tests {
		t.Run(tt.typ, func(t *testing.T) {
			a, err := BuildAction(tt.typ, nil)
			if err != nil {
				t.Fatal(err)
			}
			m, err := NewMatcher(a)
			if err != nil {
				t.Fatal(err)
			}
			if !m.RoleOK(tt.role) {
				t.Fatalf("%s must accept role %s, has %v", tt.typ, tt.role, a.Roles)
			}
			for _, n := range tt.match {
				if !m.MatchName(n) {
					t.Errorf("%q should match %s", n, tt.typ)
				}
			}
			for _, n := range tt.miss {
				if m.MatchName(n) {
					t.Errorf("%q should not match %s", n, tt.typ)
				}
			}
		})
	}
}

func TestBuildActionOverride(t *testing.T) {
	a, err := BuildAction(PrimaryCTA, &Override{Regex: "^(book|reservar)$", Roles: []string{"button"}})
	if err != nil {
		t.Fatal(err)
	}
	if a.NameRegex != "^(book|reservar)$" || len(a.Roles) != 1 || a.Roles[0] != "button" {
		t.Fatalf("%+v", a)
	}
	// An override keeps the default roles when it only sets the regex.
	a, _ = BuildAction(PrimaryCTA, &Override{Regex: "buy"})
	if len(a.Roles) != 2 {
		t.Fatalf("%+v", a)
	}
}

func TestBuildActionErrors(t *testing.T) {
	if _, err := BuildAction(PrimaryCTA, nil); err == nil {
		t.Fatal("primary_cta without an override must fail: it is site specific")
	}
	if _, err := BuildAction(MainNav, nil); err == nil {
		t.Fatal("main_nav is built from the AX tree, not from the vocabulary")
	}
	if _, err := BuildAction("nope", nil); err == nil {
		t.Fatal("unknown type must fail")
	}
	if _, err := BuildAction(Login, &Override{Regex: "("}); err == nil {
		t.Fatal("invalid regex must fail")
	}
}
