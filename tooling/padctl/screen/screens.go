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
	case "welcome", "layouts":
		switch {
		case u.name == "welcome" && len(u.plan().list("options")) == 0:
			u.welcome()
		case u.page == "regions":
			u.regions()
		case u.page == "sizes":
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
		u.side(side{percent: -1, step: -1, title: u.t("正在从电脑传文件", "Copying files from the computer"),
			lead: u.t("进度看电脑屏幕，传完这里会自动继续。", "Follow the progress on the computer. This screen goes on by itself.")})
		u.groups([]group{{u.t("传完之前", "Until it is done, do not"), red,
			[]string{u.t("别拔数据线", "unplug the cable"), u.t("别关机，也别重启", "power off or restart")}}}, foot)
	default:
		u.side(side{percent: -1, step: -1, title: u.t("正在检查平板", "Checking the tablet"), lead: u.t("几秒就好。", "A few seconds.")})
	}
}

// The first screen on a tablet with macOS, or an installation that stopped: what it has, and what can be done with it. Without macOS the
// choice of the systems is the first one (layouts).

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
		s.title, s.next = u.t("安装 macOS", "Install macOS"), u.t("下一步", "Next")
		s.lead = u.t("先检查能怎么装，下一步再选。", "What can be installed is checked first.")
	case !installed.yes("finished"):
		if len(modes) > 0 {
			main = modes[0]
		}
		s.title, s.next = u.t("上次没装完", "The last installation did not finish"), u.t("继续安装", "Continue")
		s.lead = u.t("可以接着装，下载过的不用再下。", "Go on from here. What was downloaded is used again.")
		if main == "restore-android" {
			s.title, s.next = u.t("上次没恢复完", "The last restore did not finish"), u.t("继续恢复", "Continue")
			s.lead = u.t("再恢复一次就好。", "Restore once more.")
		}
	case slices.Contains(modes, "update") && (have != version || u.msg.obj("change").str("to") != ""):
		main = "update"
		s.title, s.next = fmt.Sprintf(u.t("有新版本 %s", "Version %s is here"), version), u.t("更新", "Update")
		s.lead = fmt.Sprintf(u.t("现在是 %s。更新不会动你的数据。", "You have %s. An update keeps all data."), have)
	default:
		s.title, s.next = u.t("macOS 已装好", "macOS is installed"), u.t("检查更新", "Check for updates")
		s.lead = fmt.Sprintf(u.t("现在是 %s 版。", "Version %s."), have)
		s.act = u.do("check_update")
	}
	if main != "" {
		s.act = u.mode(main)
	}
	switch check.str("state") {
	case "checking":
		s.lead = u.t("正在检查更新…", "Checking for a new version…")
		s.off = main == ""
	case "up_to_date":
		s.lead = fmt.Sprintf(u.t("已经是最新版 %s。", "%s is the latest version."), check.str("version"))
	case "error":
		s.lead, s.warn = u.t("检查更新失败：", "Could not check: ")+check.str("detail"), true
	}
	u.side(s)

	var cards []func(at rect)
	add := func(id, title, note string, act func()) {
		cards = append(cards, func(at rect) { u.card(id, at, title, note, false, act) })
	}
	hyper := slices.Contains(dev.strs("systems"), "android")
	if low(dev) && hyper {
		add("charge", u.t("先回安卓充电", "Charge in Android first"), u.t("电量太低，充到 30% 以上再来", "Below 30%. Come back with more"), u.do("reboot_android"))
	}
	for _, m := range modes {
		if m == main {
			continue
		}
		switch m {
		case "update":
			add(m, u.t("修复 macOS", "Repair macOS"), u.t("macOS 打不开时试试，数据都会留着", "When macOS does not start. Keeps all data"), u.mode(m))
		case "reinstall-macos":
			add(m, u.t("重装 macOS", "Reinstall macOS"), u.t("只清空 macOS，别的系统不动", "Erases macOS; other systems stay"), u.mode(m))
		case "install":
			add(m, u.t("清空平板重装", "Clean install"), u.t("重新选方案，平板上的数据都会清掉", "Erases the tablet; choose the systems again"), u.mode(m))
		case "restore-android":
			add(m, u.t("恢复成安卓", "Go back to Android"), u.t("不用 macOS 了，变回原来的系统", "Done with macOS? Back to the original system"), u.mode(m))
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
	y = u.row(y, h, u.t("内存 / 存储", "Memory / storage"), fmt.Sprintf("%d GB / %d GB", int(max(0, dev.num("ram_gb"))), int(max(0, dev.num("disk_gb")))), ink)
	col := ink
	if low(dev) {
		col = red
	}
	y = u.row(y, h, u.t("电量", "Battery"), u.battery(dev), col)
	y = u.row(y, h, u.t("装了哪些系统", "Systems"), u.systemsText(dev.strs("systems")), ink)
	if now := boot.str("default"); now != "" && len(choices) > 1 {
		y += 12
		label := u.t("开机默认进", "Starts into")
		if boot.yes("saved") {
			label = u.t("开机默认进（已保存）", "Starts into (saved)")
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
	x, bottom := u.footer(), foot+16
	if installed.yes("finished") {
		x = u.plain("network", x, bottom-72, false, u.t("换网络", "Network"), u.do("change_network"))
		if main == "update" {
			u.plain("check", x, bottom-72, false, u.t("检查更新", "Check for updates"), u.do("check_update"))
		}
	}
	at := bottom - 72 - 12 - len(cards)*(tall+gap) + gap
	for _, draw := range cards {
		draw(rect{rightX, at, rightW, tall})
		at += tall + gap
	}
}

// footer is the last line of a first screen: the language, and the ways out of the installer. It returns where the language ends.
func (u *ui) footer() int {
	y := foot + 16 - 72
	x := u.plain("lang", rightX-24, y, false, u.t("English", "中文"), func() {
		u.en, u.stale = !u.en, true
		value := "zh"
		if u.en {
			value = "en"
		}
		u.send(object{"action": "lang", "value": value})
	})
	left := u.plain("off", rightX+rightW+24, y, true, u.t("关机", "Power off"), u.do("poweroff"))
	left = u.plain("restart", left, y, true, u.t("重启", "Restart"), u.do("reboot"))
	left = u.plain("fastbootd", left, y, true, "fastboot", u.do("reboot_fastbootd"))
	if dev := u.msg.obj("device"); u.msg.obj("installed") == nil && low(dev) && slices.Contains(dev.strs("systems"), "android") {
		u.plain("charge", left, y, true, u.t("回安卓充电", "Charge in Android"), u.do("reboot_android"))
	}
	return x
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
		s.title, s.next = u.t("恢复成安卓", "Go back to Android"), u.t("按住 2 秒恢复", "Hold 2 s to restore")
		s.lead = u.t("平板会变回原来的安卓，空间也都还给它。", "Back to the original Android, with all the storage. ") + minutes + u.t("。", ".")
		all = append(all, group{u.t("会恢复", "Restored"), green, []string{u.t("安卓的启动文件和分区，用安装前的备份", "The original boot files and partitions, from the backup made before the installation")}},
			group{u.t("不会变", "Unchanged"), ink, []string{u.t("Bootloader 还是解锁的，以后还能再装 macOS", "The bootloader stays unlocked, so macOS can be installed again")}})
		keep = nil
	case "update", "update-installer":
		to := u.msg.str("target_version")
		s.title, s.next = u.t("更新 macOS", "Update macOS"), u.t("开始更新", "Update now")
		if mode == "update-installer" {
			s.title = fmt.Sprintf(u.t("更新到 %s", "Update to %s"), to)
			s.lead = u.t("先更新安装器，重启后自动接着更新。", "The new installer comes first; then the tablet restarts and goes on.") + " "
		}
		if s.hold {
			s.next = u.t("按住 2 秒更新", "Hold 2 s to update")
		}
		s.lead += minutes + u.t("。", ".")
	default:
		s.step = 3
		s.title, s.next = u.t("最后确认一下", "Confirm to install"), u.t("按住 2 秒安装", "Hold 2 s to install")
		s.lead = minutes + u.t("。一旦开始，平板上现在的数据就找不回来了。", ". Once it starts, the data on this tablet is gone for good.")
		if mode == "reinstall-macos" {
			s.lead = minutes + u.t("。一旦开始，macOS 里的数据就找不回来了。", ". Once it starts, the data in macOS is gone for good.")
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
		all = append(all, group{u.t("空间怎么分", "Storage"), ink, []string{strings.Join(sizes, u.t("、", ", "))}})
	}
	if c := u.change(); c != "" {
		all = append(all, group{u.t("新系统", "New system"), ink, []string{c}})
	}
	all = append(all, group{u.t("会保留", "Kept"), green, texts(keep)}, group{u.t("以后自己装", "Left for later"), ink, u.reserved()})
	if mode == "install" {
		all = append(all, group{u.t("先备份", "Backed up first"), green, []string{u.t("安卓的启动文件和分区表，以后恢复要用", "The original boot files and partition table, for the way back")}})
	}
	u.side(s)
	bottom := foot
	if share := u.msg.obj("shared_choice"); share.yes("can_merge") {
		title := fmt.Sprintf(u.t("共享空间 %d GB：保留", "Shared, %d GB: kept"), int(share.num("gib")))
		note := u.t("点一下改成清空，空间给系统用", "Tap to merge it into the system's storage")
		if !share.yes("keep") {
			title = fmt.Sprintf(u.t("共享空间 %d GB：清空，给系统用", "Shared, %d GB: erased and merged"), int(share.num("gib")))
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
			out = append(out, u.t("Windows：空间留好了，以后装 ARM64 版", "Windows: a partition for the ARM64 version"))
		case "linux":
			out = append(out, u.t("Ubuntu：空间留好了，安装方法见 ", "Ubuntu: a partition; install it with ")+"github.com/yzddmr6/xiaomipad-8pro-mainline")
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
	s := side{percent: -1, step: -1, title: u.t("没有完成", "It did not finish"), next: u.t("重试", "Try again"), act: u.do("back"),
		lead: u.t("停在这一步：", "Stopped at: ") + u.named(stepNames, u.msg.str("step")), warn: true}
	if stopped {
		s.title, s.next = u.t("上次中途断了", "The last run stopped"), u.t("继续", "Continue")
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
	button("fastbootd", u.t("重启到 fastboot", "Restart into fastboot"), u.t("需要连接电脑", "For a computer"), u.do("reboot_fastbootd"))
	if u.msg.yes("can_reboot_android") {
		button("android", u.t("重启到安卓", "Reboot to Android"), "", u.do("reboot_android"))
	}
	if u.msg.str("log_tail") != "" {
		button("log", u.t("查看日志", "View the log"), "", u.open("log"))
	}
	send := func() { u.send(object{"action": "feedback"}) }
	private := u.t("发之前会去掉序列号、Wi-Fi 名称、账户和密码", "Without serial numbers, network names, accounts and passwords")
	switch u.msg.str("feedback") {
	case "ready":
		button("feedback", u.t("把日志发给开发者", "Send the log to the developer"), private, send)
	case "offline":
		button("feedback", u.t("连上网，把日志发给开发者", "Connect and send the log to the developer"), private, send)
	case "failed":
		button("feedback", u.t("没发出去，再试一次", "It was not sent; try again"), private, send)
	case "sending":
		y -= 40
		u.line(rightX, y+14, rightW, u.t("正在发送日志…", "Sending the log…"), noteStyle)
	case "sent":
		y -= 40
		u.line(rightX, y+14, rightW, u.t("日志已经发出去了", "The log has been sent"), noteStyle)
	}
	u.groups([]group{{u.t("原因", "Reason"), ink, []string{u.detail()}}}, y-10)
}

func (u *ui) log() {
	u.side(side{percent: -1, step: -1, back: u.open(""), title: u.t("安装日志", "Installation log"),
		lead: u.t("最新的在最下面，可以上下拖动。", "The newest is at the bottom. Drag to move.")})
	s := style{20, 1.5, false, ink}
	u.list("log", rect{sideW + 40, 40, unitsW - sideW - 96, unitsH - 80}, true, func(y int) int {
		return u.para(sideW+40, y, unitsW-sideW-96, u.msg.str("log_tail"), s)
	})
}
