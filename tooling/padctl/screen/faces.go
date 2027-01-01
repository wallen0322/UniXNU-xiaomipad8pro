// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	_ "embed"
	"image"
	"os"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// regularFile is the face, beside the program. It has every character a network's name may have.
const regularFile = "NotoSansCJKsc-Regular.otf"

// bold is the heavier one, with the characters of the installer's own texts. Any other is written in the first.
//
//go:embed NotoSansCJKsc-Bold.subset.otf
var bold []byte

// style is how words look: their size in units, the height of a line as a part of it, the weight and the colour.
type style struct {
	size   int
	line   float64
	bold   bool
	colour colour
}

func (s style) in(c colour) style { s.colour = c; return s }

func (s style) height() int { return int(float64(s.size)*s.line + .5) }

type glyphKey struct {
	bold bool
	size int
	r    rune
}

// glyph is a character drawn: how much of each pixel it covers, from LEFT, TOP as seen from the baseline.
type glyph struct {
	cover           *image.Alpha
	left, top, wide int
}

type faces struct {
	face  [2]*sfnt.Font
	drawn map[glyphKey]*glyph
	buf   sfnt.Buffer
}

// openFaces reads the face at PATH.
func openFaces(path string) (*faces, error) {
	f := &faces{drawn: map[glyphKey]*glyph{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for i, data := range [][]byte{data, bold} {
		if f.face[i], err = sfnt.Parse(data); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// heavy says whether the bold face has R.
func (f *faces) heavy(r rune) bool {
	index, err := f.face[1].GlyphIndex(&f.buf, r)
	return err == nil && index != 0
}

func (f *faces) glyph(s style, r rune) *glyph {
	key := glyphKey{s.bold, s.size, r}
	if g := f.drawn[key]; g != nil {
		return g
	}
	g := &glyph{}
	f.drawn[key] = g
	face := f.face[0]
	if s.bold && f.heavy(r) {
		face = f.face[1]
	}
	em := fixed.I(s.size * unit)
	index, err := face.GlyphIndex(&f.buf, r)
	if err != nil {
		return g
	}
	if wide, err := face.GlyphAdvance(&f.buf, index, em, font.HintingNone); err == nil {
		g.wide = wide.Round()
	}
	parts, err := face.LoadGlyph(&f.buf, index, em, nil)
	if err != nil || len(parts) == 0 {
		return g
	}
	b := parts.Bounds()
	x0, y0, x1, y1 := b.Min.X.Floor(), b.Min.Y.Floor(), b.Max.X.Ceil(), b.Max.Y.Ceil()
	if x1 <= x0 || y1 <= y0 {
		return g
	}
	g.left, g.top = x0, y0
	g.cover = image.NewAlpha(image.Rect(0, 0, x1-x0, y1-y0))
	draw := vector.NewRasterizer(x1-x0, y1-y0)
	at := func(p fixed.Point26_6) (x, y float32) {
		return float32(p.X)/64 - float32(x0), float32(p.Y)/64 - float32(y0)
	}
	for _, part := range parts {
		ax, ay := at(part.Args[0])
		bx, by := at(part.Args[1])
		cx, cy := at(part.Args[2])
		switch part.Op {
		case sfnt.SegmentOpMoveTo:
			draw.ClosePath()
			draw.MoveTo(ax, ay)
		case sfnt.SegmentOpLineTo:
			draw.LineTo(ax, ay)
		case sfnt.SegmentOpQuadTo:
			draw.QuadTo(ax, ay, bx, by)
		case sfnt.SegmentOpCubeTo:
			draw.CubeTo(ax, ay, bx, by, cx, cy)
		}
	}
	draw.ClosePath()
	draw.Draw(g.cover, g.cover.Bounds(), image.Opaque, image.Point{})
	return g
}

// wide is the width of S in pixels.
func (f *faces) wide(text string, s style) int {
	n := 0
	for _, r := range text {
		n += f.glyph(s, r).wide
	}
	return n
}

// width is the width of S in units.
func (f *faces) width(text string, s style) int { return (f.wide(text, s) + unit - 1) / unit }

// words writes one line: X is where it starts, MIDDLE the middle of its characters, in units.
func (c *canvas) words(x, middle int, text string, s style) {
	px, base := x*unit, middle*unit+(s.size*unit*3+4)/8
	for _, r := range text {
		g := c.glyph(s, r)
		if g.cover != nil {
			w := g.cover.Stride
			in := rect{px + g.left, base + g.top, w, len(g.cover.Pix) / w}
			for y := max(in.y, c.clip.y); y < min(in.y+in.h, c.clip.y+c.clip.h); y++ {
				row := g.cover.Pix[(y-in.y)*w:]
				for x := max(in.x, c.clip.x); x < min(in.x+in.w, c.clip.x+c.clip.w); x++ {
					c.mix(y*panelW+x, s.colour, uint32(row[x-in.x]))
				}
			}
		}
		px += g.wide
	}
}

// What may not start a line, and what may not end one.
const (
	noStart = "，。、；：？！）」』》”’…·%,.;:?!)]}"
	noEnd   = "（「『《“‘([{"
)

func wideRune(r rune) bool { return r >= 0x2e80 }

// wrap breaks TEXT into lines of at most WIDTH units: between Chinese characters, and at spaces in other writing.
func (f *faces) wrap(text string, width int, s style) (lines []string) {
	for _, paragraph := range strings.Split(text, "\n") {
		found := f.broken([]rune(paragraph), width*unit, s)
		// No line of a Chinese character or two at the end: the others give some away.
		alone := func() bool {
			last := []rune(found[len(found)-1])
			return len(found) > 1 && len(last) < 4 && wideRune(last[0])
		}
		for narrow := width - s.size; alone() && narrow > width*2/3; narrow -= s.size {
			if better := f.broken([]rune(paragraph), narrow*unit, s); len(better) == len(found) {
				found = better
			} else {
				break
			}
		}
		lines = append(lines, found...)
	}
	return lines
}

// broken is a paragraph in lines of at most MOST pixels.
func (f *faces) broken(rest []rune, most int, s style) (lines []string) {
	for {
		n, used := 0, 0
		for n < len(rest) && used+f.glyph(s, rest[n]).wide <= most {
			used += f.glyph(s, rest[n]).wide
			n++
		}
		if n == len(rest) {
			return append(lines, string(rest))
		}
		n = max(n, 1)
		for cut := n; cut > 0; cut-- {
			before, after := rest[cut-1], rest[cut]
			free := before == ' ' || after == ' ' || wideRune(before) || wideRune(after)
			if free && !strings.ContainsRune(noStart, after) && !strings.ContainsRune(noEnd, before) {
				n = cut
				break
			}
		}
		lines = append(lines, strings.TrimRight(string(rest[:n]), " "))
		rest = []rune(strings.TrimLeft(string(rest[n:]), " "))
	}
}

// short is TEXT cut to WIDTH units, with … where something is missing.
func (f *faces) short(text string, width int, s style) string {
	if f.wide(text, s) <= width*unit {
		return text
	}
	all := []rune(text)
	for len(all) > 0 && f.wide(string(all)+"…", s) > width*unit {
		all = all[:len(all)-1]
	}
	return string(all) + "…"
}
