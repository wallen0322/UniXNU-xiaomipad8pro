// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"padctl/internal/config"
	"padctl/internal/fastboot"
	"padctl/internal/image"
	"padctl/internal/journal"
	"padctl/internal/link"
	"padctl/internal/tablet"
)

const stateCommand = "python3 /opt/piano/src/tooling/installer/boot_slot.py state"

var installerStart = 3 * time.Minute

var unready = fmt.Errorf("%w。平板没有改动，离开 fastboot：padctl back", errNotReady)

var programs = tablet.Programs{ADB: "adb", Fastboot: "fastboot"}

// install starts the installer on the tablet and hands it the files it needs. What is erased is chosen and confirmed on its screen.
//
// From fastbootd the installer goes into the boot partition of the slot Android is not in, which is then made the active one. That starts the
// other slot's firmware, the bootloader's fastboot with it, so it happens only when the tablet's own marks and this computer's record show
// that the slot starts. Otherwise the installer starts from memory, through the bootloader's fastboot, and the tablet is not written for it.
// Either way the installer makes sure that the next start goes to Android's slot before it takes any files.
func install(c *config.Config, o options) error {
	installer, files, err := load(c)
	if err != nil {
		return err
	}
	fmt.Printf("安装文件完整：%d 个\n", len(files))
	t, err := find(c, o)
	if err != nil {
		return err
	}
	var systems map[string]string // what is in both slots
	var why error                 // the reason not to start from the other slot
	switch t.Mode {
	case tablet.Android:
		if err := checkAndroid(t, c.Tablet.Product); err != nil {
			return err
		}
		slot, seen, err := look(c, t)
		if err != nil {
			return err
		}
		if err := returned(c, t); err != nil {
			return err
		}
		if slot != config.Home {
			return fmt.Errorf("安卓现在在 %s 槽。%s。这次已记下当前版本 %s", slot, fastboot.Move(config.Home), seen[slot].System)
		}
		if systems, why = seen.basis(config.Home); why == nil {
			fmt.Println("平板在安卓里，重启进 fastbootd")
			if err := t.EnterFastbootd(); err != nil {
				return err
			}
		}
	case tablet.Fastbootd:
		systems, why = recorded(c, t)
	}
	if t.Mode == tablet.Fastbootd {
		state, all, err := inspect(c, t)
		switch {
		case err != nil:
			return err
		case !fastboot.ReadyFromMemory(all):
			return unready
		case why == nil && fastboot.Ready(all):
			return fromSlot(c, o, t, installer, files, state, systems)
		case why == nil:
			why = fmt.Errorf("平板的标记证明不了 %s 槽能启动", config.Target)
		}
	}
	return fromMemory(c, o, t, installer, files, why)
}

// load reads the installation package and checks it.
func load(c *config.Config) (*image.Image, []link.File, error) {
	installer, err := image.Open(c.Install.Image())
	if err != nil {
		return nil, nil, err
	}
	files, err := link.Bundle(installer)
	return installer, files, err
}

// fromSlot writes the installer to the other slot's boot partition and starts it from there. STATE is what the tablet said when it was judged.
func fromSlot(c *config.Config, o options, t *tablet.Tablet, installer *image.Image, files []link.File, state fastboot.State, systems map[string]string) error {
	have, err := state.Bytes(tablet.Installer)
	if err != nil {
		return err
	}
	if have != installer.Size { // its seal is at the end of the partition
		return fmt.Errorf("安装镜像 %d 字节，%s 有 %d 字节，不能写", installer.Size, tablet.Installer, have)
	}
	lost := fmt.Sprintf("fastbootd 不让读分区，%s 原来的内容备份不了：按这台 Mac 的记录，它是 %s 槽旧安卓（%s）的启动镜像，小米官方的完整包里有同样的一份", tablet.Installer, config.Target, systems[config.Target])
	fmt.Printf("\n接下来：把安装器写进空着的 %s 并从那里启动。%s 槽不写。\n%s。\n清空数据要在平板屏幕上再确认一次。\n", tablet.Installer, config.Home, lost)
	if err := confirm(o.yes, "安装"); err != nil {
		fmt.Println("平板正在重启")
		return errors.Join(err, t.Restart())
	}
	everything, err := t.Everything()
	if err != nil {
		return err
	}
	record, err := journal.New(c.Install.Backup, journal.Record{Tablet: t.Key(), Route: journal.Slot, Image: installer.SHA256, Systems: systems,
		Before: &state, Notes: []string{lost}})
	if err != nil {
		return err
	}
	if err := record.Keep("getvar-all.txt", []byte(everything)); err != nil {
		return err
	}
	fmt.Println("槽位状态和安装记录已写到 " + record.Folder())
	const kept = "%w\n启动槽位没换，平板重启后照常进安卓。离开 fastbootd：padctl back"
	if err := same(t, state); err != nil {
		return fmt.Errorf(kept, err)
	}
	if err := record.Mark(journal.Writing); err != nil {
		return err
	}
	if err := t.Flash(installer.Path); err != nil {
		return fmt.Errorf(kept, err)
	}
	if err := record.Mark(journal.Written); err != nil {
		return err
	}
	if err := same(t, state); err != nil {
		return fmt.Errorf(kept, err)
	}
	if err := leave(t, record, state); err != nil {
		return err
	}
	if err := t.Restart(); err != nil {
		return fmt.Errorf("%w\n安装器已写好，下次启动就是它。要继续：在平板屏幕上选重启，再运行 padctl push。不装了：运行 padctl back", err)
	}
	return follow(c, files, o.port, installer, record, "没进安装界面：长按电源键重启，引导程序试几次后会退回安卓；停在 FASTBOOT 时运行 padctl back")
}

// same is whether the tablet still says what it was judged by: nobody has unplugged it, used it or changed it in between.
func same(t *tablet.Tablet, state fastboot.State) error {
	now, err := fastboot.Read(t, tablet.Installer)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(now, state) {
		return errors.New("平板的状态和刚才检查时不一样了，没有继续")
	}
	return nil
}

// fromMemory starts the installer through the bootloader's fastboot. WHY is the reason not to start it from the other slot, if that was asked.
func fromMemory(c *config.Config, o options, t *tablet.Tablet, installer *image.Image, files []link.File, why error) error {
	if err := unfinished(c, t); err != nil { // it must not restart as it is
		return err
	}
	if t.Mode == tablet.Android || t.Mode == tablet.Fastbootd {
		fmt.Printf("不从 %s 槽启动：%v\n改从内存启动安装器，不写平板，也不换槽位。正在重启进官方 FASTBOOT\n", config.Target, why)
		if err := t.EnterBootloader(); errors.Is(err, tablet.ErrUnseen) {
			return fmt.Errorf("%w\n%s", err, elsewhere(installer.Path))
		} else if err != nil {
			return err
		}
	}
	state, all, err := inspect(c, t)
	if err != nil {
		return err
	}
	if !fastboot.ReadyFromMemory(all) {
		return unready
	}
	fmt.Println("\n接下来：从内存启动安装器，不写平板。\n清空数据要在平板屏幕上再确认一次。")
	if err := confirm(o.yes, "安装"); err != nil {
		return err
	}
	record, err := journal.New(c.Install.Backup, journal.Record{Tablet: t.Key(), Route: journal.Memory, Image: installer.SHA256, Before: &state})
	if err != nil {
		return err
	}
	if err := same(t, state); err != nil {
		return err
	}
	if err := t.Boot(installer.Path); err != nil {
		return err
	}
	if runtime.GOOS == "windows" { // the link to the installer is for a Mac or Linux
		fmt.Println("安装器正在启动。进了安装界面，把平板接到 Mac 上，运行 padctl push：它会先备份，再传安装文件")
		return nil
	}
	return follow(c, files, o.port, installer, record, "没进安装界面：长按电源键重启，平板没有改动")
}

// elsewhere is what to do when this computer does not see the bootloader's fastboot.
func elsewhere(installer string) string {
	return "平板屏幕上有 FASTBOOT 字样时，改用另一台电脑（Windows 可以）：\n" +
		"1. 把 " + installer + " 拷过去，平板也接过去\n" +
		"2. 在那台电脑上运行 fastboot boot installer.img\n" +
		"3. 进了安装界面，把平板接回这台 Mac，运行 padctl push\n" +
		"不装了：长按电源键重启，平板没有改动"
}

func follow(c *config.Config, files []link.File, port string, installer *image.Image, record *journal.Record, otherwise string) error {
	fmt.Println("安装器正在启动，先别拔线")
	if err := hand(c, files, port, installer, record); err != nil {
		return fmt.Errorf("%w\n平板已进安装界面：别拔线，运行 padctl push 重来\n%s", err, otherwise)
	}
	return nil
}

func checkAndroid(t *tablet.Tablet, product string) error {
	for _, want := range []struct{ property, value, advice string }{
		{"ro.product.device", product, "不是这款平板"},
		{"ro.boot.flash.locked", "0", "先解锁 Bootloader"},
		{"sys.boot_completed", "1", "等安卓进桌面再运行"}} {
		got, err := t.Property(want.property)
		if err != nil {
			return err
		}
		if !strings.EqualFold(got, want.value) {
			return fmt.Errorf("%s（%s = %q）", want.advice, want.property, got)
		}
	}
	return nil
}

// inspect asks the tablet in a fastboot for its state, judges it and says what it found.
func inspect(c *config.Config, t *tablet.Tablet) (fastboot.State, []fastboot.Finding, error) {
	state, err := fastboot.Read(t, tablet.Installer)
	if err != nil {
		return state, nil, err
	}
	all := state.Judge(c.Tablet.Product, config.Home, config.Target)
	for _, f := range all {
		fmt.Println(f)
	}
	return state, all, nil
}

// confirm wants WORD typed, so that no stray Return starts anything.
func confirm(yes bool, word string) error {
	if yes {
		return nil
	}
	fmt.Printf("输入“%s”继续：", word)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if strings.TrimSpace(line) != word {
		if err != nil {
			fmt.Println()
		}
		return errors.New("已取消，平板没有改动")
	}
	return nil
}

// push sends the files to an installer that runs already.
func push(c *config.Config, o options) error {
	installer, files, err := load(c)
	if err != nil {
		return err
	}
	return hand(c, files, o.port, installer, nil)
}

// hand copies what the tablet must not lose to the computer, and then gives the installer its files. RECORD is the installation that started
// it, nil when it ran already. Nothing goes either way before the tablet is known to be that one and to start from Android's slot next.
func hand(c *config.Config, files []link.File, port string, installer *image.Image, record *journal.Record) error {
	var l *link.Link
	var err error
	if port != "" {
		l, err = link.OpenWithin(port, installerStart)
	} else {
		l, err = link.Wait(installerStart)
	}
	if err != nil {
		return err
	}
	defer l.Close()
	record, target, err := meet(c, l, installer, record)
	if err != nil {
		return err
	}
	if err := backup(l, record, target != installer.SHA256); err != nil {
		return fmt.Errorf("备份没做成，没有继续：%w", err)
	}
	if err := l.Push(files, "/run", meter("传文件")); err != nil {
		return err
	}
	if err := record.Mark(journal.Handed); err != nil {
		return err
	}
	fmt.Println("文件已传完并校验，可以拔线。接着在平板屏幕上操作")
	return nil
}

// meet asks the installer on the other end which tablet it runs on and how its slots stand (tooling/installer/boot_slot.py state). It returns the
// record to go on with and the sum of what is in the other slot's boot partition.
func meet(c *config.Config, l *link.Link, installer *image.Image, record *journal.Record) (*journal.Record, string, error) {
	out, err := l.Run(stateCommand, nil, time.Minute)
	if err != nil {
		return nil, "", err
	}
	var is struct{ Tablet, Started, Next, Stopped, Target string }
	if err := json.Unmarshal([]byte(out[strings.LastIndexByte(out, '\n')+1:]), &is); err != nil || is.Tablet == "" || is.Target == "" {
		return nil, "", errors.New("平板上的安装器没说清自己的状态，可能是旧的安装器：用这次的 installer.img 重新启动它")
	}
	written := record // the installation that put the installer into the boot partition it has started from
	if record == nil {
		if written, err = journal.Last(c.Install.Backup, is.Tablet); err != nil {
			return nil, "", err
		}
		if written != nil && (!written.Open() || is.Started != config.Target) {
			written = nil
		}
	} else if record.Route != journal.Slot {
		written = nil
	}
	switch {
	case record != nil && record.Tablet != is.Tablet:
		return nil, "", errors.New("连上的不是刚才那台平板，什么都没传")
	case is.Stopped != "":
		return nil, "", fmt.Errorf("平板上的安装器停住了，不能安装：%s", is.Stopped)
	case is.Next != config.Home:
		return nil, "", fmt.Errorf("平板下次启动不是从 %s 槽（它说 %q），不能安装", config.Home, is.Next)
	case written != nil && is.Started != config.Target:
		return nil, "", fmt.Errorf("平板上运行的不是刚写进 %s 的安装器，什么都没传", tablet.Installer)
	case written != nil && is.Target != written.Image:
		return nil, "", fmt.Errorf("%s 里的内容和写进去的不一样，不能安装", tablet.Installer)
	}
	if written != nil {
		if err := written.Mark(journal.Running); err != nil {
			return nil, "", err
		}
		fmt.Printf("%s 读回来和安装镜像一致，下次启动回 %s 槽\n", tablet.Installer, config.Home)
	}
	if record == nil { // what is copied now gets a folder of its own, whatever an earlier run left behind
		if record, err = journal.New(c.Install.Backup, journal.Record{Tablet: is.Tablet, Route: journal.Found, Image: installer.SHA256}); err != nil {
			return nil, "", err
		}
	}
	if !record.Had(journal.Running) {
		err = record.Mark(journal.Running)
	}
	return record, is.Target, err
}

// backup copies the partition tables of all the tablet's disks and the boot images of the system there is into the record's folder, reads
// them back there, and lists their sums. TARGET is whether the other slot's boot partition still has what was there before the installer.
func backup(l *link.Link, record *journal.Record, target bool) error {
	const made = "/run/piano/padctl"
	disks, err := l.Run("mkdir -p "+made+" && for d in /sys/block/sd*; do n=${d##*/}; sgdisk --backup="+made+"/gpt-$n.bin /dev/$n >/dev/null || exit 1; echo $n; done",
		nil, time.Minute)
	if err != nil {
		return err
	}
	from := map[string]string{}
	for _, d := range strings.Fields(disks) {
		from["gpt-"+d+".bin"] = made + "/gpt-" + d + ".bin"
	}
	if len(from) == 0 {
		return errors.New("平板没有给出任何分区表")
	}
	for _, p := range []string{"boot_a", "init_boot_a", "vendor_boot_a"} {
		from[p+".img"] = "/dev/disk/by-partlabel/" + p
	}
	if target {
		from[tablet.Installer+".img"] = "/dev/disk/by-partlabel/" + tablet.Installer
	}
	sums := map[string]string{}
	for name, path := range from {
		if sums[name], err = l.Pull(path, filepath.Join(record.Folder(), name)); err != nil {
			return err
		}
	}
	if err := record.Seal(sums); err != nil {
		return err
	}
	if record.Route == journal.Slot {
		record.Notes = append(record.Notes, "分区表是从 "+config.Target+" 槽启动时备份的，两个槽的分区类型那时是对调的：不能原样写回，引导程序换回 "+config.Home+" 槽时会自己改")
	}
	if err := record.Mark(journal.Saved); err != nil {
		return err
	}
	fmt.Println("分区表和启动镜像已备份到 " + record.Folder())
	return nil
}

// meter prints a line per tenth.
func meter(what string) func(done, total int64) {
	last := int64(-1)
	return func(done, total int64) {
		if total == 0 || done*10/total == last {
			return
		}
		last = done * 10 / total
		fmt.Printf("%s %d%%（%d / %d MB）\n", what, last*10, done/1e6, total/1e6)
	}
}
