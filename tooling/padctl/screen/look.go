// SPDX-License-Identifier: GPL-2.0-or-later

package main

// The colours of the design.
const (
	ground colour = 0xe3e7e9
	ink    colour = 0x15181a
	soft   colour = 0x4d5860
	rule   colour = 0xcdd3d7
	rule2  colour = 0xaab4ba
	white  colour = 0xffffff
	dark   colour = 0x1b1e20
	pale   colour = 0xc6ccd1
	later  colour = 0x353a3e
	green  colour = 0x0b6b57
	lively colour = 0x2aa98a
	mint   colour = 0x7fcdb8
	red    colour = 0xa8321a
	peach  colour = 0xf3a48f
	dim    colour = 0xeef1f2 // a white button while it is pressed
	blue   colour = 0x3f7fb5
	orange colour = 0xc9793f
)

var (
	titleStyle = style{56, 1.25, true, white}
	leadStyle  = style{26, 1.6, false, pale}
	headStyle  = style{28, 1.5, true, ink}
	factStyle  = style{28, 1.4, false, soft}
	bodyStyle  = style{30, 1.5, false, ink}
	cardStyle  = style{30, 1.35, true, ink}
	noteStyle  = style{24, 1.5, false, soft}
	goStyle    = style{32, 1.2, true, ink}
)

// The dark side on the left and the light one on the right.
const (
	sideW  = 520
	sideX  = 56
	sideIn = sideW - 2*sideX
	rightX = sideW + 72
	rightW = unitsW - sideW - 2*72
	foot   = unitsH - 56
)

// side is what stands on the left of every screen.
type side struct {
	back        func()
	percent     int // -1: none
	title, lead string
	warn        bool // the lead is a warning
	step        int  // of an installation, -1: none
	next        string
	act         func()
	off, hold   bool
	note        string
	more        func(y, end int) // between the lead at Y and the foot at END
}

func (u *ui) side(s side) {
	c := u.c
	c.box(rect{0, 0, sideW, unitsH}, dark, corners{})
	if s.back != nil {
		at := rect{sideX - 16, 40, 190, 80}
		col := pale
		if u.down("back") {
			col = white
		}
		c.mark(goBack, sideX-6, 66, 28, 2.4, col)
		u.line(sideX+34, 80, 140, u.t("返回", "Back"), style{26, 1, false, col})
		u.put(spot{id: "back", at: at, act: s.back})
	}
	y := 152
	if s.percent >= 0 {
		number := u.line(sideX-6, y+88, sideIn, itoa(s.percent), style{176, 1, true, white})
		c.words(sideX+number, y+88+42, "%", style{72, 1, true, white})
		u.say(itoa(s.percent)+"%", rect{sideX, y, number, 176})
		y += 176 + 40
	}
	y = u.para(sideX, y, sideIn, s.title, titleStyle) + 24
	lead := leadStyle
	if s.warn {
		lead = lead.in(peach)
	}
	if s.lead != "" {
		y = u.para(sideX, y, sideIn, s.lead, lead)
	}
	end := foot
	if s.next != "" {
		end -= 100
		u.main(rect{sideX, end, sideIn, 100}, s)
		end -= 32
	}
	if s.step >= 0 {
		end -= 84
		u.steps(end, s.step)
		end -= 32
	}
	if s.note != "" {
		st := style{24, 1.6, false, pale}
		end -= u.tall(sideIn, s.note, st)
		u.para(sideX, end, sideIn, s.note, st)
		end -= 24
	}
	if s.more != nil {
		s.more(y, end)
	}
}

// main is the one white button on the left.
func (u *ui) main(at rect, s side) {
	text, off := s.next, s.off
	if u.busy() {
		text, off = u.waitFor, true
	}
	face, letters := white, goStyle
	switch {
	case off:
		face, letters = later, goStyle.in(rule2)
	case u.down("next") && !s.hold:
		face = rule
	}
	u.c.box(at, face, all(14))
	if s.hold && !off {
		if u.down("next") {
			if !u.fired {
				text = u.t("别松手…", "Keep holding")
			}
			done := int(float64(at.w) * clamp(float64(u.ms-u.since)/holdTime))
			u.c.within(rect{at.x, at.y, done, at.h}, func() { u.c.box(at, peach, all(14)) })
		}
	}
	u.centred(at, text, letters)
	if !off {
		u.put(spot{id: "next", at: at, act: s.act, hold: s.hold})
		u.first = "next"
	}
}

func (u *ui) steps(y, now int) {
	names := []string{u.t("方案", "Systems"), u.t("账户", "Account"), u.t("网络", "Network"), u.t("确认", "Confirm")}
	w := (sideIn - 6*(len(names)-1)) / len(names)
	for i, name := range names {
		face, letters := later, pale
		if i < now {
			face, letters = lively, ink
		} else if i == now {
			face, letters = white, ink
		}
		at := rect{sideX + i*(w+6), y, w, 84}
		u.c.box(at, face, below(10))
		u.centred(rect{at.x, at.y + 42, at.w, 36}, name, style{20, 1, i == now, letters})
	}
}

// card is a button over the whole width of the right side: what it does, a note under it, an arrow.
func (u *ui) card(id string, at rect, title, note string, warn bool, act func()) {
	face := white
	if u.down(id) {
		face = dim
	}
	u.c.box(at, face, all(14))
	letters := cardStyle
	if warn {
		letters = letters.in(red)
	}
	w := at.w - 32 - 86
	if note == "" {
		u.line(at.x+32, at.y+at.h/2, w, title, letters)
	} else {
		u.line(at.x+32, at.y+at.h/2-20, w, title, letters)
		u.line(at.x+32, at.y+at.h/2+22, w, note, noteStyle)
	}
	u.c.mark(goOn, at.x+at.w-62, at.y+at.h/2-15, 30, 2.4, soft)
	u.put(spot{id: id, at: at, act: act})
}

// plain is a button of words alone; it starts at X and returns where it ends, or ends at X with LEFT.
func (u *ui) plain(id string, x, y int, left bool, text string, act func()) int {
	s := style{26, 1, false, soft}
	w := u.c.width(text, s) + 48
	if left {
		x -= w
	}
	at := rect{x, y, w, 72}
	if u.down(id) {
		u.c.box(at, rule, all(12))
	}
	u.centred(at, text, s)
	u.put(spot{id: id, at: at, act: act})
	if left {
		return x
	}
	return x + w
}

// pill is a small white button.
func (u *ui) pill(id string, at rect, text string, chosen bool, act func()) {
	face, edge := white, white
	if u.down(id) {
		face, edge = dim, dim
	}
	if chosen {
		edge = green
	}
	u.c.frame(at, edge, face, 4, 14)
	u.centred(at, text, style{26, 1, chosen, ink})
	u.put(spot{id: id, at: at, act: act})
}

// row is a fact: its name on the left, the value on the right, a rule under it.
func (u *ui) row(y, h int, name, value string, col colour) int {
	w := u.line(rightX, y+h/2, rightW/2, name, factStyle)
	s := style{28, 1.4, true, col}
	cut := u.c.short(value, rightW-w-32, s)
	wide := u.c.width(cut, s)
	u.line(rightX+rightW-wide, y+h/2, wide+2, cut, s)
	u.c.box(rect{rightX, y + h - 2, rightW, 2}, rule, corners{})
	return y + h
}

// link is a fact that can be changed.
func (u *ui) link(id string, y, h int, name, value string, act func()) int {
	at := rect{rightX, y, rightW, h}
	if u.down(id) {
		u.c.box(at.grown(8), rule, all(10))
	}
	w := u.line(rightX, y+h/2, rightW/2, name, factStyle.in(ink))
	s := style{28, 1.4, false, soft}
	cut := u.c.short(value, rightW-w-80, s)
	wide := u.c.width(cut, s)
	u.line(rightX+rightW-44-wide, y+h/2, wide+2, cut, s)
	u.c.mark(goOn, rightX+rightW-28, y+h/2-14, 28, 2.4, soft)
	u.c.box(rect{rightX, y + h - 2, rightW, 2}, rule, corners{})
	u.put(spot{id: id, at: at, act: act})
	return y + h
}

type group struct {
	name  string
	col   colour
	items []string
}

// groups lists what happens to what, as long as it may be.
func (u *ui) groups(all []group, bottom int) {
	u.list("groups", rect{rightX, 104, rightW, bottom - 104}, false, func(y int) int {
		for _, g := range all {
			if len(g.items) == 0 {
				continue
			}
			y = u.para(rightX, y+8, rightW, g.name, headStyle.in(g.col)) + 8
			for _, item := range g.items {
				y = u.para(rightX, y+18, rightW, item, bodyStyle) + 18
				u.c.box(rect{rightX, y, rightW, 2}, rule, corners{})
				y += 2
			}
			y += 32
		}
		return y - 32
	})
}
