// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"fmt"
	"regexp"
	"strings"
)

// forms are the fields somebody types in.
type forms struct {
	field            string // the one that gets what is typed
	user, pass       string
	ssid, psk, proxy string
	tried            string
	proxied          bool // the proxy's field is open
	hidden           bool
	capital, symbols bool
}

var goodUser = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)

func (u *ui) value() *string {
	return map[string]*string{"user": &u.user, "pass": &u.pass, "psk": &u.psk, "proxy": &u.proxy}[u.field]
}

// type_ gives TEXT to the field; \b takes a character away.
func (u *ui) type_(text string) {
	v := u.value()
	if v == nil {
		return
	}
	u.stale = true
	for _, r := range text {
		switch {
		case r == '\b':
			if all := []rune(*v); len(all) > 0 {
				*v = string(all[:len(all)-1])
			}
		case r >= ' ' && len(*v) < 200:
			*v += string(r)
		}
	}
}

func (u *ui) input(name, label string, at rect, secret bool) {
	u.line(at.x, at.y+18, at.w, label, style{26, 1, false, soft})
	box := rect{at.x, at.y + 46, at.w, 92}
	edge := white
	if u.field == name && u.focus == "" {
		edge = green
	}
	u.c.frame(box, edge, white, 4, 14)
	u.put(spot{id: "field:" + name, at: box, field: true, act: func() { u.field, u.stale = name, true }})
	text := *map[string]*string{"user": &u.user, "pass": &u.pass, "psk": &u.psk, "proxy": &u.proxy}[name]
	room := at.w - 64
	if secret {
		show := u.t("隐藏", "Hide")
		if u.hidden {
			show, text = u.t("显示", "Show"), strings.Repeat("•", len([]rune(text)))
		}
		room -= 90
		to := rect{box.x + box.w - 110, box.y + 8, 100, 76}
		u.centred(to, show, style{24, 1, false, green})
		u.put(spot{id: "show:" + name, at: to, act: func() { u.hidden, u.stale = !u.hidden, true }})
	}
	s := style{30, 1, false, ink}
	all := []rune(text)
	for len(all) > 0 && u.c.width(string(all), s) > room {
		all = all[1:] // the end of it is what is being typed
	}
	wide := u.line(box.x+28, box.y+46, room+8, string(all), s)
	if u.field == name && u.focus == "" && u.ms/500%2 == 0 {
		u.c.box(rect{box.x + 30 + wide, box.y + 26, 3, 40}, green, corners{})
	}
}

// The name and the password of macOS.

func (u *ui) account() {
	userOK := goodUser.MatchString(u.user)
	ready := userOK && u.pass != ""
	u.side(side{percent: -1, step: 1, back: u.do("back"), title: u.t("设置登录账户", "Create your account"),
		lead: u.t("装好后用它登录 macOS。", "The name and password for macOS."), next: u.t("继续", "Continue"), off: !ready, act: func() {
			if ready {
				u.ask(object{"action": "account", "user": u.user, "password": u.pass, "confirm": u.pass}, u.t("请稍等…", "One moment…"))
			}
		}})
	u.input("user", u.t("用户名", "Name"), rect{rightX, 80, rightW, 138}, false)
	u.input("pass", u.t("密码", "Password"), rect{rightX, 242, rightW, 138}, true)
	hint, col := u.t("记住这个密码，忘了就只能重装。", "Remember this password: without it, macOS has to be installed again."), soft
	switch fault := u.msg.str("error"); {
	case u.user != "" && !userOK:
		hint, col = u.t("用户名要用小写字母开头，只能有小写字母、数字和下划线，最多 31 位。", "Start with a small letter; only small letters, digits and underscores, 31 at most."), red
	case fault == "reserved":
		hint, col = u.t("这个名字系统自己要用，换一个吧。", "macOS uses this name itself. Choose another."), red
	case fault == "user":
		hint, col = u.t("这个名字不能用，换一个吧。", "This name cannot be used. Choose another."), red
	case fault != "":
		hint, col = u.t("这个密码不能用，换一个吧。", "This password cannot be used. Choose another."), red
	case u.pass == "":
		hint = u.t("密码自己定，没有默认密码。", "There is no default password. Only you know it.")
	}
	u.para(rightX, 396, rightW, hint, noteStyle.in(col))
	u.keyboard()
}

// The network.

func (u *ui) enterWifi(entering bool) {
	if at := u.msg.str("connecting"); at != "" {
		u.ssid = at
	}
	if entering {
		u.capital, u.symbols = false, false
	}
	if u.network(u.ssid) == nil {
		u.ssid, u.psk = "", ""
	}
	u.toField()
}

// toField is the field the chosen network needs: none for an open one.
func (u *ui) toField() {
	if n := u.network(u.ssid); n != nil && n.yes("secure") {
		u.field = "psk"
	} else if u.field != "proxy" {
		u.field = ""
	}
}

func (u *ui) network(ssid string) object {
	for _, v := range u.msg.list("networks") {
		if n, ok := v.(map[string]any); ok && ssid != "" && object(n).str("ssid") == ssid {
			return n
		}
	}
	return nil
}

func (u *ui) wifi() {
	chosen, connecting := u.network(u.ssid), u.msg.str("connecting")
	need := 8 - len(u.psk)
	secure := chosen.yes("secure")
	s := side{percent: -1, step: -1, back: u.do("back"), title: u.t("连接 Wi-Fi", "Connect to Wi-Fi"), next: u.t("连接", "Connect"),
		lead: u.t("安装时要联网下载文件。", "The installation downloads files."),
		off:  chosen == nil || secure && need > 0, act: func() {
			u.tried = u.ssid
			u.ask(object{"action": "wifi_connect", "ssid": u.ssid, "psk": u.psk, "proxy": u.proxy}, u.t("正在连接…", "Connecting…"))
		}}
	if u.flow {
		s.step = 2
	}
	if mib := u.msg.num("download_mib"); mib >= 1024 {
		s.lead = fmt.Sprintf(u.t("大约要下载 %.0f GB。", "About %.0f GB to download."), mib/1024)
	} else if mib > 0 {
		s.lead = fmt.Sprintf(u.t("大约要下载 %.0f MB。", "About %.0f MB to download."), mib)
	}
	if connecting != "" {
		s.next, s.off = u.t("正在连接…", "Connecting…"), true
	}
	u.side(s)

	const w = (rightW - 40) / 2
	bottom := foot
	if u.field != "" {
		bottom = keysTop - 20
	}
	u.line(rightX, 70, w, u.t("选择 Wi-Fi", "Choose a network"), headStyle)
	u.plain("scan", rightX+w+24, 34, true, u.t("刷新", "Refresh"), u.do("wifi_scan"))
	nets := u.msg.list("networks")
	if len(nets) == 0 {
		u.para(rightX, 130, w, u.t("没找到 Wi-Fi，点“刷新”再试试。", "No networks found. Tap Refresh to look again."), noteStyle)
	}
	u.list("nets", rect{rightX, 112, w, bottom - 112}, false, func(y int) int {
		for _, v := range nets {
			m, _ := v.(map[string]any)
			n := object(m)
			ssid := n.str("ssid")
			if ssid == "" {
				continue
			}
			id := "net:" + ssid
			at := rect{rightX, y, w, 88}
			edge, face := white, white
			if u.down(id) {
				edge, face = dim, dim
			}
			if ssid == u.ssid {
				edge = green
			}
			u.c.frame(at, edge, face, 4, 14)
			tag := u.t("无密码", "Open")
			if n.yes("secure") {
				tag = ""
			}
			tagW := u.c.width(tag, noteStyle)
			u.line(at.x+28, y+44, w-28-64-tagW-28, ssid, style{28, 1, true, ink})
			if tag != "" {
				u.line(at.x+w-72-tagW, y+44, tagW+4, tag, noteStyle)
			}
			for i := range 4 {
				col := rule
				if float64(i) < n.num("signal") {
					col = ink
				}
				u.c.box(rect{at.x + w - 60 + i*10, y + 56 - 7*(i+1), 6, 7 * (i + 1)}, col, all(2))
			}
			u.put(spot{id: id, at: at, act: func() {
				if u.ssid != ssid {
					u.ssid, u.psk = ssid, ""
				}
				u.focus = ""
				u.field = ""
				u.toField()
				u.stale = true
			}})
			y += 100
		}
		return y - 12
	})

	x, y := rightX+w+40, 56
	if chosen != nil && secure {
		u.input("psk", u.ssid+u.t(" 的密码", ": password"), rect{x, y, w, 138}, true)
		y += 138 + 14
	}
	fault := map[string]string{
		"auth":    u.t("密码不对，再输一次。", "The password is not right."),
		"dhcp":    u.t("连上了，但上不了网。再试一次，或换一个 Wi-Fi。", "Connected, but no address was given."),
		"dns":     u.t("连上了，但打不开网址。换一个 Wi-Fi，或者用 IP 地址填代理。", "Connected, but this network finds no addresses. Choose another, or enter a proxy by its IP address."),
		"proxy":   u.t("代理连不上，检查一下地址和端口。", "The proxy does not answer. Check its address and port."),
		"timeout": u.t("等太久没连上，再试一次。", "It took too long. Try again."),
	}[u.msg.str("error")]
	switch {
	case fault != "" && connecting == "" && !u.busy():
		y = u.para(x, y, w, fault, noteStyle.in(red)) + 8
	case chosen == nil:
	case !secure:
		y = u.para(x, y, w, u.t("这个 Wi-Fi 不用密码。", "This network needs no password."), noteStyle) + 8
	case need > 0:
		y = u.para(x, y, w, fmt.Sprintf(u.t("密码至少 8 位，还差 %d 位。", "At least 8 characters; %d to go."), need), noteStyle) + 8
	}
	if u.proxied || u.proxy != "" {
		u.input("proxy", u.t("代理（地址:端口）", "Proxy, host:port"), rect{x, y, w, 138}, false)
	} else if chosen != nil { // it goes with a network
		u.plain("proxy", x-24, y, false, u.t("使用代理", "Use a proxy?"), func() { u.proxied, u.field, u.focus, u.stale = true, "proxy", "", true })
	}
	if u.field != "" {
		u.keyboard()
	}
}

// The keyboard on the screen.

const keysTop = unitsH - 40 - 5*78 - 4*10

func (u *ui) keyboard() {
	type key struct {
		face, text string
		grow       float64
		act        func()
	}
	letters := func(s string) (row []key) {
		for _, r := range s {
			text := string(r)
			if u.capital {
				text = strings.ToUpper(text)
			}
			row = append(row, key{text, text, 1, nil})
		}
		return row
	}
	back := key{u.t("删除", "Delete"), "\b", 1.5, nil}
	signs := key{u.t("符号", "#+="), "", 1.5, func() { u.symbols, u.stale = !u.symbols, true }}
	space := key{u.t("空格", "Space"), " ", 6, nil}
	shift := key{u.t("大写", "Shift"), "", 1.5, func() { u.capital, u.stale = !u.capital, true }}
	rows := [][]key{letters("1234567890"), letters("qwertyuiop"), letters("asdfghjkl"),
		append(append([]key{shift}, letters("zxcvbnm")...), back), append([]key{signs, space}, letters(".-_")...)}
	if u.symbols {
		signs.face, space.grow = "abc", 4
		rows = [][]key{letters("1234567890"), letters("!@#$%^&*()"), letters(`-_=+[]{}/\`),
			append(append([]key{signs}, letters(`.,:;?~'"`)...), back), append(append(letters("`|"), space), letters("<>")...)}
	}
	const x0, width, gap = sideW + 40, unitsW - sideW - 80, 10
	y := keysTop
	for _, row := range rows {
		sum := 0.
		for _, k := range row {
			sum += k.grow
		}
		room, x := float64(width-gap*(len(row)-1)), float64(x0)
		for i, k := range row {
			w := room * k.grow / sum
			at := rect{int(x + .5), y, int(x+w+.5) - int(x+.5), 78}
			id := fmt.Sprintf("key:%d:%d", y, i)
			face, col := white, ink
			if k.act != nil || k.text == "\b" {
				face, col = dark, white
			}
			if k.face == shift.face && u.capital {
				face = green
			}
			if u.down(id) {
				face = rule2
			}
			u.c.box(at, face, all(10))
			u.centred(at, k.face, style{28, 1, false, col})
			act := k.act
			if act == nil {
				act = func() { u.focus = ""; u.type_(k.text) }
			}
			u.put(spot{id: id, at: at.grown(gap / 2), act: act, again: k.text == "\b", quiet: true})
			x += w + gap
		}
		y += 78 + gap
	}
}
