package daemon

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/page"
	"github.com/juandarn/tokk/internal/protocol"
)

const navTimeout = 30 * time.Second

// Browser owns one headless Chromium process shared by all requests.
type Browser struct {
	l *launcher.Launcher
	b *rod.Browser
}

// NewBrowser launches Chromium. A locally installed Chrome is preferred; rod
// downloads Chromium only when none is found.
func NewBrowser() (*Browser, error) {
	l := launcher.New().Headless(true)
	if bin, ok := launcher.LookPath(); ok {
		l = l.Bin(bin)
	}
	u, err := l.Launch()
	if err != nil {
		return nil, fmt.Errorf("launch browser: %w", err)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		l.Kill()
		return nil, fmt.Errorf("connect browser: %w", err)
	}
	return &Browser{l: l, b: b}, nil
}

// Close shuts Chromium down and removes its profile directory.
func (br *Browser) Close() error {
	err := br.b.Close()
	br.l.Kill()
	br.l.Cleanup()
	return err
}

// Outline opens url in a fresh incognito context, returns its outline and
// discards the context, so requests never share cookies or storage.
func (br *Browser) Outline(ctx context.Context, url string) ([]protocol.Node, error) {
	ictx, cancel := context.WithTimeout(ctx, navTimeout)
	defer cancel()
	inc, err := br.b.Incognito()
	if err != nil {
		return nil, fmt.Errorf("new context: %w", err)
	}
	defer inc.Close()
	p, err := inc.Context(ictx).Page(proto.TargetCreateTarget{})
	if err != nil {
		return nil, fmt.Errorf("new page: %w", err)
	}
	if err := p.Navigate(url); err != nil {
		return nil, fmt.Errorf("navigate: %w", err)
	}
	if err := p.WaitLoad(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("page did not load within %s", navTimeout)
		}
		return nil, fmt.Errorf("wait load: %w", err)
	}
	return page.Outline(p)
}
