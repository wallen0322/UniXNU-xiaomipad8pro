// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"padctl/internal/config"
	"padctl/internal/journal"
	"padctl/internal/tablet"
)

// Making the other slot active changes the whole chain at once: its XBL, its ABL with the bootloader's fastboot, its trusted system. The chip
// refuses firmware with a lower rollback number than it has run, for good. Whether the slot is whole is asked of the tablet (fastboot.Judge).
// Which firmware is in it, nothing outside the tablet reads: that needs a system seen running there by this computer, and proof that it is
// what the slot still holds.

// rollback is the anti-rollback number in the OEM metadata of xbl_config, abl, tz and devcfg, read from Xiaomi's full package of each system.
// It says which firmware may start after which, and nothing about a slot. A system that is not here is not known to go with any other.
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

// sight is an Android this computer has seen running in a slot, and Android's count of its starts at the first and the last time.
type sight struct {
	System string `json:"system"`
	First  int    `json:"first_start,omitempty"`
	Last   int    `json:"last_start,omitempty"`
}

// UnmarshalJSON also takes what was written before the counts were: the system alone.
func (s *sight) UnmarshalJSON(raw []byte) error {
	if json.Unmarshal(raw, &s.System) == nil {
		return nil
	}
	type plain sight
	return json.Unmarshal(raw, (*plain)(s))
}

type sights map[string]sight // slot -> what ran there

func sightings(c *config.Config) (string, map[string]sights, error) {
	path, all := filepath.Join(c.Install.Backup, "slots.json"), map[string]sights{}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, all, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &all)
	}
	if err != nil {
		return "", nil, fmt.Errorf("%s 读不了：%w", path, err)
	}
	return path, all, nil
}

// look writes down which Android runs now, and returns the slot it is in and all that was seen on this tablet.
func look(c *config.Config, t *tablet.Tablet) (string, sights, error) {
	slot, err := t.Property("ro.boot.slot_suffix")
	if err != nil {
		return "", nil, err
	}
	slot = strings.TrimPrefix(slot, "_")
	system, err := t.Property("ro.build.version.incremental")
	if err != nil {
		return "", nil, err
	}
	if slot != "a" && slot != "b" || system == "" {
		return "", nil, fmt.Errorf("读不到安卓的槽位或版本（%q，%q）", slot, system)
	}
	starts, err := t.Boots()
	if err != nil {
		return "", nil, err
	}
	path, all, err := sightings(c)
	if err != nil {
		return "", nil, err
	}
	mine := all[t.Key()]
	if mine == nil {
		mine = sights{}
		all[t.Key()] = mine
	}
	before := mine[slot]
	mine.see(slot, system, starts)
	if mine[slot] != before {
		raw, err := json.MarshalIndent(all, "", "  ")
		if err == nil {
			err = errors.Join(os.MkdirAll(c.Install.Backup, 0o755), journal.Replace(path, append(raw, '\n')))
		}
		if err != nil {
			return "", nil, err
		}
	}
	return slot, mine, nil
}

// see takes in that SYSTEM runs in SLOT at Android's start number STARTS. It is the same stay as before only when nothing else was seen since.
func (s sights) see(slot, system string, starts int) {
	was := s[slot]
	if was.System == system && was.Last > 0 && starts >= was.Last && s[opposite(slot)].Last <= was.First {
		was.Last = starts
	} else {
		was = sight{system, starts, starts}
	}
	s[slot] = was
}

// basis is which system's firmware each slot holds, or why that is not known.
//
// The other slot's system counts when it was seen running in the very start before this one came up: an update went from there to HOME, and
// HOME has held the same system since. Anything that writes both slots, or another update, changes what runs in HOME or breaks the count. An
// update that has begun to write to the other slot marks it, which the tablet says itself.
func (s sights) basis(home string) (map[string]string, error) {
	other := opposite(home)
	here, there := s[home], s[other]
	switch {
	case here.System == "":
		return nil, fmt.Errorf("这台 Mac 没见过平板 %s 槽里的系统", home)
	case there.System == "":
		return nil, fmt.Errorf("这台 Mac 没见过平板从 %s 槽启动，不知道里面是哪一版固件", other)
	case there.Last == 0 || here.First != there.Last+1:
		return nil, fmt.Errorf("记录里 %s 槽是 %s，但从那以后平板还启动过别的，或记录里没有启动次数，不能当作现在的状态", other, there.System)
	case !goes(there.System, here.System):
		return nil, fmt.Errorf("%s 槽的固件（%s）能不能在 %s 之后启动，还没有从小米的官方包里查过", other, there.System, here.System)
	}
	return map[string]string{home: here.System, other: there.System}, nil
}

var release = regexp.MustCompile(`OS\d+(\.\d+)+\.[A-Z]+`)

// names is whether FINGERPRINT, as recovery has it, is of SYSTEM. Recovery leaves the last letters out: OS4.0.6.0.XPYCN for OS4.0.6.0.XPYCNXM.
func names(fingerprint, system string) bool {
	found := release.FindString(fingerprint)
	return found != "" && strings.HasPrefix(system, found)
}

// recorded is basis for a tablet that is in fastbootd already, where no Android can be asked. With macOS alone nothing changes the slots any more.
func recorded(c *config.Config, t *tablet.Tablet) (map[string]string, error) {
	_, all, err := sightings(c)
	if err != nil {
		return nil, err
	}
	systems, err := all[t.Key()].basis(config.Home)
	if err != nil {
		return nil, err
	}
	print, err := t.Get("system-fingerprint")
	if err != nil {
		return nil, err
	}
	if !names(print, systems[config.Home]) {
		return nil, fmt.Errorf("平板上的系统（%q）和记录的 %s 不同", print, systems[config.Home])
	}
	return systems, nil
}

func opposite(slot string) string { return map[string]string{"a": "b", "b": "a"}[slot] }
