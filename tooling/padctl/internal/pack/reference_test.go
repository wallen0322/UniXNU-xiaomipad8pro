// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// reference asks tooling/update/package.py, which decides on the tablet.
func reference(t *testing.T, in []byte, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("python3", append([]string{"../../tests/reference.py"}, args...)...)
	cmd.Stdin = bytes.NewReader(in)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("reference.py %v: %v\n%s", args, err, stderr.String())
	}
	return out
}

func TestEachOpensTheOthersPackage(t *testing.T) {
	store, m := example(t)
	private, public, key := keys(t)
	text, _ := json.Marshal(m)
	theirs, err := Unseal(reference(t, text, "seal", private), &key.PublicKey)
	if err != nil || !reflect.DeepEqual(theirs, m) {
		t.Fatal("Python's package", err)
	}
	ours, err := Seal(m, key)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ReadManifest(reference(t, ours, "unseal", public))
	if err != nil || !reflect.DeepEqual(back, m) {
		t.Fatal("this package in Python", err)
	}
	if _, err := store.Offer(m, key); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "update.tar")
	if _, err := store.WriteTar("pad1", file, &key.PublicKey); err != nil {
		t.Fatal(err)
	}
	var read map[string]string
	if err := json.Unmarshal(reference(t, nil, "archive", file, public), &read); err != nil {
		t.Fatal(err)
	}
	if pieces, _ := m.Pieces(); len(read) != len(pieces) {
		t.Fatal(len(read), "pieces read")
	}
	for name, sum := range read {
		if name != sum {
			t.Fatal("the updater reads another piece", name)
		}
	}
}

func TestOpensslKeys(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("no openssl")
	}
	for _, args := range [][]string{{"ecparam", "-name", "prime256v1", "-genkey", "-noout"}, {"ecparam", "-name", "prime256v1", "-genkey"},
		{"genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:P-256"}} {
		out, err := exec.Command("openssl", args...).Output()
		if err != nil {
			t.Fatal(args, err)
		}
		path := filepath.Join(t.TempDir(), "k.pem")
		if err := os.WriteFile(path, out, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := PrivateKey(path); err != nil {
			t.Fatal(args, err)
		}
	}
}

// The same verdict as the tablet's on every one of these. Where this tool is stricter on purpose, `stricter` says so.
func TestSameVerdicts(t *testing.T) {
	type change struct {
		name     string
		stricter bool
		do       func(m map[string]any)
	}
	sub := func(m map[string]any, path ...string) map[string]any {
		for _, p := range path {
			m = m[p].(map[string]any)
		}
		return m
	}
	entry := func(m map[string]any) map[string]any { return m["menu"].([]any)[0].(map[string]any) }
	changes := []change{{"as it is", false, func(map[string]any) {}}}
	set := func(name string, value any, path ...string) {
		changes = append(changes, change{name, false, func(m map[string]any) { sub(m, path...)[name] = value }})
	}
	drop := func(name string, path ...string) {
		changes = append(changes, change{"without " + name, false, func(m map[string]any) { delete(sub(m, path...), name) }})
	}
	menu := func(name string, value any) {
		changes = append(changes, change{"menu " + name, false, func(m map[string]any) { entry(m)[name] = value }})
	}
	num := func(s string) json.Number { return json.Number(s) }
	for _, f := range []string{"schema", "unit", "version", "esp", "default", "menu", "system", "files", "boot_a", "userland", "maint", "subject", "later"} {
		drop(f)
		set(f, nil)
		set(f, "text")
		set(f, num("2"))
		set(f, map[string]any{})
	}
	for _, v := range []any{"..", ".", "", "a/b", "a b", "pad1\n", "平板", "a.b-c_d"} {
		set("unit", v)
		set("version", v)
		set("stage", v, "userland")
		menu("path", v)
		menu("initrd", v)
		menu("id", v)
	}
	for _, v := range []any{"a\nb", "\t", "a\u00a0b", "\u200b", "中文 é", "\U0001F600", nil, num("1"), true, []any{}} {
		menu("title", v)
		menu("type", v)
	}
	menu("type", "linux")
	menu("type", "xnu")
	good := func(m map[string]any) map[string]any { return sub(m, "system", "kernel.macho") }
	for _, v := range []any{num("-1"), num("0"), num("1.0"), num("1e3"), num("-0"), "1", nil, true, num("9223372036854775807")} {
		// The tablet takes -0 for 0, and a negative place of the EFI volume, which its own table then contradicts.
		negative := v == num("-1")
		zero := v == num("-0")
		changes = append(changes, change{"piece bytes", zero, func(m map[string]any) { good(m)["bytes"] = v }},
			change{"blocks", zero || negative, func(m map[string]any) { sub(m, "esp")["blocks"] = v }},
			change{"first_lba", zero || negative, func(m map[string]any) { sub(m, "esp")["first_lba"] = v }})
	}
	for _, v := range []any{strings.Repeat("A", 64), strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("a", 64) + "\n", nil, num("1")} {
		changes = append(changes, change{"piece sha256", false, func(m map[string]any) { good(m)["sha256"] = v }})
	}
	for _, path := range []string{"EFI/UniXNU/unixnu.toml", "efi/unixnu/unixnu.toml", "EFI/UniXNU/UNIXNU.TOML", "EFI/UniXNU/Payloads/x",
		"EFI/UniXNU/PAYLOADS", "EFI/UniXNU/../x", "EFI/UniXNU//x", "/EFI/UniXNU/x", "EFI/UniXNU", "EFI/BOOT/BOOTAA64.EFI", "EFI/UniXNU/x y",
		"EFI/UniXNU/a/b/c", "EFI/UniXNU/x\n", "EFI/UniXNU/.x", "EFI/UniXNU/..."} {
		changes = append(changes, change{"file " + path, false, func(m map[string]any) { sub(m, "files")[path] = good(m) }})
	}
	for _, name := range []string{"..", "a/b", "ok", "a b", ""} {
		changes = append(changes, change{"system " + name, false, func(m map[string]any) { sub(m, "system")[name] = good(m) }})
	}
	for _, name := range []string{"kernel.macho", "kernel.macho.adt", "kernel.macho.trustcache", "seed.img"} {
		drop(name, "system")
	}
	for _, name := range []string{"archive", "apply", "stage"} {
		drop(name, "userland")
	}
	for _, name := range []string{"Image", "initrd.gz", "piano.dtb"} {
		drop(name, "maint", "files")
	}
	drop("args", "maint")
	drop("files", "maint")
	for _, v := range []any{"piano.diag=maintenance2", "a\tpiano.diag=maintenance\nb", "", nil} {
		set("args", v, "maint")
	}
	changes = append(changes,
		change{"maint, a fourth file", false, func(m map[string]any) { sub(m, "maint", "files")["x"] = good(m) }},
		change{"two entries of one name", false, func(m map[string]any) { m["menu"] = []any{entry(m), entry(m)} }},
		change{"an empty menu", false, func(m map[string]any) { m["menu"] = []any{} }},
		change{"another default", false, func(m map[string]any) { m["default"] = "linux" }},
		change{"one piece with two sizes", true, func(m map[string]any) {
			m["boot_a"] = map[string]any{"sha256": good(m)["sha256"], "bytes": json.Number("7")}
		}},
		change{"schema 1.0", true, func(m map[string]any) { m["schema"] = json.Number("1.0") }},
		change{"a size past 64 bits", true, func(m map[string]any) { good(m)["bytes"] = json.Number("9223372036854775808") }},
		change{"boot_a false", true, func(m map[string]any) { m["boot_a"] = false }},
	)
	_, m := example(t)
	whole, _ := json.Marshal(m)
	texts := make([]string, len(changes))
	for i, c := range changes {
		copied, err := ReadManifest(whole)
		if err != nil {
			t.Fatal(err)
		}
		c.do(copied)
		text, err := encode(copied, "")
		if err != nil {
			t.Fatal(c.name, err)
		}
		texts[i] = string(text)
	}
	in, _ := json.Marshal(texts)
	var theirs []bool
	if err := json.Unmarshal(reference(t, in, "verdicts"), &theirs); err != nil {
		t.Fatal(err)
	}
	taken := 0
	for i, c := range changes {
		m, err := ReadManifest([]byte(texts[i]))
		if err == nil {
			err = m.Check()
		}
		if err == nil {
			taken++
		}
		switch {
		case c.stricter && (err == nil || !theirs[i]):
			t.Errorf("%s: this tool should be the stricter one (here: %v, tablet takes it: %v)", c.name, err, theirs[i])
		case !c.stricter && (err == nil) != theirs[i]:
			t.Errorf("%s: here %v, tablet takes it: %v\n%s", c.name, err, theirs[i], texts[i])
		}
	}
	t.Logf("%d manifests, %d taken by both", len(changes), taken)
}
