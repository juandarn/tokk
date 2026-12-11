// Command groundtruth derives the corpus ground truth from Chrome's AX tree
// (CDP Accessibility.getFullAXTree). It never calls tokk.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/test/corpus/corpus"
)

const (
	viewW, viewH = 1280, 800
	shotScale    = 0.6
	maxAXDump    = 600
)

var blockTitle = regexp.MustCompile(`(?i)access denied|just a moment|attention required|captcha|forbidden|are you a human|verify you are|security check|pardon our interruption|request blocked|robot check|not authorized`)

// captured is what one browser visit yields.
type captured struct {
	finalURL string
	title    string
	status   int
	nodes    []corpus.AXNode
	png      []byte
	clicks   func(corpus.AXNode) bool
}

type dropped struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

type siteOutcome struct {
	site    corpus.Site
	gt      *corpus.SiteActions
	dropped []dropped
	ax      []corpus.AXNode
	png     []byte
	failure string
}

func main() {
	dir := flag.String("dir", "test/corpus", "corpus directory")
	conc := flag.Int("conc", 3, "sites visited at a time")
	take := flag.Int("take", 50, "global sites to keep")
	settle := flag.Duration("settle", 3*time.Second, "wait after the load event before reading the AX tree")
	only := flag.String("only", "", "comma separated site ids (debug; writes nothing)")
	flag.Parse()

	var cands corpus.SitesFile
	mustRead(filepath.Join(*dir, "groundtruth", "candidates.json"), &cands)
	var specs []corpus.SiteSpec
	mustRead(filepath.Join(*dir, "groundtruth", "spec.json"), &specs)
	specByID := map[string]corpus.SiteSpec{}
	for _, s := range specs {
		specByID[s.ID] = s
	}

	l := launcher.New().Headless(true)
	if bin, ok := launcher.LookPath(); ok {
		l = l.Bin(bin)
	}
	u, err := l.Launch()
	check(err)
	br := rod.New().ControlURL(u)
	check(br.Connect())
	defer func() { _ = br.Close(); l.Cleanup() }()
	ver, err := proto.BrowserGetVersion{}.Call(br)
	check(err)
	ua := strings.Replace(ver.UserAgent, "HeadlessChrome", "Chrome", 1)

	var todo []corpus.Site
	for _, s := range cands.Sites {
		if *only == "" || slices.Contains(strings.Split(*only, ","), s.ID) {
			todo = append(todo, s)
		}
	}
	outcomes := make([]siteOutcome, len(todo))
	var wg sync.WaitGroup
	sem := make(chan struct{}, *conc)
	for i, s := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			spec, ok := specByID[s.ID]
			if !ok {
				outcomes[i] = siteOutcome{site: s, failure: "no spec"}
				return
			}
			outcomes[i] = process(br, ua, s, spec, *settle)
			fmt.Fprintf(os.Stderr, "%-16s %s\n", s.ID, summary(outcomes[i]))
		}()
	}
	wg.Wait()
	if *only != "" {
		return
	}
	write(*dir, cands, outcomes, *take, ver.Product)
}

func summary(o siteOutcome) string {
	if o.failure != "" {
		return "FAILED " + o.failure
	}
	var ts []string
	for _, a := range o.gt.Actions {
		m := a.Type
		if a.AXMissing {
			m += "(ax_missing)"
		}
		ts = append(ts, m)
	}
	var ds []string
	for _, d := range o.dropped {
		ds = append(ds, d.Type)
	}
	return fmt.Sprintf("ok actions=%v dropped=%v", ts, ds)
}

func process(br *rod.Browser, ua string, s corpus.Site, spec corpus.SiteSpec, settle time.Duration) siteOutcome {
	use := func(c *captured) siteOutcome { return classify(c, s, spec) }
	out, err := capture(br, ua, s, settle, use)
	if err != nil { // one retry: the network is the flaky part, not the page
		out, err = capture(br, ua, s, settle, use)
	}
	if err != nil {
		return siteOutcome{site: s, failure: err.Error()}
	}
	return out
}

// classify runs while the page is still open, because clickable() queries the DOM.
func classify(c *captured, s corpus.Site, spec corpus.SiteSpec) siteOutcome {
	out := siteOutcome{site: s}
	var err error
	live := 0
	for _, n := range c.nodes {
		if os.Getenv("GT_DEBUG") != "" && n.Name != "" {
			fmt.Fprintf(os.Stderr, "  %+v clickable=%v\n", n, c.clicks(n))
		}
		if !n.Ignored {
			live++
		}
	}
	switch {
	case c.status >= 400:
		out.failure = fmt.Sprintf("http_%d", c.status)
		return out
	case blockTitle.MatchString(c.title):
		out.failure = "block page: " + c.title
		return out
	case live < 20:
		out.failure = fmt.Sprintf("near-empty page (%d AX nodes)", live)
		return out
	}
	gt := &corpus.SiteActions{ID: s.ID, Screenshot: "screenshots/" + s.ID + ".png", FinalURL: c.finalURL, Title: c.title}
	add := func(a corpus.Action, st corpus.AXStatus, ex string) {
		switch st {
		case corpus.AXFound:
			a.AXExample = ex
			gt.Actions = append(gt.Actions, a)
		case corpus.AXMissingStatus:
			a.AXMissing, a.AXExample = true, ex
			gt.Actions = append(gt.Actions, a)
		default:
			out.dropped = append(out.dropped, dropped{a.Type, "not present in the AX tree and no clickable text matched"})
		}
	}
	for _, typ := range spec.Types {
		var a corpus.Action
		if typ == corpus.MainNav {
			names := corpus.NavLinkNames(c.nodes, 12)
			if len(names) < 3 {
				out.dropped = append(out.dropped, dropped{typ, fmt.Sprintf("only %d links under navigation/banner landmarks", len(names))})
				continue
			}
			a = corpus.NavAction(names)
		} else {
			var ov *corpus.Override
			if o, ok := spec.Overrides[typ]; ok {
				ov = &o
			}
			a, err = corpus.BuildAction(typ, ov)
			if err != nil {
				out.failure = err.Error()
				return out
			}
		}
		st, ex, err := corpus.ClassifyAction(c.nodes, a, c.clicks)
		if err != nil {
			out.failure = err.Error()
			return out
		}
		add(a, st, ex)
	}
	if len(gt.Actions) < 4 && !slices.Contains(spec.Types, corpus.CookieConsent) {
		if a, err := corpus.BuildAction(corpus.CookieConsent, nil); err == nil {
			if st, ex, _ := corpus.ClassifyAction(c.nodes, a, func(corpus.AXNode) bool { return false }); st == corpus.AXFound {
				add(a, st, ex)
			}
		}
	}
	out.gt, out.png, out.ax = gt, c.png, compact(c.nodes)
	return out
}

func capture(br *rod.Browser, ua string, s corpus.Site, settle time.Duration, use func(*captured) siteOutcome) (siteOutcome, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	inc, err := br.Context(ctx).Incognito()
	if err != nil {
		return siteOutcome{}, err
	}
	defer inc.Close()
	p, err := inc.Page(proto.TargetCreateTarget{})
	if err != nil {
		return siteOutcome{}, err
	}
	if err := (proto.EmulationSetUserAgentOverride{UserAgent: ua, AcceptLanguage: "en-US,en"}).Call(p); err != nil {
		return siteOutcome{}, err
	}
	if err := p.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: viewW, Height: viewH, DeviceScaleFactor: 1}); err != nil {
		return siteOutcome{}, err
	}
	if err := (proto.NetworkEnable{}).Call(p); err != nil {
		return siteOutcome{}, err
	}
	var mu sync.Mutex
	status := 0
	go p.EachEvent(func(e *proto.NetworkResponseReceived) {
		if e.Type == proto.NetworkResourceTypeDocument && e.FrameID == p.FrameID {
			mu.Lock()
			status = e.Response.Status
			mu.Unlock()
		}
	})()
	navErr := p.Navigate(s.URL)
	if navErr == nil {
		// A slow load event is not a ground-truth failure: take what has rendered after 45s.
		if err := p.Timeout(45 * time.Second).WaitLoad(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			navErr = err
		}
	}
	if navErr != nil && !strings.Contains(navErr.Error(), "ERR_HTTP_RESPONSE_CODE_FAILURE") {
		return siteOutcome{}, fmt.Errorf("navigate: %w", navErr)
	}
	time.Sleep(settle)

	c := &captured{}
	mu.Lock()
	c.status = status
	mu.Unlock()
	if info, err := p.Info(); err == nil {
		c.finalURL, c.title = info.URL, info.Title
	}
	png, err := p.Screenshot(false, &proto.PageCaptureScreenshot{
		Format: proto.PageCaptureScreenshotFormatPng,
		Clip:   &proto.PageViewport{X: 0, Y: 0, Width: viewW, Height: viewH, Scale: shotScale},
	})
	if err != nil {
		return siteOutcome{}, fmt.Errorf("screenshot: %w", err)
	}
	c.png = png
	tree, err := proto.AccessibilityGetFullAXTree{}.Call(p)
	if err != nil {
		return siteOutcome{}, fmt.Errorf("ax tree: %w", err)
	}
	backend := map[string]proto.DOMBackendNodeID{}
	parent := map[string]string{}
	for _, n := range tree.Nodes {
		for _, ch := range n.ChildIDs {
			parent[string(ch)] = string(n.NodeID)
		}
	}
	for _, n := range tree.Nodes {
		id := string(n.NodeID)
		pid := string(n.ParentID)
		if pid == "" {
			pid = parent[id]
		}
		node := corpus.AXNode{ID: id, ParentID: pid, Role: axStr(n.Role), Name: axStr(n.Name), Ignored: n.Ignored}
		c.nodes = append(c.nodes, node)
		backend[id] = n.BackendDOMNodeID
	}
	byID := make(map[string]corpus.AXNode, len(c.nodes))
	for _, n := range c.nodes {
		byID[n.ID] = n
	}
	// Text nodes often cannot be resolved to a DOM element, so walk up the AX tree.
	c.clicks = func(n corpus.AXNode) bool {
		for i := 0; i < 3 && n.ID != ""; i++ {
			if clickable(p, backend[n.ID]) {
				return true
			}
			n = byID[n.ParentID]
		}
		return false
	}
	return use(c), nil
}

func axStr(v *proto.AccessibilityAXValue) string {
	if v == nil {
		return ""
	}
	return v.Value.Str()
}

// clickable reports whether the DOM element behind an AX node (or one of its
// first ancestors) looks like a control: pointer cursor, click handler, or
// tabindex.
func clickable(p *rod.Page, id proto.DOMBackendNodeID) bool {
	if id == 0 {
		return false
	}
	r, err := proto.DOMResolveNode{BackendNodeID: id}.Call(p)
	if err != nil || r.Object == nil {
		if os.Getenv("GT_DEBUG") != "" {
			fmt.Fprintf(os.Stderr, "    resolve %d: %v\n", id, err)
		}
		return false
	}
	res, err := proto.RuntimeCallFunctionOn{
		ObjectID: r.Object.ObjectID,
		FunctionDeclaration: `function(){let e=this.nodeType===1?this:this.parentElement;
			for(let i=0;e&&i<4;i++,e=e.parentElement){
				if(getComputedStyle(e).cursor==='pointer'||e.hasAttribute('onclick')||e.hasAttribute('tabindex'))return true}
			return false}`,
		ReturnByValue: true,
	}.Call(p)
	return err == nil && res.Result != nil && res.Result.Value.Bool()
}

var dumpRoles = map[string]bool{
	"link": true, "button": true, "searchbox": true, "textbox": true, "combobox": true, "menuitem": true,
	"tab": true, "navigation": true, "banner": true, "search": true, "dialog": true, "main": true,
}

// compact keeps the nodes a reviewer needs: interactive controls and landmarks.
func compact(nodes []corpus.AXNode) []corpus.AXNode {
	var out []corpus.AXNode
	for _, n := range nodes {
		if n.Ignored || !dumpRoles[n.Role] {
			continue
		}
		if len(n.Name) > 100 {
			n.Name = n.Name[:100]
		}
		out = append(out, n)
		if len(out) >= maxAXDump {
			break
		}
	}
	return out
}

func write(dir string, cands corpus.SitesFile, outcomes []siteOutcome, take int, product string) {
	sites := corpus.SitesFile{Source: cands.Source}
	actions := corpus.ActionsFile{
		GeneratedAt: time.Now().UTC().Format("2006-01-02"),
		Chrome:      product,
		Method: "Chrome Accessibility.getFullAXTree after the load event plus a 3s settle, viewport 1280x800, " +
			"fresh incognito context, User-Agent without the HeadlessChrome token, Accept-Language en-US. " +
			"Expected roles and name regexes come from groundtruth/vocab (corpus.BuildAction) and groundtruth/spec.json; " +
			"an action is kept when the AX tree exposes it with an expected role (or, as ax_missing, when only clickable text with another role matches). " +
			"main_nav is the set of short link names under navigation/banner landmarks, min_count 3.",
	}
	reviewDrops := map[string][]dropped{}
	keptGlobal := 0
	for _, o := range outcomes {
		ex := corpus.Excluded{ID: o.site.ID, Rank: o.site.Rank, URL: o.site.URL}
		switch {
		case o.failure != "":
			ex.Reason = "ground-truth browser could not load a usable page: " + o.failure
		case len(o.gt.Actions) < 2:
			ex.Reason = fmt.Sprintf("fewer than 2 actions verifiable in the AX tree (kept %d, dropped %d)", len(o.gt.Actions), len(o.dropped))
			reviewDrops[o.site.ID] = o.dropped
		case o.site.Group == "global" && keptGlobal >= take:
			ex.Reason = fmt.Sprintf("valid candidate beyond the first %d global sites", take)
		}
		if ex.Reason != "" {
			sites.Excluded = append(sites.Excluded, ex)
			continue
		}
		if o.site.Group == "global" {
			keptGlobal++
		}
		sites.Sites = append(sites.Sites, o.site)
		actions.Sites = append(actions.Sites, *o.gt)
		check(os.MkdirAll(filepath.Join(dir, "screenshots"), 0o755))
		check(os.WriteFile(filepath.Join(dir, o.gt.Screenshot), o.png, 0o644))
		check(os.MkdirAll(filepath.Join(dir, "groundtruth", "ax"), 0o755))
		writeJSON(filepath.Join(dir, "groundtruth", "ax", o.site.ID+".json"), o.ax)
		if len(o.dropped) > 0 {
			reviewDrops[o.site.ID] = o.dropped
		}
	}
	writeJSON(filepath.Join(dir, "sites.json"), sites)
	writeJSON(filepath.Join(dir, "actions.json"), actions)
	writeJSON(filepath.Join(dir, "groundtruth", "dropped.json"), reviewDrops)
	fmt.Fprintf(os.Stderr, "kept %d sites (%d global), excluded %d\n", len(sites.Sites), keptGlobal, len(sites.Excluded))
}

func mustRead(path string, v any) {
	b, err := os.ReadFile(path)
	check(err)
	check(json.Unmarshal(b, v))
}

func writeJSON(path string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	check(err)
	check(os.WriteFile(path, append(b, '\n'), 0o644))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "groundtruth:", err)
		os.Exit(1)
	}
}
