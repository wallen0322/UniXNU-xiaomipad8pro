// SPDX-License-Identifier: GPL-2.0-or-later

package tablet

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// standIn makes an adb and a fastboot that act on a folder: the files adb and fastboot list devices, vars/ holds fastboot's variables.
func standIn(t *testing.T) (Programs, string) {
	t.Helper()
	home := t.TempDir()
	for name, script := range map[string]string{
		"adb": `#!/bin/sh
echo "adb $*" >>log
case "$*" in
  devices) echo 'List of devices attached'; cat adb-devices 2>/dev/null || : ;;
  *'reboot fastboot') : >adb-devices; printf 'AAA\tfastboot\n' >fb-devices; echo yes >vars/is-userspace ;;
  *'reboot bootloader') : >adb-devices; [ -f unseen ] || printf 'AAA\tfastboot\n' >fb-devices; echo no >vars/is-userspace ;;
  *'getprop ro.product.device') printf 'piano\r\n' ;;
  *'settings get global boot_count') cat boots ;;
esac
`, "fastboot": `#!/bin/sh
echo "fastboot $*" >>log
for v; do :; done
case "$*" in
  devices) cat fb-devices 2>/dev/null || : ;;
  *' getvar all') printf '(bootloader) product:piano\n(bootloader) serialno:AAA\n(bootloader) partition-size:boot_b:0x6000000\nall: Done!!\n' >&2 ;;
  *' getvar '*) [ -f "vars/$v" ] && echo "$v: $(cat "vars/$v")" >&2 || { echo "getvar:$v FAILED (remote: 'unknown')" >&2; exit 1; } ;;
  *' set_active '*) echo "$v" >vars/current-slot ;;
  *' reboot bootloader') echo no >vars/is-userspace; [ ! -f unseen ] || : >fb-devices ;;
  *' flash '*) [ ! -f full ] || { echo "FAILED (remote: 'no space')" >&2; exit 1; } ;;
esac
`} {
		body := strings.Replace(script, "\n", "\ncd '"+home+"' || exit 9\n", 1)
		if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.Mkdir(filepath.Join(home, "vars"), 0o755)
	return Programs{filepath.Join(home, "adb"), filepath.Join(home, "fastboot"), 10 * time.Millisecond}, home
}

func put(t *testing.T, home, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFind(t *testing.T) {
	for _, c := range []struct {
		name, adb, fb, product, userspace, serial string
		mode                                      Mode
		says                                      string
	}{
		{"nothing", "", "", "", "", "", 0, "没找到平板"},
		{"Android", "AAA\tdevice\n", "", "", "", "", Android, ""},
		{"Android that has not allowed it", "AAA\tunauthorized\n", "", "", "", "", 0, "允许"},
		{"Android and another device that has not", "AAA\tdevice\nBBB\tunauthorized\n", "", "", "", "", Android, ""},
		{"fastbootd", "", "AAA\tfastboot\n", "piano", "yes", "", Fastbootd, ""},
		{"the bootloader", "", "AAA\tfastboot\n", "piano", "no", "", Bootloader, ""},
		{"the boot menu", "", "AAA\tfastboot\n", "piano-uefi", "no", "", Menu, ""},
		{"two", "AAA\tdevice\n", "BBB\tfastboot\n", "piano", "no", "", 0, "--serial"},
		{"two, one chosen", "AAA\tdevice\n", "BBB\tfastboot\n", "piano", "yes", "BBB", Fastbootd, ""},
		{"an absent one chosen", "AAA\tdevice\n", "", "", "", "CCC", 0, "没找到平板"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p, home := standIn(t)
			put(t, home, "adb-devices", c.adb)
			put(t, home, "fb-devices", c.fb)
			put(t, home, "vars/product", c.product)
			put(t, home, "vars/is-userspace", c.userspace)
			got, err := p.Find(c.serial)
			if c.says != "" {
				if err == nil || !strings.Contains(err.Error(), c.says) {
					t.Error(err)
				}
			} else if err != nil || got.Mode != c.mode {
				t.Errorf("%+v %v", got, err)
			}
			asked, _ := os.ReadFile(filepath.Join(home, "log"))
			for _, line := range strings.Split(strings.TrimSpace(string(asked)), "\n") {
				if !strings.HasSuffix(line, " devices") && !strings.Contains(line, " getvar ") {
					t.Error("looking for the tablet did something to it:", line)
				}
			}
		})
	}
	if _, err := (Programs{ADB: "/none/adb", Fastboot: "/none/fastboot"}).Find(""); err == nil || !strings.Contains(err.Error(), "brew install") {
		t.Error(err)
	}
}

func TestActions(t *testing.T) {
	t.Parallel()
	p, home := standIn(t)
	put(t, home, "adb-devices", "AAA\tdevice\n")
	put(t, home, "vars/product", "piano")
	put(t, home, "vars/current-slot", "b")
	pad, err := p.Find("")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := pad.Property("ro.product.device"); v != "piano" || err != nil {
		t.Fatalf("%q %v", v, err)
	}
	for said, want := range map[string]int{"41\n": 41, "null\n": 0, "-1\n": 0, "": 0} {
		put(t, home, "boots", said)
		if n, err := pad.Boots(); n != want || err != nil {
			t.Errorf("%q: %d %v", said, n, err)
		}
	}
	if err := pad.Flash("/x.img"); err == nil {
		t.Error("written outside fastbootd")
	}
	if err := pad.EnterFastbootd(); err != nil || pad.Mode != Fastbootd {
		t.Fatal(pad.Mode, err)
	}
	all, err := pad.Everything()
	if err != nil || strings.Contains(all, "AAA") || !strings.Contains(all, "partition-size:boot_b:0x6000000") {
		t.Errorf("%q %v", all, err)
	}
	if err := pad.Flash("/x.img"); err != nil {
		t.Fatal(err)
	}
	if err := pad.Activate("a"); err != nil {
		t.Fatal(err)
	}
	for _, slot := range []string{"", "c", "all", "_b"} {
		if err := pad.Activate(slot); err == nil {
			t.Errorf("slot %q", slot)
		}
	}
	put(t, home, "full", "")
	if err := pad.Flash("/x.img"); err == nil || !strings.Contains(err.Error(), "no space") {
		t.Error("a failed write:", err)
	}
	if err := pad.EnterBootloader(); err != nil || pad.Mode != Bootloader {
		t.Fatal(pad.Mode, err)
	}
	put(t, home, "unseen", "") // as on a Mac that does not see it
	pad.Mode = Fastbootd
	if err := pad.EnterBootloader(); !errors.Is(err, ErrUnseen) {
		t.Error(err)
	}
	log, _ := os.ReadFile(filepath.Join(home, "log"))
	for _, want := range []string{"adb -s AAA reboot fastboot", "fastboot -s AAA flash boot_b /x.img", "fastboot -s AAA set_active a", "fastboot -s AAA reboot bootloader"} {
		if !strings.Contains(string(log), want+"\n") {
			t.Error("missing:", want)
		}
	}
	if n := strings.Count(string(log), "set_active"); n != 1 {
		t.Error("slots that do not exist were sent:", n)
	}
}
