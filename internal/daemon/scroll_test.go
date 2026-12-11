package daemon_test

import (
	"strings"
	"testing"
)

// Each control adds a "Done <kind>" button at the top of the page when the step
// really reached it.
const controls = `<button onclick="done('click')">Go</button>` +
	`<input aria-label="Name" oninput="done('type')">` +
	`<select aria-label="Size" onchange="done('select')"><option>S</option><option>M</option></select>` +
	`<script>function done(k){document.body.insertAdjacentHTML('afterbegin','<button style="position:fixed;right:0;bottom:0">Done '+k+'</button>')}</script>`

const gap = `<div style="height:3000px"></div>`

func TestElementsThatNeedScrollingAreActedOn(t *testing.T) {
	pages := []struct {
		name string
		html string
	}{
		{"far below the fold", gap + controls + gap},
		{"far to the right", `<div style="margin-left:3000px;width:600px">` + controls + `</div>`},
		{"nested scroll container", gap + `<div style="height:200px;overflow:auto"><div style="height:900px"></div>` + controls + `<div style="height:900px"></div></div>` + gap},
		{"horizontal carousel", gap + `<div style="width:300px;height:100px;overflow:auto;white-space:nowrap"><span style="display:inline-block;width:2000px"></span>` + controls + `</div>` + gap},
		{"smooth scrolling", `<style>html,div{scroll-behavior:smooth}</style>` + gap + `<div style="height:200px;overflow:auto"><div style="height:900px"></div>` + controls + `</div>` + gap},
		{"already scrolled", gap + controls + gap + `<script>scrollTo(0,2700)</script>`},
		{"under a sticky header", `<div style="position:fixed;top:0;left:0;right:0;height:150px;background:red">Header</div>` + gap + controls + gap + `<script>scrollTo(0,2950)</script>`},
		{"under a bottom bar", `<div style="position:fixed;bottom:0;left:0;width:80%;height:150px;background:red">Cookies</div>` + gap + controls + gap + `<script>scrollTo(0,3050-innerHeight)</script>`},
	}
	steps := map[string]string{
		"click":  `[{"click":"Go"}]`,
		"type":   `[{"type":["Name","Juan"]}]`,
		"select": `[{"select":["Size","M"]}]`,
	}
	for _, p := range pages {
		for kind, step := range steps {
			t.Run(p.name+"/"+kind, func(t *testing.T) {
				id := openSession(t)
				if exit, stdout := act(t, id, `[{"goto":"`+snippetURL(p.html)+`"}]`); exit != 0 {
					t.Fatalf("goto: %s", stdout)
				}
				exit, stdout := act(t, id, step)
				if exit != 0 || !strings.Contains(stdout, "Done "+kind) {
					t.Fatalf("exit=%d %s", exit, stdout)
				}
			})
		}
	}
}
