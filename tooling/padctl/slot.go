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

// Making a slot the active one writes the partition tables of several disks and then the boot LUN, one after the other (boot HAL of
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
		if err := record.Mark(journal.Switched); err != nil {
			return fmt.Errorf("%w\n槽位已经换到 %s，平板还没重启。腾出电脑的磁盘空间，插好线运行 padctl back", err, config.Target)
		}
		return nil
	case failure != nil && reflect.DeepEqual(now, before):
		// The table of the disk with the boot, ABL and trusted-system partitions is written in one go, and the boot LUN after it: neither has
		// been. The disk before it may have been, with vm-bootsys and vbmeta_system. The bootloader finds those by their names, and the next
		// change of slot goes by each pair's own marks, so that is no reason to write to the tables once more.
		return errors.Join(failure, record.Mark(journal.Undone), errors.New("启动用的槽位没有改动，平板重启后照常进安卓。离开 fastbootd：padctl back"))
	}
	if failure == nil {
		failure = errors.New("平板说槽位换了，标记却对不上")
	}
	fmt.Println("换槽没换完整，正在换回 " + config.Home + " 槽")
	if err := home(t, record, now); err != nil {
		return errors.Join(failure, err, errors.New(halfway))
	}
	return errors.Join(failure, errors.New("已换回 "+config.Home+" 槽。"+unmarked+"。离开 fastbootd：padctl back"))
}

const (
	halfway = "槽位可能只换了一半：别关机别重启，插好线运行 padctl back"
	// What set_active costs the slot it makes active. Without the mark the bootloader starts it seven times (tooling/installer/boot_slot.py).
	unmarked = "换回来会清掉它的启动标记，没有标记只能启动 7 次：先进安卓桌面停几分钟，安卓会补上"
)

// home makes Android's slot the active one again, for the installation in RECORD. STATE is what the tablet says now.
func home(t *tablet.Tablet, record *journal.Record, state fastboot.State) error {
	// The command takes the slot's mark of a good start away: when this was begun before, it may be gone already.
	a := state.Slots[config.Home]
	if a.Barred != fastboot.No || a.Started != fastboot.Yes && !record.Had(journal.Undoing) {
		return fmt.Errorf("%s 槽没有能启动的标记（启动过 %q，停用 %q），槽位没有改动", config.Home, a.Started, a.Barred)
	}
	if state.Fastbootd && state.Update != "none" {
		return fmt.Errorf("平板有一次系统更新没完成（%q），换槽会毁掉它：槽位没有改动。在平板屏幕上选重启，让它装完", state.Update)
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
	// fastbootd only repeats the slot it was told. That the mark is gone shows that the tables were written.
	if state.Fastbootd && a.Started == fastboot.Yes && now.Slots[config.Home].Started != fastboot.No {
		return fmt.Errorf("平板说换回了 %s 槽，它的启动标记却没有变", config.Home)
	}
	if err := record.Mark(journal.Undone); err != nil {
		return fmt.Errorf("槽位已换回 %s，但%w", config.Home, err)
	}
	return nil
}

// trace is what an installation may have left of its change of slot.
type trace int

const (
	settled trace = iota // nothing: the tablet may restart
	begun                // the other slot is, wholly or in part, the active one because of it
	unclear              // the tablet does not say enough to tell
)

// left is what the installation in RECORD has left on a tablet that says STATE.
func left(record *journal.Record, state fastboot.State) trace {
	if record == nil || record.Route != journal.Slot || !record.Had(journal.Switching) {
		return settled
	}
	switch record.Step() {
	case journal.Undone, journal.Returned:
		return settled
	}
	other, there := state.Slots[config.Target], state.Current == config.Target
	switch {
	case !there && state.Current != config.Home:
		return unclear
	case !there && !record.Open():
		return settled // the installer has run, and the tablet is back
	case other.Started == fastboot.Yes:
		// The installer never gets that mark. An Android that moved in since has it, and so has a slot whose marks were not written at all.
		return settled
	case other.Started != fastboot.No || other.Barred == fastboot.Silent:
		return unclear
	case there && (record.Open() || other.Barred == fastboot.Yes):
		return begun
	case !there && other.Barred == fastboot.No:
		return begun
	}
	// Back by the bootloader itself, which bars the slot it leaves; or there, by an update since.
	return settled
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
	if left(record, state) != settled {
		return errors.New("上次安装停在换槽的半路：先运行 padctl back")
	}
	return nil
}

// returned closes what an installation left open, when an Android runs on T: the bootloader has started it, from whichever slot, and a slot
// that is changed from now on is changed by that Android.
func returned(c *config.Config, t *tablet.Tablet) error {
	record, err := journal.Last(c.Install.Backup, t.Key())
	if err != nil || record == nil || !record.Open() {
		return err
	}
	return record.Mark(journal.Returned)
}

// find finds the tablet. When there is none to be seen, it says what to do about an installation that has stopped while it changed the slot.
func find(c *config.Config, o options) (*tablet.Tablet, error) {
	t, err := programs.Find(o.serial)
	if errors.Is(err, tablet.ErrNone) {
		if record, _ := journal.Last(c.Install.Backup, ""); record != nil && record.Open() {
			return nil, fmt.Errorf("%w\n\n上次安装停在换槽上。平板屏幕上有 FASTBOOT 字样而这台电脑读不到它时，把它接到另一台电脑（Windows 可以），"+
				"依次运行：\n  fastboot set_active %s\n  fastboot reboot\n%s", err, config.Home, unmarked)
		}
	}
	return t, err
}

// back leaves a fastboot for the system the tablet starts. It changes the active slot only to undo what an installation on this very tablet,
// written down on this computer, did to it.
func back(c *config.Config, o options) error {
	t, err := find(c, o)
	if err != nil {
		return err
	}
	switch t.Mode {
	case tablet.Android:
		fmt.Println("平板已经在安卓里")
		return returned(c, t)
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
	if state.Current != config.Home && state.Current != config.Target {
		return fmt.Errorf("平板没说清当前槽位（%q），什么都没做", state.Current)
	}
	b := state.Slots[config.Target]
	switch left(record, state) {
	case unclear:
		return fmt.Errorf("上次安装停在换槽上，平板又没说清 %s 槽的标记（启动过 %q，停用 %q）：什么都没做。重新插线再试", config.Target, b.Started, b.Barred)
	case begun:
		if err := home(t, record, state); err != nil {
			return fmt.Errorf("%w\n没有重启平板", err)
		}
		fmt.Printf("已切回 %s 槽。%s\n", config.Home, unmarked)
	default:
		if state.Current == config.Home {
			break
		}
		if b.Started != fastboot.Yes {
			return fmt.Errorf("当前是 %s 槽，里面的系统还没有正常启动过，这台电脑又没有把它换过去的安装记录：什么都没做。\n"+
				"在别的电脑上装的，回那台运行 padctl back。是系统更新在等重启，就在平板屏幕上选重启", state.Current)
		}
		fmt.Printf("槽位没换，仍是 %s：那里是能正常启动的系统\n", state.Current)
	}
	fmt.Println("正在重启")
	return t.Restart()
}

// enter brings the tablet into fastbootd, from Android or from the installer that runs on it, with macOS alone the one that stays there.
func enter(c *config.Config, o options) error {
	t, err := find(c, o)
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
			if err := returned(c, t); err != nil {
				return err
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
