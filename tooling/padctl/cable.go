// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"padctl/internal/config"
	"padctl/internal/image"
	"padctl/internal/journal"
	"padctl/internal/link"
)

const (
	work       = "/run/piano"
	live       = work + "/live" // setup_server.py LIVE
	tabletHalf = "cable_update.py"
)

var (
	pause       = time.Second      // between two looks at the tablet
	leaving     = 40 * time.Second // the installer has this long to restart
	silence     = 3 * time.Minute  // and this long to show something afterwards: its start, or a tablet that is off the cable
	writingTime = 10 * time.Minute // for the new installer and the update's files, some 300 MB
)

// updateTablet puts this computer's installation package onto a tablet that is in its installer, whatever version that is, and keeps macOS and
// its data. It is the update from macOS (tooling/update/stage_system.py) with the cable in the place of the network: everything is collected
// here, goes onto the tablet's ESP with the new installer, and the new installer does the rest by itself after a restart.
func updateTablet(c *config.Config, o options) error {
	if runtime.GOOS == "windows" {
		return errors.New("插线更新要在 Mac 上运行：Windows 连不上平板的安装器")
	}
	installer, _, err := load(c)
	if err != nil {
		return err
	}
	folder, version, err := collect(c)
	if err != nil {
		return err
	}
	files, err := link.Folder(folder)
	if err != nil {
		return err
	}
	script := filepath.Join(c.Install.Source, tabletHalf)
	if files, err = with(files, script); err != nil {
		return err
	}
	l, err := reach(o.port, installerStart)
	if err != nil {
		return fmt.Errorf("%w\n%s", err, intoInstaller)
	}
	defer func() {
		if l != nil {
			l.Close()
		}
	}()
	if at, err := seen(l); err == nil && at.Screen == "progress" {
		return fmt.Errorf("平板正在安装（%d%%），没有打断它。看进度：padctl log", at.Percent)
	}
	if err := l.Work(); err != nil {
		return err
	}
	record, target, err := meet(c, l, installer, nil)
	if err != nil {
		return err
	}
	have, err := l.Run("python3 -c \"import json; print(json.load(open('/etc/piano-installer.json'))['version'])\"", nil, patient)
	if err != nil {
		return err
	}
	fmt.Printf("\n接下来：把平板更新到 %s（平板上的安装器是 %s）。macOS 里的文件、账户和设置都保留。\n更新时别拔线、别关机。\n", version, have)
	if err := confirm(o.yes, "更新"); err != nil {
		return errors.Join(err, l.Release("/run"))
	}
	if err := prepare(l, record, installer, files, target, version); err != nil {
		l.Release("/run") // its screen goes back to the user
		return fmt.Errorf("%w\nmacOS 没有改动，还能照常启动。再运行一次会接着来", err)
	}
	if err := record.Mark(journal.Handed); err != nil {
		return err
	}
	fmt.Println("新的安装器已写好，平板正在重启")
	if _, err := l.Run("sync; (sleep 1; reboot -f) >/dev/null 2>&1 &", nil, patient); err != nil {
		return err
	}
	if l.Ended(leaving) {
		l.Close()
		l = nil
	}
	l, err = accompany(l, o.port, record)
	return err
}

const intoInstaller = "先让平板进安装器，再插上线：在 macOS 里点菜单栏的平板设置 › 安装与更新，或者开机菜单 › 选项 › 工具"

const patient = time.Minute

// collect makes the folder with all an update needs: the package, and Apple's and the publishers' files it names. They stay for the next time.
func collect(c *config.Config) (folder, version string, err error) {
	python, err := exec.LookPath("python3")
	if err != nil {
		return "", "", errors.New("这台 Mac 上没有 python3：先运行 xcode-select --install")
	}
	from, err := os.MkdirTemp("", "padctl-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(from)
	cached, err := filepath.Glob(filepath.Join(c.Install.Bundle, "cache", "*"))
	if err != nil {
		return "", "", err
	}
	for _, file := range append(cached, c.Install.Image()) {
		if err := os.Symlink(file, filepath.Join(from, filepath.Base(file))); err != nil {
			return "", "", err
		}
	}
	folder = filepath.Join(filepath.Dir(c.Update.Store), "cable")
	fmt.Println("正在备齐更新文件，第一次要下载约 40 MB")
	stage := exec.Command(python, "-B", filepath.Join(c.Install.Source, "../update/stage_system.py"),
		"--from", from, "--cache-dir", folder, "--no-esp", "--no-auto-update")
	if out, err := stage.CombinedOutput(); err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return "", "", fmt.Errorf("更新文件没备齐：%s", strings.TrimPrefix(lines[len(lines)-1], "piano-update: "))
	}
	raw, err := os.ReadFile(filepath.Join(folder, "prebuilt-manifest.json"))
	if err != nil {
		return "", "", err
	}
	var manifest struct{ Version string }
	if err := json.Unmarshal(raw, &manifest); err != nil || !regexp.MustCompile(`^[0-9A-Za-z.-]+$`).MatchString(manifest.Version) {
		return "", "", errors.New("安装包没写自己的版本：重新运行 padctl build")
	}
	return folder, manifest.Version, nil
}

// with is FILES and the one at PATH.
func with(files []link.File, path string) ([]link.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	sum, err := link.Sum(path)
	return append(files, link.File{Path: path, Name: filepath.Base(path), SHA256: sum, Size: info.Size()}), err
}

func reach(port string, limit time.Duration) (*link.Link, error) {
	if port != "" {
		return link.OpenWithin(port, limit)
	}
	return link.Wait(limit)
}

// prepare copies what must not be lost to this computer, the update to the tablet, and has cable_update.py put it in place there.
func prepare(l *link.Link, record *journal.Record, installer *image.Image, files []link.File, target, version string) error {
	if err := backup(l, record, target != installer.SHA256); err != nil {
		return fmt.Errorf("备份没做成，没有继续：%w", err)
	}
	if err := l.Put(files, "/run", meter("传文件")); err != nil {
		return err
	}
	// It runs on its own, so that what it does does not hang on the cable, and each look keeps the installer's screen waiting.
	log, end := work+"/cable.log", work+"/cable.end"
	start := fmt.Sprintf("rm -f %[2]s; (python3 %[3]s/cache/%[4]s %[5]s; echo $? >%[2]s.new; mv %[2]s.new %[2]s) >%[1]s 2>&1 </dev/null &",
		log, end, work, tabletHalf, version)
	if _, err := l.Run(start, nil, patient); err != nil {
		return err
	}
	said := ""
	for limit := time.Now().Add(writingTime); ; time.Sleep(pause) {
		out, err := l.Run("cat "+log+"; [ ! -f "+end+" ] || echo \"ENDED $(cat "+end+")\"", nil, patient)
		if err != nil {
			return err
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		last := lines[len(lines)-1]
		if code, ended := strings.CutPrefix(last, "ENDED "); ended {
			if err := record.Keep("cable.log", []byte(out+"\n")); err != nil {
				return err
			}
			if code == "0" {
				return nil
			}
			return fmt.Errorf("平板上没写成：%s", reason(lines[:len(lines)-1]))
		}
		for at := len(lines) - 1; at >= 0; at-- {
			if now, ok := strings.CutPrefix(lines[at], "SAYS "); ok {
				if now = doing(now); now != said && now != "" {
					said = now
					fmt.Println(now)
				}
				break
			}
		}
		if time.Now().After(limit) {
			return errors.New("平板写了太久还没写完")
		}
	}
}

// doing is a line of cable_update.py in words.
func doing(line string) string {
	what, much, _ := strings.Cut(line, " ")
	name := map[string]string{"files": "写入更新文件", "download": "检查新的安装器", "env_files": "写入新的安装器"}[what]
	if name == "" {
		return ""
	}
	return strings.TrimSpace(name + " " + much)
}

// reason is what a Python program said as it failed: the text of its error, Chinese where it has both.
func reason(lines []string) string {
	for at := len(lines) - 1; at >= 0; at-- {
		if line := strings.TrimSpace(lines[at]); line != "" {
			_, text, named := strings.Cut(line, ": ")
			if !named {
				text = line
			}
			text, _, _ = strings.Cut(text, " / ")
			return text
		}
	}
	return "它没说原因"
}
