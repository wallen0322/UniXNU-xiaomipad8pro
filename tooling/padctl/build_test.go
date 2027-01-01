// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"padctl/internal/image"
	"padctl/internal/link"
)

func put(t *testing.T, folder string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func payloadOf(t *testing.T, kernel string) string {
	t.Helper()
	folder, rows := t.TempDir(), map[string]any{}
	files := map[string]string{}
	for role, text := range map[string]string{"kernel": kernel, "kexts": "k", "userland": "u", "setup": "s"} {
		name := "piano-prebuilt-" + role + ".tar.zst"
		files[name] = text
		rows[role] = map[string]any{"filename": name, "sha256": sumOf([]byte(text)), "bytes": len(text)}
	}
	manifest, _ := json.Marshal(map[string]any{"version": "1.2.3", "commit": "abc", "archives": rows})
	files[manifestName] = string(manifest)
	put(t, folder, files)
	return folder
}

// What build writes is what install reads: every file goes to the tablet, and by the sum of this build.
func TestBundle(t *testing.T) {
	parts, err := archives(payloadOf(t, "our kernel"))
	if err != nil || parts.Version != "1.2.3" || parts.Commit != "abc" {
		t.Fatal(parts, err)
	}
	released := t.TempDir()
	put(t, released, map[string]string{"directmetal.tar.gz": "metal", "piano-prebuilt-kernel.tar.zst": "their kernel",
		cacheSums: sumOf([]byte("metal")) + "  directmetal.tar.gz\n" + sumOf([]byte("their kernel")) + "  piano-prebuilt-kernel.tar.zst\n"})
	folder := t.TempDir()
	if err := bundle(folder, []byte("installer"), parts, released); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, "installer.img")
	files, err := link.Bundle(&image.Image{Path: path, Size: 9, SHA256: sumOf([]byte("installer"))})
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]string{}
	for _, f := range files {
		have[f.Name] = f.SHA256
	}
	if len(have) != 9 || have["piano-prebuilt-kernel.tar.zst"] != sumOf([]byte("our kernel")) || have["directmetal.tar.gz"] != sumOf([]byte("metal")) ||
		have["installer.img"] != sumOf([]byte("installer")) || have[manifestName] == "" {
		t.Error(have)
	}
	put(t, released, map[string]string{"directmetal.tar.gz": "other"})
	if err := bundle(t.TempDir(), nil, parts, released); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Error(err)
	}
}

func TestArchivesRefuse(t *testing.T) {
	if _, err := archives(t.TempDir()); err == nil || !strings.Contains(err.Error(), "payload/build") {
		t.Error(err)
	}
	folder := payloadOf(t, "kernel")
	put(t, folder, map[string]string{"piano-prebuilt-kernel.tar.zst": "Kernel"})
	if _, err := archives(folder); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Error(err)
	}
}

func TestReplace(t *testing.T) {
	home := t.TempDir()
	at := func(name string) string { return filepath.Join(home, name) }
	put(t, home, map[string]string{"new/installer.img": "1"})
	if err := replace(at("new"), at("bundle")); err != nil {
		t.Fatal(err)
	}
	put(t, home, map[string]string{"new/installer.img": "2"})
	if err := replace(at("new"), at("bundle")); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(at("bundle/installer.img")); string(data) != "2" {
		t.Errorf("%q", data)
	}
	put(t, home, map[string]string{"new/installer.img": "3", "bundle/photo.jpg": "mine"})
	if err := replace(at("new"), at("bundle")); err == nil || !strings.Contains(err.Error(), "photo.jpg") {
		t.Error(err)
	}
	if data, _ := os.ReadFile(at("bundle/photo.jpg")); string(data) != "mine" {
		t.Error("a folder with something else in it was replaced")
	}
}

// What changed after the payload was made is named, and what does not go into it is not.
func TestSince(t *testing.T) {
	repo := t.TempDir()
	git := func(words ...string) string {
		out, err := output(repo, nil, "git", append([]string{"-c", "user.name=x", "-c", "user.email=x@example.com", "-c", "commit.gpgsign=false"}, words...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	put(t, repo, map[string]string{"package/A/a.cpp": "1", "tooling/padctl/main.go": "1", "tooling/update/a.sh": "1"})
	git("init", "-q")
	git("add", ".")
	git("commit", "-qm", "x")
	made := git("rev-parse", "HEAD")
	put(t, repo, map[string]string{"tooling/padctl/main.go": "2", "package/A/README.md": "2", "tooling/update/tests/test_a.py": "2"})
	git("add", ".")
	if changed, err := since(repo, made); err != nil || len(changed) != 0 {
		t.Error(changed, err)
	}
	put(t, repo, map[string]string{"package/A/a.cpp": "2"})
	if changed, err := since(repo, made); err != nil || strings.Join(changed, " ") != "package/A/a.cpp" {
		t.Error(changed, err)
	}
	if _, err := since(repo, strings.Repeat("0", 40)); err == nil {
		t.Error("a commit that is not here")
	}
}

// A checkout on Windows has neither links nor marks of programs: git says which files are which.
func TestReadWithoutLinks(t *testing.T) {
	repo := t.TempDir()
	put(t, repo, map[string]string{"a/real.h": "text", "b/link.h": "../a/real.h", "b/plain": "../a/real.h"})
	kinds := map[string]string{"a/real.h": "100644", "b/link.h": symlink, "b/plain": "100644", "b/true.h": symlink}
	if err := os.Symlink("../a/real.h", filepath.Join(repo, "b/true.h")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"a/real.h": "text", "b/link.h": "text", "b/true.h": "text", "b/plain": "../a/real.h"} {
		if data, err := read(repo, name, kinds); string(data) != want || err != nil {
			t.Errorf("%s: %q %v", name, data, err)
		}
	}
	// The repository's own: one that is a program, and every link leads to a file.
	repo = mustAbs(t, "../..")
	kinds, err := kindsOf(repo)
	if err != nil {
		t.Skip("no git here")
	}
	if kinds["tooling/padctl/payload/build"] != program || kinds["tooling/padctl/build.go"] != "100644" {
		t.Error(kinds["tooling/padctl/payload/build"], kinds["tooling/padctl/build.go"])
	}
}
