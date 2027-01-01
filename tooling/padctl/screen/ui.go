// SPDX-License-Identifier: GPL-2.0-or-later

package main

import "math"

// object is a message of the installer (tooling/installer/setup_server.py). What is missing or of another kind reads as nothing.
type object map[string]any

func (o object) str(key string) string { s, _ := o[key].(string); return s }
func (o object) yes(key string) bool   { b, _ := o[key].(bool); return b }
func (o object) list(key string) []any { l, _ := o[key].([]any); return l }

func (o object) obj(key string) object { m, _ := o[key].(map[string]any); return m }

// num is the number at KEY, or -1.
func (o object) num(key string) float64 {
	if n, ok := o[key].(float64); ok {
		return n
	}
	return -1
}

func (o object) strs(key string) (all []string) {
	for _, v := range o.list(key) {
		if s, ok := v.(string); ok {
			all = append(all, s)
		}
	}
	return all
}

// spot is a place that does something when it is touched.
type spot struct {
	id    string
	at    rect
	act   func()
	hold  bool // only after two seconds
	again bool // at once, and again while it is held
	field bool // a place to type in
	quiet bool // the arrow keys pass it: a key of the keyboard on the screen
}

// word is a text on the screen, for the tests.
type word struct {
	text string
	at   rect
}

// scroller is a part of the screen that is longer than its place.
type scroller struct {
	at         rect
	off, full  int
	from, grip int
}

const (
	holdTime   = 2000
	repeatWait = 450
	repeatTime = 110
	tapSlip    = 16 // units a finger may leave a button before the release
	dragStart  = 12 // units before a touch in a list moves the list
	waitMost   = 20000
)

type ui struct {
	c    *canvas
	send func(object)
	ms   int64
	en   bool
	msg  object
	name string // of the screen in msg
	page string // a page of this program's own over it

	spots []spot
	words []word
	first string // the button Enter presses on a new screen

	focus   string
	keyed   bool // the last input came from keys: show where the focus is
	pressed string
	byKey   bool
	since   int64
	fired   bool
	slipped bool
	x, y    int
	startY  int
	px, py  int  // of the mouse, in pixels
	arrow   bool // it was moved: show where it is
	scroll  map[string]*scroller
	grabbed string

	stale   bool
	waiting int64 // when something was sent that a new screen answers
	waitFor string

	choice
	forms
	running
	flow bool // the screens of an installation, with the steps on the left
}

func newUI(c *canvas, send func(object)) *ui {
	return &ui{c: c, send: send, px: panelW / 2, py: panelH / 2, scroll: map[string]*scroller{}, stale: true}
}

// t is the text in the language of the screen.
func (u *ui) t(zh, en string) string {
	if u.en {
		return en
	}
	return zh
}

// ask sends an action whose answer is another screen; the main button says TEXT until it comes.
func (u *ui) ask(action object, text string) {
	u.waiting, u.waitFor = u.ms+1, text
	u.send(action)
	u.stale = true
}

func (u *ui) do(action string) func() {
	return func() { u.ask(object{"action": action}, u.t("请稍等…", "One moment…")) }
}

func (u *ui) busy() bool { return u.waiting > 0 && u.ms-u.waiting < waitMost }

func (u *ui) open(page string) func() {
	return func() { u.page, u.focus, u.field, u.stale = page, "", "", true; delete(u.scroll, page) }
}

// show takes the next message.
func (u *ui) show(msg object) {
	name := msg.str("screen")
	if name == "" {
		return
	}
	entering := name != u.name
	u.msg, u.stale = msg, true
	u.waiting = 0
	if name == "error" || name != "progress" {
		u.page = ""
	}
	if entering {
		u.name, u.focus, u.field = name, "", ""
		u.pressed, u.grabbed, u.fired = "", "", false
		u.scroll = map[string]*scroller{}
	}
	switch name {
	case "layouts":
		u.choose(msg.str("selected"))
		u.region = msg.str("region")
		u.flow = true
	case "welcome":
		u.flow = false
		if plan := msg.obj("plan"); plan != nil {
			u.choose(plan.str("selected"))
			u.region = plan.str("region")
			u.flow = true
		}
	case "wifi":
		u.enterWifi(entering)
	case "account":
		if u.field == "" {
			u.field = "user"
		}
	case "progress":
		u.advance(msg, entering)
	case "done":
		u.end, u.pass = u.ms+int64(msg.num("reboot_in"))*1000, ""
		if msg.num("reboot_in") <= 0 {
			u.end = 0
		}
	}
	if name == "progress" || name == "done" || name == "welcome" {
		u.user, u.pass = "", ""
	}
}

// draw makes the picture of the present state, and the list of what can be touched on it.
func (u *ui) draw() {
	u.stale = false
	u.spots, u.words, u.first = u.spots[:0], u.words[:0], ""
	u.c.box(rect{0, 0, unitsW, unitsH}, ground, corners{})
	u.build()
	if u.focus == "" && u.field == "" {
		u.focus = u.first
	}
	if u.keyed {
		for _, s := range u.spots {
			if s.id == u.focus && !s.field {
				u.ring(s.at)
			}
		}
	}
	if u.arrow {
		u.c.mark(pointer, u.x-4, u.y-2, 30, 5, ink)
		u.c.mark(pointer, u.x-4, u.y-2, 30, 2, white)
	}
}

func (u *ui) ring(r rect) {
	for _, side := range []rect{{r.x - 8, r.y - 8, r.w + 16, 4}, {r.x - 8, r.y + r.h + 4, r.w + 16, 4}, {r.x - 8, r.y - 8, 4, r.h + 16}, {r.x + r.w + 4, r.y - 8, 4, r.h + 16}} {
		u.c.box(side, lively, corners{})
	}
}

func (u *ui) put(s spot) {
	if s.at.w > 0 && s.at.h > 0 {
		u.spots = append(u.spots, s)
	}
}

func (u *ui) find(id string) *spot {
	for i := range u.spots {
		if u.spots[i].id == id {
			return &u.spots[i]
		}
	}
	return nil
}

// Touch and mouse, in units.

func (u *ui) press(x, y int) {
	u.keyed, u.x, u.y, u.startY, u.stale = false, x, y, y, true
	u.pressed, u.grabbed, u.slipped = "", "", false
	for id, s := range u.scroll {
		if s.at.has(x, y) && s.full > s.at.h {
			u.grabbed, s.from, s.grip = id, s.off, y
		}
	}
	for _, s := range u.spots {
		if s.at.has(x, y) {
			u.pressed = s.id
		}
	}
	u.begin(false)
}

// begin is the moment a button goes down.
func (u *ui) begin(byKey bool) {
	u.since, u.fired, u.byKey, u.stale = u.ms, false, byKey, true
	if s := u.find(u.pressed); s != nil && s.again {
		u.fired = true
		s.act()
	}
}

func (u *ui) move(x, y int) {
	u.x, u.y = x, y
	if u.arrow {
		u.stale = true
	}
	if s := u.scroll[u.grabbed]; s != nil {
		if d := y - u.startY; d > dragStart || d < -dragStart {
			u.pressed = ""
		}
		if u.pressed == "" {
			s.off = max(0, min(s.full-s.at.h, s.from+s.grip-y))
			u.stale = true
		}
	}
	if s := u.find(u.pressed); s != nil && !s.at.grown(tapSlip).has(x, y) {
		u.pressed, u.stale = "", true
	}
}

func (u *ui) release() {
	id, fired := u.pressed, u.fired
	u.pressed, u.grabbed, u.fired, u.stale = "", "", false, true
	if s := u.find(id); s != nil && !fired && !s.hold {
		if s.field {
			u.focus = ""
		}
		s.act()
	}
}

// Keys. The names are those of keyNames; text is what a keyboard types.

func (u *ui) keyDown(name string) {
	u.keyed, u.stale = true, true
	switch name {
	case "up", "left":
		u.step(-1)
	case "down", "right":
		u.step(1)
	case "tab":
		u.step(1)
	case "backspace":
		u.type_("\b")
	case "esc":
		if s := u.find("back"); s != nil {
			s.act()
		}
	case "enter":
		if u.field != "" && u.focus == "" {
			u.submit()
			return
		}
		if u.pressed == "" && u.find(u.focus) != nil {
			u.pressed = u.focus
			u.begin(true)
		}
	}
}

func (u *ui) keyUp(name string) {
	if name == "enter" && u.pressed != "" && u.byKey {
		u.release()
	}
}

// step moves the focus to the next place, or the one before.
func (u *ui) step(by int) {
	var all []spot
	at := -1
	for _, s := range u.spots {
		if s.quiet {
			continue
		}
		if s.id == u.focus || u.focus == "" && s.field && s.id == "field:"+u.field {
			at = len(all)
		}
		all = append(all, s)
	}
	if len(all) == 0 {
		return
	}
	if at < 0 && by < 0 {
		at = 0
	}
	next := all[(at+by+len(all))%len(all)]
	if next.field {
		u.focus = ""
		next.act()
		return
	}
	u.focus = next.id
}

// submit is Enter in a field: the next one, or what the main button does.
func (u *ui) submit() {
	seen := false
	for _, s := range u.spots {
		if s.field && seen {
			s.act()
			return
		}
		seen = seen || s.field && s.id == "field:"+u.field
	}
	if s := u.find("next"); s != nil && !s.hold {
		s.act()
	}
}

// pass time: buttons that are held, the progress that moves, the seconds until the restart.
func (u *ui) tick(ms int64) {
	before := u.ms
	u.ms = ms
	if s := u.find(u.pressed); s != nil && u.pressed != "" {
		switch held := ms - u.since; {
		case s.hold && !u.fired:
			u.stale = true
			if held >= holdTime {
				u.fired = true
				s.act()
			}
		case s.again && held >= repeatWait && (held-repeatWait)/repeatTime != (before-u.since-repeatWait)/repeatTime:
			s.act()
			u.stale = true
		}
	}
	if u.name == "progress" || u.name == "done" {
		if u.flowKeys(ms-before) || ms/1000 != before/1000 {
			u.stale = true
		}
	}
	if u.name == "done" && u.end > 0 && ms >= u.end {
		u.end = 0
		u.ask(object{"action": "reboot"}, u.t("正在重启…", "Restarting…"))
	}
	if u.waiting > 0 && ms-u.waiting >= waitMost {
		u.waiting, u.stale = 0, true
	}
	if u.field != "" && ms/500 != before/500 {
		u.stale = true
	}
}

// moving says whether the picture changes by itself now, so that time has to pass in small steps.
func (u *ui) moving() bool {
	return u.pressed != "" || (u.name == "progress" || u.name == "done") && u.behind()
}

// Parts every screen uses.

func (u *ui) say(text string, at rect) { u.words = append(u.words, word{text, at}) }

// line writes one line of at most W units, cut with … if it is longer.
func (u *ui) line(x, middle, w int, text string, s style) int {
	cut := u.c.short(text, w, s)
	u.c.words(x, middle, cut, s)
	wide := u.c.width(cut, s)
	u.say(text, rect{x, middle - s.size/2, wide, s.size})
	return wide
}

func (u *ui) centred(at rect, text string, s style) {
	cut := u.c.short(text, at.w, s)
	wide := u.c.width(cut, s)
	u.c.words(at.x+(at.w-wide)/2, at.y+at.h/2, cut, s)
	u.say(text, at)
}

// para writes TEXT from Y down and returns where it ends.
func (u *ui) para(x, y, w int, text string, s style) int {
	top := y
	for _, l := range u.c.wrap(text, w, s) {
		u.c.words(x, y+s.height()/2, l, s)
		y += s.height()
	}
	u.say(text, rect{x, top, w, y - top})
	return y
}

func (u *ui) tall(w int, text string, s style) int { return len(u.c.wrap(text, w, s)) * s.height() }

func (u *ui) down(id string) bool { return u.pressed == id }

// list draws something longer than its place R, which a finger moves; DRAW starts at the Y it is given and returns where it ended.
func (u *ui) list(id string, r rect, atEnd bool, draw func(y int) int) {
	s := u.scroll[id]
	fresh := s == nil
	if fresh {
		s = &scroller{}
		u.scroll[id] = s
	}
	s.at = r
	from, said := len(u.spots), len(u.words)
	run := func() {
		u.spots, u.words = u.spots[:from], u.words[:said]
		u.c.within(r, func() { s.full = draw(r.y-s.off) - r.y + s.off })
		kept := u.spots[:from]
		for _, p := range u.spots[from:] {
			if p.at = p.at.within(r); p.at.w > 0 && p.at.h > 0 {
				kept = append(kept, p)
			}
		}
		u.spots = kept
		for i := said; i < len(u.words); i++ {
			u.words[i].at = u.words[i].at.within(r)
		}
	}
	run()
	off := min(s.off, max(0, s.full-r.h))
	if fresh && atEnd {
		off = max(0, s.full-r.h)
	}
	if off != s.off {
		s.off = off
		u.c.box(r, ground, corners{})
		run()
	}
	if s.full > r.h {
		tall := max(40, r.h*r.h/s.full)
		u.c.box(rect{r.x + r.w + 12, r.y + (r.h-tall)*s.off/(s.full-r.h), 6, tall}, rule2, all(3))
	}
}

func clamp(x float64) float64 { return math.Max(0, math.Min(1, x)) }
