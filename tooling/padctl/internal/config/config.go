// SPDX-License-Identifier: GPL-2.0-or-later

// Package config reads padctl.toml, the only file that says what belongs to this owner.
package config

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

// Home is the slot Android and macOS start from, and Target the one whose boot partition the installer may start from. The installer on the
// tablet writes to boot_a whatever a computer wants (tooling/installer/board.py SLOT), so no configuration may say anything else.
const Home, Target = "a", "b"

type Config struct {
	Tablet  Tablet  `toml:"tablet"`
	Install Install `toml:"install"`
	Update  Update  `toml:"update"`
	Build   Build   `toml:"build"`
	Release Release `toml:"release"`
}

type Tablet struct {
	Product string `toml:"product"`
	Slot    string `toml:"slot"`
	Unit    string `toml:"unit"`
}

type Install struct {
	Bundle string `toml:"bundle"`
	Backup string `toml:"backup"`
	Source string `toml:"-"` // tooling/installer beside the configuration: what the installer on the tablet is made of
}

type Build struct {
	Released string `toml:"released"`
	Payload  string `toml:"payload"`
}

type Release struct {
	Repo string `toml:"repo"`
}

type Update struct {
	Key   string `toml:"key"`
	Store string `toml:"store"`
}

var (
	name = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	repo = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
)

// Load reads PATH. Relative paths in it start at the main checkout that holds PATH, or at PATH's folder outside git.
func Load(path string) (*Config, error) {
	var c Config
	meta, err := toml.DecodeFile(path, &c)
	if err != nil {
		return nil, fmt.Errorf("配置文件 %s 读不了：%w", path, err)
	}
	if extra := meta.Undecoded(); len(extra) > 0 {
		return nil, fmt.Errorf("配置文件 %s 里有不认识的项：%s", path, extra[0])
	}
	for _, field := range []struct{ key, value string }{
		{"tablet.product", c.Tablet.Product}, {"tablet.unit", c.Tablet.Unit}} {
		if !name.MatchString(field.value) {
			return nil, fmt.Errorf("配置文件 %s 的 %s 没填或有特殊字符", path, field.key)
		}
	}
	if c.Tablet.Slot != Home {
		return nil, fmt.Errorf("配置文件 %s 的 tablet.slot 只能是 %s：平板上的安装器只会把系统装进 %[2]s 槽", path, Home)
	}
	if c.Update.Key == "" || c.Update.Store == "" || c.Install.Bundle == "" || c.Install.Backup == "" || c.Build.Released == "" || c.Build.Payload == "" {
		return nil, fmt.Errorf("配置文件 %s 缺 install、build 或 update 里的某一项", path)
	}
	if c.Release.Repo != "" && !repo.MatchString(c.Release.Repo) {
		return nil, fmt.Errorf("配置文件 %s 的 release.repo 应该是 用户名/仓库名", path)
	}
	base, err := root(path)
	if err != nil {
		return nil, err
	}
	for _, p := range []*string{&c.Install.Bundle, &c.Install.Backup, &c.Build.Released, &c.Build.Payload, &c.Update.Key, &c.Update.Store} {
		if !filepath.IsAbs(*p) {
			*p = filepath.Join(base, *p)
		}
	}
	if c.Install.Bundle == c.Build.Released { // build replaces the one and starts from the other
		return nil, fmt.Errorf("配置文件 %s 的 install.bundle 和 build.released 不能是同一个文件夹", path)
	}
	if c.Install.Source, err = filepath.Abs(filepath.Join(filepath.Dir(path), "../installer")); err != nil {
		return nil, err
	}
	return &c, nil
}

// Image is where the installer image is.
func (i Install) Image() string { return filepath.Join(i.Bundle, "installer.img") }

// PublicKey is where the public half of the signing key is.
func (u Update) PublicKey() string {
	return strings.TrimSuffix(u.Key, filepath.Ext(u.Key)) + ".pub"
}

func root(path string) (string, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	folder := filepath.Dir(full)
	out, err := exec.Command("git", "-C", folder, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return folder, nil
	}
	return filepath.Dir(strings.TrimSpace(string(out))), nil
}

// Find is the configuration to use when none is named: padctl.toml here, or the repository's.
func Find() (string, error) {
	here := "padctl.toml"
	if _, err := os.Stat(here); err == nil {
		return here, nil
	}
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err == nil {
		there := filepath.Join(strings.TrimSpace(string(out)), "tooling/padctl/padctl.toml")
		if _, err := os.Stat(there); err == nil {
			return there, nil
		}
	}
	return "", fmt.Errorf("没找到 padctl.toml：请在仓库里运行，或用 --config 指定")
}
