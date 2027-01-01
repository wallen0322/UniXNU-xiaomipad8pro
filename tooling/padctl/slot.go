// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"padctl/internal/config"
	"padctl/internal/fastboot"
	"padctl/internal/journal"
	"padctl/internal/link"
	"padctl/internal/tablet"
)

// Making a slot the active one writes the partition tables of several disks and the boot LUN, one after the other (boot HAL of
// OS4.0.5.0.XPYCNXM and OS4.0.6.0.XPYCNXM). Cut off in the middle, the tablet may stop in the bootloader's fastboot until the rest is done. So each
// change is written down before it is asked for, and what a later run does about it goes by that and by the slots' marks, never by one alone.

// turned is whether the marks show that the other slot has been made the active one: it may start, and has not yet.
func turned(s fastboot.State) bool {
	return s.Slots[config.Target] == fastboot.Slot{Started: fastboot.No, Barred: fastboot.No}
}

// leave makes the other slot the active one. BEFORE is what the tablet said until now. When it returns an error, the tablet starts from Android's
// slot as before, or the error says what to do.
func leave(t *tablet.Tablet, record *journal.Record, before fastboot.State) error {
	if err := record.Mark(journal.Switching); err != nil {
		return err
	}
	failure := t.Activate(config.Target)
	now, err := fastboot.Read(t, tablet.Installer)
	switch {
	case err != nil:
		return errors.Join(failure, fmt.Errorf("换槽的结果没读到：%w\n%s", err, halfway))
	case failure == nil && turned(now) && now.Current == config.Target:
		return record.Mark(journal.Switched)
	case failure != nil && reflect.DeepEqual(now, before):
		// The marks are the first thing that is written.
		return errors.Join(failure, record.Mark(journal.Undone), errors.New("槽位没有改动，平板重启后照常进安卓。离开 fastbootd：padctl back"))
	}
	if failure == nil {
		failure = errors.New("平板说槽位换了，标记却对不上")
	}
	fmt.Println("换槽没换完整，正在换回 " + config.Home + " 槽")
	if err := home(t, record, now); err != nil {
		return errors.Join(failure, err, errors.New(halfway))
	}
	return errors.Join(failure, errors.New("已换回 "+config.Home+" 槽，平板重启后照常进安卓。离开 fastbootd：padctl back"))
}

const halfway = "槽位可能只换了一半：别关机别重启，插好线运行 padctl back"

// home makes Android's slot the active one again, for the installation in RECORD. STATE is what the tablet says now.
func home(t *tablet.Tablet, record *journal.Record, state fastboot.State) error {
	// The command takes the slot's mark of a good start away: when this was begun before, it may be gone already.
	a := state.Slots[config.Home]
	if a.Barred != fastboot.No || a.Started != fastboot.Yes && !record.Had(journal.Undoing) {
		return fmt.Errorf("%s 槽没有能启动的标记（启动过 %q，停用 %q），槽位没有改动", config.Home, a.Started, a.Barred)
	}
	if err := record.Mark(journal.Undoing); err != nil {
		return err
	}
	if err := t.Activate(config.Home); err != nil {
		return err
	}
	now, err := fastboot.Read(t, tablet.Installer)
	if err != nil {
		return err
	}
	if now.Current != config.Home || now.Slots[config.Home].Barred != fastboot.No {
		return fmt.Errorf("换回 %s 槽后，平板说当前槽位是 %q", config.Home, now.Current)
	}
	return record.Mark(journal.Undone)
}

// mine is whether the installation in RECORD may be why the other slot is, wholly or in part, the active one.
func mine(record *journal.Record, state fastboot.State) bool {
	if record == nil || record.Route != journal.Slot || !record.Had(journal.Switching) || record.Step() == journal.Undone {
		return false
	}
	other := state.Slots[config.Target]
	if state.Current == config.Target {
		// A system that has started well there is an Android that moved in since. The installer never gets that mark, and bars the slot itself.
		return other.Started == fastboot.No && (record.Open() || other.Barred == fastboot.Yes)
	}
	// Android's slot is the current one. When the other one is barred, the bootloader has gone back by itself, and nothing is left to do.
	return record.Open() && turned(state)
}

// unfinished is an error when the tablet must not restart before padctl back has run.
func unfinished(c *config.Config, t *tablet.Tablet) error {
	record, err := journal.Last(c.Install.Backup, t.Key())
	if err != nil || record == nil || t.Mode == tablet.Android {
		return err
	}
	state, err := fastboot.Read(t, tablet.Installer)
	if err != nil {
		return err
	}
	if mine(record, state) {
		return errors.New("上次安装停在换槽的半路：先运行 padctl back")
	}
	return nil
}

// back leaves a fastboot for the system the tablet starts. It changes the active slot only to undo what an installation on this very tablet,
// written down on this computer, did to it.
func back(c *config.Config, o options) error {
	t, err := programs.Find(o.serial)
	if err != nil {
		return err
	}
	switch t.Mode {
	case tablet.Android:
		fmt.Println("平板已经在安卓里")
		return nil
	case tablet.Menu:
		return errors.New("平板在启动菜单里：直接在屏幕上选 HyperOS")
	}
	state, err := fastboot.Read(t, tablet.Installer)
	if err != nil {
		return err
	}
	if !strings.EqualFold(state.Product, c.Tablet.Product) {
		return fmt.Errorf("连着的是 %q，不是 %s：什么都没做", state.Product, c.Tablet.Product)
	}
	record, err := journal.Last(c.Install.Backup, t.Key())
	if err != nil {
		return fmt.Errorf("%w\n什么都没做", err)
	}
	switch {
	case state.Current != config.Home && state.Current != config.Target:
		return fmt.Errorf("平板没说清当前槽位（%q），什么都没做", state.Current)
	case mine(record, state):
		if err := home(t, record, state); err != nil {
			return fmt.Errorf("%w\n没有重启平板", err)
		}
		fmt.Printf("已切回 %s 槽\n", config.Home)
	case state.Current != config.Home:
		fmt.Printf("槽位没换，仍是 %s：这台 Mac 没有把它换过去的安装记录，或者那里已经是能正常启动的系统\n", state.Current)
	}
	fmt.Println("正在重启")
	return t.Restart()
}

// enter brings the tablet into fastbootd, from Android or from the installer that runs on it, with macOS alone the one that stays there.
func enter(c *config.Config, o options) error {
	t, err := programs.Find(o.serial)
	if err == nil {
		switch t.Mode {
		case tablet.Fastbootd:
			fmt.Println("平板已经在 fastbootd 里")
			return nil
		case tablet.Menu:
			return errors.New("平板在启动菜单里：在屏幕上选“工具”，打开安装器，再运行一次")
		case tablet.Android:
			if name, err := t.Property("ro.product.device"); err != nil || !strings.EqualFold(name, c.Tablet.Product) {
				return errors.Join(err, fmt.Errorf("连着的是 %q，不是 %s：什么都没做", name, c.Tablet.Product))
			}
		case tablet.Bootloader:
			if name, err := t.Get("product"); err != nil || !strings.EqualFold(name, c.Tablet.Product) {
				return errors.Join(err, fmt.Errorf("连着的是 %q，不是 %s：什么都没做", name, c.Tablet.Product))
			}
			if err := unfinished(c, t); err != nil {
				return err
			}
		}
		fmt.Println("正在重启进 fastbootd")
		err = t.EnterFastbootd()
	} else if ports := link.Ports(); o.port != "" || len(ports) == 1 {
		if o.port == "" {
			o.port = ports[0]
		}
		var l *link.Link
		if l, err = link.Open(o.port); err != nil {
			return err
		}
		defer l.Close()
		if _, err = l.Run("python3 /opt/piano/src/tooling/installer/fastbootd.py", nil, time.Minute); err != nil {
			return err
		}
		fmt.Println("正在重启进 fastbootd")
		_, err = programs.WaitFastbootd(o.serial)
	} else {
		return fmt.Errorf("%w\n平板里只有 macOS：重启，在启动菜单里选“工具”，打开安装器，再运行一次", err)
	}
	if err != nil {
		return err
	}
	fmt.Println("已经在 fastbootd 里。装或修复：padctl install。离开：padctl back")
	return nil
}
