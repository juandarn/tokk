// Package corpus is the pure logic of the tokk eval corpus: types, matching,
// page accounting, aggregation, rendering. No browser or network access.
package corpus

// Action vocabulary. Every action in actions.json uses one of these types.
const (
	SearchInput      = "search_input"
	SearchSubmit     = "search_submit"
	Login            = "login"
	Signup           = "signup"
	Cart             = "cart"
	MainNav          = "main_nav"
	PrimaryCTA       = "primary_cta"
	LanguageOrRegion = "language_or_region"
	CookieConsent    = "cookie_consent"
)

// ActionTypes lists the vocabulary in its canonical (reporting) order.
var ActionTypes = []string{
	SearchInput, SearchSubmit, Login, Signup, Cart, MainNav, PrimaryCTA, LanguageOrRegion, CookieConsent,
}

// Site is one entry of sites.json.
type Site struct {
	ID         string `json:"id"`
	Rank       int    `json:"rank"`
	RankSource string `json:"rank_source"`
	RankDomain string `json:"rank_domain,omitempty"` // registrable domain the rank belongs to, when it differs from the URL host
	URL        string `json:"url"`
	Category   string `json:"category"`
	Lang       string `json:"lang"`
	Group      string `json:"group"` // "global" or "latam"
}

// Excluded records a candidate that was not kept, and why.
type Excluded struct {
	ID     string `json:"id"`
	Rank   int    `json:"rank"`
	URL    string `json:"url"`
	Reason string `json:"reason"`
}

// SitesFile is test/corpus/sites.json.
type SitesFile struct {
	Source   SitesSource `json:"source"`
	Sites    []Site      `json:"sites"`
	Excluded []Excluded  `json:"excluded,omitempty"`
}

// SitesSource documents where the ranks come from.
type SitesSource struct {
	TrancoListID string `json:"tranco_list_id"`
	TrancoDate   string `json:"tranco_date"`
	TrancoURL    string `json:"tranco_url"`
	Selection    string `json:"selection"`
	LatamNote    string `json:"latam_note"`
}

// Action is one expected key action on a site. It is derived from Chrome's
// accessibility tree, never from tokk.
type Action struct {
	Type      string   `json:"type"`
	Roles     []string `json:"roles"`
	NameRegex string   `json:"name_regex"`
	MinCount  int      `json:"min_count,omitempty"`
	// AXMissing marks an action that is visible and clickable on the page but
	// that the accessibility tree does not expose with an expected role.
	AXMissing bool   `json:"ax_missing,omitempty"`
	AXExample string `json:"ax_example,omitempty"`
}

// Need is how many distinct matching entries satisfy the action.
func (a Action) Need() int {
	if a.MinCount > 1 {
		return a.MinCount
	}
	return 1
}

// SiteActions is the ground truth of one site.
type SiteActions struct {
	ID         string   `json:"id"`
	Screenshot string   `json:"screenshot"`
	FinalURL   string   `json:"final_url,omitempty"`
	Title      string   `json:"title,omitempty"`
	Actions    []Action `json:"actions"`
}

// ActionsFile is test/corpus/actions.json.
type ActionsFile struct {
	GeneratedAt string        `json:"generated_at"`
	Chrome      string        `json:"chrome"`
	Method      string        `json:"method"`
	Sites       []SiteActions `json:"sites"`
}

// Entry is one tokk outline entry.
type Entry struct {
	Role string
	Name string
}
