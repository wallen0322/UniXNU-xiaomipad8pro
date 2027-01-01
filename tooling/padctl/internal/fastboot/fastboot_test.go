// SPDX-License-Identifier: GPL-2.0-or-later

package fastboot

import (
	"errors"
	"os"
	"path/filepath"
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
		{"the boot menu's own fastboot", map[string]string{"product": "piano-uefi", "unlocked": "", "current-slot": ""}, false, "不是平板官方的"},
		{"locked", map[string]string{"unlocked": "no"}, false, "先解锁"},
		{"no product", map[string]string{"product": ""}, false, "没回答"},
		{"no lock state", map[string]string{"unlocked": ""}, false, "没回答"},
		{"no slot", map[string]string{"current-slot": ""}, false, "没回答"},
		{"slot b", map[string]string{"current-slot": "b"}, true, "换到 a"},
		{"half an Android update in a", map[string]string{"current-slot": "b", "slot-unbootable:a": "yes"}, false, "没装完"},
		{"an Android update being merged", map[string]string{"snapshot-update-status": "merging"}, false, "merging"},
		{"fastbootd", map[string]string{"is-userspace": "yes"}, false, "fastbootd"},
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

// The program against a stand-in for fastboot that writes down what it is asked.
func TestOnlyAsks(t *testing.T) {
	folder := t.TempDir()
	log, program := filepath.Join(folder, "log"), filepath.Join(folder, "fastboot")
	script := `#!/bin/sh
echo "$*" >> '` + log + `'
case "$*" in
  devices) printf 'AAA\tfastboot\n'; [ -z "$TWO" ] || printf 'BBB\tfastboot\n' ;;
  *'getvar product') echo 'product: piano' >&2 ;;
  *'getvar unlocked') echo 'unlocked: yes' >&2 ;;
  *'getvar current-slot') echo 'current-slot: a' >&2 ;;
  *) echo "getvar FAILED (remote: 'unknown')" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	tablet, err := Open(program, "")
	if err != nil {
		t.Fatal(err)
	}
	all, err := Inspect(tablet, "piano", "a")
	if err != nil || !Ready(all) {
		t.Fatal(all, err)
	}
	asked, _ := os.ReadFile(log)
	for _, line := range strings.Split(strings.TrimSpace(string(asked)), "\n") {
		if line != "devices" && !strings.HasPrefix(line, "-s AAA getvar ") {
			t.Errorf("the tablet was told to do something: %s", line)
		}
	}
	t.Setenv("TWO", "1")
	if _, err := Open(program, ""); err == nil || !strings.Contains(err.Error(), "--serial") {
		t.Error("two tablets, none chosen:", err)
	}
	if _, err := Open(program, "BBB"); err != nil {
		t.Error(err)
	}
	if _, err := Open(program, "CCC"); err == nil {
		t.Error("an absent tablet was opened")
	}
	if _, err := Open(filepath.Join(folder, "none"), ""); err == nil || !strings.Contains(err.Error(), "brew install") {
		t.Error("no fastboot:", err)
	}
}
