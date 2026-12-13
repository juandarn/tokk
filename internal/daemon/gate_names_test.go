package daemon_test

import (
	"fmt"
	"testing"
)

// paymentNames is the list of docs/page-model.md section 7, rule 1.
var paymentNames = []string{
	"pagar", "pagar ahora", "paga", "comprar", "comprar ahora", "finalizar compra", "realizar pedido",
	"hacer pedido", "confirmar pedido", "confirmar pago", "confirmar compra", "suscribirse", "donar",
	"pay", "pay now", "buy", "buy now", "place order", "complete order", "complete purchase",
	"confirm order", "confirm payment", "confirm purchase", "subscribe", "donate",
}

func TestEveryPaymentNameOfTheDocIsGatedAndReservationsAreNot(t *testing.T) {
	const listen = `<script>document.querySelector('button').addEventListener('click',()=>fetch('/order'))</script>`
	page := func(name string) string {
		return snippetURL(`<button type="button">` + name + `</button>` + listen)
	}
	id := openSession(t)
	for _, name := range paymentNames {
		t.Run("gated "+name, func(t *testing.T) {
			before := orderHits.Load()
			act(t, id, fmt.Sprintf(`[{"goto":%q}]`, page(name)))
			exit, stdout := act(t, id, fmt.Sprintf(`[{"click":%q}]`, name))
			if r := result(t, stdout); exit != 3 || r.Reason != "approval_not_implemented" || orderHits.Load() != before {
				t.Fatalf("exit=%d, want denied: %s", exit, stdout)
			}
		})
	}
	for _, name := range []string{"checkout", "Book now", "Reservar", "Ordenar"} {
		t.Run("free "+name, func(t *testing.T) {
			act(t, id, fmt.Sprintf(`[{"goto":%q}]`, page(name)))
			if exit, stdout := act(t, id, fmt.Sprintf(`[{"click":%q}]`, name)); exit != 0 {
				t.Fatalf("a reservation is not a payment: exit=%d %s", exit, stdout)
			}
		})
	}
}

// A control that only toggles its own state cannot pay, whatever it is called:
// the newsletter checkbox "Subscribe" must not be taken for a purchase.
func TestAStateToggleWithAPaymentNameIsNotGated(t *testing.T) {
	cases := map[string]string{
		"checkbox":      `<label><input type="checkbox"> %s</label>`,
		"radio":         `<label><input type="radio" name="r"> %s</label>`,
		"role checkbox": `<div role="checkbox" aria-checked="false" tabindex="0" aria-label="%s">x</div>`,
		"role switch":   `<div role="switch" aria-checked="false" tabindex="0" aria-label="%s">x</div>`,
	}
	id := openSession(t)
	for kind, markup := range cases {
		for _, name := range []string{"Subscribe", "Donate", "Pay now"} {
			t.Run(kind+" "+name, func(t *testing.T) {
				act(t, id, fmt.Sprintf(`[{"goto":%q}]`, snippetURL(fmt.Sprintf(markup, name))))
				if exit, stdout := act(t, id, fmt.Sprintf(`[{"click":%q}]`, name)); exit != 0 {
					t.Fatalf("a toggle is not a payment: exit=%d %s", exit, stdout)
				}
			})
		}
	}
}

func TestPaymentNamesIgnoreCaseAndAccents(t *testing.T) {
	for _, name := range []string{"PAGAR AHORA", "Comprár", "Suscríbirse", "Finalizár compra"} {
		t.Run(name, func(t *testing.T) {
			id := openSession(t)
			act(t, id, fmt.Sprintf(`[{"goto":%q}]`, snippetURL(`<button type="button">`+name+`</button>`)))
			if exit, stdout := act(t, id, fmt.Sprintf(`[{"click":%q}]`, name)); exit != 3 {
				t.Fatalf("exit=%d, want denied: %s", exit, stdout)
			}
		})
	}
}
