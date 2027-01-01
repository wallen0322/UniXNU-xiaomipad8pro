// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"padctl/internal/fastboot"
	"padctl/internal/journal"
)

// Whole runs of padctl against a stand-in tablet (tests/stand-in-tablet.py) that fails at one point. What counts is every command that
// reached it besides questions: no case may have a write, a change of slot or a restart that is not listed.

func TestMain(m *testing.M) {
	if os.Getenv("PADCTL_RUN") == "" {
		os.Exit(m.Run())
	}
	installerStart, programs.Patience = 2*time.Second, time.Second
	pause, leaving, silence = 50*time.Millisecond, 1500*time.Millisecond, 3*time.Second
	main()
}

const (
	five  = "OS4.0.5.0.XPYCNXM"
	six   = "OS4.0.6.0.XPYCNXM"
	flash = "fastboot flash boot_b IMAGE"
	toB   = "fastboot set_active b"
	toA   = "fastboot set_active a"
	again = "fastboot reboot"
	boot  = "fastboot boot IMAGE"
	intoD = "adb reboot fastboot"
	intoB = "adb reboot bootloader"
	dToB  = "fastboot reboot bootloader"
	// Seen running in b, then, with the very next start, in a.
	proven = `{"KEY":{"b":{"system":"` + five + `","last_start":41},"a":{"system":"` + six + `","last_start":42}}}`
)

type files map[string]string

// An installation that stopped after the change of slot.
const opened = `{"tablet":"KEY","route":"other-slot","installer_sha256":"x","steps":[{"step":"switching","at":"2026-12-01T00:00:00Z"},{"step":"switched","at":"2026-12-01T00:00:01Z"}]}`

// pad is a stand-in tablet with a folder for the computer's side.
type pad struct {
	t    *testing.T
	home string
}

func stand(t *testing.T, change files) pad {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := pad{t, home}
	command := exec.Command("python3", "tests/stand-in-tablet.py", home, "../installer/server", "small")
	var said bytes.Buffer
	command.Stdout, command.Stderr = &said, &said
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		command.Process.Kill()
		command.Wait()
		exec.Command("chmod", "-R", "u+w", home).Run() // a case may take it away
	})
	for end := time.Now().Add(20 * time.Second); p.read("port") == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the stand-in did not start: ", said.String())
		}
	}
	os.Symlink(mustAbs(t, "../installer"), filepath.Join(home, "installer"))
	settings, err := os.ReadFile("padctl.toml")
	if err != nil {
		t.Fatal(err)
	}
	p.put("mac/padctl.toml", strings.NewReplacer("private/bundle", "install", "private/backup", "backup", "private/update/store", "update/store").Replace(string(settings)))
	p.put("mac/backup/slots.json", proven)
	for name, text := range change {
		p.put(name, text)
	}
	return p
}

func mustAbs(t *testing.T, path string) string {
	full, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return full
}

func (p pad) put(name, text string) {
	p.t.Helper()
	path := filepath.Join(p.home, name)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(text, "KEY", "cb1ad2119d8f")+"\n"), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p pad) read(name string) string {
	raw, _ := os.ReadFile(filepath.Join(p.home, name))
	return strings.TrimSpace(string(raw))
}

// run is padctl with WORDS, what it said, and whether it went well.
func (p pad) run(words ...string) (string, bool) {
	self, err := os.Executable()
	if err != nil {
		p.t.Fatal(err)
	}
	command := exec.Command(self, append(words, "--port", p.read("port"))...)
	command.Dir = filepath.Join(p.home, "mac")
	command.Env = append(os.Environ(), "PADCTL_RUN=1", "PATH="+filepath.Join(p.home, "bin")+":"+os.Getenv("PATH"))
	out, err := command.CombinedOutput()
	return string(out), err == nil
}

var named = regexp.MustCompile(`\S+/installer\.img`)

// did is what was done to the tablet since the last time, without the questions.
func (p pad) did() []string {
	var done []string
	for _, line := range strings.Split(p.read("log"), "\n") {
		if line == "" || strings.HasSuffix(line, " devices") || strings.Contains(line, " getvar ") || strings.Contains(line, " shell ") {
			continue
		}
		done = append(done, named.ReplaceAllString(strings.Replace(line, " -s AAA", "", 1), "IMAGE"))
	}
	p.put("log", "")
	return done
}

func (p pad) step() journal.Step {
	r, err := journal.Last(filepath.Join(p.home, "mac/backup"), "cb1ad2119d8f")
	if err != nil {
		p.t.Fatal(err)
	}
	if r == nil {
		return ""
	}
	return r.Step()
}

func (p pad) expect(words string, good bool, says string, did ...string) {
	p.t.Helper()
	out, ok := p.run(strings.Fields(words)...)
	if done := p.did(); ok != good || !strings.Contains(out, says) || fmt.Sprint(done) != fmt.Sprint(did) {
		p.t.Errorf("padctl %s: went well %v, done %q, want %q and %q\n%s", words, ok, done, did, says, out)
	}
}

const gone = "echo off >mode; gone"

func TestInstallFaults(t *testing.T) {
	type list = []string
	for _, c := range []struct {
		name   string
		change files
		good   bool
		says   string
		did    list
		step   journal.Step
	}{
		// What must be so before the other slot is used.
		{"everything is known", nil, true, "可以拔线", list{intoD, flash, toB, again}, journal.Handed},
		{"b is barred: as after an update", files{"barred-b": "yes"}, true, "证明不了 b 槽能启动", list{intoD, dToB, boot}, journal.Handed},
		{"b never started", files{"started-b": "no"}, true, "从内存启动", list{intoD, dToB, boot}, journal.Handed},
		{"b does not answer", files{"vars/slot-unbootable:b": ""}, true, "从内存启动", list{intoD, dToB, boot}, journal.Handed},
		{"a has lost its mark", files{"started-a": "no"}, true, "从内存启动", list{intoD, dToB, boot}, journal.Handed},
		{"macOS alone", files{"vars/partition-size:userdata": "0x400000000"}, true, "看着只有 macOS", list{intoD, dToB, boot}, journal.Handed},
		{"an old change of slot, and Android runs", files{"mac/backup/1/install.json": opened}, true, "可以拔线", list{intoD, flash, toB, again}, journal.Handed},
		{"no slot count", files{"vars/slot-count": ""}, true, "从内存启动", list{intoD, dToB, boot}, journal.Handed},
		{"b was never seen", files{"mac/backup/slots.json": "{}"}, true, "没有 b 槽的版本记录", list{intoB, boot}, journal.Handed},
		{"an old record", files{"mac/backup/slots.json": `{"KEY":{"a":"` + six + `","b":"` + five + `"}}`}, true, "按这台 Mac 的记录", list{"adb reboot fastboot", "fastboot flash boot_b IMAGE", "fastboot set_active b", "fastboot reboot"}, journal.Handed},
		{"an old record of another system in a", files{"mac/backup/slots.json": `{"KEY":{"a":"OS3.0.9.0.WPYCNXM","b":"` + five + `"}}`}, true, "没有 b 槽的版本记录", list{intoB, boot}, journal.Handed},
		{"a system nobody has read", files{"system": "OS5.0.1.0.XPYCNXM"}, true, "不写平板", list{intoB, boot}, journal.Handed},
		{"this computer does not see the bootloader", files{"barred-b": "yes", "unseen": ""}, false, "fastboot boot installer.img", list{intoD, dToB}, ""},

		// What stops both ways. In Android nothing at all is done then.
		{"another tablet", files{"product": "erhai"}, false, "不是这款平板", nil, ""},
		{"Android is in b", files{"active": "b"}, false, "安卓现在在 b 槽", nil, ""},
		{"a is barred", files{"barred-a": "yes"}, false, "现在还不能安装", list{intoD}, ""},
		{"an update is being merged", files{"vars/snapshot-update-status": "merging"}, false, "现在还不能安装", list{intoD}, ""},
		{"an update waits for its restart", files{"vars/snapshot-update-status": "snapshotted"}, false, "现在还不能安装", list{intoD}, ""},
		{"an update it does not tell", files{"vars/snapshot-update-status": ""}, false, "现在还不能安装", list{intoD}, ""},
		{"locked", files{"vars/unlocked": "no"}, false, "先解锁", list{intoD}, ""},
		{"boot_b has another size", files{"vars/partition-size:boot_b": "0x8000000"}, false, "不能写", list{intoD}, ""},
		{"boot_b without a size", files{"vars/partition-size:boot_b": ""}, false, "读不到 boot_b 的大小", list{intoD}, ""},

		// The write.
		{"the write fails", files{"before-flash": "no 'write error'"}, false, "启动槽位没换", list{intoD, flash}, journal.Writing},
		{"the cable goes during the write", files{"before-flash": "head -c 999 \"$v\" >flashed; " + gone}, false, "启动槽位没换", list{intoD, flash}, journal.Writing},
		{"b is barred after the write", files{"before-flash": "echo yes >barred-b"}, false, "不一样了", list{intoD, flash}, journal.Written},

		// The change of slot.
		{"it is refused", files{"before-set_active": "no 'not now'"}, false, "槽位没有改动", list{intoD, flash, toB}, journal.Undone},
		{"it is done by half", files{"before-set_active": "[ $v = a ] || { echo no >started-b; no 'boot lun'; }"}, false, "已换回 a 槽", list{intoD, flash, toB, toA}, journal.Undone},
		{"the record cannot be written any more", files{"before-set_active": "chmod a-w mac/backup/2*"}, false, "已经换到 b", list{intoD, flash, toB}, journal.Switching},
		{"it is said to be done and is not", files{"before-set_active": "[ $v = a ] || { echo b >told; exit 0; }"}, false, "已换回 a 槽", list{intoD, flash, toB, toA}, journal.Undone},
		{"the cable goes, and it was done", files{"before-set_active": "echo b >active; echo b >told; echo no >started-b; " + gone}, false, "运行 padctl back", list{intoD, flash, toB}, journal.Switching},
		{"half, and the way back fails", files{"before-set_active": "echo no >started-b; no 'boot lun'"}, false, "别关机别重启", list{intoD, flash, toB, toA}, journal.Undoing},

		// The start.
		{"the restart fails", files{"before-reboot": "no 'busy'"}, false, "安装器已写好", list{intoD, flash, toB, again}, journal.Switched},
		{"the installer never starts", files{"never": ""}, false, "退回安卓", list{intoD, flash, toB, again}, journal.Switched},
		{"another tablet answers", files{"serial": "BBB"}, false, "不是刚才那台平板", list{intoD, flash, toB, again}, journal.Switched},
		{"the next start is not a", files{"next": "b"}, false, "不能安装", list{intoD, flash, toB, again}, journal.Switched},
		{"the next start is not known", files{"next": ""}, false, "不能安装", list{intoD, flash, toB, again}, journal.Switched},
		{"the way back to a failed", files{"stopped": "a has no mark"}, false, "a has no mark", list{intoD, flash, toB, again}, journal.Switched},
		{"boot_b was not written whole", files{"before-set_active": "echo x >>flashed"}, false, "和写进去的不一样", list{intoD, flash, toB, again}, journal.Switched},
		{"an installer that does not know the question", files{"state": "boot_a is already marked"}, false, "旧的安装器", list{intoD, flash, toB, again}, journal.Switched},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := stand(t, c.change)
			p.expect("install --yes", c.good, c.says, c.did...)
			if step := p.step(); step != c.step {
				t.Errorf("the record stands at %q, want %q", step, c.step)
			}
			if p.read("active") == "b" != (c.step == journal.Switching || c.step == journal.Switched && (c.name == "the restart fails") || c.change["active"] == "b") {
				t.Error("the active slot is", p.read("active"))
			}
		})
	}
}

// What an installation left behind, and what padctl back makes of it.
func TestBack(t *testing.T) {
	t.Run("no record", func(t *testing.T) {
		t.Parallel()
		p := stand(t, files{"mode": "fastbootd", "active": "b", "told": "b", "started-b": "no"})
		p.expect("back", false, "什么都没做")
		p.put("started-b", "yes")
		p.expect("back", true, "槽位没换", again)
	})
	t.Run("an update since, which waits for its restart", func(t *testing.T) {
		t.Parallel()
		at := files{"active": "b", "told": "b", "started-b": "no", "mac/backup/1/install.json": opened, "vars/snapshot-update-status": "snapshotted", "mode": "fastbootd"}
		p := stand(t, at)
		p.expect("back", false, "让它装完")
		// Android was seen on the way: the record is closed, and no longer a reason for anything.
		p = stand(t, files{"mac/backup/1/install.json": opened})
		p.expect("status", true, "可以运行 padctl install")
		if p.step() != journal.Returned {
			t.Error(p.step())
		}
		for name, text := range at {
			if name != "mac/backup/1/install.json" {
				p.put(name, text)
			}
		}
		p.expect("back", false, "什么都没做")
	})
	t.Run("another tablet", func(t *testing.T) {
		t.Parallel()
		p := stand(t, files{"mode": "fastbootd", "active": "b", "told": "b", "product": "erhai"})
		p.expect("back", false, "什么都没做")
		p.expect("fastboot", true, "已经在 fastbootd 里")
		p.put("mode", "bootloader")
		p.expect("back", false, "什么都没做")
		p.expect("fastboot", false, "什么都没做")
		p.put("mode", "android")
		p.expect("fastboot", false, "什么都没做")
	})
	t.Run("no answer about the slot", func(t *testing.T) {
		t.Parallel()
		p := stand(t, files{"mode": "fastbootd", "vars/current-slot": ""})
		p.expect("back", false, "什么都没做")
	})
	t.Run("a damaged record", func(t *testing.T) {
		t.Parallel()
		p := stand(t, files{"mode": "fastbootd", "active": "b", "told": "b", "started-b": "no", "mac/backup/x/install.json": "{"})
		p.expect("back", false, "什么都没做")
		p.expect("install --yes", false, "现在还不能安装")
	})
	t.Run("nothing to undo", func(t *testing.T) {
		t.Parallel()
		p := stand(t, files{"mode": "fastbootd"})
		p.expect("back", true, "正在重启", again)
	})

	// cut is a tablet whose cable went while the slot was changed.
	cut := func(t *testing.T) pad {
		t.Parallel()
		p := stand(t, files{"before-set_active": "echo b >active; echo b >told; echo no >started-b; " + gone})
		p.expect("install --yes", false, "运行 padctl back", intoD, flash, toB)
		os.Remove(filepath.Join(p.home, "before-set_active"))
		return p
	}
	t.Run("the slot was changed", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "fastbootd")
		p.expect("back", true, "已切回 a 槽", toA, again)
		if p.read("active") != "a" || p.step() != journal.Undone {
			t.Error(p.read("active"), p.step())
		}
	})
	t.Run("the slot was changed, and the bootloader answers", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "bootloader")
		p.expect("install --yes", false, "先运行 padctl back")
		p.expect("fastboot", false, "先运行 padctl back")
		p.expect("status", false, "先运行 padctl back")
		p.expect("back", true, "已切回 a 槽", toA, again)
	})
	t.Run("half of it was changed", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "fastbootd")
		p.put("active", "a")
		p.put("told", "a")
		p.expect("install --yes", false, "先运行 padctl back")
		p.expect("back", true, "已切回 a 槽", toA, again)
	})
	t.Run("b does not say how it stands", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "fastbootd")
		for _, mark := range []string{"vars/slot-successful:b", "vars/slot-unbootable:b"} {
			p.put(mark, "")
			p.expect("back", false, "什么都没做")
			p.expect("status", false, "先运行 padctl back")
			os.Remove(filepath.Join(p.home, mark))
		}
	})
	t.Run("this computer does not see the bootloader", func(t *testing.T) {
		p := cut(t)
		for _, command := range []string{"back", "status", "install --yes"} {
			p.expect(command, false, "fastboot set_active a")
		}
	})
	t.Run("the way back is said to be done and is not", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "fastbootd")
		p.put("before-set_active", "echo a >told; exit 0")
		p.expect("back", false, "没有重启平板", toA)
	})
	t.Run("a is barred now", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "fastbootd")
		p.put("barred-a", "yes")
		p.expect("back", false, "没有重启平板")
	})
	t.Run("a does not say whether it is barred", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "fastbootd")
		p.put("vars/slot-unbootable:a", "")
		p.expect("back", false, "没有重启平板")
	})
	t.Run("the bootloader has gone back by itself", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "fastbootd")
		p.put("active", "a")
		p.put("told", "a")
		p.put("barred-b", "yes")
		p.expect("back", true, "正在重启", again)
	})
	t.Run("Android has moved to b since", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "fastbootd")
		p.put("started-b", "yes")
		p.expect("back", true, "槽位没换", again)
	})
	t.Run("the way back is cut off too", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "fastbootd")
		p.put("before-set_active", "echo no >started-a; "+gone)
		p.expect("back", false, "没有重启平板", toA)
		os.Remove(filepath.Join(p.home, "before-set_active"))
		p.put("mode", "fastbootd") // a's mark of a good start is gone, by this command
		p.expect("back", true, "已切回 a 槽", toA, again)
	})
	t.Run("another computer has no record", func(t *testing.T) {
		p := cut(t)
		p.put("mode", "fastbootd")
		os.RemoveAll(filepath.Join(p.home, "mac/backup"))
		p.expect("back", false, "什么都没做")
	})
}

// What the other languages of this repository hold of the same facts.
func TestMacOnly(t *testing.T) {
	raw, err := os.ReadFile("../persist/layout_pad2.py")
	if err != nil || !strings.Contains(string(raw), fmt.Sprintf("USERDATA_GIB_MIN, USERDATA_GIB_MAX = %d,", fastboot.MacOnly)) {
		t.Error("layout_pad2.py has another least size for Android", err)
	}
}

// What is copied, and that a second run takes a folder of its own.
func TestBackup(t *testing.T) {
	t.Parallel()
	p := stand(t, files{"barred-b": "yes"})
	sums := func(n, lines int, holds string) {
		t.Helper()
		lists, _ := filepath.Glob(filepath.Join(p.home, "mac/backup/2*/SHA256SUMS"))
		if len(lists) != n {
			t.Fatal("backups:", lists)
		}
		raw, _ := os.ReadFile(lists[n-1])
		if got := strings.Count(string(raw), "\n"); got != lines || strings.Contains(string(raw), "boot_b.img") != (holds != "") {
			t.Errorf("%s", raw)
		}
		check := exec.Command("shasum", "-a", "256", "-c", "SHA256SUMS")
		check.Dir = filepath.Dir(lists[n-1])
		if out, err := check.CombinedOutput(); err != nil {
			t.Errorf("%s", out)
		}
	}
	p.expect("install --yes", true, "可以拔线", intoD, dToB, boot)
	sums(1, 6, "boot_b") // nothing has written to it
	p.expect("push", true, "可以拔线")
	sums(2, 6, "boot_b")
	kept, _ := filepath.Glob(filepath.Join(p.home, "mac/backup/2*/getvar-all.txt"))
	if len(kept) != 0 {
		t.Error("questions are kept only where the tablet is written to:", kept)
	}
	// From the other slot boot_b holds the installer, and the record says that what was there is not kept.
	p = stand(t, nil)
	p.expect("install --yes", true, "备份不了", intoD, flash, toB, again)
	sums(1, 5, "")
	kept, _ = filepath.Glob(filepath.Join(p.home, "mac/backup/2*/getvar-all.txt"))
	if len(kept) != 1 {
		t.Fatal(kept)
	}
	if raw, _ := os.ReadFile(kept[0]); bytes.Contains(raw, []byte("AAA")) || !bytes.Contains(raw, []byte("product:piano")) {
		t.Errorf("%s", raw)
	}
	// An installer that is unplugged before it has its files is found again by push, from the same record.
	p = stand(t, files{"stopped": "wait"})
	p.expect("install --yes", false, "wait", intoD, flash, toB, again)
	p.put("stopped", "")
	p.expect("push", true, "读回来和安装镜像一致")
}

func TestUpdateOverTheCable(t *testing.T) {
	const (
		begun = `{"screen":"progress","percent":40,"stage":{"zh":"安装驱动","en":"x"},"detail":{"zh":"解压驱动","en":"x"},"steps":[]}`
		ended = `{"screen":"done","mode":"update","reboot_in":10,"reserved":[],"note":null}`
		wrong = `{"screen":"error","step":"boot","detail":"写进去后核对不上 / reads back differently","log":null,"can_reboot_android":false}`
		given = "installer cable_update.py 0.0.1"
		away  = "installer reboot"
	)
	type list = []string
	for _, c := range []struct {
		name   string
		change files
		yes    bool
		good   bool
		says   list
		did    list
		step   journal.Step
	}{
		{"from an old installer", files{"old": "", "shows": begun + "\n" + ended}, true, true,
			list{"更新到 0.0.1（平板上的安装器是 1.3.7）", "写入更新文件 50%", "40% 安装驱动：解压驱动", "更新完成"}, list{given, away}, journal.Handed},
		{"from one like this", files{"shows": ended}, true, true, list{"更新完成"}, list{given, away}, journal.Handed},
		{"nobody says yes", files{"shows": ended}, false, false, list{"已取消"}, nil, journal.Running},
		{"the tablet refuses", files{"refuses": "电量只有 10%"}, true, false, list{"平板上没写成：电量只有 10%\n", "还能照常启动"}, list{given}, journal.Saved},
		{"it is at work", files{"run/piano/live/screen.json": begun}, true, false, list{"平板正在安装（40%），没有打断它"}, nil, ""},
		{"the update fails", files{"shows": begun + "\n" + wrong}, true, false, list{"平板报错：写进去后核对不上\n", "日志：" + "/"}, list{given, away}, journal.Handed},
		{"it does not start by itself", files{"shows": `{"screen":"welcome"}`}, true, false, list{"平板停在安装器首页"}, list{given, away}, journal.Handed},
		{"nothing on its screen", files{"shows": ""}, true, false, list{"看平板屏幕停在哪儿"}, list{given, away}, journal.Handed},
		{"the next start is in b", files{"next": "b"}, true, false, list{"下次启动不是从 a 槽"}, nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.change["mode"] = "installer"
			p := stand(t, c.change)
			words := list{"update", "tablet"}
			if c.yes {
				words = append(words, "--yes")
			}
			out, ok := p.run(words...)
			for _, says := range c.says {
				if !strings.Contains(out, says) {
					t.Errorf("it does not say %q", says)
				}
			}
			if did := p.did(); ok != c.good || fmt.Sprint(did) != fmt.Sprint(c.did) || p.step() != c.step {
				t.Errorf("went well %v, done %q, at %q", ok, did, p.step())
			}
			if t.Failed() {
				t.Log(out)
			}
			if c.did != nil && !strings.Contains(p.read("cached"), "cable_update.py\ninstaller.img\nkernel.tar.zst\nprebuilt-manifest.json\nuefi") {
				t.Error("the tablet got ", p.read("cached"))
			}
			if c.good {
				if logs, _ := filepath.Glob(filepath.Join(p.home, "mac/backup/*/install-*.log")); len(logs) != 1 {
					t.Error("logs: ", logs)
				}
			}
			if !ok && len(c.did) < 2 {
				time.Sleep(400 * time.Millisecond)
				if _, err := os.Stat(filepath.Join(p.home, "run/installer-host")); err == nil && c.step != "" {
					t.Error("the tablet still waits for the computer")
				}
			}
		})
	}
}

func TestLookingIn(t *testing.T) {
	p := stand(t, files{"mode": "installer", "run/piano/live/screen.json": `{"screen":"wifi"}`, "run/piano/live/install.log": "STEP check"})
	p.expect("log", true, "平板停在连 Wi-Fi 那一页")
	if logs, _ := filepath.Glob(filepath.Join(p.home, "mac/logs/install-*.log")); len(logs) != 1 {
		t.Error("logs: ", logs)
	}
	p.expect("run pwd", true, "/")
	if _, err := os.Stat(filepath.Join(p.home, "run/installer-host")); err == nil {
		t.Error("looking took the screen from the user")
	}
	p.put("old", "")
	p.expect("log", false, "版本太旧")
}
