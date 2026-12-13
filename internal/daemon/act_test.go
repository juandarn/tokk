package daemon_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/juandarn/tokk/internal/protocol"
)

const formOutline = `[{"role":"main"},{"role":"heading","name":"Booking","level":1},{"role":"textbox","name":"Name"},` +
	`{"role":"combobox","name":"Guests"},{"role":"checkbox","name":"Subscribe"},{"role":"textbox","name":"Password"},` +
	`{"role":"button","name":"Save draft"},{"role":"heading","name":"Name: none","level":2},` +
	`{"role":"heading","name":"Guests: none","level":2},{"role":"button","name":"Reserve table"},` +
	`{"role":"textbox","name":"Note"},{"role":"button","name":"Delete account"},{"role":"search"},` +
	`{"role":"searchbox","name":"Search site"},{"role":"button","name":"Send"}]`

func result(t *testing.T, stdout string) protocol.Response {
	t.Helper()
	var r protocol.Response
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		t.Fatalf("stdout is not one response JSON: %q", stdout)
	}
	return r
}

func TestActGotoReturnsTheOutlineOfTheNewPage(t *testing.T) {
	id := openSession(t)
	exit, stdout := act(t, id, "["+gotoStep("/form.html")+"]")
	want := fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"change":"outline","steps":%s,"notes":[],"truncated":false,"page":{"url":%q,"outline":%s}}`,
		id, okSteps("goto"), site.URL+"/form.html", formOutline)
	wantAct(t, exit, stdout, 0, want)
}

func TestActTypeSelectAndClickReturnTheExactDiff(t *testing.T) {
	id := enter(t, "/form.html")
	exit, stdout := act(t, id, `[{"type":["Name","Juan"]},{"select":["Guests","4"]},{"click":"Subscribe"},{"click":"Save draft"}]`)
	want := diffOK(id, okSteps("type", "select", "click", "click"), site.URL+"/form.html", `[`+
		`{"op":"~","role":"textbox","name":"Name","state":"value=Juan"},`+
		`{"op":"~","role":"combobox","name":"Guests","state":"value=4"},`+
		`{"op":"~","role":"checkbox","name":"Subscribe","state":"checked"},`+
		`{"op":"~","role":"button","name":"Saved","state":"disabled","was":"Save draft"},`+
		`{"op":"~","role":"heading","name":"Name: Juan trusted","was":"Name: none"},`+
		`{"op":"~","role":"heading","name":"Guests: 4 synthetic","was":"Guests: none"},`+
		`{"op":"+","role":"status","name":"Draft saved"}]`)
	wantAct(t, exit, stdout, 0, want)
}

func TestTheDiffBaseIsTheEndOfThePreviousAct(t *testing.T) {
	id := enter(t, "/form.html")
	act(t, id, `[{"click":"Subscribe"}]`)
	exit, stdout := act(t, id, `[{"click":"Subscribe"}]`)
	want := diffOK(id, okSteps("click"), site.URL+"/form.html", `[{"op":"~","role":"checkbox","name":"Subscribe","state":"unchecked"}]`)
	wantAct(t, exit, stdout, 0, want)
}

func TestActThatChangesNothingReturnsAnEmptyDiff(t *testing.T) {
	id := enter(t, "/form.html")
	exit, stdout := act(t, id, `[{"click":"Subscribe"},{"click":"Subscribe"}]`)
	wantAct(t, exit, stdout, 0, diffOK(id, okSteps("click", "click"), site.URL+"/form.html", `[]`))
}

func TestTypeReplacesByDefaultAppendsOnRequestAndEmptiesWithAnEmptyString(t *testing.T) {
	id := enter(t, "/form.html")
	url := site.URL + "/form.html"
	nameEntry := func(state string) string {
		return fmt.Sprintf(`{"op":"~","role":"textbox","name":"Name","state":%q}`, state)
	}
	echo := func(was, now string) string {
		return fmt.Sprintf(`{"op":"~","role":"heading","name":%q,"was":%q}`, now, was)
	}
	steps := []struct{ in, diff string }{
		{`[{"type":["Name","Juan"]}]`, nameEntry("value=Juan") + "," + echo("Name: none", "Name: Juan trusted")},
		{`[{"type":["Name","Rios"],"append":true}]`, nameEntry("value=JuanRios") + "," + echo("Name: Juan trusted", "Name: JuanRios trusted")},
		{`[{"type":["Name","Ana"]}]`, nameEntry("value=Ana") + "," + echo("Name: JuanRios trusted", "Name: Ana trusted")},
		{`[{"type":["Name",""]}]`, nameEntry("value=") + "," + echo("Name: Ana trusted", "Name: trusted")},
	}
	for _, s := range steps {
		exit, stdout := act(t, id, s.in)
		wantAct(t, exit, stdout, 0, diffOK(id, okSteps("type"), url, "["+s.diff+"]"))
	}
}

func TestTypeWithKeysSendsOneKeyEventPerCharacter(t *testing.T) {
	url := site.URL + "/keys.html"
	id := enter(t, "/keys.html")
	exit, stdout := act(t, id, `[{"type":["Code","abcd"],"keys":true}]`)
	wantAct(t, exit, stdout, 0, diffOK(id, okSteps("type"), url, `[`+
		`{"op":"~","role":"textbox","name":"Code","state":"value=abcd"},`+
		`{"op":"~","role":"heading","name":"keydowns: 4","was":"keydowns: 0"}]`))

	id = enter(t, "/keys.html")
	exit, stdout = act(t, id, `[{"type":["Code","abcd"]}]`)
	wantAct(t, exit, stdout, 0, diffOK(id, okSteps("type"), url, `[{"op":"~","role":"textbox","name":"Code","state":"value=abcd"}]`))
}

func TestSecretsInFieldsAreMaskedInTheDiff(t *testing.T) {
	id := enter(t, "/form.html")
	exit, stdout := act(t, id, `[{"type":["Password","hunter2"]}]`)
	wantAct(t, exit, stdout, 0, diffOK(id, okSteps("type"), site.URL+"/form.html", `[{"op":"~","role":"textbox","name":"Password","state":"value=••••"}]`))
	if strings.Contains(stdout, "hunter2") {
		t.Fatal("the typed password leaked into the output")
	}
}

func TestPressEnterInASearchFormNavigatesAndReturnsTheOutline(t *testing.T) {
	id := enter(t, "/form.html")
	exit, stdout := act(t, id, `[{"type":["Search site","Barranquilla"]},{"press":"Enter"}]`)
	want := fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"change":"outline","steps":%s,"notes":[],"truncated":false,"page":{"url":%q,"outline":[{"role":"heading","name":"Results for Barranquilla","level":1}]}}`,
		id, okSteps("type", "press"), site.URL+"/search?q=Barranquilla")
	wantAct(t, exit, stdout, 0, want)
}

func TestClickingALinkReturnsTheOutlineOfTheNextPage(t *testing.T) {
	id := enter(t, "/buttons.html")
	exit, stdout := act(t, id, `[{"click":{"role":"link","name":"Go to booking"}}]`)
	want := fmt.Sprintf(`{"v":1,"status":"ok","session":%q,"change":"outline","steps":%s,"notes":[],"truncated":false,"page":{"url":%q,"outline":%s}}`,
		id, okSteps("click"), site.URL+"/form.html", formOutline)
	wantAct(t, exit, stdout, 0, want)
}

func TestTargetNamesAreNormalisedAndRoleNarrowsTheMatch(t *testing.T) {
	id := enter(t, "/form.html")
	exit, stdout := act(t, id, `[{"click":"  subscribe "}]`)
	wantAct(t, exit, stdout, 0, diffOK(id, okSteps("click"), site.URL+"/form.html", `[{"op":"~","role":"checkbox","name":"Subscribe","state":"checked"}]`))

	exit, stdout = act(t, id, `[{"click":{"role":"button","name":"Subscribe"}}]`)
	r := result(t, stdout)
	if exit != 1 || r.Reason != "target_not_found" {
		t.Fatalf("a role that does not match must not find the element: exit=%d %s", exit, stdout)
	}
}

func TestAmbiguousTargetListsItsCandidatesAndNthPicksOne(t *testing.T) {
	id := enter(t, "/buttons.html")
	exit, stdout := act(t, id, `[{"click":"Add"}]`)
	msg := "more than one element matches; the candidates are in page.candidates"
	want := fmt.Sprintf(`{"v":1,"status":"ambiguous","reason":"ambiguous_target","message":%q,"session":%q,"change":"diff","steps":[{"i":0,"step":"click","status":"ambiguous","reason":"ambiguous_target","message":%q}],"notes":[],"truncated":false,`+
		`"page":{"url":%q,"diff":[],"candidates":[{"role":"button","name":"Add","nth":1},{"role":"button","name":"Add","nth":2}]}}`,
		msg, id, msg, site.URL+"/buttons.html")
	wantAct(t, exit, stdout, 4, want)

	exit, stdout = act(t, id, `[{"click":{"role":"button","name":"Add","nth":2}}]`)
	wantAct(t, exit, stdout, 0, diffOK(id, okSteps("click"), site.URL+"/buttons.html", `[{"op":"~","role":"button","name":"Added","was":"Add"}]`))
	_, stdout, _ = tokk(t, "read", "-s", id, "--mode", "outline")
	if !strings.Contains(stdout, `{"role":"button","name":"Add"},{"role":"heading","name":"Mains","level":2},{"role":"button","name":"Added"}`) {
		t.Fatalf("nth 2 must click the second button only: %s", stdout)
	}
}

func TestTargetNotFoundNamesTheClosestElements(t *testing.T) {
	id := enter(t, "/buttons.html")
	exit, stdout := act(t, id, `[{"click":"Ad"}]`)
	msg := "no element matches the target; the closest names are in page.closest"
	r := result(t, stdout)
	if exit != 1 || r.Reason != "target_not_found" || len(r.State.Closest) == 0 || r.State.Closest[0] != "Add" {
		t.Fatalf("exit=%d %s", exit, stdout)
	}
	if r.Message != msg {
		t.Fatalf("message = %q", r.Message)
	}
}

func TestStepFailuresCarryTheirReason(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		steps  string
		reason string
	}{
		{"disabled", "/buttons.html", `[{"click":"Locked"}]`, "disabled"},
		{"not visible", "/buttons.html", `[{"click":"Ghost"}]`, "not_visible"},
		{"not stable", "/buttons.html", `[{"click":"Mover"}]`, "not_stable"},
		{"stale target", "/buttons.html", `[{"click":"Vanish"}]`, "stale_target"},
		{"covered", "/overlay.html", `[{"click":"Behind"}]`, "covered"},
		{"type into a button", "/form.html", `[{"type":["Save draft","x"]}]`, "not_editable"},
		{"type into a checkbox", "/form.html", `[{"type":["Subscribe","x"]}]`, "not_editable"},
		{"select on a textbox", "/form.html", `[{"select":["Name","x"]}]`, "not_a_select"},
		{"select an unknown option", "/form.html", `[{"select":["Guests","9"]}]`, "option_not_found"},
		{"select a disabled option", "/form.html", `[{"select":["Guests","5"]}]`, "option_disabled"},
		{"wait times out", "/form.html", `[{"wait":"Never appears","timeout":200}]`, "wait_timeout"},
		{"wait for a role and name times out", "/form.html", `[{"wait":{"role":"button","name":"Never"},"timeout":200}]`, "wait_timeout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := enter(t, tt.path)
			exit, stdout := act(t, id, tt.steps)
			r := result(t, stdout)
			if exit != 1 || r.Status != "failed" || r.Reason != tt.reason || r.Message == "" {
				t.Fatalf("exit=%d, want failed/%s: %s", exit, tt.reason, stdout)
			}
			if len(r.Steps) != 1 || r.Steps[0].Status != "failed" || r.Steps[0].Reason != tt.reason || r.Steps[0].I != 0 {
				t.Fatalf("steps = %+v", r.Steps)
			}
		})
	}
}

func TestACoveredClickNamesTheElementOnTop(t *testing.T) {
	id := enter(t, "/overlay.html")
	_, stdout := act(t, id, `[{"click":"Behind"}]`)
	if r := result(t, stdout); r.State == nil || r.State.CoveredBy != "div#veil" {
		t.Fatalf("covered_by: %s", stdout)
	}
}

func TestNavigationFailuresInAGotoKeepTheirReasonAndTheBudgetEndsTheAct(t *testing.T) {
	tests := []struct {
		name, steps, reason string
		extra               []string
	}{
		{"http error", "[" + gotoStep("/status/404") + "]", "http_404", nil},
		{"dns", `[{"goto":"http://tokk-nx.invalid/"}]`, "dns", nil},
		{"connection refused", fmt.Sprintf(`[{"goto":%q}]`, closedPortURL(t)), "connection_refused", nil},
		{"budget", "[" + gotoStep("/hang") + "]", "timeout", []string{"--timeout", "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := openSession(t)
			drain(hangEntered)
			exit, stdout := act(t, id, tt.steps, tt.extra...)
			r := result(t, stdout)
			if exit != 1 || r.Status != "failed" || r.Reason != tt.reason {
				t.Fatalf("exit=%d want failed/%s: %s", exit, tt.reason, stdout)
			}
		})
	}
}

func TestAStepFailingAfterOthersRanIsPartialAndLaterStepsDoNotRun(t *testing.T) {
	id := enter(t, "/form.html")
	exit, stdout := act(t, id, `[{"click":"Subscribe"},{"click":"Nope"},{"click":"Save draft"}]`)
	r := result(t, stdout)
	if exit != 8 || r.Status != "partial" || r.Reason != "target_not_found" {
		t.Fatalf("exit=%d %s", exit, stdout)
	}
	if len(r.Steps) != 2 || r.Steps[0].Status != "ok" || r.Steps[1].Status != "failed" || r.Steps[1].I != 1 {
		t.Fatalf("steps = %+v", r.Steps)
	}
	// What did run is still reported, and what did not run left no trace.
	if len(r.State.Diff) != 1 || r.State.Diff[0].Name != "Subscribe" || r.State.Diff[0].State != "checked" {
		t.Fatalf("diff = %+v", r.State.Diff)
	}
}

func TestIrreversibleStepsAreDeniedAndNeverExecuted(t *testing.T) {
	crossOrigin := strings.Replace(site.URL, "127.0.0.1", "localhost", 1) + "/card.html"
	framed := snippetURL(fmt.Sprintf(`<iframe src=%q></iframe><button onclick="fetch('/order')">Continue</button>`, crossOrigin))
	named := func(name string) string {
		return snippetURL(fmt.Sprintf(`<button onclick="fetch('/order')">%s</button>`, name))
	}
	tests := []struct {
		name  string
		page  string
		steps string
		step  string
	}{
		{"submit of a form with a card field", "/card.html", `[{"click":"Continue"}]`, "click"},
		{"enter in a card field", "/card.html", `[{"type":["Card number","4111"]},{"press":"Enter"}]`, "press"},
		{"button named Buy now, no form", "/buy.html", `[{"click":"Buy now"}]`, "click"},
		{"button next to a cross-origin card frame", framed, `[{"click":"Continue"}]`, "click"},
		{"Spanish name pagar", named("Pagar ahora"), `[{"click":"Pagar ahora"}]`, "click"},
		{"Spanish name finalizar compra", named("Finalizar compra"), `[{"click":"Finalizar compra"}]`, "click"},
		{"name confirmar pago", named("Confirmar pago"), `[{"click":"Confirmar pago"}]`, "click"},
		{"name place order", named("Place order"), `[{"click":"Place order"}]`, "click"},
		{"explicit flag on a harmless click", named("Details"), `[{"click":"Details","irreversible":true}]`, "click"},
		{"explicit flag on a press", "/form.html", `[{"press":"Tab","irreversible":true}]`, "press"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := orderHits.Load()
			if !strings.HasPrefix(tt.page, "http") {
				tt.page = site.URL + tt.page
			}
			id := openSession(t)
			act(t, id, fmt.Sprintf(`[{"goto":%q}]`, tt.page))
			exit, stdout := act(t, id, tt.steps)
			r := result(t, stdout)
			if exit != 3 || r.Status != "denied" || r.Reason != "approval_not_implemented" || r.Message == "" {
				t.Fatalf("exit=%d, want denied/approval_not_implemented: %s", exit, stdout)
			}
			last := r.Steps[len(r.Steps)-1]
			if last.Status != "denied" || last.Step != tt.step || last.Reason != "approval_not_implemented" {
				t.Fatalf("last step = %+v", last)
			}
			if got := orderHits.Load(); got != before {
				t.Fatalf("the irreversible step reached the server (%d hits)", got-before)
			}
			// The page is unchanged by the denied step.
			_, out, _ := tokk(t, "read", "-s", id, "--mode", "outline")
			if tt.name == "explicit flag on a harmless click" && strings.Contains(out, "checked") {
				t.Fatalf("the denied click ran: %s", out)
			}
		})
	}
}

func TestOnlyPaymentsAreGated(t *testing.T) {
	// Approvals are for payments: a POST form that is not a payment executes.
	before := orderHits.Load()
	id := enter(t, "/form.html")
	exit, stdout := act(t, id, `[{"click":"Reserve table"}]`)
	r := result(t, stdout)
	if exit != 0 || r.Change != "outline" || r.State.URL != site.URL+"/order" || orderHits.Load() != before+1 {
		t.Fatalf("a non-payment POST form must run: exit=%d hits=%d %s", exit, orderHits.Load()-before, stdout)
	}
	// Enter in a non-payment POST form runs too.
	id = enter(t, "/form.html")
	exit, stdout = act(t, id, `[{"type":["Note","hello"]},{"press":"Enter"}]`)
	if exit != 0 || orderHits.Load() != before+2 {
		t.Fatalf("Enter in a non-payment POST form must run: exit=%d %s", exit, stdout)
	}
	// Destructive but not payment names are not gated unless the agent flags them.
	id = enter(t, "/form.html")
	if exit, stdout = act(t, id, `[{"click":"Delete account"}]`); exit != 0 {
		t.Fatalf("Delete account is not a payment: exit=%d %s", exit, stdout)
	}
	// A GET search form is safe.
	id = enter(t, "/form.html")
	exit, stdout = act(t, id, `[{"type":["Search site","tokk"]},{"click":"Send"}]`)
	r = result(t, stdout)
	if exit != 0 || r.Change != "outline" || r.State.URL != site.URL+"/search?q=tokk" {
		t.Fatalf("a GET search form is safe: exit=%d %s", exit, stdout)
	}
	// Names that merely contain a payment word as part of another word are safe.
	for _, name := range []string{"Save draft", "Payment history", "Prepay info", "Buyer guide", "Payroll"} {
		page := snippetURL(fmt.Sprintf(`<button onclick="fetch('/order')">%s</button>`, name))
		id = openSession(t)
		act(t, id, fmt.Sprintf(`[{"goto":%q}]`, page))
		if exit, stdout = act(t, id, fmt.Sprintf(`[{"click":%q}]`, name)); exit != 0 {
			t.Fatalf("%q must be allowed, exit=%d %s", name, exit, stdout)
		}
	}
}

func TestWaitSeesAnElementAppearAndTextThatIsNotInTheOutline(t *testing.T) {
	id := enter(t, "/slow.html")
	exit, stdout := act(t, id, `[{"click":"Start"},{"wait":{"role":"button","name":"Ready"}}]`)
	wantAct(t, exit, stdout, 0, diffOK(id, okSteps("click", "wait"), site.URL+"/slow.html", `[{"op":"+","role":"button","name":"Ready"}]`))

	page := snippetURL(`<button onclick="setTimeout(() => document.body.append('Booking confirmed'), 400)">Go</button>`)
	id = openSession(t)
	act(t, id, fmt.Sprintf(`[{"goto":%q}]`, page))
	exit, stdout = act(t, id, `[{"click":"Go"},{"wait":"Booking confirmed"}]`)
	wantAct(t, exit, stdout, 0, diffOK(id, okSteps("click", "wait"), page, `[]`))
}

func TestOutlinesAfterNavigationArePaged(t *testing.T) {
	id := openSession(t)
	links := site.URL + "/links?n=130"
	exit, stdout := act(t, id, fmt.Sprintf(`[{"goto":%q}]`, links))
	r := result(t, stdout)
	if exit != 0 || !r.Truncated || r.Pages != 3 || r.NextPage != 2 || len(r.State.Outline) != 60 || r.State.Outline[0].Name != "Link 1" {
		t.Fatalf("page 1: exit=%d truncated=%v pages=%d next=%d len=%d", exit, r.Truncated, r.Pages, r.NextPage, len(r.State.Outline))
	}
	_, stdout, _ = tokk(t, "read", "-s", id, "--mode", "outline", "--page", "3")
	var p3 protocol.Response
	if err := json.Unmarshal([]byte(stdout), &p3); err != nil || len(p3.Outline) != 10 || p3.Outline[0].Name != "Link 121" || p3.Truncated || p3.Page != 3 {
		t.Fatalf("page 3: %s", stdout)
	}
}

func TestADiffOverTheCapIsTruncatedAndTheRestIsReadable(t *testing.T) {
	page := snippetURL(`<button onclick="for (let i = 1; i <= 50; i++) { const b = document.createElement('button'); b.textContent = 'Item ' + i; document.body.appendChild(b); }">Expand</button>`)
	id := openSession(t)
	act(t, id, fmt.Sprintf(`[{"goto":%q}]`, page))
	exit, stdout := act(t, id, `[{"click":"Expand"}]`)
	r := result(t, stdout)
	if exit != 0 || !r.Truncated || r.Pages != 2 || r.NextPage != 2 || len(r.State.Diff) != 40 || r.State.Diff[0].Name != "Item 1" || r.State.Diff[39].Name != "Item 40" {
		t.Fatalf("page 1: exit=%d truncated=%v pages=%d next=%d len=%d", exit, r.Truncated, r.Pages, r.NextPage, len(r.State.Diff))
	}
	exit, stdout, _ = tokk(t, "read", "-s", id, "--mode", "diff", "--page", "2")
	r = result(t, stdout)
	if exit != 0 || r.Truncated || r.Pages != 2 || len(r.State.Diff) != 10 || r.State.Diff[0].Name != "Item 41" || r.State.Diff[9].Name != "Item 50" {
		t.Fatalf("page 2: exit=%d %s", exit, stdout)
	}
	exit, stdout, _ = tokk(t, "read", "-s", id, "--mode", "diff", "--page", "3")
	if r = result(t, stdout); exit != 2 || r.Reason != "bad_page" {
		t.Fatalf("page 3 is out of range: exit=%d %s", exit, stdout)
	}
}

func TestInvalidStepsAreRejectedBeforeAnythingRuns(t *testing.T) {
	tests := []struct {
		name   string
		steps  string
		reason string
	}{
		{"not json", `not json`, "bad_steps"},
		{"an object instead of an array", `{"click":"x"}`, "bad_steps"},
		{"empty list", `[]`, "empty_steps"},
		{"unknown step", `[{"jump":"x"}]`, "unknown_step"},
		{"step in the design but not built yet", `[{"scroll":"down"}]`, "unsupported_step"},
		{"target of the wrong type", `[{"click":5}]`, "bad_step"},
		{"two steps in one object", `[{"click":"a","press":"Enter"}]`, "bad_step"},
		{"type without text", `[{"type":["Name"]}]`, "bad_step"},
		{"append on a click", `[{"click":"x","append":true}]`, "bad_step"},
		{"secret values are not supported yet", `[{"type":["Card",{"secret":"card.number"}]}]`, "bad_step"},
		{"unknown key", `[{"press":"Hyper"}]`, "unknown_key"},
		{"goto without a leading slash", `[{"goto":"relative/path"}]`, "invalid_url"},
		{"protocol-relative goto", `[{"goto":"//evil.test/x"}]`, "invalid_url"},
		{"goto with a file url", `[{"goto":"file:///etc/passwd"}]`, "unsupported_scheme"},
		{"a bad step after a good one", `[{"click":"Subscribe"},{"jump":1}]`, "unknown_step"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := enter(t, "/form.html")
			exit, stdout := act(t, id, tt.steps)
			r := result(t, stdout)
			if exit != 2 || r.Status != "invalid_input" || r.Reason != tt.reason || r.Message == "" || r.Steps != nil {
				t.Fatalf("exit=%d, want invalid_input/%s with no steps run: %s", exit, tt.reason, stdout)
			}
			// Nothing ran, not even the valid first step.
			_, out, _ := tokk(t, "read", "-s", id, "--mode", "outline")
			if strings.Contains(out, `"checked"`) {
				t.Fatal("a step ran")
			}
		})
	}
}

func TestPayloadComesFromAFileOrStdin(t *testing.T) {
	id := enter(t, "/form.html")
	dir := t.TempDir()
	file := dir + "/steps.json"
	if err := os.WriteFile(file, []byte(`[{"click":"Subscribe"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	exit, stdout, _ := tokk(t, "act", "-s", id, "--steps", "@"+file)
	if exit != 0 || !strings.Contains(stdout, `"name":"Subscribe","state":"checked"`) {
		t.Fatalf("@file: exit=%d %s", exit, stdout)
	}
	exit, stdout, _ = tokk(t, "act", "-s", id, "--steps", "@"+dir+"/missing.json")
	if r := result(t, stdout); exit != 2 || r.Reason != "unreadable_payload" {
		t.Fatalf("missing @file: exit=%d %s", exit, stdout)
	}
	exit, stdout, _ = tokk(t, "act", "-s", id)
	if r := result(t, stdout); exit != 2 || r.Reason != "missing_steps" {
		t.Fatalf("no payload: exit=%d %s", exit, stdout)
	}
	exit, stdout, _ = tokk(t, "act", "-s", id, "--timeout", "0", `[{"click":"Subscribe"}]`)
	if r := result(t, stdout); exit != 2 || r.Reason != "bad_timeout" {
		t.Fatalf("zero timeout: exit=%d %s", exit, stdout)
	}
}

func TestADiffReportsARemovedElementWithTheMinusOp(t *testing.T) {
	page := snippetURL(`<button onclick="this.remove()">Remove me</button><button>Keep</button>`)
	id := openSession(t)
	act(t, id, fmt.Sprintf(`[{"goto":%q}]`, page))
	exit, stdout := act(t, id, `[{"click":"Remove me"}]`)
	wantAct(t, exit, stdout, 0, diffOK(id, okSteps("click"), page, `[{"op":"-","role":"button","name":"Remove me"}]`))
}

func TestBrowserKilledInsideAPageLoadEndsTheActPromptly(t *testing.T) {
	id := enter(t, "/form.html")
	drain(hangEntered)
	type reply struct {
		exit   int
		stdout string
	}
	done := make(chan reply, 1)
	go func() {
		exit, stdout := act(t, id, fmt.Sprintf(`[{"goto":%q}]`, site.URL+"/hang"), "--timeout", "60")
		done <- reply{exit, stdout}
	}()
	<-hangEntered // the browser is inside the navigation
	if err := syscall.Kill(testBrowser.PID(), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		res := result(t, r.stdout)
		if r.exit != 5 || res.Status != "session_error" || res.Reason != "session_lost" {
			t.Fatalf("exit=%d, want session_error/session_lost: %s", r.exit, r.stdout)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the act was still blocked 20s after the browser died; its budget was 60s")
	}
}

// A stopped browser answers no CDP call and never closes its socket, so only a
// deadline on CreateTarget (and on the shutdown that follows) gets out.
func TestAFrozenBrowserDoesNotBlockSessionOpen(t *testing.T) {
	frozen := testBrowser.PID()
	if err := syscall.Kill(frozen, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(frozen, syscall.SIGKILL) })
	done := make(chan string, 1)
	go func() {
		_, stdout, _ := tokk(t, "session", "open")
		done <- stdout
	}()
	select {
	case stdout := <-done:
		if r := result(t, stdout); r.Status != "ok" || r.Session == "" || testBrowser.PID() == frozen {
			t.Fatalf("want a session on a relaunched browser: %s", stdout)
		}
	case <-time.After(45 * time.Second):
		t.Fatal("session open was still blocked 45s after the browser froze")
	}
}

func TestALostBrowserReportsSessionLostAndANewSessionWorks(t *testing.T) {
	id := enter(t, "/form.html")
	if err := syscall.Kill(testBrowser.PID(), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	exit, stdout := act(t, id, `[{"click":"Subscribe"}]`)
	r := result(t, stdout)
	if exit != 5 || r.Status != "session_error" || r.Reason != "session_lost" {
		t.Fatalf("exit=%d, want session_error/session_lost: %s", exit, stdout)
	}
	// The browser came back and the session is gone for good; a new one works.
	exit, stdout, _ = tokk(t, "read", "-s", id, "--mode", "outline")
	if r = result(t, stdout); exit != 5 || r.Reason != "session_not_found" {
		t.Fatalf("lost session: exit=%d %s", exit, stdout)
	}
	id = enter(t, "/form.html")
	if exit, stdout := act(t, id, `[{"click":"Subscribe"}]`); exit != 0 {
		t.Fatalf("new session after a relaunch: %s", stdout)
	}
}
