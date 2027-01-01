// SPDX-License-Identifier: GPL-2.0-or-later

package main

import "math"

// The panel in pixels, and how many of them one unit of the design has: the screens are drawn on 1600 × 1068 units.
const (
	panelW, panelH = 3200, 2136
	unit           = 2
	unitsW, unitsH = panelW / unit, panelH / unit
)

type colour uint32

// rect is a place on the screen, in units.
type rect struct{ x, y, w, h int }

func (r rect) has(x, y int) bool { return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h }

func (r rect) grown(by int) rect { return rect{r.x - by, r.y - by, r.w + 2*by, r.h + 2*by} }

func (r rect) within(o rect) rect {
	x, y := max(r.x, o.x), max(r.y, o.y)
	return rect{x, y, max(0, min(r.x+r.w, o.x+o.w)-x), max(0, min(r.y+r.h, o.y+o.h)-y)}
}

// corners are the radii of a rectangle's corners, in units.
type corners struct{ tl, tr, br, bl int }

func all(r int) corners   { return corners{r, r, r, r} }
func below(r int) corners { return corners{br: r, bl: r} }

// canvas is the picture of the whole panel, 0x00RRGGBB a pixel. Its methods take units.
type canvas struct {
	pix  []uint32
	clip rect // in pixels
	*faces
}

func newCanvas(f *faces) *canvas {
	return &canvas{make([]uint32, panelW*panelH), rect{0, 0, panelW, panelH}, f}
}

// within draws only inside R while DRAW runs.
func (c *canvas) within(r rect, draw func()) {
	old := c.clip
	c.clip = rect{r.x * unit, r.y * unit, r.w * unit, r.h * unit}.within(old)
	draw()
	c.clip = old
}

// mix puts COL over the pixel at AT; A is how much of it, 0 to 255.
func (c *canvas) mix(at int, col colour, a uint32) {
	switch {
	case a == 0:
	case a >= 255:
		c.pix[at] = uint32(col)
	default:
		old, b := c.pix[at], 255-a
		rb := (uint32(col)&0xff00ff)*a + (old&0xff00ff)*b + 0x800080
		g := (uint32(col)&0x00ff00)*a + (old&0x00ff00)*b + 0x008000
		rb = (rb + (rb>>8)&0xff00ff) >> 8 & 0xff00ff
		g = (g + (g>>8)&0x00ff00) >> 8 & 0x00ff00
		c.pix[at] = rb | g
	}
}

func cover(d float64) uint32 { return uint32(255 * math.Max(0, math.Min(1, d))) }

func (c *canvas) span(y, x0, x1 int, col colour) {
	if x0 >= x1 {
		return
	}
	row := c.pix[y*panelW+x0 : y*panelW+x1]
	row[0] = uint32(col)
	for n := 1; n < len(row); n *= 2 {
		copy(row[n:], row[:n])
	}
}

// box fills R with COL, its corners rounded.
func (c *canvas) box(r rect, col colour, k corners) {
	c.fill(rect{r.x * unit, r.y * unit, r.w * unit, r.h * unit}, col, corners{k.tl * unit, k.tr * unit, k.br * unit, k.bl * unit})
}

// fill is box in pixels.
func (c *canvas) fill(r rect, col colour, k corners) {
	in := r.within(c.clip)
	if in.w == 0 || in.h == 0 {
		return
	}
	most := min(r.w, r.h) / 2
	for _, radius := range []*int{&k.tl, &k.tr, &k.br, &k.bl} {
		*radius = min(*radius, most)
	}
	for y := in.y; y < in.y+in.h; y++ {
		left, right, from := 0, 0, 0
		switch top, bottom := y-r.y, r.y+r.h-1-y; {
		case top < max(k.tl, k.tr):
			left, right, from = k.tl, k.tr, top
		case bottom < max(k.bl, k.br):
			left, right, from = k.bl, k.br, bottom
		}
		if from >= left {
			left = 0
		}
		if from >= right {
			right = 0
		}
		c.span(y, max(in.x, r.x+left), min(in.x+in.w, r.x+r.w-right), col)
		corner := func(radius, x, along int) {
			if x < in.x || x >= in.x+in.w {
				return
			}
			dx, dy := float64(radius-along)-.5, float64(radius-from)-.5
			c.mix(y*panelW+x, col, cover(float64(radius)-math.Hypot(dx, dy)+.5))
		}
		for i := 0; i < left; i++ {
			corner(left, r.x+i, i)
		}
		for i := 0; i < right; i++ {
			corner(right, r.x+r.w-1-i, i)
		}
	}
}

// frame is box with a border of WIDTH units in EDGE.
func (c *canvas) frame(r rect, edge, col colour, width, radius int) {
	c.box(r, edge, all(radius))
	c.box(r.grown(-width), col, all(max(0, radius-width)))
}

type point struct{ x, y float64 }

// The marks of the design, on a square of 24.
var (
	tick    = []point{{5, 12.5}, {9.5, 17}, {19, 7.5}}
	goBack  = []point{{15, 5}, {8, 12}, {15, 19}}
	goOn    = []point{{9, 5}, {16, 12}, {9, 19}}
	pointer = []point{{4, 2}, {4, 20}, {9, 15.5}, {12, 21.5}, {15, 20}, {12.2, 14.3}, {18.5, 14}, {4, 2}}
)

// mark draws a line through POINTS with round ends, as an icon of SIZE units with its corner at X, Y.
func (c *canvas) mark(points []point, x, y, size int, width float64, col colour) {
	scale := float64(size*unit) / 24
	half := width * scale / 2
	in := rect{x * unit, y * unit, size * unit, size * unit}.within(c.clip)
	for py := in.y; py < in.y+in.h; py++ {
		for px := in.x; px < in.x+in.w; px++ {
			at := point{float64(px-x*unit) + .5, float64(py-y*unit) + .5}
			near := math.MaxFloat64
			for i := 1; i < len(points); i++ {
				a, b := points[i-1], points[i]
				near = math.Min(near, distance(at, point{a.x * scale, a.y * scale}, point{b.x * scale, b.y * scale}))
			}
			c.mix(py*panelW+px, col, cover(half-near+.5))
		}
	}
}

func distance(p, a, b point) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	t := 0.
	if long := dx*dx + dy*dy; long > 0 {
		t = math.Max(0, math.Min(1, ((p.x-a.x)*dx+(p.y-a.y)*dy)/long))
	}
	return math.Hypot(p.x-a.x-t*dx, p.y-a.y-t*dy)
}
