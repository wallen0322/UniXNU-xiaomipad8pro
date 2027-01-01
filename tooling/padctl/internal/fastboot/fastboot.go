// SPDX-License-Identifier: GPL-2.0-or-later

// Package fastboot understands what a tablet in fastboot answers and judges whether an installation may start. It runs nothing itself.
package fastboot

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Tablet answers questions: the value of a variable, "" when it does not know it.
type Tablet interface {
	Get(variable string) (string, error)
}

// Devices are the serial numbers in the answer of `fastboot devices`.
func Devices(out string) []string {
	var found []string
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[1] == "fastboot" {
			found = append(found, f[0])
		}
	}
	return found
}

// Move says how Android gets into SLOT.
func Move(slot string) string {
	return "安卓要在 " + slot + " 槽：在平板的系统更新里装一次更新（没有更新时，重装当前版本的完整包），重启后它会换过去"
}

// Value is VARIABLE in the answer of `fastboot getvar`. A name may have a colon of its own (slot-unbootable:a).
func Value(out, variable string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "(bootloader)"))
		if len(line) <= len(variable) || !strings.EqualFold(line[:len(variable)], variable) {
			continue
		}
		if rest := strings.TrimLeft(line[len(variable):], " \t"); strings.HasPrefix(rest, ":") {
			return strings.TrimSpace(rest[1:])
		}
	}
	return ""
}

// Level is how a finding bears on an installation.
type Level int

const (
	OK Level = iota
	Note
	Unknown
	Stop
)

func (l Level) String() string { return [...]string{"通过", "提示", "未知", "停止"}[l] }

// Finding is one checked fact.
type Finding struct {
	Level       Level
	What, Found string
}

var hex = regexp.MustCompile(`^(0[xX])?[0-9a-fA-F]+$`)

// Inspect checks what an installation from scratch needs: this product, unlocked, with a whole Android in SLOT, the active one. In fastbootd
// the installer goes into the other slot, and the tablet falls back to SLOT only when it is marked as started well.
func Inspect(t Tablet, product, slot string) ([]Finding, error) {
	var out []Finding
	var failure error
	get := func(variable string) string {
		if failure != nil {
			return ""
		}
		value, err := t.Get(variable)
		failure = err
		return value
	}
	expect := func(what, value, want, advice string) {
		switch {
		case value == "":
			out = append(out, Finding{Unknown, what, "平板没回答"})
		case strings.EqualFold(value, want):
			out = append(out, Finding{OK, what, value})
		default:
			out = append(out, Finding{Stop, what, value + "：" + advice})
		}
	}
	name := get("product")
	if strings.EqualFold(name, product+"-uefi") { // the boot menu of UniXNU has a fastboot of its own, which cannot do what the tablet's does
		return append(out, Finding{Stop, "模式", "这是启动菜单自带的 fastboot，装不了系统：先进安卓，打开 USB 调试再连"}), failure
	}
	expect("机型", name, product, "不是这款平板")
	expect("解锁", get("unlocked"), "yes", "先解锁 Bootloader")
	written := strings.EqualFold(get("is-userspace"), "yes")
	if written {
		out = append(out, Finding{OK, "模式", "fastbootd"})
	}
	switch current := strings.TrimPrefix(strings.ToLower(get("current-slot")), "_"); current {
	case "":
		out = append(out, Finding{Unknown, "当前槽位", "平板没回答"})
	case slot:
		out = append(out, Finding{OK, "当前槽位", current})
	default:
		out = append(out, Finding{Stop, "当前槽位", current + "：" + Move(slot)})
	}
	if written {
		expect("安卓启动正常", get("slot-successful:"+slot), "yes", "先回安卓桌面等几分钟")
	}
	// Android marks the slot an update goes to before it writes there: until the update ends, its boot firmware may be half written.
	if strings.EqualFold(get("slot-unbootable:"+slot), "yes") {
		out = append(out, Finding{Stop, "槽位 " + slot, "里面是没装完的系统更新：先回 HyperOS 把更新装完"})
	}
	if s := get("snapshot-update-status"); s != "" && !strings.EqualFold(s, "none") {
		out = append(out, Finding{Stop, "系统更新", s + "：先回 HyperOS 等更新合并完"})
	}
	if size := get("partition-size:userdata"); size != "" {
		out = append(out, Finding{Note, "安卓数据分区", gib(size)})
	}
	for _, p := range []string{"macos", "macos_data"} { // mccding's installer, lenzhang's
		if size := get("partition-size:" + p); size != "" {
			out = append(out, Finding{Note, "已有 macOS 分区", p + " " + gib(size)})
		}
	}
	return out, failure
}

// gib is a partition's size for people. Bootloaders give it in hexadecimal, with or without 0x.
func gib(size string) string {
	if !hex.MatchString(size) {
		return size
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(size), "0x"), 16, 64)
	if err != nil {
		return size
	}
	return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
}

// Ready is whether nothing stops an installation and nothing that decides it is unknown.
func Ready(all []Finding) bool {
	for _, f := range all {
		if f.Level >= Unknown {
			return false
		}
	}
	return true
}
