// SPDX-License-Identifier: GPL-2.0-or-later

// Package pack writes and reads signed update packages (tooling/pipeline/MANIFEST.md). The rules are those of
// tooling/update/package.py, which the tablet's updater runs: tests/ holds the two against each other.
package pack

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const (
	schema    = "1"
	espConfig = "EFI/UniXNU/unixnu.toml"
)

var (
	nameRule  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	shaRule   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	wholeRule = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)
)

// Manifest is the JSON as it was signed. Fields this version does not know stay in it.
type Manifest map[string]any

// Piece is one file of a package, named by its content.
type Piece struct {
	SHA256 string
	Bytes  int64
}

// Pieces are the files a manifest names, each once, in a fixed order.
func (m Manifest) Pieces() ([]Piece, error) {
	found := map[string]int64{}
	add := func(what string, v any) error {
		p, err := piece(v)
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		if size, ok := found[p.SHA256]; ok && size != p.Bytes {
			return fmt.Errorf("%s: 同一个文件写了两种大小", what)
		}
		found[p.SHA256] = p.Bytes
		return nil
	}
	for _, field := range []string{"system", "files"} {
		table, err := object(m, field)
		if err != nil {
			return nil, err
		}
		for name, v := range table {
			if err := add(field+" "+name, v); err != nil {
				return nil, err
			}
		}
	}
	if set(m["boot_a"]) {
		if err := add("boot_a", m["boot_a"]); err != nil {
			return nil, err
		}
	}
	userland, err := object(m, "userland")
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"archive", "apply"} {
		if err := add("userland "+name, userland[name]); err != nil {
			return nil, err
		}
	}
	if set(m["maint"]) {
		maint, err := object(m, "maint")
		if err != nil {
			return nil, err
		}
		files, err := object(maint, "files")
		if err != nil {
			return nil, err
		}
		for name, v := range files {
			if err := add("maint "+name, v); err != nil {
				return nil, err
			}
		}
	}
	out := make([]Piece, 0, len(found))
	for sha, size := range found {
		out = append(out, Piece{sha, size})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SHA256 < out[j].SHA256 })
	return out, nil
}

// Text is a field of the manifest for people: "" when it is missing or no text.
func (m Manifest) Text(field string) string {
	s, _ := m[field].(string)
	return s
}

// signedField is when the manifest was signed, in seconds since 1970: what tells a newer package from an older one. The version cannot, it
// is made of a commit and a hash. The tablet's updater ignores the field.
const signedField = "signed"

// Signed is that time, 0 when the manifest has none.
func (m Manifest) Signed() int64 {
	n, err := whole(m[signedField])
	if err != nil {
		return 0
	}
	return n
}

// Stamp sets it.
func (m Manifest) Stamp(seconds int64) { m[signedField] = json.Number(strconv.FormatInt(seconds, 10)) }

// Check refuses what the tablet's updater could not install safely.
func (m Manifest) Check() error {
	if n, ok := m["schema"].(json.Number); !ok || n.String() != schema {
		return errors.New("清单的 schema 不是 " + schema)
	}
	for _, field := range []string{"unit", "version"} {
		if !safeName(m.Text(field)) {
			return fmt.Errorf("清单的 %s 不合规", field)
		}
	}
	if _, err := m.Pieces(); err != nil {
		return err
	}
	system, err := object(m, "system")
	if err != nil {
		return err
	}
	for name := range system {
		if !safeName(name) {
			return fmt.Errorf("系统文件名不合规：%q", name)
		}
	}
	files, err := object(m, "files")
	if err != nil {
		return err
	}
	for path := range files {
		if !fixedPath(path) {
			return fmt.Errorf("不允许更新这个文件：%q", path)
		}
	}
	esp, err := object(m, "esp")
	if err != nil {
		return err
	}
	for _, field := range []string{"first_lba", "blocks"} {
		if _, err := whole(esp[field]); err != nil {
			return fmt.Errorf("esp %s: %w", field, err)
		}
	}
	if err := m.checkMenu(system); err != nil {
		return err
	}
	userland, err := object(m, "userland")
	if err != nil {
		return err
	}
	if stage, _ := userland["stage"].(string); !nameRule.MatchString(stage) {
		return errors.New("userland stage 不合规")
	}
	if set(m["maint"]) {
		return m.checkMaint()
	}
	return nil
}

func (m Manifest) checkMenu(system map[string]any) error {
	menu, ok := m["menu"].([]any)
	if !ok {
		return errors.New("清单没有启动菜单")
	}
	ids := map[string]bool{}
	for _, v := range menu {
		entry, ok := v.(map[string]any)
		if !ok {
			return errors.New("启动项不合规")
		}
		for key, v := range entry {
			if s, ok := v.(string); !ok || !printable(s) {
				return fmt.Errorf("启动项的 %s 不是普通文字", key)
			}
		}
		text := func(key string) string { s, _ := entry[key].(string); return s }
		id, path := text("id"), text("path")
		if _, ok := entry["id"]; !ok || ids[id] {
			return fmt.Errorf("启动项 %q 重名或没有名字", id)
		}
		ids[id] = true
		if text("type") != "xnu" {
			return fmt.Errorf("启动项 %s 不是 macOS", id)
		}
		needed := []string{path, path + ".adt", path + ".trustcache"} // the firmware reads both beside the kernel
		if _, ok := entry["initrd"]; ok {
			needed = append(needed, text("initrd"))
		}
		for _, file := range needed {
			if _, ok := system[file]; !ok {
				return fmt.Errorf("启动项 %s 缺文件 %q", id, file)
			}
		}
	}
	if first, ok := m["default"].(string); !ok || !ids[first] {
		return errors.New("默认启动项不在菜单里")
	}
	return nil
}

func (m Manifest) checkMaint() error {
	maint, err := object(m, "maint")
	if err != nil {
		return err
	}
	files, err := object(maint, "files")
	if err != nil {
		return err
	}
	for _, name := range []string{"Image", "initrd.gz", "piano.dtb"} {
		if _, ok := files[name]; !ok || len(files) != 3 {
			return errors.New("维护系统的文件不齐或有多余的")
		}
	}
	args, _ := maint["args"].(string)
	for _, arg := range strings.Fields(args) {
		if arg == "piano.diag=maintenance" {
			return nil
		}
	}
	return errors.New("维护系统的启动参数不对")
}

func object(m map[string]any, field string) (map[string]any, error) {
	v, ok := m[field].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("清单的 %s 缺失或不合规", field)
	}
	return v, nil
}

func piece(v any) (Piece, error) {
	m, _ := v.(map[string]any)
	sha, _ := m["sha256"].(string)
	if !shaRule.MatchString(sha) {
		return Piece{}, errors.New("SHA-256 不合规")
	}
	size, err := whole(m["bytes"])
	return Piece{sha, size}, err
}

func whole(v any) (int64, error) {
	n, ok := v.(json.Number)
	if !ok || !wholeRule.MatchString(n.String()) {
		return 0, errors.New("应为非负整数")
	}
	return strconv.ParseInt(n.String(), 10, 64)
}

// set is whether an optional field is used: Python's updater takes an empty value for an absent one.
func set(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case map[string]any:
		return len(v) > 0
	}
	return true
}

func safeName(s string) bool { return nameRule.MatchString(s) && strings.Trim(s, ".") != "" }

// fixedPath is whether a package may replace PATH of the EFI volume: under EFI/UniXNU, not the menu, not a system's payload folder.
func fixedPath(path string) bool {
	parts := strings.Split(path, "/")
	if len(parts) < 3 || parts[0] != "EFI" || parts[1] != "UniXNU" {
		return false
	}
	for _, p := range parts {
		if !safeName(p) {
			return false
		}
	}
	return !strings.EqualFold(parts[2], "payloads") && !strings.EqualFold(path, espConfig)
}

func printable(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
