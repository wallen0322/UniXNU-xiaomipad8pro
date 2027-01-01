// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"padctl/internal/config"
	"padctl/internal/image"
)

const (
	manifestName = "prebuilt-manifest.json"
	cacheSums    = "CACHE-SHA256SUMS"
	sources      = "opt/piano/src/"
	screen       = "opt/piano/ui/piano-installer-ui"
	notices      = "usr/share/doc/piano-installer-ui/"
)

// programs of tooling/installer that have a place of their own in the installer, as its build-environment puts them.
var placed = map[string]string{"init": "init", "server": "bin/installer-server", "device": "bin/installer-device", "piano-net": "bin/piano-net",
	"piano-self-image": "bin/piano-self-image", "installer-mark": "bin/installer-mark", "udhcpc.script": "etc/udhcpc.script"}

// listing asks build-environment what the installer takes from the repository. Its list leaves the tests and the documents out; the notices
// of other people's work go along with that work.
const listing = `import json, runpy, subprocess
m = runpy.run_path('tooling/installer/build-environment', run_name='listing')
files = {p.relative_to(m['REPO']).as_posix() for p in m['source_files']()}
tracked = subprocess.run(['git', 'ls-files', '-z', '--', *m['SOURCES']], check=True, capture_output=True, text=True).stdout.split('\0')
files |= {name for name in tracked if name.endswith('.license') or name.rpartition('/')[2].startswith('NOTICE')}
print(json.dumps(dict(files=sorted(files), macos=m['macos_release'].release())))`

// build makes what install puts on the tablet: this repository's installer with its own screens, and with it the drivers and programs
// that were built from here. The kernel, the system programs and their libraries in the installer stay those of the release it starts from.
func build(c *config.Config) error {
	repo := filepath.Dir(filepath.Dir(c.Install.Source))
	released, err := image.Open(filepath.Join(c.Build.Released, "installer.img"))
	if err != nil {
		return err
	}
	parts, err := archives(c.Build.Payload)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(released.Path)
	if err != nil {
		return err
	}
	i, err := image.TakeApart(data)
	if err != nil {
		return err
	}
	if err := ours(i, repo, parts); err != nil {
		return err
	}
	if changed, err := since(repo, parts.Commit); err != nil {
		fmt.Printf("注意：没法核对驱动和程序是不是当前源码的：%v\n", err)
	} else if len(changed) > 0 {
		fmt.Printf("注意：驱动和程序做好以后，源码又改了 %d 个文件，这些改动不在包里：%s\n要带上，就在 Mac 上重新运行 tooling/padctl/payload/build\n",
			len(changed), strings.Join(changed[:min(5, len(changed))], "、"))
	}
	if data, err = i.Pack(); err != nil {
		return err
	}
	// The new bundle is complete before it takes the place of the one before.
	work, err := os.MkdirTemp(filepath.Dir(c.Install.Bundle), ".padctl-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if err := bundle(work, data, parts, filepath.Join(c.Build.Released, "cache")); err != nil {
		return err
	}
	if _, err := image.Open(filepath.Join(work, "installer.img")); err != nil {
		return err
	}
	if err := os.Chmod(work, 0o755); err != nil {
		return err
	}
	if err := replace(work, c.Install.Bundle); err != nil {
		return err
	}
	fmt.Printf("安装包做好了：%s\n版本 %s，驱动和程序来自提交 %.12s，安装器 SHA-256 %.12s\n", c.Install.Bundle, parts.Version, parts.Commit, sumOf(data))
	return nil
}

// since is which sources of the kernel, the drivers and the programs are others than at COMMIT, which the payload was made from.
func since(repo, commit string) ([]string, error) {
	out, err := output(repo, nil, "git", "diff", "--no-renames", "--name-only", "-z", commit, "--", "firmware", "package", "patches", "dts", "configs", "tooling/fingerprint",
		"tooling/k27", "tooling/kc", "tooling/kernel", "tooling/native", "tooling/padctl/payload", "tooling/update", "tooling/userland", ":(exclude)*.md", ":(exclude)*test*")
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

func sumOf(data []byte) string { s := sha256.Sum256(data); return hex.EncodeToString(s[:]) }

// payload is what payload/build leaves: archives of drivers and programs, and their list.
type payload struct {
	Version  string
	Commit   string
	Archives map[string]struct {
		Name   string `json:"filename"`
		SHA256 string
		Bytes  int64
	}
	files map[string][]byte // the archives and the manifest, by name
}

func archives(folder string) (*payload, error) {
	data, err := os.ReadFile(filepath.Join(folder, manifestName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s 里没有编译好的驱动和程序：先运行 tooling/padctl/payload/build", folder)
	}
	if err != nil {
		return nil, err
	}
	p := &payload{files: map[string][]byte{manifestName: data}}
	if err := json.Unmarshal(data, p); err != nil {
		return nil, fmt.Errorf("%s 读不了：%w", manifestName, err)
	}
	if len(p.Archives) != 4 {
		return nil, fmt.Errorf("%s 里应该有 4 个包，现在是 %d 个", manifestName, len(p.Archives))
	}
	for _, a := range p.Archives {
		if a.Name != filepath.Base(a.Name) {
			return nil, fmt.Errorf("%s 里的文件名不对：%q", manifestName, a.Name)
		}
		if data, err = os.ReadFile(filepath.Join(folder, a.Name)); err != nil {
			return nil, err
		}
		if sumOf(data) != a.SHA256 || int64(len(data)) != a.Bytes {
			return nil, fmt.Errorf("%s 和 %s 不一致：重新运行 tooling/padctl/payload/build", a.Name, manifestName)
		}
		p.files[a.Name] = data
	}
	return p, nil
}

// sums is the list of FILES as sha256sum writes it.
func sums(files map[string][]byte) []byte {
	var lines []string
	for name, data := range files {
		lines = append(lines, sumOf(data)+"  "+name+"\n")
	}
	slices.SortFunc(lines, func(a, b string) int { return strings.Compare(a[66:], b[66:]) })
	return []byte(strings.Join(lines, ""))
}

// ours puts into the installer I what this repository has for it.
func ours(i *image.Installer, repo string, parts *payload) error {
	version, err := os.ReadFile(filepath.Join(repo, "VERSION"))
	if err != nil {
		return err
	}
	if own := strings.TrimSpace(string(version)); parts.Version != own {
		return fmt.Errorf("驱动和程序是版本 %s 的，仓库是 %s：重新运行 tooling/padctl/payload/build", parts.Version, own)
	}
	var list struct {
		Files []string
		Macos string
	}
	out, err := output(repo, nil, python(), "-c", listing)
	if err == nil {
		err = json.Unmarshal(out, &list)
	}
	if err != nil {
		return fmt.Errorf("读不到安装器的文件清单：%w", err)
	}
	head, err := output(repo, nil, "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if changed, err := output(repo, nil, "git", "status", "--porcelain", "--untracked-files=no"); err != nil {
		return err
	} else if len(changed) > 0 {
		fmt.Println("注意：仓库里有没提交的改动，它们会进安装包，但包里记的是上一次提交")
	}
	kinds, err := kindsOf(repo)
	if err != nil {
		return err
	}
	i.Remove(strings.TrimSuffix(sources, "/"))
	put := func(from, to string) error {
		data, err := read(repo, from, kinds)
		if err != nil {
			return err
		}
		mode := uint32(0o644)
		if kinds[from] == program {
			mode = 0o755
		}
		switch from {
		case "tooling/build/project_identity.py": // as a source archive records the commit: there is no git on the tablet
			mark, commit := []byte("ARCHIVED = '$Format:%H$'"), []byte("ARCHIVED = '"+strings.TrimSpace(string(head))+"'")
			if bytes.Count(data, mark) != 1 {
				return fmt.Errorf("%s 里没有提交号的位置", from)
			}
			data = bytes.Replace(data, mark, commit, 1)
		case "tooling/feedback/endpoint": // the upstream project's server, which has no use for the logs of this build
			data = nil
		}
		i.Put(to, mode, data)
		return nil
	}
	for _, name := range list.Files {
		if err := put(name, sources+name); err != nil {
			return err
		}
	}
	for from, to := range placed {
		if _, there := i.Files[to]; !there {
			return fmt.Errorf("安装器里没有 %s：它的结构变了", to)
		}
		if err := put("tooling/installer/"+from, to); err != nil {
			return err
		}
	}
	if err := screens(i, repo); err != nil {
		return err
	}
	return record(i, parts, list.Macos)
}

// What git knows of a file besides its bytes, also on Windows, where files have no such marks and a link is a file with a path in it.
const program, symlink = "100755", "120000"

// kindsOf is git's mode of every file of the repository at REPO.
func kindsOf(repo string) (map[string]string, error) {
	out, err := output(repo, nil, "git", "ls-files", "-s", "-z")
	if err != nil {
		return nil, err
	}
	kinds := map[string]string{}
	for _, line := range strings.Split(string(out), "\x00") {
		if about, name, ok := strings.Cut(line, "\t"); ok {
			kinds[name] = about[:6]
		}
	}
	return kinds, nil
}

// read is what the file NAME of the repository holds, or the file it links to.
func read(repo, name string, kinds map[string]string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(repo, name))
	if err != nil || kinds[name] != symlink {
		return data, err
	}
	about, err := os.Lstat(filepath.Join(repo, name))
	if err != nil || about.Mode()&fs.ModeSymlink != 0 {
		return data, err // it was followed
	}
	return os.ReadFile(filepath.Join(repo, path.Join(path.Dir(name), strings.TrimSpace(string(data)))))
}

// python is Python's name: on Windows python3 is only a link to the shop.
func python() string {
	if runtime.GOOS == "windows" {
		return "python"
	}
	return "python3"
}

// screens puts the program of screen/ in the place of the released one.
func screens(i *image.Installer, repo string) error {
	folder := filepath.Join(repo, "tooling/padctl")
	work, err := os.MkdirTemp("", "padctl-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	to := filepath.Join(work, "screen")
	env := []string{"GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0", "GOFLAGS=-mod=vendor"}
	if _, err := output(folder, env, "go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", to, "./screen"); err != nil {
		return fmt.Errorf("安装界面没编译成：%w", err)
	}
	data, err := os.ReadFile(to)
	if err != nil {
		return err
	}
	if _, there := i.Files[screen]; !there {
		return fmt.Errorf("安装器里没有 %s：它的结构变了", screen)
	}
	i.Put(screen, 0o755, data)
	i.Remove(strings.TrimSuffix(notices, "/"))
	for name, from := range map[string]string{
		"NotoSansCJK-LICENSE": filepath.Join(folder, "screen/NotoSansCJK-LICENSE"),
		"Go-LICENSE":          filepath.Join(folder, "vendor/golang.org/x/image/LICENSE"), // the same for Go and its other libraries
		"LICENSE":             filepath.Join(repo, "LICENSES/GPL-2.0-or-later.txt"),
	} {
		if data, err = os.ReadFile(from); err != nil {
			return err
		}
		i.Put(notices+name, 0o644, data)
	}
	return nil
}

// record writes what the installer knows of itself and of the files it installs. PARTS' list turns away any other build of them.
func record(i *image.Installer, parts *payload, macos string) error {
	kernel, err := i.Kernel()
	if err != nil {
		return err
	}
	base := regexp.MustCompile(`(?m)^DEFAULT_RELEASE_BASE = '(https://[^']+)'$`).FindSubmatch(i.Files[sources+"tooling/build/support/prebuilt.py"].Data)
	name := regexp.MustCompile(`Linux version (\S+)`).FindSubmatch(kernel)
	if base == nil || name == nil {
		return errors.New("读不到发布地址或安装器内核的版本")
	}
	place := string(base[1]) + "/v" + parts.Version
	sizes := map[string]int64{}
	for _, a := range parts.Archives {
		sizes[a.Name] = a.Bytes
	}
	for file, what := range map[string]any{
		"etc/piano-installer.json": map[string]string{"version": parts.Version, "url": place + "/installer.img", "kernel_sha256": sumOf(kernel),
			"dtb_sha256": sumOf(i.DeviceTree()), "kernel_release": string(name[1])},
		"opt/piano/release.json": map[string]any{"version": parts.Version, "macos": macos, "archive_sizes": sizes, "assets": place},
	} {
		data, err := json.Marshal(what)
		if err != nil {
			return err
		}
		i.Put(file, 0o644, append(data, '\n'))
	}
	i.Put("opt/piano/prebuilt.sha256", 0o644, sums(parts.files))
	return nil
}

// bundle writes into FOLDER the installer, what it installs, the lists, and the files beside those in RELEASED that no build changes.
func bundle(folder string, installer []byte, parts *payload, released string) error {
	all := map[string][]byte{"installer.img": installer}
	for name, data := range parts.files {
		all[name] = data
	}
	list, files := sums(all), map[string][]byte{"installer.img": installer}
	files[image.SumsName], files["cache/"+image.SumsName] = list, list
	for name, data := range parts.files {
		files["cache/"+name] = data
	}
	known, err := image.Sums(filepath.Join(released, cacheSums))
	if err != nil {
		return err
	}
	kept := map[string][]byte{}
	for name, sum := range known {
		if name == image.SumsName || name == manifestName || all[name] != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(released, name))
		if err != nil {
			return err
		}
		if sumOf(data) != sum {
			return fmt.Errorf("cache/%s 和校验表不一致", name)
		}
		kept[name], files["cache/"+name] = data, data
	}
	files["cache/"+cacheSums] = sums(kept)
	for name, data := range files {
		to := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// replace puts the folder NEW in the place of OLD, which goes, if it is one that bundle made.
func replace(new, old string) error {
	held, err := os.ReadDir(old)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range held {
		if name := e.Name(); name != "installer.img" && name != image.SumsName && name != "cache" && name != ".DS_Store" {
			return fmt.Errorf("%s 里有别的东西（%s），没有覆盖", old, name)
		}
	}
	aside := new + ".old"
	err = os.Rename(old, aside)
	if errors.Is(err, fs.ErrNotExist) {
		return os.Rename(new, old)
	}
	if err != nil {
		return err
	}
	if err := os.Rename(new, old); err != nil {
		return errors.Join(err, os.Rename(aside, old))
	}
	return os.RemoveAll(aside)
}

// output runs a program of this computer in FOLDER.
func output(folder string, env []string, name string, args ...string) ([]byte, error) {
	run := exec.Command(name, args...)
	run.Dir, run.Env = folder, append(os.Environ(), env...)
	var says bytes.Buffer
	run.Stderr = &says
	out, err := run.Output()
	if err != nil {
		return nil, fmt.Errorf("%s：%w：%s", name, err, strings.TrimSpace(says.String()))
	}
	return out, nil
}
