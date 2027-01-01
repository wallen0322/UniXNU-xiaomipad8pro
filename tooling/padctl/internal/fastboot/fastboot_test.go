// SPDX-License-Identifier: GPL-2.0-or-later

package fastboot

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

type answers map[string]string

func (a answers) Get(v string) (string, error) {
	if a[v] == "gone" {
		return "", errors.New("gone")
	}
	return a[v], nil
}

// with is a tablet in fastbootd with a whole Android in a and a slot b that started well, as its fastbootd answers: slot-successful is the
// wrong way round there.
func with(change map[string]string) answers {
	a := answers{"product": "piano", "unlocked": "yes", "slot-count": "2", "current-slot": "a", "slot-unbootable:a": "no", "slot-unbootable:b": "no",
		"slot-successful:a": "no", "slot-successful:b": "no", "is-userspace": "yes", "snapshot-update-status": "none", "is-logical:boot_b": "no",
		"partition-size:boot_b": "0x6000000", "partition-size:userdata": "0x1CF8000000"}
	for k, v := range change {
		a[k] = v
	}
	return a
}

// bootloader is the same tablet in its own fastboot, which answers slot-successful as it is and knows less.
func bootloader(change map[string]string) answers {
	a := with(map[string]string{"is-userspace": "no", "slot-successful:a": "yes", "slot-successful:b": "yes", "is-logical:boot_b": ""})
	for k, v := range change {
		a[k] = v
	}
	return a
}

func judge(t *testing.T, a answers) ([]Finding, string) {
	t.Helper()
	s, err := Read(a, "boot_b")
	if err != nil {
		t.Fatal(err)
	}
	all := s.Judge("piano", "a", "b")
	var said strings.Builder
	for _, f := range all {
		said.WriteString(f.Level.String() + " " + f.What + "：" + f.Found + "\n" + f.String() + "\n")
	}
	return all, said.String()
}

func TestJudge(t *testing.T) {
	type change = map[string]string
	for _, c := range []struct {
		name  string
		a     answers
		ready bool
		says  string
	}{
		{"both slots start", with(nil), true, "通过 槽位 b 能启动"},
		{"capitals, as some bootloaders answer", with(change{"product": "PIANO", "unlocked": "Yes", "current-slot": "_A"}), true, "PIANO"},
		{"another tablet", with(change{"product": "erhai"}), false, "不是这款平板"},
		{"the boot menu's own fastboot", answers{"product": "piano-uefi"}, false, "装不了系统"},
		{"locked", with(change{"unlocked": "no"}), false, "先解锁"},
		{"slot b", with(change{"current-slot": "b"}), false, "装一次更新"},
		{"a third slot", with(change{"current-slot": "c"}), false, "停止 当前槽位"},
		{"one slot only", with(change{"slot-count": "1"}), false, "停止 槽位数"},
		{"a is barred", with(change{"slot-unbootable:a": "yes"}), false, "停止 槽位 a 停用"},
		{"b is barred", with(change{"slot-unbootable:b": "yes"}), false, "[不换槽] 槽位 b 停用：yes"},
		{"a not yet known to start", with(change{"slot-successful:a": "yes"}), false, "停止 槽位 a 能启动"},
		{"b never started, or not read", with(change{"slot-successful:b": "yes"}), false, "停止 槽位 b 能启动"},
		{"an answer that is neither", with(change{"slot-unbootable:b": "maybe"}), false, "未知 槽位 b 停用"},
		{"an update being merged", with(change{"snapshot-update-status": "merging"}), false, "merging"},
		{"an update waiting for its restart", with(change{"snapshot-update-status": "snapshotted"}), false, "snapshotted"},
		{"boot_b is no partition of its own", with(change{"is-logical:boot_b": "yes"}), false, "停止 boot_b"},
		{"macOS alone: no Android to mark a again", with(change{"partition-size:userdata": "0x400000000"}), false, "[不换槽] 装着安卓"},
		{"mccding's macOS on it", with(change{"partition-size:macos": "0x4000000000"}), true, "macos 256.0 GiB"},
		{"lenzhang's macOS on it", with(change{"partition-size:macos_data": "4000000000"}), true, "macos_data 256.0 GiB"},

		{"the bootloader", bootloader(nil), true, "115.9 GiB"},
		{"the bootloader, b is barred: it is not used", bootloader(change{"slot-unbootable:b": "yes"}), true, "通过"},
		{"the bootloader, b active", bootloader(change{"current-slot": "b"}), false, "padctl back"},
		{"the bootloader, half an update in a", bootloader(change{"slot-unbootable:a": "yes"}), false, "没装完"},
		{"the bootloader, an update being merged", bootloader(change{"snapshot-update-status": "merging"}), false, "merging"},
	} {
		if all, said := judge(t, c.a); Ready(all) != c.ready || !strings.Contains(said, c.says) {
			t.Errorf("%s: ready %v\n%s", c.name, Ready(all), said)
		}
	}
	// What decides it and is not answered stops: nothing is taken to be fine.
	for v := range with(nil) {
		if v == "partition-size:boot_b" {
			continue // boot_b's is compared with the image by the caller
		}
		if all, said := judge(t, with(change{v: ""})); v != "is-userspace" && Ready(all) {
			t.Errorf("%s was not answered and it goes on:\n%s", v, said)
		}
	}
	// What is wrong with b alone leaves the start from memory. Anything else stops that too.
	for v, said := range map[string]string{"slot-unbootable:b": "yes", "slot-successful:b": "yes", "slot-count": "", "is-logical:boot_b": "",
		"slot-successful:a": "yes", "partition-size:userdata": ""} {
		if all, _ := judge(t, with(change{v: said})); Ready(all) || !ReadyFromMemory(all) {
			t.Error(v, "stops a start from memory")
		}
	}
	for v, said := range map[string]string{"slot-unbootable:a": "yes", "snapshot-update-status": "merging", "unlocked": "", "product": "erhai", "current-slot": "b"} {
		if all, _ := judge(t, with(change{v: said})); ReadyFromMemory(all) {
			t.Error(v, "does not stop a start from memory")
		}
	}
}

func TestRead(t *testing.T) {
	// A tablet that goes away in the middle is an error, whatever it said before.
	for _, v := range []string{"product", "unlocked", "current-slot", "slot-unbootable:b", "snapshot-update-status", "partition-size:macos_data"} {
		if _, err := Read(with(map[string]string{v: "gone"}), "boot_b"); err == nil {
			t.Error(v, "was lost without an error")
		}
	}
	// The same slots, asked in both fastboots.
	in, _ := Read(with(map[string]string{"slot-successful:b": "yes"}), "boot_b")
	boot, _ := Read(bootloader(map[string]string{"slot-successful:b": "no"}), "boot_b")
	want := map[string]Slot{"a": {Yes, No}, "b": {No, No}}
	if !reflect.DeepEqual(in.Slots, want) || !reflect.DeepEqual(boot.Slots, want) {
		t.Errorf("fastbootd %v, bootloader %v", in.Slots, boot.Slots)
	}
	if n, err := in.Bytes("boot_b"); n != 100663296 || err != nil {
		t.Error(n, err)
	}
	if _, err := in.Bytes("macos"); err == nil {
		t.Error("a size that was not answered")
	}
}

func TestValue(t *testing.T) {
	for _, c := range []struct{ out, variable, want string }{
		{"product: piano\nFinished. Total time: 0.001s\n", "product", "piano"},
		{"(bootloader) slot-unbootable:a: no\r\n", "slot-unbootable:a", "no"},
		{"Unlocked:yes\n", "unlocked", "yes"},
		{"getvar:battery FAILED (remote: 'GetVar Variable Not found')\n", "battery", ""},
		{"product-name: x\n", "product", ""},
		{"product:\n", "product", ""},
		{"", "product", ""},
	} {
		if got := Value(c.out, c.variable); got != c.want {
			t.Errorf("%q %s: %q", c.out, c.variable, got)
		}
	}
}
