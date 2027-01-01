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
	"strings"
	"time"

	"padctl/internal/fastboot"
)

const (
	patience  = 15 * time.Second
	flashTime = 5 * time.Minute
	startTime = 2 * time.Minute // from Android into fastbootd: 24 s measured
)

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
type Programs struct{ ADB, Fastboot string }

// Tablet is the one found, in the mode it was in then.
type Tablet struct {
	programs Programs
	serial   string
	Mode     Mode
}

var errNone = errors.New("没找到平板：在安卓里打开 USB 调试，用能传数据的线连到 Mac")

// Find finds the one tablet there is, or the one with SERIAL.
func (p Programs) Find(serial string) (*Tablet, error) {
	for _, program := range []string{p.ADB, p.Fastboot} {
		if _, err := exec.LookPath(program); err != nil {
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
		return nil, errNone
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
	return "", nil // it does not know the variable
}

// Key names this tablet in a file on the computer without giving its serial number away.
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

// Flash writes the image at PATH to PARTITION.
func (t *Tablet) Flash(partition, path string) error {
	out, err := run(flashTime, t.programs.Fastboot, "-s", t.serial, "flash", partition, path)
	if err != nil {
		return failed("写 "+partition, out, err)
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

// Activate makes SLOT the one the tablet starts from, and asks it whether that is so.
func (t *Tablet) Activate(slot string) error {
	if out, err := run(patience, t.programs.Fastboot, "-s", t.serial, "set_active", slot); err != nil {
		return failed("切换到 "+slot+" 槽", out, err)
	}
	now, err := t.Get("current-slot")
	if err != nil {
		return err
	}
	if strings.TrimPrefix(strings.ToLower(now), "_") != slot {
		return fmt.Errorf("切换到 %s 槽后，平板说现在是 %q", slot, now)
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
