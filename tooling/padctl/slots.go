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
// in starts that slot's firmware too, and firmware older than what ran last may be refused by the chip for good, where the maker uses its
// rollback protection. Nothing outside the tablet reads what a slot holds, so the computer keeps which system it has seen running in each.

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

func opposite(slot string) string { return map[string]string{"a": "b", "b": "a"}[slot] }

// checkSlots wants Android in the slot for it, and the same system's firmware in the other one.
func checkSlots(c *config.Config, t *tablet.Tablet) error {
	slot, system, other, err := firmware(c, t)
	switch {
	case err != nil:
		return err
	case slot != c.Tablet.Slot:
		return fmt.Errorf("安卓现在在 %s 槽。%s。这次已记下当前版本 %s", slot, fastboot.Move(c.Tablet.Slot), system)
	case other != system:
		if other == "" {
			other = "没有记录"
		}
		return fmt.Errorf("%s 槽的固件版本（%s）和现在的 %s 不一致，从那边启动有变砖风险：在系统更新里把当前版本的完整包再装两次，每次重启后运行一次 padctl status",
			opposite(slot), other, system)
	}
	return nil
}
