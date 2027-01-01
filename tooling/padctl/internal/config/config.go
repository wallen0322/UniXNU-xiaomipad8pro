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

type Config struct {
	Tablet Tablet `toml:"tablet"`
	Update Update `toml:"update"`
}

type Tablet struct {
	Product string `toml:"product"`
	Slot    string `toml:"slot"`
	Unit    string `toml:"unit"`
}

type Update struct {
	Key   string `toml:"key"`
	Store string `toml:"store"`
}

var name = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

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
	if c.Tablet.Slot != "a" && c.Tablet.Slot != "b" {
		return nil, fmt.Errorf("配置文件 %s 的 tablet.slot 只能是 a 或 b", path)
	}
	if c.Update.Key == "" || c.Update.Store == "" {
		return nil, fmt.Errorf("配置文件 %s 缺 update.key 或 update.store", path)
	}
	base, err := root(path)
	if err != nil {
		return nil, err
	}
	for _, p := range []*string{&c.Update.Key, &c.Update.Store} {
		if !filepath.IsAbs(*p) {
			*p = filepath.Join(base, *p)
		}
	}
	return &c, nil
}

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
