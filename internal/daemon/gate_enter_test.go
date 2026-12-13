package daemon_test

import (
	"fmt"
	"testing"
)

// With no button in the form, Enter submits implicitly from the card field itself.
func TestEnterInALoneCardFieldSubmitsAndIsGated(t *testing.T) {
	before := orderHits.Load()
	id := openSession(t)
	html := `<form action="/order" method="post"><input autocomplete="cc-number" aria-label="Card number"></form>`
	act(t, id, fmt.Sprintf(`[{"goto":%q}]`, snippetURL(html)))
	exit, stdout := act(t, id, `[{"type":["Card number","4242"]},{"press":"Enter"}]`)
	if r := result(t, stdout); exit != 3 || r.Reason != "approval_not_implemented" || orderHits.Load() != before {
		t.Fatalf("exit=%d, want denied: %s", exit, stdout)
	}
}
