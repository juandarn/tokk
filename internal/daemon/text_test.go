package daemon_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// readText runs `tokk read --format text` against the shared daemon.
func readText(t *testing.T, target string, extra ...string) (exit int, stdout, stderr string) {
	t.Helper()
	return tokk(t, append(append([]string{"read", "--format", "text"}, extra...), target)...)
}

func wantText(t *testing.T, exit int, stdout, stderr, want string) {
	t.Helper()
	if exit != 0 || stdout != want || stderr != "" {
		t.Fatalf("exit=%d stderr=%q\n got=%s\nwant=%s", exit, stderr, stdout, want)
	}
}

func TestReadTextArticleKeepsEveryWordAndEveryLinkWithItsHref(t *testing.T) {
	target := snippetURL(`<title>Docs</title><h1>Guide</h1><p>Read the <a href="/intro">intro</a> first. It has <b>bold</b> text.</p>` +
		`<h2>Install</h2><p>Run it.</p><a href="https://other.test/x?y=1">Elsewhere</a><button>Save</button>`)
	exit, stdout, stderr := readText(t, target)
	want := `# "Docs" "` + target + `"
## "Guide"
"Read the intro [/intro] first. It has bold text."
### "Install"
"Run it."
link "Elsewhere" -> "https://other.test/x?y=1"
button "Save"
`
	wantText(t, exit, stdout, stderr, want)
}

func cards(n int) string {
	var b strings.Builder
	b.WriteString("<ul>")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, `<li><a href="/p/%d"><img alt="Photo %d"></a><div><a href="/p/%d">Fridge Model %02d</a></div><div>$%d,299</div><button>Add to cart</button></li>`, i, i, i, i, i)
	}
	return b.String() + "</ul>"
}

func TestReadTextGroupsRepeatedCardsIntoOneItemEach(t *testing.T) {
	target := snippetURL(`<h1>Fridges</h1>` + cards(3))
	exit, stdout, stderr := readText(t, target)
	want := `# "" "` + target + `"
## "Fridges"
- "Fridge Model 01" "$1,299" -> "/p/1" [button "Add to cart"]
- "Fridge Model 02" "$2,299" -> "/p/2" [button "Add to cart"]
- "Fridge Model 03" "$3,299" -> "/p/3" [button "Add to cart"]
`
	wantText(t, exit, stdout, stderr, want)
}

func TestReadTextTwoSiblingsAreNotAGroupButThreeAre(t *testing.T) {
	two := snippetURL(`<ul><li><a href="/a">One</a></li><li><a href="/b">Two</a></li></ul>`)
	exit, stdout, stderr := readText(t, two)
	wantText(t, exit, stdout, stderr, `# "" "`+two+`"
link "One" -> "/a"
link "Two" -> "/b"
`)
	three := snippetURL(`<ul><li><a href="/a">One</a></li><li><a href="/b">Two</a></li><li><a href="/c">Three</a></li></ul>`)
	exit, stdout, stderr = readText(t, three)
	wantText(t, exit, stdout, stderr, `# "" "`+three+`"
- "One" -> "/a"
- "Two" -> "/b"
- "Three" -> "/c"
`)
}

func TestReadTextACardWithALongArticleStaysAnOrdinaryBlock(t *testing.T) {
	long := strings.Repeat("word ", 130) // 650 characters: prose, not a card
	target := snippetURL(`<div><div><p>` + long + `</p><a href="/x">A</a></div><div><p>b</p><a href="/y">B</a></div><div><p>c</p><a href="/z">C</a></div></div>`)
	exit, stdout, stderr := readText(t, target, "--budget", "5000")
	if exit != 0 || stderr != "" || !strings.Contains(stdout, "\n\""+strings.TrimSpace(long)+"\"\nlink \"A\" -> \"/x\"\n") {
		t.Fatalf("exit=%d stderr=%q\n%s", exit, stderr, stdout)
	}
}

func TestReadTextNeverCutsAWordOrAName(t *testing.T) {
	para := strings.TrimSpace(strings.Repeat("Wikipedia style sentence with many words. ", 40))
	label := "Add to cart: Samsung Galaxy S21 FE 5G 128 GB graphite " + strings.Repeat("with a very long model name ", 8) + "SM-G990BZAGZTO"
	target := snippetURL(`<p>` + para + `</p><button>` + label + `</button>`)
	exit, stdout, stderr := readText(t, target)
	want := `# "" "` + target + `"
"` + para + `"
button "` + label + `"
`
	wantText(t, exit, stdout, stderr, want)
	if strings.Contains(stdout, "…") {
		t.Fatal("the text view must not elide")
	}
}

func TestReadTextKeepsSpacesBetweenBlocksInsideALink(t *testing.T) {
	target := snippetURL(`<a href="/p"><div>Blanco</div><div>4.9 (113)</div></a>`)
	exit, stdout, stderr := readText(t, target)
	wantText(t, exit, stdout, stderr, `# "" "`+target+`"
link "Blanco 4.9 (113)" -> "/p"
`)
}

func TestReadTextAFormIsItsControlsWithTheirLabelsOnce(t *testing.T) {
	target := site.URL + "/form.html"
	exit, stdout, stderr := readText(t, target)
	want := `# "Booking" "` + target + `"
## "Booking"
textbox "Name"
combobox "Guests" value="1"
checkbox "Subscribe"
textbox "Password"
button "Save draft"
### "Name: none"
### "Guests: none"
button "Reserve table"
textbox "Note"
button "Delete account"
searchbox "Search site"
button "Send"
`
	wantText(t, exit, stdout, stderr, want)
}

func TestReadTextJSONCarriesTheCountsAndThePageText(t *testing.T) {
	target := snippetURL(`<h1>Hi</h1><p>Body</p>`)
	exit, stdout, _ := tokk(t, "read", "--format", "json", target)
	text := "# \"\" \"" + target + "\"\n## \"Hi\"\n\"Body\"\n"
	want, _ := json.Marshal(text)
	wantJSON := fmt.Sprintf(`{"v":1,"status":"ok","url":%q,"text":%s,"tokens":%d,"shown":1,"total":1,"truncated":false}`+"\n", target, want, (len(text)+3)/4)
	if exit != 0 || stdout != wantJSON {
		t.Fatalf("exit=%d\n got=%s\nwant=%s", exit, stdout, wantJSON)
	}
}

func TestReadTextBudgetAndQuery(t *testing.T) {
	target := site.URL + "/cards?n=200"
	t.Run("a page over the default budget is cut and says how to see more", func(t *testing.T) {
		exit, stdout, stderr := readText(t, target)
		lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
		last := lines[len(lines)-1]
		if exit != 0 || stderr != "" || lines[2] != `- "Fridge Model 01" "$1,299" -> "/p/1" [button "Add to cart"]` {
			t.Fatalf("exit=%d stderr=%q\n%s", exit, stderr, stdout)
		}
		if want := `# truncated: first 123 of 200 blocks, ~1996 of ~3285 tokens. See more: --query "<what you look for>" or --budget 3500`; last != want {
			t.Fatalf("trailer = %q\nwant      %q", last, want)
		}
		if strings.Contains(stdout, "Model 190") {
			t.Fatal("blocks past the budget must not be shown")
		}
	})
	t.Run("a bigger budget returns the whole page", func(t *testing.T) {
		exit, stdout, _ := readText(t, target, "--budget", "5000")
		if exit != 0 || strings.Contains(stdout, "# truncated") || !strings.Contains(stdout, `- "Fridge Model 200" "$200,299" -> "/p/200"`) {
			t.Fatalf("exit=%d\n%s", exit, stdout)
		}
	})
	t.Run("the query ranks the matching block to the top of a small budget", func(t *testing.T) {
		exit, stdout, _ := readText(t, target, "--budget", "100", "--query", "57")
		if exit != 0 || !strings.Contains(stdout, `- "Fridge Model 57" "$57,299" -> "/p/57"`) || strings.Contains(stdout, "Model 01") {
			t.Fatalf("exit=%d\n%s", exit, stdout)
		}
		if !strings.Contains(stdout, `# truncated: `) || !strings.Contains(stdout, `blocks matching "57" of 200`) {
			t.Fatalf("trailer missing\n%s", stdout)
		}
	})
	t.Run("a query that matches nothing falls back to the first blocks", func(t *testing.T) {
		exit, stdout, _ := readText(t, target, "--budget", "100", "--query", "zzzz")
		if exit != 0 || !strings.Contains(stdout, `Model 01`) || !strings.Contains(stdout, `# truncated: no block matches "zzzz"; showing the first `) {
			t.Fatalf("exit=%d\n%s", exit, stdout)
		}
	})
}

func TestReadTextInASessionPrintsRefsThatActAccepts(t *testing.T) {
	id := openSession(t)
	target := snippetURL(`<a href="/search?q=refs">Go search</a><button>Noop</button>`)
	exit, stdout, stderr := tokk(t, "read", "-s", id, "--format", "text", target)
	want := `# "" "` + target + `"
link "Go search" -> "/search?q=refs" @1
button "Noop" @2
`
	wantText(t, exit, stdout, stderr, want)
	exit, again, _ := tokk(t, "read", "-s", id, "--format", "text")
	if exit != 0 || again != want {
		t.Fatalf("a second read must print the same refs\n%s", again)
	}
	exit, out := act(t, id, `[{"click":"@1"}]`)
	r := result(t, out)
	if exit != 0 || r.State == nil || r.State.URL != site.URL+"/search?q=refs" {
		t.Fatalf("exit=%d %s", exit, out)
	}
}

func TestReadTextRefsInsideCardsAndProseAreActionable(t *testing.T) {
	id := openSession(t)
	target := snippetURL(`<p>Open <a href="/search?q=prose">the prose link</a> now.</p>` + cards(3))
	exit, stdout, stderr := tokk(t, "read", "-s", id, "--format", "text", target)
	want := `# "" "` + target + `"
"Open the prose link [@1 /search?q=prose] now."
- "Fridge Model 01" "$1,299" -> "/p/1" @2 [button "Add to cart" @3]
- "Fridge Model 02" "$2,299" -> "/p/2" @4 [button "Add to cart" @5]
- "Fridge Model 03" "$3,299" -> "/p/3" @6 [button "Add to cart" @7]
`
	wantText(t, exit, stdout, stderr, want)
	if exit, out := act(t, id, `[{"click":"@1"}]`); exit != 0 || result(t, out).State.URL != site.URL+"/search?q=prose" {
		t.Fatalf("exit=%d %s", exit, out)
	}
}

func TestAStaleOrUnknownRefIsRefusedWithAReasonAndNeverReboundToAnotherPage(t *testing.T) {
	id := openSession(t)
	a := snippetURL(`<button>Alpha</button>`)
	b := snippetURL(`<button>Bravo</button>`)
	if exit, out, _ := tokk(t, "read", "-s", id, "--format", "text", a); exit != 0 || !strings.Contains(out, `button "Alpha" @1`) {
		t.Fatalf("exit=%d %s", exit, out)
	}
	exit, out, _ := tokk(t, "read", "-s", id, "--format", "text", b)
	if exit != 0 || !strings.Contains(out, `button "Bravo" @2`) {
		t.Fatalf("refs are never reused in a session: exit=%d %s", exit, out)
	}
	for _, ref := range []string{"@1", "@99"} {
		exit, stdout := act(t, id, fmt.Sprintf(`[{"click":%q}]`, ref))
		r := result(t, stdout)
		if exit != 1 || r.Status != "failed" || r.Reason != "stale_target" || len(r.Steps) != 1 || r.Steps[0].Reason != "stale_target" {
			t.Fatalf("%s: exit=%d %s", ref, exit, stdout)
		}
	}
}

func TestActTypesIntoARef(t *testing.T) {
	id := openSession(t)
	target := snippetURL(`<label>Name <input id="n"></label><output id="o"></output><script>n.oninput=()=>o.textContent=n.value</script>`)
	exit, stdout, _ := tokk(t, "read", "-s", id, "--format", "text", target)
	if exit != 0 || !strings.Contains(stdout, `textbox "Name" @1`) {
		t.Fatalf("exit=%d %s", exit, stdout)
	}
	if exit, out := act(t, id, `[{"type":["@1","Juan"]}]`); exit != 0 {
		t.Fatalf("exit=%d %s", exit, out)
	}
	_, after, _ := tokk(t, "read", "-s", id, "--format", "text")
	if !strings.Contains(after, `textbox "Name" value="Juan" @1`) {
		t.Fatalf("value not printed\n%s", after)
	}
}

func TestGotoAcceptsTheRootRelativeHrefTheTextViewPrints(t *testing.T) {
	id := openSession(t)
	target := snippetURL(`<a href="/search?q=rel">Find</a>`)
	if exit, out, _ := tokk(t, "read", "-s", id, "--format", "text", target); exit != 0 || !strings.Contains(out, `-> "/search?q=rel"`) {
		t.Fatalf("exit=%d %s", exit, out)
	}
	exit, out := act(t, id, `[{"goto":"/search?q=rel"}]`)
	if r := result(t, out); exit != 0 || r.State == nil || r.State.URL != site.URL+"/search?q=rel" {
		t.Fatalf("exit=%d %s", exit, out)
	}
}

func TestActAcceptsTheNameTheOutlineViewPrintsForALongControl(t *testing.T) {
	label := "Add to cart: Samsung Galaxy S21 FE 5G 128 GB graphite with a very long model name SM-G990BZAGZTO"
	target := snippetURL(`<button onclick="document.title='clicked'">` + label + `</button>`)
	id := openSession(t)
	exit, stdout, _ := tokk(t, "read", "-s", id, "--mode", "outline", target)
	var resp struct {
		Outline []struct{ Name string } `json:"outline"`
	}
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil || exit != 0 || len(resp.Outline) != 1 || !strings.HasSuffix(resp.Outline[0].Name, "…") {
		t.Fatalf("exit=%d %s", exit, stdout)
	}
	if exit, out := act(t, id, fmt.Sprintf(`[{"click":%q}]`, resp.Outline[0].Name)); exit != 0 {
		t.Fatalf("the printed name must be a valid target: exit=%d %s", exit, out)
	}
}

func TestReadTextNonOKResponsesKeepTheirReason(t *testing.T) {
	exit, stdout, _ := tokk(t, "read", "--format", "json", site.URL+"/status/404")
	if want := failedJSON("http_404", "main document answered HTTP 404", site.URL+"/status/404"); exit != 1 || stdout != want {
		t.Fatalf("exit=%d\n got=%s\nwant=%s", exit, stdout, want)
	}
}
