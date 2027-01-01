// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"fmt"
	"slices"
	"strings"
)

// build draws the screen of the last message, or a page of this program's own over it.
func (u *ui) build() {
	switch u.name {
	case "welcome":
		u.welcome()
	case "layouts":
		switch u.page {
		case "regions":
			u.regions()
		case "sizes":
			u.sizes()
		default:
			u.layouts()
		}
	case "account":
		u.account()
	case "wifi":
		u.wifi()
	case "confirm":
		u.confirm()
	case "progress":
		u.progress()
	case "done":
		u.done()
	case "error":
		if u.page == "log" {
			u.log()
		} else {
			u.failure()
		}
	case "host_busy":
		u.side(side{percent: -1, step: -1, title: u.t("Mac 正在操作这台平板", "The Mac is working on this tablet"),
			lead: u.t("进度看 Mac 的屏幕，完成后这里会自动继续。", "Follow the progress on the Mac. This screen goes on by itself.")})
		u.groups([]group{{u.t("完成前不要", "Until it is done, do not"), red,
			[]string{u.t("拔下数据线", "unplug the cable"), u.t("关机或重启", "power off or restart")}}}, foot)
	default:
		u.side(side{percent: -1, step: -1, title: u.t("正在检查平板", "Checking the tablet"), lead: u.t("几秒就好。", "A few seconds.")})
	}
}

// The first screen: what this tablet has, and what can be done with it.

func (u *ui) mode(value string) func() {
	return func() {
		u.flow = value == "install" || value == "reinstall-macos"
		u.ask(object{"action": "mode", "value": value}, u.t("请稍等…", "One moment…"))
	}
}

func (u *ui) welcome() {
	dev, installed := u.msg.obj("device"), u.msg.obj("installed")
	version, have := u.msg.str("version"), installed.str("version")
	modes := u.msg.strs("modes")
	check := u.msg.obj("update_check")
	s := side{percent: -1, step: -1}
	main := ""
	switch {
	case installed == nil:
		main = "install"
		s.title, s.next = u.t("装上 macOS", "Put macOS on this tablet"), u.t("开始安装", "Install")
		s.lead = u.t("约 20 分钟。装完随时可以变回 HyperOS。", "About 20 minutes. You can go back to HyperOS at any time.")
	case !installed.yes("finished"):
		if len(modes) > 0 {
			main = modes[0]
		}
		s.title, s.next = u.t("上次没有装完", "The last installation did not finish"), u.t("继续", "Continue")
		s.lead = u.t("接着装就好，已经下载的会再用。", "Go on from here. What was downloaded is used again.")
		if main == "restore-android" {
			s.title, s.lead = u.t("上次没有恢复完", "The last restore did not finish"), u.t("再恢复一次就好。", "Restore once more.")
		}
	case slices.Contains(modes, "update") && (have != version || u.msg.obj("change").str("to") != ""):
		main = "update"
		s.title, s.next = fmt.Sprintf(u.t("有新版本 %s", "Version %s is here"), version), u.t("更新", "Update")
		s.lead = fmt.Sprintf(u.t("现在是 %s。更新会保留全部数据。", "You have %s. An update keeps all data."), have)
	default:
		s.title, s.next = u.t("macOS 已装好", "macOS is installed"), u.t("检查新版本", "Check for updates")
		s.lead = fmt.Sprintf(u.t("版本 %s。", "Version %s."), have)
		s.act = u.do("check_update")
	}
	if main != "" {
		s.act = u.mode(main)
	}
	switch check.str("state") {
	case "checking":
		s.lead = u.t("正在检查新版本…", "Checking for a new version…")
		s.off = main == ""
	case "up_to_date":
		s.lead = fmt.Sprintf(u.t("已经是最新版本 %s。", "%s is the latest version."), check.str("version"))
	case "error":
		s.lead, s.warn = u.t("查不到新版本：", "Could not check: ")+check.str("detail"), true
	}
	u.side(s)

	var cards []func(at rect)
	add := func(id, title, note string, act func()) {
		cards = append(cards, func(at rect) { u.card(id, at, title, note, false, act) })
	}
	hyper := slices.Contains(dev.strs("systems"), "android")
	if low(dev) && hyper {
		add("charge", u.t("先回 HyperOS 充电", "Charge in HyperOS first"), u.t("电量低于 30%，充到 30% 以上再来", "Below 30%. Come back with more"), u.do("reboot_android"))
	}
	for _, m := range modes {
		if m == main {
			continue
		}
		switch m {
		case "update":
			add(m, u.t("修复启动文件", "Repair the boot files"), u.t("数据全部保留", "Keeps all data"), u.mode(m))
		case "reinstall-macos":
			add(m, u.t("重装 macOS", "Reinstall macOS"), u.t("清空 macOS，其他系统不动", "Erases macOS; other systems stay"), u.mode(m))
		case "install":
			add(m, u.t("全新安装", "Clean install"), u.t("清空平板，重新分配空间", "Erases the tablet and divides the storage anew"), u.mode(m))
		case "restore-android":
			add(m, u.t("恢复原厂系统", "Restore the original system"), u.t("不想用 macOS 了，变回 HyperOS", "Done with macOS? Back to HyperOS"), u.mode(m))
		}
	}

	boot := installed.obj("boot")
	choices := boot.strs("systems")
	h, gap, tall := 76, 16, 112
	if len(cards) > 2 {
		h, gap, tall = 64, 12, 100
	}
	if len(cards) > 3 {
		h, tall = 58, 92
	}
	y := 96
	if len(cards) > 2 {
		y = 48
	}
	u.line(rightX, y+20, rightW, u.t("这台平板", "This tablet"), headStyle)
	y += 48
	model := u.t("小米平板 8 Pro", "Xiaomi Pad 8 Pro")
	y = u.row(y, h, u.t("型号", "Model"), model, ink)
	y = u.row(y, h, u.t("内存和存储", "Memory and storage"), fmt.Sprintf("%d GB / %d GB", int(max(0, dev.num("ram_gb"))), int(max(0, dev.num("disk_gb")))), ink)
	col := ink
	if low(dev) {
		col = red
	}
	y = u.row(y, h, u.t("电量", "Battery"), u.battery(dev), col)
	y = u.row(y, h, u.t("现在的系统", "Systems now"), u.systemsText(dev.strs("systems")), ink)
	if len(cards) <= 3 {
		cable := u.t("可以拔掉", "May be unplugged")
		if u.msg.yes("host_cached") {
			cable = u.t("文件已经传完，可以拔掉", "All files are here; may be unplugged")
		}
		y = u.row(y, h, u.t("连 Mac 的线", "Cable to the Mac"), cable, ink)
	}
	if now := boot.str("default"); now != "" && len(choices) > 1 {
		y += 12
		label := u.t("开机进入", "Starts into")
		if boot.yes("saved") {
			label = u.t("开机进入（已保存）", "Starts into (saved)")
		}
		u.line(rightX, y+34, 320, label, factStyle)
		w := 168
		x := rightX + rightW - len(choices)*(w+12) + 12
		for _, id := range choices {
			u.pill("default:"+id, rect{x, y, w, 68}, u.named(systems, id), id == now, func() {
				if id != now {
					u.send(object{"action": "default_system", "value": id})
				}
			})
			x += w + 12
		}
	}
	bottom := foot + 16
	x := u.plain("lang", rightX-24, bottom-72, false, u.t("English", "中文"), func() {
		u.en, u.stale = !u.en, true
		value := "zh"
		if u.en {
			value = "en"
		}
		u.send(object{"action": "lang", "value": value})
	})
	if installed.yes("finished") {
		x = u.plain("network", x, bottom-72, false, u.t("更换网络", "Network"), u.do("change_network"))
		if main == "update" {
			u.plain("check", x, bottom-72, false, u.t("检查新版本", "Check for updates"), u.do("check_update"))
		}
	}
	left := u.plain("off", rightX+rightW+24, bottom-72, true, u.t("关机", "Power off"), u.do("poweroff"))
	left = u.plain("restart", left, bottom-72, true, u.t("重启", "Restart"), u.do("reboot"))
	u.plain("fastbootd", left, bottom-72, true, "fastboot", u.do("reboot_fastbootd"))
	at := bottom - 72 - 12 - len(cards)*(tall+gap) + gap
	for _, draw := range cards {
		draw(rect{rightX, at, rightW, tall})
		at += tall + gap
	}
}

// What an installation will do.

func (u *ui) confirm() {
	mode, minutes := u.msg.str("mode"), u.minutes(int(u.msg.num("minutes")))
	erase, keep := u.msg.strs("erase"), u.msg.strs("keep")
	s := side{percent: -1, step: -1, back: u.do("back"), hold: len(erase) > 0, act: func() {
		u.ask(object{"action": "confirm"}, u.t("正在开始…", "Starting…"))
	}}
	var all []group
	texts := func(ids []string) (out []string) {
		for _, id := range ids {
			out = append(out, u.named(contents, id))
		}
		return out
	}
	all = append(all, group{u.t("会清空", "Erased"), red, texts(erase)})
	switch mode {
	case "restore-android":
		s.title, s.next = u.t("恢复原厂系统", "Restore the original system"), u.t("按住 2 秒恢复", "Hold 2 s to restore")
		s.lead = u.t("平板变回 HyperOS，空间全部还给它。", "Back to HyperOS, with all the storage. ") + minutes + u.t("。", ".")
		all = append(all, group{u.t("会恢复", "Restored"), green, []string{u.t("原厂启动文件和分区，来自安装前的备份", "The original boot files and partitions, from the backup made before the installation")}},
			group{u.t("不会变", "Unchanged"), ink, []string{u.t("Bootloader 保持解锁，以后还能再装 macOS", "The bootloader stays unlocked, so macOS can be installed again")}})
		keep = nil
	case "update", "update-installer":
		to := u.msg.str("target_version")
		s.title, s.next = u.t("更新 macOS", "Update macOS"), u.t("现在更新", "Update now")
		if mode == "update-installer" {
			s.title = fmt.Sprintf(u.t("更新到 %s", "Update to %s"), to)
			s.lead = u.t("先换成新版安装器，再自动重启继续。", "The new installer comes first; then the tablet restarts and goes on.") + " "
		}
		if s.hold {
			s.next = u.t("按住 2 秒更新", "Hold 2 s to update")
		}
		s.lead += minutes + u.t("。", ".")
	default:
		s.step = 3
		s.title, s.next = u.t("确认后开始安装", "Confirm to install"), u.t("按住 2 秒安装", "Hold 2 s to install")
		s.lead = minutes + u.t("。开始之后，平板上现有的数据找不回来。", ". Once it starts, the data on this tablet is gone for good.")
		if mode == "reinstall-macos" {
			s.lead = minutes + u.t("。开始之后，macOS 里的数据找不回来。", ". Once it starts, the data in macOS is gone for good.")
		}
	}
	var sizes []string
	for _, p := range u.msg.list("sizes") {
		if part, ok := p.([]any); ok && len(part) > 1 {
			id, _ := part[0].(string)
			gib, _ := part[1].(float64)
			if id != "" {
				sizes = append(sizes, u.named(systems, id)+" "+u.gb(int(gib)))
			}
		}
	}
	if len(sizes) > 0 && mode != "update" {
		all = append(all, group{u.t("空间", "Storage"), ink, []string{strings.Join(sizes, u.t("、", ", "))}})
	}
	if c := u.change(); c != "" {
		all = append(all, group{u.t("新系统", "New system"), ink, []string{c}})
	}
	all = append(all, group{u.t("会保留", "Kept"), green, texts(keep)}, group{u.t("以后自己装", "Left for later"), ink, u.reserved()})
	if mode == "install" {
		all = append(all, group{u.t("先备份", "Backed up first"), green, []string{u.t("原厂启动文件和分区表，恢复时用", "The original boot files and partition table, for the way back")}})
	}
	u.side(s)
	bottom := foot
	if share := u.msg.obj("shared_choice"); share.yes("can_merge") {
		title := fmt.Sprintf(u.t("共享空间 %d GB：保留", "Shared, %d GB: kept"), int(share.num("gib")))
		note := u.t("点一下改成并入系统空间", "Tap to merge it into the system's storage")
		if !share.yes("keep") {
			title = fmt.Sprintf(u.t("共享空间 %d GB：清空并入系统空间", "Shared, %d GB: erased and merged"), int(share.num("gib")))
			note = u.t("点一下改成保留", "Tap to keep it")
		}
		bottom -= 112
		u.card("shared", rect{rightX, bottom, rightW, 112}, title, note, false, func() { u.send(object{"action": "toggle_shared"}) })
		bottom -= 24
	}
	u.groups(all, bottom)
}

// reserved are the systems whose partitions are made and left empty.
func (u *ui) reserved() (out []string) {
	for _, id := range u.msg.strs("reserved") {
		switch id {
		case "windows":
			out = append(out, u.t("Windows：留好分区，以后装 ARM64 版", "Windows: a partition for the ARM64 version"))
		case "linux":
			out = append(out, u.t("Ubuntu：留好分区，用这个项目安装：", "Ubuntu: a partition; install it with ")+"github.com/yzddmr6/xiaomipad-8pro-mainline")
		}
	}
	return out
}

// An installation that failed.

func (u *ui) detail() string {
	text := u.msg.str("detail")
	// The installer writes some of them in both languages, one after the other.
	if zh, en, both := strings.Cut(text, " / "); both && strings.ContainsFunc(zh, wideRune) && !strings.ContainsFunc(en, wideRune) {
		return u.t(zh, en)
	}
	return text
}

func (u *ui) failure() {
	stopped := u.msg.yes("stopped")
	s := side{percent: -1, step: -1, title: u.t("安装没有完成", "The installation did not finish"), next: u.t("重试", "Try again"), act: u.do("back"),
		lead: u.t("停在：", "Stopped at: ") + u.named(stepNames, u.msg.str("step")), warn: true}
	if stopped {
		s.title, s.next = u.t("上次中途停了", "The last run stopped"), u.t("继续", "Continue")
	}
	u.side(s)
	y := foot
	button := func(id, title, note string, act func()) {
		tall := 88
		if note != "" {
			tall = 112
		}
		y -= tall
		u.card(id, rect{rightX, y, rightW, tall}, title, note, false, act)
		y -= 14
	}
	button("off", u.t("关机", "Power off"), "", u.do("poweroff"))
	button("fastbootd", u.t("进 fastboot", "Restart into fastboot"), u.t("要连着电脑", "For a computer"), u.do("reboot_fastbootd"))
	if u.msg.yes("can_reboot_android") {
		button("android", u.t("重启到 HyperOS", "Restart into HyperOS"), "", u.do("reboot_android"))
	}
	if u.msg.str("log_tail") != "" {
		button("log", u.t("查看日志", "View the log"), "", u.open("log"))
	}
	send := func() { u.send(object{"action": "feedback"}) }
	private := u.t("会先去掉序列号、网络名、账户和密码", "Without serial numbers, network names, accounts and passwords")
	switch u.msg.str("feedback") {
	case "ready":
		button("feedback", u.t("把日志发给开发者", "Send the log to the developer"), private, send)
	case "offline":
		button("feedback", u.t("联网，把日志发给开发者", "Connect and send the log to the developer"), private, send)
	case "failed":
		button("feedback", u.t("没有发出去，再试一次", "It was not sent; try again"), private, send)
	case "sending":
		y -= 40
		u.line(rightX, y+14, rightW, u.t("正在发送日志…", "Sending the log…"), noteStyle)
	case "sent":
		y -= 40
		u.line(rightX, y+14, rightW, u.t("日志已经发给开发者", "The log has been sent"), noteStyle)
	}
	u.groups([]group{{u.t("原因", "Reason"), ink, []string{u.detail()}}}, y-10)
}

func (u *ui) log() {
	u.side(side{percent: -1, step: -1, back: u.open(""), title: u.t("安装日志", "Installation log"),
		lead: u.t("最后发生的在最下面，可以拖动。", "The newest is at the bottom. Drag to move.")})
	s := style{20, 1.5, false, ink}
	u.list("log", rect{sideW + 40, 40, unitsW - sideW - 96, unitsH - 80}, true, func(y int) int {
		return u.para(sideW+40, y, unitsW-sideW-96, u.msg.str("log_tail"), s)
	})
}
