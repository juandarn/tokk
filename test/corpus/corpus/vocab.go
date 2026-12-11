package corpus

import (
	"fmt"
	"regexp"
)

// Override replaces the default roles and/or name regex of an action type for
// one site (used for site-specific wording and for primary_cta).
type Override struct {
	Roles []string `json:"roles,omitempty"`
	Regex string   `json:"regex,omitempty"`
}

// SiteSpec lists which vocabulary actions to check on a site.
type SiteSpec struct {
	ID        string              `json:"id"`
	Types     []string            `json:"types"`
	Overrides map[string]Override `json:"overrides,omitempty"`
}

var linkOrButton = []string{"link", "button"}

// Default name regexes are multilingual unions (English, Spanish, Portuguese,
// French, German, Russian, Chinese, Japanese) matched case-insensitively.
var defaults = map[string]Action{
	SearchInput: {
		Roles:     []string{"searchbox", "textbox", "combobox"},
		NameRegex: `search|buscar|busca|pesquis|recherch|suche|поиск|найти|搜索|搜|検索|looking for|buscador|help you find|what are you|what do you|query|keyword|qu[eé] (est[aá]s )?busc|encontrar|procura`,
	},
	SearchSubmit: {
		Roles:     linkOrButton,
		NameRegex: `^(search|go|find|buscar|pesquisar|busca|rechercher|suchen|найти|поиск|搜索|百度一下|検索)$|google search|search button|submit search`,
	},
	Login: {
		Roles:     linkOrButton,
		NameRegex: `log ?in|sign ?in|iniciar sesi|inicia sesi|ingresar|ingresa|acceder|entrar|connexion|se connecter|anmelden|einloggen|войти|登录|登入|ログイン|my account|mi cuenta|minha conta|tu cuenta|mon compte`,
	},
	Signup: {
		Roles:     linkOrButton,
		NameRegex: `sign ?up|register|create (an |your |a )?(free )?account|join|get started|regist|crear (una )?cuenta|crea tu cuenta|cadastr|criar (uma )?conta|inscri|registrieren|注册|зарегистр|регистрац|新規登録`,
	},
	Cart: {
		Roles:     linkOrButton,
		NameRegex: `cart([^a-z]|$)|basket|\bbag\b|carrito|cesta|sacola|carrinho|bolsa|panier|warenkorb|корзин|购物车|カート|trolley`,
	},
	LanguageOrRegion: {
		Roles:     []string{"button", "link", "combobox", "menuitem"},
		NameRegex: `language|idioma|region|regi[oó]n|country|pa[ií]s|locale|ship to|deliver to|english|espa[nñ]ol|portugu[eê]s|deutsch|fran[cç]ais|语言|言語|язык`,
	},
	CookieConsent: {
		Roles:     linkOrButton,
		NameRegex: `accept|agree|allow all|allow cookies|got it|aceptar|aceitar|accepter|akzeptieren|zustimmen|同意|принять|согласен|permitir`,
	},
	PrimaryCTA: {Roles: linkOrButton},
}

// BuildAction returns the action for typ, with ov applied. primary_cta needs
// an override because it is site specific; main_nav is derived from the AX
// tree (see NavAction) and cannot be built from the vocabulary.
func BuildAction(typ string, ov *Override) (Action, error) {
	if typ == MainNav {
		return Action{}, fmt.Errorf("%s is built from the AX tree, not from the vocabulary", typ)
	}
	a, ok := defaults[typ]
	if !ok {
		return Action{}, fmt.Errorf("unknown action type %q", typ)
	}
	a.Type = typ
	a.Roles = append([]string(nil), a.Roles...)
	if ov != nil {
		if ov.Regex != "" {
			a.NameRegex = ov.Regex
		}
		if len(ov.Roles) > 0 {
			a.Roles = append([]string(nil), ov.Roles...)
		}
	}
	if a.NameRegex == "" {
		return Action{}, fmt.Errorf("%s needs a site-specific regex override", typ)
	}
	if _, err := regexp.Compile("(?i)" + a.NameRegex); err != nil {
		return Action{}, fmt.Errorf("%s: invalid regex %q: %w", typ, a.NameRegex, err)
	}
	return a, nil
}
