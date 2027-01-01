// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"padctl/internal/config"
	"padctl/internal/fastboot"
	"padctl/internal/tablet"
)

// The bootloader, the trusted system and the other firmware come from the active slot. Starting the installer from the slot Android is not
// in starts that slot's firmware too, and the chip refuses firmware with a lower rollback number than it has run, for good. Nothing outside
// the tablet reads what a slot holds, so the computer keeps which system it has seen running in each.

// rollback is the anti-rollback number in the OEM metadata of xbl_config, abl, tz and devcfg, read from Xiaomi's full package of each system.
// A system that is not here is not known to go with any other.
var rollback = map[string]int{
	"OS3.0.3.0.WPYCNXM": 1,
	"OS3.0.9.0.WPYCNXM": 1,
	"OS4.0.5.0.XPYCNXM": 1,
	"OS4.0.6.0.XPYCNXM": 1,
}

// goes says whether the firmware of system OTHER may start after that of SYSTEM has run.
func goes(other, system string) bool {
	return other != "" && (other == system || rollback[other] != 0 && rollback[other] == rollback[system])
}

type seen map[string]map[string]string // tablet -> slot -> system

// firmware writes down what runs now and returns the slot it is in, the system, and the last one seen in the other slot.
func firmware(c *config.Config, t *tablet.Tablet) (slot, system, other string, err error) {
	if slot, err = t.Property("ro.boot.slot_suffix"); err != nil {
		return
	}
	slot = strings.TrimPrefix(slot, "_")
	if system, err = t.Property("ro.build.version.incremental"); err != nil {
		return
	}
	if slot != "a" && slot != "b" || system == "" {
		return "", "", "", fmt.Errorf("读不到安卓的槽位或版本（%q，%q）", slot, system)
	}
	path, all := filepath.Join(c.Install.Backup, "slots.json"), seen{}
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &all)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", "", "", fmt.Errorf("%s 读不了：%w", path, err)
	}
	mine := all[t.Key()]
	if mine == nil {
		mine = map[string]string{}
		all[t.Key()] = mine
	}
	other = mine[opposite(slot)]
	if mine[slot] != system {
		mine[slot] = system
		raw, err = json.MarshalIndent(all, "", "  ")
		if err == nil {
			err = errors.Join(os.MkdirAll(c.Install.Backup, 0o755), os.WriteFile(path, append(raw, '\n'), 0o644))
		}
	} else {
		err = nil
	}
	return slot, system, other, err
}

// recorded checks the slots of a tablet that is in fastbootd already, where no Android can be asked, by what was seen in them before. With
// macOS alone nothing changes them any more.
func recorded(c *config.Config, t *tablet.Tablet) error {
	path, all := filepath.Join(c.Install.Backup, "slots.json"), seen{}
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &all)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s 读不了：%w", path, err)
	}
	mine := all[t.Key()]
	system, other := mine[c.Tablet.Slot], mine[opposite(c.Tablet.Slot)]
	if system == "" || !goes(other, system) {
		return errors.New("平板在 fastbootd 里，这台 Mac 又没有它两个槽位的版本记录，不能写：有安卓就先运行 padctl back 回安卓，再运行 padctl install")
	}
	print, err := t.Get("system-fingerprint")
	if err != nil {
		return err
	}
	if print != "" && !strings.Contains(print, system) {
		return fmt.Errorf("平板上的系统（%s）和记录的 %s 不同：先运行 padctl back 回安卓，再运行 padctl status", print, system)
	}
	fmt.Printf("槽位按记录：%s 槽 %s，%s 槽 %s\n", c.Tablet.Slot, system, opposite(c.Tablet.Slot), other)
	return nil
}

func opposite(slot string) string { return map[string]string{"a": "b", "b": "a"}[slot] }

// checkSlots wants Android in the slot for it, and firmware that may run after it in the other one.
func checkSlots(c *config.Config, t *tablet.Tablet) error {
	slot, system, other, err := firmware(c, t)
	switch {
	case err != nil:
		return err
	case slot != c.Tablet.Slot:
		return fmt.Errorf("安卓现在在 %s 槽。%s。这次已记下当前版本 %s", slot, fastboot.Move(c.Tablet.Slot), system)
	case !goes(other, system):
		if other == "" {
			other = "没有记录"
		}
		return fmt.Errorf("%s 槽的固件版本（%s）能不能在 %s 之后启动还没有查过，不能从那边启动：在系统更新里把当前版本的完整包再装两次，每次重启后运行一次 padctl status",
			opposite(slot), other, system)
	}
	return nil
}
