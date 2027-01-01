// SPDX-License-Identifier: GPL-2.0-or-later

// Command screen is what the installer shows on the tablet, and where it is touched. The installer (tooling/installer/setup_server.py)
// writes one state a line to its standard input, as JSON, and reads one action a line from its standard output.
//
// On the tablet it draws on the framebuffer and reads the touch panel, the tablet's buttons, keyboards and mice. With --headless it draws in
// memory, and lines on standard input stand for the hand: {"tap":[x,y]}, {"press":[x,y]}, {"move":[x,y]} with points in pixels, {"release":1},
// {"tap":"label"}, {"press":"label"}, {"key":"text"}, {"keycode":"enter"}, {"key_down":"enter"}, {"key_up":"enter"}, {"rel":[x,y]},
// {"mouse_btn":1}, {"btn_ev":[code,value]}, {"wait":ms} and {"shot":"file.png"}. Time passes only through them.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const longestLine = 1 << 20

func main() {
	flags := flag.NewFlagSet("piano-installer-ui", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	headless := flags.Bool("headless", false, "")
	lang := flags.String("lang", "zh", "")
	font := flags.String("font", "", "")
	if flags.Parse(os.Args[1:]) != nil || flags.NArg() > 0 || *lang != "zh" && *lang != "en" {
		fmt.Fprintln(os.Stderr, "usage: piano-installer-ui [--headless] [--lang zh|en] [--font FILE]")
		os.Exit(2)
	}
	if *font == "" {
		*font = os.Getenv("PIANO_UI_FONT")
	}
	if *font == "" {
		self, _ := os.Readlink("/proc/self/exe")
		*font = filepath.Join(filepath.Dir(self), regularFile)
	}
	f, err := openFaces(*font)
	if err != nil {
		fmt.Fprintln(os.Stderr, "font:", err)
		os.Exit(1)
	}
	out := json.NewEncoder(os.Stdout)
	out.SetEscapeHTML(false)
	u := newUI(newCanvas(f), func(o object) { out.Encode(o) })
	u.en = *lang == "en"
	if *headless {
		os.Exit(rehearse(u, os.Stdin))
	}
	if err := perform(u, lines(os.Stdin)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func scanner(r io.Reader) *bufio.Scanner {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64<<10), longestLine)
	return s
}

// lines gives the messages on R as they come, and closes at its end.
func lines(r io.Reader) <-chan object {
	c := make(chan object)
	go func() {
		defer close(c)
		for s := scanner(r); s.Scan(); {
			if m := parse(s.Bytes()); m != nil {
				c <- m
			}
		}
	}()
	return c
}

func parse(line []byte) object {
	var m map[string]any
	if json.Unmarshal(line, &m) != nil {
		return nil
	}
	return m
}

// input is what a hand did, on any device.
type input struct {
	kind string // press, move, release, rel, button, down, up, text
	x, y int    // in units; of rel in pixels
	key  string
}

// take gives an input to the screen.
func (u *ui) take(in input) {
	switch in.kind {
	case "press":
		u.arrow = false
		u.press(in.x, in.y)
	case "move":
		u.move(in.x, in.y)
	case "release":
		u.release()
	case "rel":
		u.arrow = true
		u.px = max(0, min(panelW-1, u.px+in.x))
		u.py = max(0, min(panelH-1, u.py+in.y))
		u.move(u.px/unit, u.py/unit)
	case "button":
		u.press(u.px/unit, u.py/unit)
	case "down":
		u.keyDown(in.key)
	case "up":
		u.keyUp(in.key)
	case "text":
		u.keyed = true
		u.type_(in.key)
	}
}

// What the buttons of the tablet stand for: there may be no keyboard, and the touch panel may fail.
var buttons = map[int]string{114: "down", 115: "up", 116: "enter"}

// perform runs the screen on the tablet until the installer closes the messages.
func perform(u *ui, messages <-chan object) error {
	show, inputs, err := openDevice()
	if err != nil {
		return err
	}
	start := time.Now()
	now := func() int64 { return time.Since(start).Milliseconds() }
	for {
		if u.stale {
			u.draw()
			show(u.c.pix)
		}
		wait := 250 * time.Millisecond
		if u.moving() {
			wait = 30 * time.Millisecond
		}
		timer := time.NewTimer(wait)
		select {
		case m, open := <-messages:
			if !open {
				return nil
			}
			u.tick(now())
			u.show(m)
		case in := <-inputs:
			u.tick(now())
			u.take(in)
			for more := true; more; { // a finger moves faster than the picture
				select {
				case in = <-inputs:
					if u.stale && in.kind != "move" && in.kind != "rel" {
						u.draw() // what is touched next is what is there then
					}
					u.take(in)
				default:
					more = false
				}
			}
		case <-timer.C:
			u.tick(now())
		}
		timer.Stop()
	}
}

// rehearse runs the lines of a test and returns the exit code: 3 when something that should be touched is not there.
func rehearse(u *ui, r io.Reader) int {
	pass := func(ms int64) {
		for ; ms > 0; ms -= 10 {
			u.tick(u.ms + min(ms, 10))
			if u.stale {
				u.draw()
			}
		}
	}
	for s := scanner(r); s.Scan(); {
		m := parse(s.Bytes())
		if m == nil {
			continue
		}
		if u.stale {
			u.draw()
		}
		if m.str("screen") != "" {
			u.show(m)
		}
		for kind, v := range m {
			if kind == "screen" {
				break
			}
			if code := u.rehearsed(kind, v, pass); code != 0 {
				return code
			}
		}
		if u.stale {
			u.draw()
		}
		pass(20)
	}
	return 0
}

func (u *ui) rehearsed(kind string, v any, pass func(int64)) int {
	pair := func() (a, b int, ok bool) {
		if l, is := v.([]any); is && len(l) == 2 {
			x, okx := l[0].(float64)
			y, oky := l[1].(float64)
			return int(x), int(y), okx && oky
		}
		return 0, 0, false
	}
	switch kind {
	case "tap", "press", "move":
		x, y, ok := pair()
		x, y = x/unit, y/unit
		if label, is := v.(string); is {
			if x, y, ok = u.where(label); !ok {
				fmt.Fprintf(os.Stderr, "%q is not on the screen %q, which has:", label, u.name)
				for _, w := range u.words {
					fmt.Fprintf(os.Stderr, " %q", w.text)
				}
				fmt.Fprintln(os.Stderr)
				return 3
			}
		}
		if !ok {
			return 0
		}
		if kind == "move" {
			u.take(input{kind: "move", x: x, y: y})
			return 0
		}
		u.take(input{kind: "press", x: x, y: y})
		if kind == "tap" {
			u.draw()
			pass(20)
			u.take(input{kind: "release"})
		}
	case "release":
		u.take(input{kind: "release"})
	case "key":
		text, _ := v.(string)
		for _, r := range text {
			switch r {
			case '\n':
				u.take(input{kind: "down", key: "enter"})
				u.take(input{kind: "up", key: "enter"})
			case '\t':
				u.take(input{kind: "down", key: "tab"})
			default:
				u.take(input{kind: "text", key: string(r)})
			}
			u.draw()
		}
	case "keycode", "key_down", "key_up":
		name, _ := v.(string)
		if kind != "key_up" {
			u.take(input{kind: "down", key: name})
		}
		if kind != "key_down" {
			u.take(input{kind: "up", key: name})
		}
	case "btn_ev":
		if code, value, ok := pair(); ok && buttons[code] != "" {
			u.take(input{kind: [2]string{"up", "down"}[min(1, max(0, value))], key: buttons[code]})
		}
	case "rel":
		if x, y, ok := pair(); ok {
			u.take(input{kind: "rel", x: x, y: y})
		}
	case "mouse_btn":
		if n, _ := v.(float64); n == 1 {
			u.take(input{kind: "button"})
		} else {
			u.take(input{kind: "release"})
		}
	case "wait":
		if n, ok := v.(float64); ok {
			pass(int64(n))
		}
	case "shot":
		if name, ok := v.(string); ok {
			if err := u.c.save(name); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
	}
	return 0
}

// where is the middle of LABEL: the text itself, or the first one it is a part of.
func (u *ui) where(label string) (x, y int, ok bool) {
	for _, whole := range []bool{true, false} {
		for _, w := range u.words {
			if (w.text == label || !whole && strings.Contains(w.text, label)) && w.at.w > 0 && w.at.h > 0 {
				return w.at.x + w.at.w/2, w.at.y + w.at.h/2, true
			}
		}
	}
	return 0, 0, false
}

func (c *canvas) save(name string) error {
	img := image.NewNRGBA(image.Rect(0, 0, panelW, panelH))
	for i, p := range c.pix {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = byte(p>>16), byte(p>>8), byte(p), 255
	}
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, img)
}
