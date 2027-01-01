// SPDX-License-Identifier: GPL-2.0-or-later

// Package tablet finds the tablet on the USB cable, in Android or in one of its fastboots, and runs adb and fastboot on it.
package tablet

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"padctl/internal/fastboot"
)

const (
	patience  = 15 * time.Second
	flashTime = 5 * time.Minute
	startTime = 2 * time.Minute // from Android into fastbootd: 24 s measured
	// From Android into the bootloader's fastboot. It is there within half a minute, or this computer does not see it.
	seenTime = 45 * time.Second
)

// Installer is the one partition this program writes: the boot partition of the slot Android and macOS do not start from.
const Installer = "boot_b"

// Mode is what runs on the tablet.
type Mode int

const (
	Android Mode = iota
	Fastbootd
	Bootloader // the tablet's own fastboot, which an Apple silicon Mac's USB port may fail to recognise
	Menu       // the boot menu's fastboot
)

func (m Mode) String() string {
	return [...]string{"安卓", "fastbootd", "官方 FASTBOOT", "启动菜单"}[m]
}

// Programs are the names of adb and fastboot: a test has its own.
type Programs struct {
	ADB, Fastboot string
	Patience      time.Duration // how long a tablet may take into the bootloader's fastboot, if not seenTime
}

func (p Programs) seen() time.Duration {
	if p.Patience > 0 {
		return p.Patience
	}
	return seenTime
}

// Tablet is the one found, in the mode it was in then.
type Tablet struct {
	programs Programs
	serial   string
	Mode     Mode
}

// ErrNone is no tablet on the cable, in Android or in a fastboot this computer sees.
var ErrNone = errors.New("没找到平板：在安卓里打开 USB 调试，用能传数据的线连到 Mac")

// Find finds the one tablet there is, or the one with SERIAL.
func (p Programs) Find(serial string) (*Tablet, error) {
	for _, program := range []string{p.ADB, p.Fastboot} {
		if _, err := exec.LookPath(program); err != nil {
			if runtime.GOOS == "windows" {
				return nil, fmt.Errorf("没找到 %s：把谷歌 platform-tools 的文件夹加进 PATH", program)
			}
			return nil, fmt.Errorf("没找到 %s：先运行 brew install --cask android-platform-tools", program)
		}
	}
	var found []*Tablet
	var refused error
	out, err := run(patience, p.Fastboot, "devices")
	if err != nil {
		return nil, fmt.Errorf("fastboot devices 失败：%w", err)
	}
	for _, s := range fastboot.Devices(out) {
		if serial == "" || s == serial {
			found = append(found, &Tablet{p, s, Bootloader})
		}
	}
	if out, err = run(patience, p.ADB, "devices"); err != nil {
		return nil, fmt.Errorf("adb devices 失败：%w", err)
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || serial != "" && f[0] != serial {
			continue
		}
		switch f[1] {
		case "device":
			found = append(found, &Tablet{p, f[0], Android})
		case "unauthorized":
			refused = errors.New("平板还没允许这台 Mac 调试：在平板上点“允许”")
		}
	}
	switch {
	case len(found) > 1:
		return nil, fmt.Errorf("连了 %d 台设备：只留要装的那台，或用 --serial 指定", len(found))
	case len(found) == 0 && refused != nil:
		return nil, refused
	case len(found) == 0:
		return nil, ErrNone
	}
	t := found[0]
	if t.Mode != Bootloader {
		return t, nil
	}
	name, err := t.Get("product")
	if err != nil {
		return nil, err
	}
	userspace, err := t.Get("is-userspace")
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(strings.ToLower(name), "-uefi") {
		t.Mode = Menu
	} else if strings.EqualFold(userspace, "yes") {
		t.Mode = Fastbootd
	}
	return t, nil
}

// Get asks fastboot for VARIABLE.
func (t *Tablet) Get(variable string) (string, error) {
	out, err := run(patience, t.programs.Fastboot, "-s", t.serial, "getvar", variable)
	if value := fastboot.Value(out, variable); value != "" {
		return value, nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "", fmt.Errorf("平板 %v 没有回答：重新插线再试", patience)
	}
	if err != nil && !strings.Contains(out, "(remote") { // the tablet itself has not said no
		return "", failed("问平板 "+variable, out, err)
	}
	return "", nil // it does not know the variable
}

// Everything is what fastboot answers to "all", without the lines that have the serial number in them.
func (t *Tablet) Everything() (string, error) {
	out, err := run(patience, t.programs.Fastboot, "-s", t.serial, "getvar", "all")
	if err != nil {
		return "", failed("读平板的全部信息", out, err)
	}
	var kept strings.Builder
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, t.serial) && !strings.Contains(strings.ToLower(line), "serial") {
			kept.WriteString(line + "\n")
		}
	}
	return kept.String(), nil
}

// Key names this tablet in a file on the computer without giving its serial number away. The installer on the tablet makes the same one
// (tooling/installer/boot_slot.py state).
func (t *Tablet) Key() string {
	sum := sha256.Sum256([]byte(t.serial))
	return hex.EncodeToString(sum[:6])
}

// Property is a system property of the Android that runs.
func (t *Tablet) Property(name string) (string, error) {
	out, err := run(patience, t.programs.ADB, "-s", t.serial, "shell", "getprop", name)
	if err != nil {
		return "", fmt.Errorf("读不到安卓的 %s：%w", name, err)
	}
	return strings.TrimSpace(out), nil
}

// Boots is how often Android has started since its data was last erased, 0 when it does not say.
func (t *Tablet) Boots() (int, error) {
	out, err := run(patience, t.programs.ADB, "-s", t.serial, "shell", "settings", "get", "global", "boot_count")
	if err != nil {
		return 0, fmt.Errorf("读不到安卓的启动次数：%w", err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil || n < 0 {
		return 0, nil
	}
	return n, nil
}

// ErrUnseen is a tablet that went into the bootloader's fastboot and that this computer does not see there.
var ErrUnseen = errors.New("这台电脑读不到平板的官方 FASTBOOT")

// EnterBootloader restarts Android, or fastbootd, into the bootloader's own fastboot and waits until the same tablet answers there.
func (t *Tablet) EnterBootloader() error {
	program := t.programs.ADB
	if t.Mode == Fastbootd {
		program = t.programs.Fastboot
	}
	if out, err := run(patience, program, "-s", t.serial, "reboot", "bootloader"); err != nil {
		return failed("重启进官方 FASTBOOT", out, err)
	}
	for end := time.Now().Add(t.programs.seen()); time.Now().Before(end); time.Sleep(time.Second) {
		if now, err := t.programs.Find(t.serial); err == nil && now.Mode == Bootloader {
			*t = *now
			return nil
		}
	}
	return ErrUnseen
}

// EnterFastbootd restarts Android, or the bootloader's own fastboot, into fastbootd and waits until the same tablet answers there.
func (t *Tablet) EnterFastbootd() error {
	program := t.programs.ADB
	if t.Mode == Bootloader {
		program = t.programs.Fastboot
	}
	if out, err := run(patience, program, "-s", t.serial, "reboot", "fastboot"); err != nil {
		return failed("重启进 fastbootd", out, err)
	}
	now, err := t.programs.WaitFastbootd(t.serial)
	if err != nil {
		return err
	}
	*t = *now
	return nil
}

// WaitFastbootd waits until the tablet, the one with SERIAL if that is known, answers in fastbootd.
func (p Programs) WaitFastbootd(serial string) (*Tablet, error) {
	for end := time.Now().Add(startTime); time.Now().Before(end); time.Sleep(time.Second) {
		if t, err := p.Find(serial); err == nil && t.Mode == Fastbootd {
			return t, nil
		}
	}
	return nil, fmt.Errorf("平板 %v 内没进 fastbootd：看一下屏幕，重新插线再试", startTime)
}

// Flash writes the installer image at PATH to its partition, the only one this program can name to fastboot. Only fastbootd is asked to.
func (t *Tablet) Flash(path string) error {
	if t.Mode != Fastbootd {
		return fmt.Errorf("平板在%s里，不写 %s", t.Mode, Installer)
	}
	out, err := run(flashTime, t.programs.Fastboot, "-s", t.serial, "flash", Installer, path)
	if err != nil {
		return failed("写 "+Installer, out, err)
	}
	return nil
}

// Boot starts the image at PATH from memory. Only the bootloader's own fastboot can.
func (t *Tablet) Boot(path string) error {
	out, err := run(flashTime, t.programs.Fastboot, "-s", t.serial, "boot", path)
	if err != nil {
		return failed("启动镜像", out, err)
	}
	return nil
}

// Activate asks the tablet to start from SLOT. That it took the command is no proof: what it says afterwards about the current slot is only
// what it was told (AOSP fastbootd keeps it in a variable), so the caller reads the slots' marks.
func (t *Tablet) Activate(slot string) error {
	if slot != "a" && slot != "b" {
		return fmt.Errorf("没有 %q 这个槽位", slot)
	}
	if out, err := run(patience, t.programs.Fastboot, "-s", t.serial, "set_active", slot); err != nil {
		return failed("切换到 "+slot+" 槽", out, err)
	}
	return nil
}

// Restart leaves fastboot for the system in the active slot.
func (t *Tablet) Restart() error {
	if out, err := run(patience, t.programs.Fastboot, "-s", t.serial, "reboot"); err != nil {
		return failed("重启", out, err)
	}
	return nil
}

func failed(what, out string, err error) error {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return fmt.Errorf("%s失败：%w：%s", what, err, strings.TrimSpace(lines[len(lines)-1]))
}

func run(limit time.Duration, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	out, err := exec.CommandContext(ctx, program, args...).CombinedOutput()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return string(out), err
}
