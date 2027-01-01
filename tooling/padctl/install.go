// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"padctl/internal/config"
	"padctl/internal/fastboot"
	"padctl/internal/image"
	"padctl/internal/link"
	"padctl/internal/tablet"
)

const installerStart = 3 * time.Minute

var programs = tablet.Programs{ADB: "adb", Fastboot: "fastboot"}

// install starts the installer on the tablet and hands it the files it needs. What is erased is chosen and confirmed on its screen.
//
// From Android the installer goes into the boot partition of the slot Android is not in, which is then made the active one. Android's own
// slot is not written. The installer makes Android's slot active again as soon as it runs; when it does not run, the bootloader does so after
// a few tries. In the bootloader's own fastboot, where a computer can use it, the installer starts from memory instead.
func install(c *config.Config, o options) error {
	installer, err := image.Open(c.Install.Image())
	if err != nil {
		return err
	}
	files, err := link.Bundle(installer)
	if err != nil {
		return err
	}
	fmt.Printf("安装文件完整：%d 个\n", len(files))
	t, err := programs.Find(o.serial)
	if err != nil {
		return err
	}
	switch t.Mode {
	case tablet.Android:
		if err := checkAndroid(t, c.Tablet.Product); err != nil {
			return err
		}
		if err := checkSlots(c, t); err != nil {
			return err
		}
		fmt.Println("平板在安卓里，重启进 fastbootd")
		if err := t.EnterFastbootd(); err != nil {
			return err
		}
	case tablet.Fastbootd:
		if err := recorded(c, t); err != nil {
			return err
		}
	}
	if err := inspect(t, c); err != nil {
		return err
	}
	slot := opposite(c.Tablet.Slot)
	partition, writes := "boot_"+slot, t.Mode == tablet.Fastbootd
	if writes {
		if err := fits(t, partition, installer.Size); err != nil {
			return err
		}
		fmt.Printf("\n接下来：把安装器写进空着的 %s 并从那里启动。%s 槽不写。\n", partition, c.Tablet.Slot)
	} else {
		fmt.Println("\n接下来：从内存启动安装器，不写平板。")
	}
	fmt.Println("清空数据要在平板屏幕上再确认一次。")
	if err := confirm(o.yes, "安装"); err != nil {
		if writes {
			fmt.Println("平板正在重启")
			err = errors.Join(err, t.Restart())
		}
		return err
	}
	if writes {
		if err := t.Flash(partition, installer.Path); err != nil {
			return fmt.Errorf("%w（启动槽位没换，平板照常进安卓）", err)
		}
		if err := t.Activate(slot); err != nil {
			return errors.Join(err, t.Activate(c.Tablet.Slot))
		}
		err = t.Restart()
	} else {
		err = t.Boot(installer.Path)
	}
	if err != nil {
		return err
	}
	fmt.Println("安装器正在启动，先别拔线")
	if err := hand(c, files, o.port); err != nil {
		return fmt.Errorf("%w\n平板已进安装界面：别拔线，运行 padctl push 重来\n没进安装界面：等它自己退回安卓", err)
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

func inspect(t *tablet.Tablet, c *config.Config) error {
	all, err := fastboot.Inspect(t, c.Tablet.Product, c.Tablet.Slot)
	for _, f := range all {
		fmt.Printf("[%s] %s：%s\n", f.Level, f.What, f.Found)
	}
	if err != nil {
		return err
	}
	if !fastboot.Ready(all) {
		return errNotReady
	}
	return nil
}

func fits(t *tablet.Tablet, partition string, size int64) error {
	answer, err := t.Get("partition-size:" + partition)
	if err != nil {
		return err
	}
	have, err := strconv.ParseInt(strings.TrimPrefix(strings.ToLower(answer), "0x"), 16, 64)
	if err != nil {
		return fmt.Errorf("读不到 %s 的大小：%q", partition, answer)
	}
	if have != size { // its seal is at the end of the partition
		return fmt.Errorf("安装镜像 %d 字节，%s 有 %d 字节，不能写", size, partition, have)
	}
	return nil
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
	installer, err := image.Open(c.Install.Image())
	if err != nil {
		return err
	}
	files, err := link.Bundle(installer)
	if err != nil {
		return err
	}
	return hand(c, files, o.port)
}

// hand copies what the tablet must not lose to the computer, and then gives the installer its files.
func hand(c *config.Config, files []link.File, port string) error {
	var l *link.Link
	var err error
	if port != "" {
		l, err = link.Open(port)
	} else {
		l, err = link.Wait(installerStart)
	}
	if err != nil {
		return err
	}
	defer l.Close()
	if err := backup(l, c.Install.Backup); err != nil {
		return fmt.Errorf("备份没做成，没有继续：%w", err)
	}
	if err := l.Push(files, "/run", meter("传文件")); err != nil {
		return err
	}
	fmt.Println("文件已传完并校验，可以拔线。接着在平板屏幕上操作")
	return nil
}

// backup copies the partition tables of all the tablet's disks and the boot images of the system there is into a new folder under PARENT.
func backup(l *link.Link, parent string) error {
	const made = "/run/piano/padctl"
	disks, err := l.Run("mkdir -p "+made+" && for d in /sys/block/sd*; do n=${d##*/}; sgdisk --backup="+made+"/gpt-$n.bin /dev/$n >/dev/null || exit 1; echo $n; done",
		nil, time.Minute)
	if err != nil {
		return err
	}
	folder := filepath.Join(parent, time.Now().Format("2006-01-02-150405"))
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	var list strings.Builder
	for _, d := range strings.Fields(disks) {
		if err := keep(l, made+"/gpt-"+d+".bin", folder, "gpt-"+d+".bin", &list); err != nil {
			return err
		}
	}
	for _, p := range []string{"boot_a", "init_boot_a", "vendor_boot_a"} {
		if err := keep(l, "/dev/disk/by-partlabel/"+p, folder, p+".img", &list); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "SHA256SUMS"), []byte(list.String()), 0o600); err != nil {
		return err
	}
	fmt.Println("分区表和启动镜像已备份到 " + folder)
	return nil
}

func keep(l *link.Link, from, folder, name string, list *strings.Builder) error {
	sum, err := l.Pull(from, filepath.Join(folder, name))
	fmt.Fprintf(list, "%s  %s\n", sum, name)
	return err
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

// back makes the tablet start Android again.
func back(c *config.Config, o options) error {
	t, err := programs.Find(o.serial)
	if err != nil {
		return err
	}
	if t.Mode == tablet.Android {
		fmt.Println("平板已经在安卓里")
		return nil
	}
	if t.Mode == tablet.Menu {
		return errors.New("平板在启动菜单里：直接在屏幕上选 HyperOS")
	}
	slot, err := t.Get("current-slot")
	if err != nil {
		return err
	}
	if slot = strings.TrimPrefix(strings.ToLower(slot), "_"); slot != c.Tablet.Slot {
		// Only from the slot an installation used: Android may be at home in the other one, and its firmware is then the newer.
		boot, err := t.Get("slot-successful:" + c.Tablet.Slot)
		if err != nil {
			return err
		}
		mine, err := t.Get("slot-successful:" + slot)
		if err != nil {
			return err
		}
		if !strings.EqualFold(boot, "yes") || strings.EqualFold(mine, "yes") {
			fmt.Printf("槽位没换，仍是 %s\n", slot)
		} else if err := t.Activate(c.Tablet.Slot); err != nil {
			return err
		} else {
			fmt.Printf("已切回 %s 槽\n", c.Tablet.Slot)
		}
	}
	fmt.Println("正在重启")
	return t.Restart()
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
