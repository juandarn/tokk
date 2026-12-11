package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/test/perf/bench"
)

// Baseline payload names, in table order.
const (
	nameHTML      = "raw HTML"
	nameAX        = "CDP AX tree"
	nameInnerText = "innerText"
)

// cdpBaselines uses its own Chrome so the daemon's memory numbers stay clean.
type cdpBaselines struct {
	l *launcher.Launcher
	b *rod.Browser
}

func newCDPBaselines() (*cdpBaselines, error) {
	l := launcher.New().Headless(true)
	if bin, ok := launcher.LookPath(); ok {
		l = l.Bin(bin)
	}
	u, err := l.Launch()
	if err != nil {
		return nil, fmt.Errorf("launch chrome: %w", err)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		l.Kill()
		l.Cleanup()
		return nil, fmt.Errorf("connect chrome: %w", err)
	}
	return &cdpBaselines{l: l, b: b}, nil
}

func (c *cdpBaselines) close() {
	_ = c.b.Close()
	c.l.Kill() // by the launcher's own PID
	c.l.Cleanup()
}

// measure returns the three baselines for url. Each failure is recorded as
// not measured with its cause.
func (c *cdpBaselines) measure(url string) []bench.Measure {
	fail := func(why string) []bench.Measure {
		return []bench.Measure{bench.NotMeasured(nameHTML, why), bench.NotMeasured(nameAX, why), bench.NotMeasured(nameInnerText, why)}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	inc, err := c.b.Context(ctx).Incognito()
	if err != nil {
		return fail("incognito: " + err.Error())
	}
	defer inc.Close()
	p, err := inc.Page(proto.TargetCreateTarget{})
	if err != nil {
		return fail("new page: " + err.Error())
	}
	if err := (proto.NetworkEnable{}).Call(p); err != nil {
		return fail("network enable: " + err.Error())
	}
	var mu sync.Mutex
	var docID proto.NetworkRequestID
	var status int
	go p.EachEvent(func(e *proto.NetworkResponseReceived) {
		if e.Type == proto.NetworkResourceTypeDocument && e.FrameID == p.FrameID {
			mu.Lock()
			docID, status = e.RequestID, e.Response.Status
			mu.Unlock()
		}
	})()
	navErr := p.Navigate(url)
	if navErr == nil {
		navErr = p.WaitLoad()
	}
	mu.Lock()
	id, st := docID, status
	mu.Unlock()
	if st >= 400 {
		return fail(fmt.Sprintf("main document answered HTTP %d", st))
	}
	if navErr != nil && id == "" {
		return fail("navigation: " + navErr.Error())
	}

	out := make([]bench.Measure, 3)
	if id == "" {
		out[0] = bench.NotMeasured(nameHTML, "no main-document response observed")
	} else if body, err := (proto.NetworkGetResponseBody{RequestID: id}).Call(p); err != nil {
		out[0] = bench.NotMeasured(nameHTML, "getResponseBody: "+err.Error())
	} else if body.Base64Encoded {
		raw, derr := base64.StdEncoding.DecodeString(body.Body)
		if derr != nil {
			out[0] = bench.NotMeasured(nameHTML, "base64: "+derr.Error())
		} else {
			out[0] = bench.NewMeasure(nameHTML, len(raw))
		}
	} else {
		out[0] = bench.NewMeasure(nameHTML, len(body.Body))
	}

	// Raw CDP reply bytes, not a re-marshaled Go struct, so the size is what Chrome sent.
	if raw, err := p.Browser().Call(ctx, string(p.SessionID), "Accessibility.getFullAXTree", struct{}{}); err != nil {
		out[1] = bench.NotMeasured(nameAX, "getFullAXTree: "+err.Error())
	} else {
		out[1] = bench.NewMeasure(nameAX, len(raw))
	}

	if v, err := p.Eval(`() => document.body ? document.body.innerText : ""`); err != nil {
		out[2] = bench.NotMeasured(nameInnerText, "eval: "+err.Error())
	} else {
		out[2] = bench.NewMeasure(nameInnerText, len(v.Value.Str()))
	}
	return out
}
