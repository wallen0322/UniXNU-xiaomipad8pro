// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

func ioctl(f *os.File, request uintptr, data unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), request, uintptr(data)); e != 0 {
		return e
	}
	return nil
}

// From linux/fb.h and linux/kd.h.
const (
	getScreen   = 0x4600
	getFixed    = 0x4602
	blank       = 0x4611
	setConsole  = 0x4b3a
	graphics    = 1
	fixedLine   = 48 // where fb_fix_screeninfo has line_length, and its size
	fixedSize   = 80
	screenWords = 40 // of fb_var_screeninfo
)

// framebuffer shows a picture of the panel. One that stands upright gets it turned, as the panel is built in.
type framebuffer struct {
	file              *os.File // stays open as long as the picture is there
	mem               []byte
	w, h, line, depth int
	turn              int // quarters
	red, blue         uint
	before            []uint32
}

func openFramebuffer() (*framebuffer, error) {
	path := os.Getenv("PIANO_UI_FB")
	if path == "" {
		path = "/dev/fb0"
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	var screen [screenWords]uint32
	var fixed [fixedSize]byte
	if err := errors.Join(ioctl(f, getScreen, unsafe.Pointer(&screen)), ioctl(f, getFixed, unsafe.Pointer(&fixed))); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), blank, 0) // on; many have no such switch
	fb := &framebuffer{file: f, w: int(screen[0]), h: int(screen[1]), depth: int(screen[6]), red: uint(screen[8]), blue: uint(screen[14]),
		line: int(binary.LittleEndian.Uint32(fixed[fixedLine:]))}
	if fb.depth != 32 && fb.depth != 16 || fb.line < fb.w*fb.depth/8 {
		return nil, fmt.Errorf("%s: %d × %d with %d bits is not supported", path, fb.w, fb.h, fb.depth)
	}
	if fb.w < fb.h {
		fb.turn = 1
	}
	if s := os.Getenv("PIANO_UI_ROTATE"); s != "" {
		var degrees int
		fmt.Sscan(s, &degrees)
		fb.turn = degrees / 90 & 3
	}
	shown := int(screen[5]) * fb.line // the picture may start further down in the memory
	mem, err := syscall.Mmap(int(f.Fd()), 0, shown+fb.line*fb.h, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	fb.mem = mem[shown:]
	return fb, nil
}

// place is where the pixel X, Y of the picture is on the framebuffer.
func (fb *framebuffer) place(x, y int) (int, int) {
	switch fb.turn {
	case 1:
		return y, fb.h - 1 - x
	case 2:
		return fb.w - 1 - x, fb.h - 1 - y
	case 3:
		return fb.w - 1 - y, x
	}
	return x, y
}

// show puts on the framebuffer what has changed since the last picture.
func (fb *framebuffer) show(pix []uint32) {
	first := fb.before == nil
	if first {
		fb.before = make([]uint32, len(pix))
	}
	wide, high := fb.w, fb.h
	if fb.turn%2 == 1 {
		wide, high = high, wide
	}
	var all sync.WaitGroup
	const bands = 4
	for band := range bands {
		all.Go(func() {
			for y := panelH * band / bands; y < panelH*(band+1)/bands && y < high; y++ {
				row, old := pix[y*panelW:(y+1)*panelW], fb.before[y*panelW:(y+1)*panelW]
				from, to := 0, panelW
				if !first {
					for from < to && row[from] == old[from] {
						from++
					}
					for to > from && row[to-1] == old[to-1] {
						to--
					}
				}
				copy(old[from:to], row[from:to])
				for x := from; x < min(to, wide); x++ {
					px, py := fb.place(x, y)
					fb.set(px, py, row[x])
				}
			}
		})
	}
	all.Wait()
}

func (fb *framebuffer) set(x, y int, p uint32) {
	r, g, b := p>>16&255, p>>8&255, p&255
	if fb.depth == 16 {
		at := (*uint16)(unsafe.Pointer(&fb.mem[y*fb.line+x*2]))
		*at = uint16(r>>3<<11 | g>>2<<5 | b>>3)
		return
	}
	at := (*uint32)(unsafe.Pointer(&fb.mem[y*fb.line+x*4]))
	if fb.red == 16 {
		*at = p | 0xff000000
	} else {
		*at = r<<fb.red | g<<8 | b<<fb.blue | 0xff000000
	}
}

// From linux/input-event-codes.h.
const (
	evSyn, evKey, evRel, evAbs  = 0, 1, 2, 3
	keyEnter, keyA              = 28, 30
	volumeDown, volumeUp, power = 114, 115, 116
	btnLeft, btnTouch           = 0x110, 0x14a
	relX, relY                  = 0, 1
	slotCode, mtX, mtY, mtTrack = 0x2f, 0x35, 0x36, 0x39
	eventSize                   = 24
	deviceCount                 = 32
)

func bits(f *os.File, kind int) (b [96]byte) {
	ioctl(f, 0x80000000|uintptr(len(b))<<16|'E'<<8|uintptr(0x20+kind), unsafe.Pointer(&b))
	return b
}

func has(b [96]byte, bit int) bool { return b[bit/8]>>(bit%8)&1 == 1 }

// span is the range of a touch axis: EVIOCGABS.
func span(f *os.File, axis int) (least, most int) {
	var a [6]int32
	if ioctl(f, 0x80000000|uintptr(len(a)*4)<<16|'E'<<8|uintptr(0x40+axis), unsafe.Pointer(&a)) != nil {
		return 0, 0
	}
	return int(a[1]), int(a[2])
}

func openDevice() (func([]uint32), <-chan input, error) {
	// Keep the console's cursor and messages off the picture.
	if tty, err := os.OpenFile("/dev/tty0", os.O_RDWR, 0); err == nil {
		syscall.Syscall(syscall.SYS_IOCTL, tty.Fd(), setConsole, graphics)
	}
	fb, err := openFramebuffer()
	if err != nil {
		return nil, nil, err
	}
	inputs := make(chan input, 256)
	go watch(fb, inputs)
	return fb.show, inputs, nil
}

// watch looks for input devices once a second: the touch panel's driver may come after this program, and keyboards come and go.
func watch(fb *framebuffer, inputs chan<- input) {
	var mu sync.Mutex
	open := map[string]bool{}
	for {
		for i := range deviceCount {
			path := fmt.Sprintf("/dev/input/event%d", i)
			mu.Lock()
			known := open[path]
			mu.Unlock()
			if known {
				continue
			}
			f, err := os.Open(path)
			if err != nil {
				continue
			}
			read := reader(fb, f)
			if read == nil {
				f.Close()
				continue
			}
			mu.Lock()
			open[path] = true
			mu.Unlock()
			go func() {
				events(f, func(kind, code, value int) { read(kind, code, value, func(in input) { inputs <- in }) })
				f.Close()
				mu.Lock()
				delete(open, path)
				mu.Unlock()
			}()
		}
		time.Sleep(time.Second)
	}
}

// events reads F until the device is gone.
func events(f *os.File, take func(kind, code, value int)) {
	buf := make([]byte, 64*eventSize)
	for {
		n, err := f.Read(buf)
		if err != nil {
			return
		}
		for b := buf[:n]; len(b) >= eventSize; b = b[eventSize:] {
			take(int(binary.LittleEndian.Uint16(b[16:])), int(binary.LittleEndian.Uint16(b[18:])), int(int32(binary.LittleEndian.Uint32(b[20:]))))
		}
	}
}

type reading func(kind, code, value int, send func(input))

// reader is how the events of F are read, or nil for a device that is none of ours.
func reader(fb *framebuffer, f *os.File) reading {
	keys, abs, rel := bits(f, evKey), bits(f, evAbs), bits(f, evRel)
	switch {
	case has(abs, mtX) && has(abs, mtY):
		t := newTouch(fb, os.Getenv("PIANO_UI_TOUCH"))
		t.x0, t.x1 = span(f, mtX)
		t.y0, t.y1 = span(f, mtY)
		if t.x1 <= t.x0 || t.y1 <= t.y0 {
			return nil
		}
		return t.read
	case has(keys, keyA) && has(keys, keyEnter):
		return (&keyboard{}).read
	case has(rel, relX) && has(rel, relY) && has(keys, btnLeft):
		return readMouse
	case has(keys, volumeUp) || has(keys, volumeDown) || has(keys, power):
		return func(kind, code, value int, send func(input)) {
			if name := buttons[code]; kind == evKey && name != "" && value < 2 {
				send(input{kind: [2]string{"up", "down"}[value], key: name})
			}
		}
	}
	return nil
}

func readMouse(kind, code, value int, send func(input)) {
	switch {
	case kind == evRel && code == relX:
		send(input{kind: "rel", x: value})
	case kind == evRel && code == relY:
		send(input{kind: "rel", y: value})
	case kind == evKey && code == btnLeft && value == 1:
		send(input{kind: "button"})
	case kind == evKey && code == btnLeft && value == 0:
		send(input{kind: "release"})
	}
}

// touch follows the first finger on the panel; what others do meanwhile counts for nothing.
type touch struct {
	fb                  *framebuffer
	x0, x1, y0, y1      int
	swap, flipX, flipY  bool
	slot, finger        int // finger: the slot that is followed, -1 for none
	x, y                int
	isDown, wasDown, at bool
}

func newTouch(fb *framebuffer, how string) *touch {
	return &touch{fb: fb, finger: -1, swap: strings.Contains(how, "swap"), flipX: strings.Contains(how, "flipx"), flipY: strings.Contains(how, "flipy")}
}

func (t *touch) read(kind, code, value int, send func(input)) {
	switch {
	case kind == evAbs && code == slotCode:
		t.slot = value
	case kind == evAbs && code == mtTrack && value >= 0:
		if t.finger < 0 {
			t.finger, t.isDown = t.slot, true
		}
	case kind == evAbs && code == mtTrack:
		if t.finger == t.slot {
			t.finger, t.isDown = -1, false
		}
	case kind == evAbs && code == mtX && (t.finger < 0 || t.finger == t.slot):
		t.x, t.at = value, true
	case kind == evAbs && code == mtY && (t.finger < 0 || t.finger == t.slot):
		t.y, t.at = value, true
	case kind == evKey && code == btnTouch: // a panel without tracking numbers
		if value == 0 {
			t.finger = -1
		}
		t.isDown = value != 0
	case kind == evSyn && code == 0:
		x, y := t.point()
		switch {
		case t.isDown && !t.wasDown:
			send(input{kind: "press", x: x, y: y})
		case !t.isDown && t.wasDown:
			send(input{kind: "release"})
		case t.isDown && t.at:
			send(input{kind: "move", x: x, y: y})
		}
		t.wasDown, t.at = t.isDown, false
	}
}

// point is where the finger is, in units. The panel reports in the frame of the framebuffer, which may be turned.
func (t *touch) point() (int, int) {
	x, y := float64(t.x-t.x0)/float64(t.x1-t.x0), float64(t.y-t.y0)/float64(t.y1-t.y0)
	if t.swap {
		x, y = y, x
	}
	if t.flipX {
		x = 1 - x
	}
	if t.flipY {
		y = 1 - y
	}
	switch t.fb.turn {
	case 1:
		x, y = 1-y, x
	case 2:
		x, y = 1-x, 1-y
	case 3:
		x, y = y, 1-x
	}
	return int(clamp(x) * (unitsW - 1)), int(clamp(y) * (unitsH - 1))
}
