package charts

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"sort"
	"strconv"
	"strings"
	"sync"
)

//go:embed inter.json
var interJSON []byte

// Glyph is one outline in font units (y up) and its advance width.
type Glyph struct {
	Adv int    `json:"a"`
	D   string `json:"d"`
}

// Face is one Inter instance: its glyphs and kerning pairs.
type Face struct {
	UPM    int              `json:"upm"`
	Glyphs map[string]Glyph `json:"glyphs"`
	Kern   map[string]int   `json:"kern"`
}

// Faces returns the embedded "regular", "bold" and "title" instances.
var Faces = sync.OnceValue(func() map[string]*Face {
	var m map[string]*Face
	if err := json.Unmarshal(interJSON, &m); err != nil {
		panic("charts: embedded inter.json: " + err.Error())
	}
	return m
})

// walk calls draw with each rune's pen position (font units) and returns the
// total advance. Runes without a glyph are drawn as "?".
func (f *Face) walk(s string, draw func(ch string, x int)) int {
	x, prev := 0, ""
	for _, r := range s {
		ch := string(r)
		if _, ok := f.Glyphs[ch]; !ok {
			ch = "?"
		}
		x += f.Kern[prev+ch]
		if draw != nil {
			draw(ch, x)
		}
		x += f.Glyphs[ch].Adv
		prev = ch
	}
	return x
}

// Width is the advance of s at the given pixel size.
func (f *Face) Width(s string, size float64) float64 {
	return float64(f.walk(s, nil)) * size / float64(f.UPM)
}

func num(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	return strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
}

type anchor int

const (
	start anchor = iota
	middle
	end
)

// canvas accumulates SVG elements and the glyph definitions they use.
type canvas struct {
	w, h float64
	body strings.Builder
	defs map[string]string
}

func newCanvas(w, h float64) *canvas { return &canvas{w: w, h: h, defs: map[string]string{}} }

func (c *canvas) rect(x, y, w, h, r float64, fill string) {
	fmt.Fprintf(&c.body, `<rect x="%s" y="%s" width="%s" height="%s" rx="%s" fill="%s"/>`, num(x), num(y), num(w), num(h), num(r), fill)
}

func (c *canvas) line(x1, y1, x2, y2, width float64, stroke string) {
	fmt.Fprintf(&c.body, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="%s"/>`, num(x1), num(y1), num(x2), num(y2), stroke, num(width))
}

func (c *canvas) circle(x, y, r float64, fill, stroke string, width float64) {
	fmt.Fprintf(&c.body, `<circle cx="%s" cy="%s" r="%s" fill="%s" stroke="%s" stroke-width="%s"/>`, num(x), num(y), num(r), fill, stroke, num(width))
}

// text outlines s with its baseline at y and returns its width.
func (c *canvas) text(face, s string, size, x, y float64, fill string, a anchor) float64 {
	f := Faces()[face]
	w := f.Width(s, size)
	switch a {
	case middle:
		x -= w / 2
	case end:
		x -= w
	}
	sc := size / float64(f.UPM)
	fmt.Fprintf(&c.body, `<g fill="%s">`, fill)
	f.walk(s, func(ch string, pen int) {
		g := f.Glyphs[ch]
		if g.D == "" {
			return
		}
		id := fmt.Sprintf("%c%x", face[0], []rune(ch)[0])
		c.defs[id] = g.D
		fmt.Fprintf(&c.body, `<use href="#%s" transform="translate(%s %s) scale(%.6f %.6f)"/>`, id, num(x+float64(pen)*sc), num(y), sc, -sc)
	})
	c.body.WriteString("</g>")
	return w
}

func (c *canvas) svg(label, bg string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %s %s" width="%s" height="%s" role="img" aria-label="%s">`,
		num(c.w), num(c.h), num(c.w), num(c.h), html.EscapeString(label))
	b.WriteString("<defs>")
	ids := make([]string, 0, len(c.defs))
	for id := range c.defs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		fmt.Fprintf(&b, `<path id="%s" d="%s"/>`, id, c.defs[id])
	}
	b.WriteString("</defs>")
	fmt.Fprintf(&b, `<rect width="%s" height="%s" fill="%s"/>`, num(c.w), num(c.h), bg)
	b.WriteString(c.body.String())
	b.WriteString("</svg>\n")
	return b.String()
}
