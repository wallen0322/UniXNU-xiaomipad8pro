// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"fmt"
	"slices"
	"strings"
)

// share is what a system gets of the storage, in GB, and the least it can have.
type share struct {
	id        string
	gb, least int
}

// choice is what was chosen on the storage screen.
type choice struct {
	layout, region string
	shares         []share // macOS last: the rest is its own
	divisible      bool
}

// plan is what the installer offers to choose from: a message of its own, or a part of the first one on a tablet without macOS.
func (u *ui) plan() object {
	if u.name == "welcome" {
		return u.msg.obj("plan")
	}
	return u.msg
}

// option is the layout ID as the installer offers it, or nil.
func (u *ui) option(id string) object {
	for _, v := range u.plan().list("options") {
		if o, ok := v.(map[string]any); ok && object(o).str("id") == id {
			return o
		}
	}
	return nil
}

func (u *ui) choose(layout string) {
	u.layout, u.shares, u.divisible = layout, nil, false
	for _, v := range u.option(layout).list("parts") {
		part, ok := v.([]any)
		if !ok || len(part) < 2 {
			break
		}
		id, named := part[0].(string)
		gb, sized := part[1].(float64)
		if !named || !sized {
			break
		}
		s := share{id, int(gb), int(gb)}
		if len(part) > 2 {
			if least, ok := part[2].(float64); ok {
				s.least = int(least)
			}
		}
		u.shares = append(u.shares, s)
	}
	for _, s := range u.shares {
		u.divisible = u.divisible || len(u.shares) > 1 && s.gb > s.least
	}
}

func (u *ui) part(id string) *share {
	for i := range u.shares {
		if u.shares[i].id == id {
			return &u.shares[i]
		}
	}
	return nil
}

// with is the layout the present one becomes when SYSTEM is taken in, or left out.
func (u *ui) with(system string, in bool) string {
	id := ""
	for _, s := range []string{"android", "windows", "linux"} {
		if s == system && in || s != system && slices.Contains(strings.Split(u.layout, "-"), s) {
			id += s + "-"
		}
	}
	return id + "macos"
}

// turn takes SYSTEM in or out; the other sizes stay as they were set, where they still fit.
func (u *ui) turn(system string, in bool) {
	to := u.with(system, in)
	if u.option(to) == nil || to == u.layout {
		return
	}
	old := u.shares
	u.choose(to)
	for _, s := range old {
		if now := u.part(s.id); now != nil && s.id != "macos" && s.id != "shared" {
			u.resize(s.id, s.gb)
		}
	}
	u.stale = true
}

// resize gives SYSTEM as near to GB as it can have; macOS gives or takes the difference.
func (u *ui) resize(system string, gb int) {
	s, rest := u.part(system), u.part("macos")
	if s == nil || rest == nil {
		return
	}
	gb = max(s.least, min(gb, s.gb+rest.gb-rest.least))
	rest.gb += s.gb - gb
	s.gb = gb
	u.stale = true
}

func stepOf(s *share) int {
	if s.least < 16 {
		return 4
	}
	return 16
}

// layouts is the choice of the systems: the first screen on a tablet without macOS, and the one after a clean installation was chosen.
func (u *ui) layouts() {
	first := u.name == "welcome"
	both, alone := u.with("android", true), u.with("android", false)
	canBoth, canAlone := u.option(both) != nil, u.option(alone) != nil
	many := len(u.plan().list("options")) > 1
	s := side{percent: -1, step: 0, back: u.do("back"), next: u.t("下一步", "Next"), act: u.sendLayout,
		title: u.t("选择安装方案", "Choose what to install"),
		lead:  u.t("两种都会清空平板。以后不想用 macOS 了，可以恢复成安卓。", "Both erase this tablet. You can go back to Android later.")}
	if !many && !u.divisible {
		s.title, s.lead = u.t("重装 macOS", "Reinstall macOS"), u.t("只重装 macOS，各系统的空间大小不变。", "The storage of each system stays as it is.")
	} else if !canBoth {
		s.title, s.lead = u.t("安装 macOS", "Install macOS"), u.t("没找到能启动的安卓，所以只能单独装 macOS。安装会清空平板。",
			"This tablet has no Android that starts, so macOS comes alone. This erases the tablet.")
	}
	bottom := foot
	if first {
		dev := u.msg.obj("device")
		s.back = nil
		s.note = fmt.Sprintf(u.t("小米平板 8 Pro\n%d GB 内存，%d GB 存储\n电量 %s", "Xiaomi Pad 8 Pro\n%d GB memory, %d GB storage\nBattery %s"),
			int(max(0, dev.num("ram_gb"))), int(max(0, dev.num("disk_gb"))), u.battery(dev))
		if low(dev) && !dev.yes("charging") {
			s.lead, s.warn = u.t("电量太低，先充到 30% 以上再装。", "The battery is low. Charge it above 30% first."), true
		}
		bottom -= 88
	}
	u.side(s)
	if first {
		u.footer()
	}
	y := 72
	if many && canBoth && canAlone {
		for _, l := range []struct {
			id, name, note string
			on             bool
		}{{"alone", u.t("只装 macOS", "macOS only"), u.t("空间都给 macOS 用", "All the storage for macOS"), false},
			{"both", u.t("macOS 和安卓都要", "macOS and Android"), u.t("开机时选择进哪个系统", "Choose one at every start"), true}} {
			at := rect{rightX, y, rightW, 148}
			chosen := (u.part("android") != nil) == l.on
			edge, face := white, white
			if u.down(l.id) {
				edge, face = dim, dim
			}
			if chosen {
				edge = green
				u.c.frame(at, edge, face, 4, 16)
				u.c.mark(tick, at.x+at.w-88, at.y+at.h/2-26, 52, 3, green)
			} else {
				u.c.frame(at, edge, face, 4, 16)
			}
			u.line(at.x+36, at.y+52, at.w-140, l.name, style{36, 1.3, true, ink})
			u.line(at.x+36, at.y+102, at.w-140, l.note, style{26, 1.5, false, soft})
			u.put(spot{id: l.id, at: at, act: func() { u.turn("android", l.on) }})
			y += at.h + 20
		}
	}
	if s := u.part("android"); s != nil && u.divisible {
		u.line(rightX, y+50, 400, u.t("给安卓多少空间", "Storage for Android"), factStyle.in(ink))
		u.stepper(s, rightX+rightW, y+6)
		y += 100
		u.c.box(rect{rightX, y - 2, rightW, 2}, rule, corners{})
	}
	y = u.link("region", y, 84, u.t("macOS 的语言", "Language of macOS"), regions[u.region], u.open("regions"))
	if u.divisible {
		u.link("sizes", y, 84, u.t("给 Windows、Ubuntu 留空间", "Room for Windows and Ubuntu"), u.others(), u.open("sizes"))
	}
	u.bar(bottom - 127)
}

// others says which systems get room besides macOS and Android.
func (u *ui) others() string {
	var all []string
	for _, id := range []string{"windows", "linux"} {
		if s := u.part(id); s != nil {
			all = append(all, u.named(systems, id)+" "+u.gb(s.gb))
		}
	}
	if len(all) == 0 {
		return u.t("不留", "None")
	}
	return strings.Join(all, u.t("、", ", "))
}

func (u *ui) sendLayout() {
	action := object{"action": "layout", "id": u.layout, "region": u.region}
	if u.divisible {
		sizes := object{}
		for _, s := range u.shares[:len(u.shares)-1] {
			sizes[s.id] = s.gb
		}
		action["sizes"] = sizes
	}
	u.ask(action, u.t("请稍等…", "One moment…"))
}

// stepper ends at X: less, the size, more.
func (u *ui) stepper(s *share, x, y int) {
	by, rest := stepOf(s), u.part("macos")
	button := func(id, sign string, x int, can bool, to int) {
		face, col := white, ink
		if !can {
			col = rule2
		} else if u.down(id) {
			face = dim
		}
		at := rect{x, y, 88, 88}
		u.c.box(at, face, all(14))
		u.c.box(rect{x + 30, y + 42, 28, 4}, col, all(2))
		if sign == "+" {
			u.c.box(rect{x + 42, y + 30, 4, 28}, col, all(2))
		}
		u.say(sign+u.named(systems, s.id), at)
		if can {
			u.put(spot{id: id, at: at, again: true, act: func() { u.resize(s.id, to) }})
		}
	}
	button("less:"+s.id, "−", x-88-180-88, s.gb > s.least, (s.gb-1)/by*by)
	u.centred(rect{x - 88 - 180, y, 180, 88}, u.gb(s.gb), style{32, 1, true, ink})
	button("more:"+s.id, "+", x-88, rest != nil && rest.gb > rest.least, (s.gb/by+1)*by)
}

func faceOf(system string) colour {
	return map[string]colour{"macos": dark, "android": white, "windows": blue, "linux": orange}[system] | 0
}

// bar shows from Y down how the storage is divided.
func (u *ui) bar(y int) {
	if len(u.shares) == 0 {
		return
	}
	total := 0
	for _, s := range u.shares {
		total += s.gb
	}
	room := rightW - 6*(len(u.shares)-1)
	widths, used, widest := make([]int, len(u.shares)), 0, 0
	for i, s := range u.shares {
		widths[i] = max(10, room*s.gb/max(1, total))
		used += widths[i]
		if widths[i] > widths[widest] {
			widest = i
		}
	}
	widths[widest] += room - used
	x, legend := rightX, rightX
	small := style{24, 1, false, ink}
	if len(u.shares) > 3 {
		small.size = 20
	}
	for n := range u.shares {
		i := len(u.shares) - 1 - n
		s := u.shares[i]
		col := faceOf(s.id)
		if s.id == "shared" {
			col = rule2
		}
		u.c.box(rect{x, y, widths[i], 72}, col, below(12))
		x += widths[i] + 6
		u.c.box(rect{legend, y + 72 + 24, 20, 20}, col, all(5))
		text := u.named(systems, s.id) + " " + u.gb(s.gb)
		legend += 30 + u.line(legend+30, y+72+34, rightW, text, small) + 26
	}
}

func (u *ui) regions() {
	u.side(side{percent: -1, step: -1, back: u.open(""), title: u.t("macOS 用哪种语言？", "Which language for macOS?"),
		lead: u.t("装好后也能在系统设置里改。", "You can change it later in System Settings.")})
	y := 104
	for _, id := range u.plan().strs("regions") {
		text := regions[id]
		if text == "" {
			text = id
		}
		at := rect{rightX, y, rightW, 96}
		edge, face := white, white
		if u.down("region:" + id) {
			edge, face = dim, dim
		}
		if id == u.region {
			edge = green
		}
		u.c.frame(at, edge, face, 4, 14)
		u.line(at.x+32, at.y+48, at.w-120, text, cardStyle)
		if id == u.region {
			u.c.mark(tick, at.x+at.w-76, at.y+26, 44, 3, green)
		}
		u.put(spot{id: "region:" + id, at: at, act: func() { u.region = id; u.open("")() }})
		y += 108
	}
}

// sizes is every system's share, and the systems that can have one.
func (u *ui) sizes() {
	u.side(side{percent: -1, step: -1, back: u.open(""), title: u.t("给别的系统留空间", "Room for other systems"),
		lead: u.t("这里只是先把空间留出来，Windows 和 Ubuntu 要以后自己装。剩下的都给 macOS。", "macOS gets the rest. Windows and Ubuntu get an empty partition, for you to install later."),
		next: u.t("完成", "Done"), act: u.open("")})
	y := 72
	for _, id := range []string{"android", "windows", "linux", "shared"} {
		s := u.part(id)
		can := id != "shared" && u.option(u.with(id, s == nil)) != nil
		if s == nil && !can {
			continue
		}
		u.line(rightX, y+44, 320, u.named(systems, id), style{30, 1, true, ink})
		note := u.t("还没留", "None")
		if id == "shared" {
			note = u.t("每个系统都能存取", "Open to every system")
		} else if s != nil {
			note = fmt.Sprintf(u.t("最少 %d GB", "At least %d GB"), s.least)
		}
		u.line(rightX, y+88, 320, note, noteStyle)
		x := rightX + rightW
		if can {
			text := u.t("添加", "Add")
			if s != nil {
				text = u.t("不留", "Remove")
			}
			u.pill("turn:"+id, rect{x - 150, y + 22, 150, 88}, text, false, func() { u.turn(id, s == nil) })
		}
		if s != nil && s.gb >= s.least && u.divisible {
			u.stepper(s, x-174, y+22)
		}
		u.c.box(rect{rightX, y + 134, rightW, 2}, rule, corners{})
		y += 144
	}
	u.bar(foot - 127)
}
