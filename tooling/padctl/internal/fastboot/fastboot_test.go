// SPDX-License-Identifier: GPL-2.0-or-later

package fastboot

import (
	"errors"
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

func with(change map[string]string) answers {
	a := answers{"product": "piano", "unlocked": "yes", "current-slot": "a", "slot-unbootable:a": "no", "is-userspace": "no",
		"snapshot-update-status": "none", "partition-size:userdata": "0x1CF8000000"}
	for k, v := range change {
		a[k] = v
	}
	return a
}

func TestInspect(t *testing.T) {
	for _, c := range []struct {
		name   string
		change map[string]string
		ready  bool
		says   string
	}{
		{"a stock tablet", nil, true, "115.9 GiB"},
		{"capitals, as some bootloaders answer", map[string]string{"product": "PIANO", "unlocked": "Yes", "current-slot": "_A"}, true, "PIANO"},
		{"another tablet", map[string]string{"product": "erhai"}, false, "不是这款平板"},
		{"the boot menu's own fastboot", map[string]string{"product": "piano-uefi", "unlocked": "", "current-slot": ""}, false, "装不了系统"},
		{"locked", map[string]string{"unlocked": "no"}, false, "先解锁"},
		{"no product", map[string]string{"product": ""}, false, "没回答"},
		{"no lock state", map[string]string{"unlocked": ""}, false, "没回答"},
		{"no slot", map[string]string{"current-slot": ""}, false, "没回答"},
		{"slot b", map[string]string{"current-slot": "b"}, false, "装一次更新"},
		{"half an Android update in a", map[string]string{"current-slot": "b", "slot-unbootable:a": "yes"}, false, "没装完"},
		{"an Android update being merged", map[string]string{"snapshot-update-status": "merging"}, false, "merging"},
		{"fastbootd", map[string]string{"is-userspace": "yes", "slot-successful:a": "yes"}, true, "fastbootd"},
		{"fastbootd, Android in b", map[string]string{"is-userspace": "yes", "current-slot": "b", "slot-successful:a": "yes"}, false, "装一次更新"},
		{"fastbootd, Android not yet known to start", map[string]string{"is-userspace": "yes", "slot-successful:a": "no"}, false, "等几分钟"},
		{"fastbootd that does not say", map[string]string{"is-userspace": "yes"}, false, "没回答"},
		{"mccding's macOS on it", map[string]string{"partition-size:macos": "0x4000000000"}, true, "macos 256.0 GiB"},
		{"lenzhang's macOS on it", map[string]string{"partition-size:macos_data": "4000000000"}, true, "macos_data 256.0 GiB"},
	} {
		all, err := Inspect(with(c.change), "piano", "a")
		if err != nil {
			t.Fatal(c.name, err)
		}
		var said strings.Builder
		for _, f := range all {
			said.WriteString(f.Found + "\n")
		}
		if Ready(all) != c.ready || !strings.Contains(said.String(), c.says) {
			t.Errorf("%s: ready %v, %s", c.name, Ready(all), said.String())
		}
	}
	// A tablet that goes away in the middle is an error, whatever it said before.
	for _, v := range []string{"product", "unlocked", "current-slot", "partition-size:macos_data"} {
		if _, err := Inspect(with(map[string]string{v: "gone"}), "piano", "a"); err == nil {
			t.Error(v, "was lost without an error")
		}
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
