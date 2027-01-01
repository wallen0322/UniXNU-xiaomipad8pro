// SPDX-License-Identifier: GPL-2.0-or-later

// Package fastboot asks a tablet in fastboot mode what it is. It can only ask: there is no call here that writes, restarts or switches.
package fastboot

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const patience = 15 * time.Second

// Tablet answers questions: the value of a variable, "" when it does not know it.
type Tablet interface {
	Get(variable string) (string, error)
}

type device struct{ program, serial string }

// Open finds the one tablet in fastboot mode, or the one with SERIAL.
func Open(program, serial string) (Tablet, error) {
	if _, err := exec.LookPath(program); err != nil {
		return nil, errors.New("没找到 fastboot：先运行 brew install --cask android-platform-tools")
	}
	out, err := run(program, "devices")
	if err != nil {
		return nil, fmt.Errorf("fastboot devices 失败：%w", err)
	}
	found := Devices(out)
	if serial != "" {
		for _, s := range found {
			if s == serial {
				return device{program, serial}, nil
			}
		}
		return nil, errors.New("没找到这个序列号的平板")
	}
	switch len(found) {
	case 0:
		return nil, errors.New("没有平板处于 fastboot：关机后按住 电源 + 音量下，用能传数据的线连到 Mac")
	case 1:
		return device{program, found[0]}, nil
	}
	return nil, fmt.Errorf("连了 %d 台设备，用 --serial 选一台：%s", len(found), strings.Join(found, " "))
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

func (d device) Get(variable string) (string, error) {
	out, err := run(d.program, "-s", d.serial, "getvar", variable)
	if value := Value(out, variable); value != "" {
		return value, nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "", fmt.Errorf("平板 %v 没有回答：重新插线或重进 fastboot", patience)
	}
	return "", nil // the bootloader does not know the variable
}

func run(program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	out, err := exec.CommandContext(ctx, program, args...).CombinedOutput()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return string(out), err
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

// Inspect checks what an installation from scratch needs: this product, unlocked, in the bootloader's own fastboot, slot SLOT whole.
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
		return append(out, Finding{Stop, "模式", "这是启动菜单自带的 fastboot，不是平板官方的：关机后按住 电源 + 音量下，出现官方 FASTBOOT 画面再连"}), failure
	}
	expect("机型", name, product, "不是这款平板")
	expect("解锁", get("unlocked"), "yes", "先解锁 Bootloader")
	if strings.EqualFold(get("is-userspace"), "yes") {
		out = append(out, Finding{Stop, "模式", "这是 fastbootd：运行 fastboot reboot bootloader 换到 fastboot"})
	}
	current := strings.TrimPrefix(strings.ToLower(get("current-slot")), "_")
	switch current {
	case slot:
		out = append(out, Finding{OK, "当前槽位", current})
	case "":
		out = append(out, Finding{Unknown, "当前槽位", "平板没回答"})
	default:
		out = append(out, Finding{Note, "当前槽位", current + "：安装前要换到 " + slot})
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
