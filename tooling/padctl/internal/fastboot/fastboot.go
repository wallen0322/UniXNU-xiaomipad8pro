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

// Answer is a yes or a no the tablet gave. Anything else it says, or nothing, is neither.
type Answer string

const (
	Silent Answer = ""
	Yes    Answer = "yes"
	No     Answer = "no"
)

func answer(value string) Answer {
	switch a := Answer(strings.ToLower(value)); a {
	case Yes, No:
		return a
	}
	return Silent
}

// Slot is what the tablet says about one of its two slots.
type Slot struct {
	Started Answer `json:"started"` // a system started well from it since it was last made the active one
	Barred  Answer `json:"barred"`  // marked as not to be started
}

// State is what a tablet in fastboot says about itself, as far as an installation depends on it.
type State struct {
	Product   string            `json:"product"`
	Fastbootd bool              `json:"fastbootd"` // Android's recovery answers, and not the bootloader
	Unlocked  Answer            `json:"unlocked"`
	Count     string            `json:"slot_count"`
	Current   string            `json:"current_slot"`
	Slots     map[string]Slot   `json:"slots"`
	Update    string            `json:"snapshot_update_status"`
	Logical   Answer            `json:"target_is_logical"`
	Sizes     map[string]string `json:"partition_sizes"`
}

// Read asks for all of it. A tablet that goes away in the middle is an error, whatever it said before.
func Read(t Tablet, target string) (State, error) {
	var failure error
	get := func(variable string) string {
		if failure != nil {
			return ""
		}
		value, err := t.Get(variable)
		failure = err
		return value
	}
	s := State{Product: get("product"), Slots: map[string]Slot{}, Sizes: map[string]string{}}
	if s.Menu() {
		return s, failure // it has none of the rest
	}
	s.Fastbootd = answer(get("is-userspace")) == Yes
	s.Unlocked = answer(get("unlocked"))
	s.Count = get("slot-count")
	s.Current = strings.TrimPrefix(strings.ToLower(get("current-slot")), "_")
	for _, slot := range []string{"a", "b"} {
		started := answer(get("slot-successful:" + slot))
		if s.Fastbootd {
			started = turn(started)
		}
		s.Slots[slot] = Slot{started, answer(get("slot-unbootable:" + slot))}
	}
	s.Update = strings.ToLower(get("snapshot-update-status"))
	s.Logical = answer(get("is-logical:" + target))
	for _, p := range []string{target, "userdata", "macos", "macos_data"} {
		if size := get("partition-size:" + p); size != "" {
			s.Sizes[p] = size
		}
	}
	return s, failure
}

// turn is what fastbootd means by its answer to slot-successful. Since Android 14 it says "no" for a slot that started well, and "yes" for
// one that did not and for one it could not read (AOSP system/core fastboot/device/variables.cpp GetSlotSuccessful, since 6befe78c3ca8).
// The fastbootd of OS4.0.5.0.XPYCNXM and OS4.0.6.0.XPYCNXM does the same, by its machine code and as a tablet answered. One that is right
// again would say "yes" for the slot Android has just left: that is a slot not known to start here, and stops.
func turn(said Answer) Answer {
	switch said {
	case Yes:
		return No
	case No:
		return Yes
	}
	return Silent
}

// Menu is whether UniXNU's boot menu answers, whose fastboot cannot do what the tablet's does.
func (s State) Menu() bool { return strings.HasSuffix(strings.ToLower(s.Product), "-uefi") }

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
	SlotOnly    bool // it stands in the way of a start from the other slot, and not of one from memory
}

func (f Finding) String() string {
	level := f.Level.String()
	if f.SlotOnly && f.Level >= Unknown {
		level = "不换槽"
	}
	return fmt.Sprintf("[%s] %s：%s", level, f.What, f.Found)
}

var hex = regexp.MustCompile(`^(0[xX])?[0-9a-fA-F]+$`)

const silent = "平板没回答"

// MacOnly is how many GiB an installation of macOS alone leaves for Android's data (tooling/persist/layout_pad2.py USERDATA_GIB_MIN).
const MacOnly = 16

// Judge checks what an installation from scratch needs: this product, unlocked, with a whole Android in HOME, the active slot.
//
// In fastbootd the installer goes into the boot partition of TARGET, which is then made the active slot: XBL, ABL and the trusted system come
// from there at the next start, and with them the bootloader's own fastboot. So both slots must be known to start, and an answer that is
// missing stops as much as a wrong one.
func (s State) Judge(product, home, target string) []Finding {
	var out []Finding
	slotOnly := false // what follows only bears on a start from the other slot
	add := func(level Level, what, found string) { out = append(out, Finding{level, what, found, slotOnly}) }
	expect := func(what, value, want, advice string) {
		switch {
		case value == "":
			add(Unknown, what, silent)
		case strings.EqualFold(value, want):
			add(OK, what, value)
		default:
			add(Stop, what, value+"："+advice)
		}
	}
	if s.Menu() {
		add(Stop, "模式", "这是启动菜单自带的 fastboot，装不了系统：先进安卓，打开 USB 调试再连")
		return out
	}
	expect("机型", s.Product, product, "不是这款平板")
	expect("解锁", string(s.Unlocked), "yes", "先解锁 Bootloader")
	switch s.Current {
	case "":
		add(Unknown, "当前槽位", silent)
	case home:
		add(OK, "当前槽位", s.Current)
	case target:
		add(Stop, "当前槽位", s.Current+"：上次安装停在这里时，运行 padctl back。"+Move(home))
	default:
		add(Stop, "当前槽位", s.Current)
	}
	// Android marks the slot an update goes to before it writes there: until the update ends, its boot firmware may be half written.
	half := "标着不能启动，里面可能是没装完的系统更新：先回 HyperOS 把更新装完"
	if s.Fastbootd {
		add(OK, "模式", "fastbootd")
		expect("槽位 "+home+" 停用", string(s.Slots[home].Barred), "no", half)
		expect("系统更新", s.Update, "none", "先回 HyperOS 等更新合并完")
		slotOnly = true
		expect("槽位 "+home+" 能启动", string(s.Slots[home].Started), "yes", "没有正常启动过的标记。安卓进桌面几分钟后会补上")
		// Coming back from the other slot by set_active takes HOME's mark of a good start away, and only Android sets it again: without an
		// Android the bootloader would start HOME seven times and then stop.
		switch data, err := s.Bytes("userdata"); {
		case err != nil:
			add(Unknown, "装着安卓", silent)
		case data <= MacOnly<<30:
			add(Stop, "装着安卓", "看着只有 macOS。万一要把槽位换回来，启动标记没有安卓能补")
		default:
			add(OK, "装着安卓", "yes")
		}
		expect("槽位数", s.Count, "2", "不是 A/B 两个槽位")
		// The same mark is there after an update that is complete: Android then marks the slot it came from (AOSP update_engine,
		// cleanup_previous_update_action.cc). Nothing fastbootd answers tells the two apart.
		expect("槽位 "+target+" 停用", string(s.Slots[target].Barred), "no",
			"标着不能启动。安卓更新完会这样标，更新写到一半也会这样标，在这里分不出来")
		expect("槽位 "+target+" 能启动", string(s.Slots[target].Started), "yes", "没有它正常启动过的标记")
		expect("boot_"+target+" 在动态分区里", string(s.Logical), "no", "不是真正的启动分区")
		slotOnly = false
	} else {
		if s.Slots[home].Barred == Yes {
			add(Stop, "槽位 "+home, half)
		}
		if s.Update != "" && s.Update != "none" {
			add(Stop, "系统更新", s.Update+"：先回 HyperOS 等更新合并完")
		}
	}
	if size := s.Sizes["userdata"]; size != "" {
		add(Note, "安卓数据分区", gib(size))
	}
	for _, p := range []string{"macos", "macos_data"} { // mccding's installer, lenzhang's
		if size := s.Sizes[p]; size != "" {
			add(Note, "已有 macOS 分区", p+" "+gib(size))
		}
	}
	return out
}

// Bytes is the size of PARTITION. Fastboots give it in hexadecimal, with or without 0x.
func (s State) Bytes(partition string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(strings.ToLower(s.Sizes[partition]), "0x"), 16, 64)
	if err != nil {
		return 0, fmt.Errorf("读不到 %s 的大小：%q", partition, s.Sizes[partition])
	}
	return n, nil
}

// gib is a partition's size for people.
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

// ReadyFromMemory is Ready for an installer that starts from memory: the other slot is not used then.
func ReadyFromMemory(all []Finding) bool {
	for _, f := range all {
		if f.Level >= Unknown && !f.SlotOnly {
			return false
		}
	}
	return true
}
