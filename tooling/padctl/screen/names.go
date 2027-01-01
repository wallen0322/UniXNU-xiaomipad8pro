// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"fmt"
	"strconv"
	"strings"
)

func itoa(n int) string { return strconv.Itoa(n) }

type name struct{ zh, en string }

func (u *ui) named(table map[string]name, id string) string {
	if n, ok := table[id]; ok {
		return u.t(n.zh, n.en)
	}
	return id
}

var systems = map[string]name{
	"android": {"HyperOS", "HyperOS"}, "windows": {"Windows", "Windows"}, "linux": {"Ubuntu", "Ubuntu"},
	"shared": {"共享空间", "Shared"}, "macos": {"macOS", "macOS"},
}

var contents = map[string]name{
	"android_data":     {"HyperOS 里的应用和数据", "Apps and data in HyperOS"},
	"android_system":   {"HyperOS 系统本身", "The HyperOS system itself"},
	"macos_data":       {"macOS 里的全部数据", "All data in macOS"},
	"windows_data":     {"Windows 的分区", "The Windows partition"},
	"linux_data":       {"Ubuntu 里的全部数据", "All data in Ubuntu"},
	"shared_data":      {"共享空间里的文件", "The files in Shared"},
	"other_partitions": {"其他工具建的分区", "Partitions another tool made"},
	"all":              {"macOS 和平板上的全部数据", "macOS and everything else on this tablet"},
}

var stepNames = map[string]name{
	"check": {"检查", "Check"}, "partition": {"分区", "Partition"}, "download": {"下载", "Download"},
	"assemble": {"组装", "Assemble"}, "boot": {"启动项", "Boot"},
}

// Each in its own language.
var regions = map[string]string{
	"zh_CN": "简体中文（中国大陆）", "zh_TW": "繁體中文（台灣）", "en_US": "English (US)", "en_GB": "English (UK)",
	"ja_JP": "日本語（日本）", "ko_KR": "한국어 (대한민국)",
}

func (u *ui) systemsText(ids []string) string {
	var all []string
	for _, id := range ids {
		all = append(all, u.named(systems, id))
	}
	if len(all) == 0 {
		return u.t("无", "None")
	}
	return strings.Join(all, u.t("、", ", "))
}

func (u *ui) gb(n int) string { return itoa(n) + " GB" }

func (u *ui) minutes(n int) string {
	if n <= 1 {
		return u.t("约 1 分钟", "About a minute")
	}
	return fmt.Sprintf(u.t("约 %d 分钟", "About %d minutes"), n)
}

func clock(seconds int) string { return fmt.Sprintf("%d:%02d", seconds/60, seconds%60) }

const lowBattery = 30

func low(m object) bool { b := m.num("battery"); return b >= 0 && b < lowBattery }

func (u *ui) battery(m object) string {
	b, charging := m.num("battery"), m.yes("charging")
	text := "—"
	if b >= 0 && b <= 100 {
		text = itoa(int(b)) + "%"
	}
	switch {
	case charging:
		text += u.t("，已接电源", ", plugged in")
	case low(m):
		text += u.t("，请接充电器", ", plug in the charger")
	}
	return text
}

// change is the new macOS an update brings, or nothing.
func (u *ui) change() string {
	c := u.msg.obj("change")
	to := c.str("to")
	if to == "" {
		return ""
	}
	if from := c.str("from"); from != "" {
		to = from + " → " + to
	}
	return fmt.Sprintf(u.t("macOS %s，要有两段各 %d GB 的空闲空间", "macOS %s; needs two free pieces of %d GB"), to, int(c.num("gib")))
}
