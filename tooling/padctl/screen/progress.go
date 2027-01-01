// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"fmt"
	"math"
)

// running is an installation under way, as the last message told it.
type running struct {
	overall  float64 // of the whole, 0 to 1; it never goes back
	stages   []stage
	at       int64 // when the message came
	stopping bool  // the network is being changed
	end      int64 // when the tablet restarts by itself
}

type stage struct {
	id, state   string
	part, shown float64 // of its key: what it is, and what the picture has reached
	took        int     // seconds, -1: not known
}

func (u *ui) advance(m object, entering bool) {
	if entering {
		u.overall, u.stages, u.stopping = 0, nil, false
	}
	u.at = u.ms
	part := m.num("fraction")
	if part < 0 || part > 1 {
		part = m.num("percent") / 100
	}
	u.overall = clamp(math.Max(part, u.overall))
	var all []stage
	active := false
	for i, v := range m.list("steps") {
		raw, _ := v.(map[string]any)
		o := object(raw)
		s := stage{id: o.str("id"), state: o.str("state"), took: int(o.num("elapsed_s"))}
		switch s.state {
		case "done":
			s.part = 1
		case "active":
			active = active || s.id == "download"
			took, left := o.num("elapsed_s"), o.num("step_eta_s")
			switch {
			case o.num("total_bytes") > 0:
				s.part = math.Max(0, o.num("done_bytes")) / o.num("total_bytes")
			case took >= 0 && left >= 0 && took+left > 0:
				s.part = took / (took + left)
			case took >= 0 && o.num("est_s") > 0:
				s.part = math.Min(.95, took/o.num("est_s"))
			}
			s.part = math.Min(.97, clamp(s.part))
		}
		if i < len(u.stages) && u.stages[i].id == s.id {
			s.shown = u.stages[i].shown
			s.part = math.Max(s.part, math.Min(u.stages[i].part, .97))
		} else if entering {
			s.shown = s.part
		}
		all = append(all, s)
	}
	if len(all) > 0 || entering {
		u.stages = all
	}
	u.stopping = u.stopping && active
}

// flowKeys moves the picture of the keys on by MS milliseconds and says whether it changed.
func (u *ui) flowKeys(ms int64) bool {
	moved := false
	for i := range u.stages {
		s := &u.stages[i]
		if d := s.part - s.shown; d > .001 {
			s.shown += math.Max(d*math.Min(1, float64(ms)/180), math.Min(d, .001))
			moved = true
		} else {
			s.shown = s.part
		}
	}
	return moved
}

func (u *ui) behind() bool {
	for _, s := range u.stages {
		if s.part-s.shown > .001 {
			return true
		}
	}
	return false
}

// both is a text the installer gives in two languages, or in one.
func (u *ui) both(key string) string {
	if s := u.msg.str(key); s != "" {
		return s
	}
	o := u.msg.obj(key)
	if s := o.str(u.t("zh", "en")); s != "" {
		return s
	}
	return o.str(u.t("en", "zh"))
}

func (u *ui) progress() {
	s := side{percent: int(u.overall*100 + 1e-9), step: -1}
	switch u.msg.str("mode") {
	case "restore-android":
		s.title = u.t("正在恢复", "Restoring")
	case "update", "update-installer":
		s.title = u.t("正在更新", "Updating")
	default:
		s.title = u.t("正在安装", "Installing")
	}
	if left := u.msg.num("eta_s"); left >= 0 {
		left -= float64(u.ms-u.at) / 1000
		if left < 60 {
			s.lead = u.t("不到 1 分钟了", "Less than a minute left")
		} else {
			s.lead = fmt.Sprintf(u.t("还要约 %d 分钟", "About %d min left"), int(math.Ceil(left/60)))
		}
	} else {
		s.lead = u.t("正在估算时间…", "Working out the time…")
	}
	s.note = u.t("可以拔掉连 Mac 的线。\n完成前不要关机。", "The cable to the Mac may be unplugged. Do not power off.")
	if low(u.msg) {
		s.note = u.t("电量不到 30%，接着充电器。\n完成前不要关机。", "Below 30%: keep the charger connected and do not power off.")
	}
	s.note += "\n" + u.t("电量 ", "Battery ") + u.battery(u.msg)
	s.more = func(y, end int) {
		for _, v := range u.msg.list("steps") {
			raw, _ := v.(map[string]any)
			o := object(raw)
			if o.str("state") != "active" {
				continue
			}
			if o.str("id") == "download" {
				at := rect{sideX, end - 84, sideIn, 84}
				text, face, letters := u.t("更换网络或代理", "Change network or proxy"), later, white
				if u.stopping {
					text, letters = u.t("正在停止下载…", "Stopping the download…"), rule2
				} else if u.down("network") {
					face = soft
				}
				u.c.box(at, face, all(14))
				u.centred(at, text, style{26, 1, false, letters})
				if !u.stopping {
					u.put(spot{id: "network", at: at, act: func() { u.stopping, u.stale = true, true; u.send(object{"action": "change_network"}) }})
				}
				end -= 84 + 16
			}
			y += 20
			if text := u.both("stage"); text != "" && y+40 <= end {
				u.line(sideX, y+20, sideIn, text, style{26, 1, true, white})
				y += 42
			}
			small := style{22, 1.5, false, pale}
			if total := o.num("total_bytes"); total > 0 && y+34 <= end {
				u.line(sideX, y+16, sideIn, bytesText(math.Max(0, o.num("done_bytes")), total, o.num("rate_bps")), small)
				y += 34
			}
			if text := u.both("detail"); text != "" {
				for _, l := range u.c.wrap(text, sideIn, small) {
					if y+33 > end {
						break
					}
					u.line(sideX, y+16, sideIn, l, small)
					y += 33
				}
			}
			break
		}
	}
	u.side(s)
	u.keys(false)
}

func bytesText(done, total, rate float64) string {
	unit, name := float64(1<<30), "GB"
	if total < 1<<30 {
		unit, name = 1<<20, "MB"
	}
	text := fmt.Sprintf("%.1f / %.1f %s", done/unit, total/unit, name)
	switch {
	case rate >= 1e6:
		text += fmt.Sprintf(", %.0f MB/s", rate/1e6)
	case rate >= 0:
		text += fmt.Sprintf(", %.0f KB/s", rate/1e3)
	}
	return text
}

// keys is the progress as the keys of a piano, one for each step.
func (u *ui) keys(done bool) {
	all := u.stages
	if len(all) == 0 && done {
		ids := []string{"check", "partition", "download", "assemble", "boot"}
		switch u.msg.str("mode") {
		case "restore-android":
			ids = []string{"check", "boot", "partition"}
		case "update-installer":
			ids = []string{"check", "download", "boot"}
		}
		for _, id := range ids {
			all = append(all, stage{id: id, took: -1})
		}
	}
	if len(all) == 0 {
		return
	}
	const gap, left = 8, sideW + 8
	width := unitsW - left - 8 - gap*(len(all)-1)
	raw := u.msg.list("steps")
	x := left
	for i, s := range all {
		w := width * (i + 1) / len(all)
		w -= width * i / len(all)
		full := done || s.state == "done" && s.shown >= .999
		tall := unitsH - 58
		if full {
			tall = unitsH - 28 // a key that is down reaches further
		}
		at := rect{x, 0, w, tall}
		u.c.box(at, white, below(22))
		col, letters, small := mint, ink, soft
		part := s.shown
		if full {
			col, letters, small, part = green, white, white, 1
		}
		if h := int(float64(tall*unit)*part + .5); h > 0 {
			u.c.within(rect{at.x, tall - (h+unit-1)/unit, w, (h + unit - 1) / unit}, func() { u.c.box(at, col, below(22)) })
		}
		u.centred(rect{x, tall - 118, w, 40}, u.named(stepNames, s.id), style{30, 1, true, letters})
		note := ""
		if i < len(raw) && !done {
			m, _ := raw[i].(map[string]any)
			o := object(m)
			switch {
			case s.state == "active" && s.took >= 0:
				note = u.t("已用 ", "") + clock(s.took+int(u.ms-u.at)/1000)
			case s.state == "done" && s.took >= 0:
				note = clock(s.took)
			case s.state != "done" && s.state != "active" && o.num("est_s") > 0:
				note = u.minutes(int(math.Ceil(o.num("est_s") / 60)))
			}
		} else if done && s.took >= 0 {
			note = clock(s.took)
		}
		if note != "" {
			u.centred(rect{x, tall - 72, w, 30}, note, style{20, 1, false, small})
		}
		if full {
			u.c.mark(tick, x+w/2-28, tall-196, 56, 3, white)
		}
		x += w + gap
		if i > 0 {
			u.c.box(rect{at.x - gap/2 - 52, 0, 104, 560}, dark, below(14))
		}
	}
}

func (u *ui) done() {
	mode, note := u.msg.str("mode"), u.msg.str("note")
	if note == "" && u.msg.yes("unmarked") {
		note = "unmarked"
	}
	s := side{percent: -1, step: -1, title: u.t("装好了", "Installed"), next: u.t("重启进入 macOS", "Restart into macOS"), act: func() {
		u.end = 0
		u.ask(object{"action": "reboot"}, u.t("正在重启…", "Restarting…"))
	}, lead: u.t("重启后就进入 macOS。", "macOS starts after the restart.")}
	switch mode {
	case "restore-android":
		s.title, s.next = u.t("已恢复原厂系统", "The original system is back"), u.t("重启进入 HyperOS", "Restart into HyperOS")
		s.lead = u.t("重启后像新平板一样设置 HyperOS。", "Set up HyperOS after the restart, like a new tablet.")
	case "update":
		s.title = u.t("更新好了", "Updated")
		s.lead = u.t("重启后就是新版本，数据都在。", "The new version starts after the restart, with all your data.")
	case "update-installer":
		s.title, s.next = u.t("安装器已更新", "The installer is updated"), u.t("重启", "Restart")
		s.lead = u.t("重启后自动继续更新，不用操作。", "The update goes on by itself after the restart.")
	}
	command := ""
	switch note {
	case "slot-b":
		command = "fastboot --set-active=b"
		s.lead = u.t("还差一步，要在电脑上完成。", "One step is left, on a computer.")
	case "inactive":
		command = "fastboot --set-active=a"
		s.lead = u.t("都写好了。还差一步，要在电脑上完成。", "Everything is written. One step is left, on a computer.")
	case "unmarked":
		command = "fastboot --set-active=a"
	}
	if note == "slot-b" || note == "inactive" {
		s.next = u.t("重启到 fastboot", "Restart into fastboot")
	}
	if u.end > 0 {
		s.lead += "\n" + fmt.Sprintf(u.t("%d 秒后自动重启。", "Restarting in %d s."), int((u.end-u.ms+999)/1000))
	}
	u.side(s)
	later := u.reserved()
	if command == "" && len(later) == 0 {
		u.keys(true)
		return
	}
	var all []group
	if command != "" {
		title := u.t("重启后，在电脑上依次运行", "After the restart, run on a computer")
		if note == "unmarked" {
			title = u.t("平板如果停在 fastboot，在电脑上依次运行", "If the tablet stops in fastboot, run on a computer")
		}
		all = append(all, group{title, red, []string{command, "fastboot reboot"}})
	}
	u.groups(append(all, group{u.t("以后自己装", "Left for later"), ink, later}), foot)
}
