package daemon_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// wallRoutes serves the pages a site puts between the agent and its content.
// Nothing here names a real site: a wall is recognised by its signals alone.
func wallRoutes(mux *http.ServeMux) {
	html := func(path, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, "<!doctype html><html><body>%s", body)
		})
	}
	status := func(path string, code int) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(code)
			fmt.Fprint(w, "<!doctype html><h1>Nothing for you here</h1><p>Come back later.</p>")
		})
	}
	redirect := func(path, to string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, to, http.StatusFound) })
	}
	long := strings.Repeat("A long article about gardens, soil and the weather. ", 20)

	// A listing that bounces to an account verification page.
	redirect("/shop/item", "/gz/account-verification?go=item")
	html("/gz/account-verification", `<h1>Verify your identity</h1><form><input aria-label="Code" autocomplete="one-time-code"><button>Verify</button></form>`)
	// A protected page that bounces to a sign-in page.
	redirect("/account", "/sign-in?next=/account")
	html("/sign-in", `<h1>Welcome back</h1><form><input type="password" aria-label="Password"><button>Sign in</button></form>`)
	// Wall words are not in the path, only the form shows it.
	redirect("/orders", "/step/two")
	html("/step/two", `<h1>One more step</h1><form><input aria-label="Code" autocomplete="one-time-code"><button>Continue</button></form>`)
	// Status walls.
	status("/p/403", http.StatusForbidden)
	status("/p/429", http.StatusTooManyRequests)
	// A captcha widget in front of a form, and a challenge interstitial.
	html("/p/captcha", `<h1>Search</h1><form><div class="cf-turnstile" data-sitekey="x"></div><button>Continue</button></form>`)
	html("/p/interstitial", `<title>Just a moment...</title><p>Checking your browser before accessing the site.</p>`)
	html("/p/denied", `<title>Access denied</title><p>You do not have permission to view this page.</p>`)

	// Pages that look like walls and are not.
	html("/login", `<h1>Sign in</h1><form><input type="password" aria-label="Password"><button>Log in</button></form>`)
	html("/blog/captcha-tips", `<h1>Captcha tips</h1><p>`+long+`</p>`)
	html("/p/login-form", `<h1>Pricing</h1><p>`+long+`</p><form><input type="password" aria-label="Password"><button>Join</button></form>`)
	html("/p/widget-article", `<h1>Contact</h1><p>`+long+`</p><div class="cf-turnstile"></div><button>Send</button>`)
	// The agent asked for a sign-in page and the site moved it along its own steps.
	redirect("/login/start", "/login/step-two")
	html("/login/step-two", `<h1>Sign in</h1><form><input type="password" aria-label="Password"><button>Next</button></form>`)
	redirect("/old-home", "/new-home")
	html("/new-home", `<h1>Home</h1><button>Shop</button>`)
}

const wallHow = " instead of the page you asked for (the final URL is in url). tokk does not bypass walls: do not retry this URL. " +
	"Ask the owner to solve it with `tokk handoff -s SESSION`, or use another source."

var wallMessage = map[string]string{
	"captcha":      "the site answered with a captcha or bot challenge" + wallHow,
	"login":        "the site answered with a login page" + wallHow,
	"verification": "the site answered with an identity verification page" + wallHow,
	"blocked":      "the site answered with a block (HTTP 403 or 429, or an access denied page)" + wallHow,
}

func wallJSON(kind, url string) string {
	return fmt.Sprintf(`{"v":1,"status":"failed","reason":"wall","kind":%q,"message":%q,"url":%q}`+"\n", kind, wallMessage[kind], url)
}

var wallCases = []struct{ name, path, kind, final string }{
	{"redirect to a verification page", "/shop/item", "verification", "/gz/account-verification?go=item"},
	{"redirect to a sign in page", "/account", "login", "/sign-in?next=/account"},
	{"redirect to a code form", "/orders", "verification", "/step/two"},
	{"403", "/p/403", "blocked", "/p/403"},
	{"429", "/p/429", "blocked", "/p/429"},
	{"captcha widget in front of a form", "/p/captcha", "captcha", "/p/captcha"},
	{"challenge interstitial", "/p/interstitial", "captcha", "/p/interstitial"},
	{"access denied page", "/p/denied", "blocked", "/p/denied"},
}

func TestReadOnAWallIsNotOKAndNamesTheKindAndTheFinalURL(t *testing.T) {
	for _, tt := range wallCases {
		t.Run(tt.name, func(t *testing.T) {
			exit, stdout, stderr := readOutline(t, site.URL+tt.path)
			if want := wallJSON(tt.kind, site.URL+tt.final); exit != 1 || stdout != want {
				t.Fatalf("exit=%d\n stdout=%s\nwant   =%s", exit, stdout, want)
			}
			if want := "tokk: failed: " + wallMessage[tt.kind] + "\n"; stderr != want {
				t.Fatalf("stderr = %q, want %q", stderr, want)
			}
		})
	}
}

func TestActGotoOnAWallFailsTheStepWithTheKind(t *testing.T) {
	for _, tt := range wallCases {
		t.Run(tt.name, func(t *testing.T) {
			id := openSession(t)
			exit, stdout := act(t, id, "["+gotoStep(tt.path)+"]")
			r := result(t, stdout)
			if exit != 1 || r.Status != "failed" || r.Reason != "wall" || r.Kind != tt.kind || r.Message != wallMessage[tt.kind] {
				t.Fatalf("exit=%d want failed/wall/%s: %s", exit, tt.kind, stdout)
			}
			if len(r.Steps) != 1 || r.Steps[0].Reason != "wall" || r.State == nil || r.State.URL != site.URL+tt.final {
				t.Fatalf("steps=%+v state=%+v", r.Steps, r.State)
			}
		})
	}
}

func TestReadOnASessionURLOnAWallFailsWithTheKind(t *testing.T) {
	id := openSession(t)
	exit, stdout, _ := tokk(t, "read", "--session", id, site.URL+"/account")
	r := result(t, stdout)
	if exit != 1 || r.Reason != "wall" || r.Kind != "login" || r.URL != site.URL+"/sign-in?next=/account" || r.Session != id {
		t.Fatalf("exit=%d %s", exit, stdout)
	}
}

func TestPagesThatOnlyLookLikeWallsStayOK(t *testing.T) {
	for _, path := range []string{"/login", "/blog/captcha-tips", "/p/login-form", "/p/widget-article", "/login/start", "/old-home"} {
		t.Run(path, func(t *testing.T) {
			exit, stdout, stderr := readOutline(t, site.URL+path)
			if exit != 0 || !strings.HasPrefix(stdout, `{"v":1,"status":"ok"`) || stderr != "" {
				t.Fatalf("exit=%d stdout=%s stderr=%q", exit, stdout, stderr)
			}
		})
	}
}
