// SPDX-License-Identifier: GPL-2.0-or-later

package image

import (
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

const (
	regular = 0o100000
	folder  = 0o040000
	link    = 0o120000
	kinds   = 0o170000
)

// Entry is a file, a folder or a link in the installer's file system.
type Entry struct {
	Mode uint32 // its kind and permissions
	Data []byte
}

// Installer is an installer image taken apart. Its kernel and device tree stay as they are.
type Installer struct {
	Files map[string]Entry // by name, without the leading /

	sealed, kernel, dtb []byte
}

var named = regexp.MustCompile(`piano\.initrd_sha256=[0-9a-f]{64}`)

// TakeApart reads the installer image DATA.
func TakeApart(data []byte) (*Installer, error) {
	if err := sealed(data); err != nil {
		return nil, err
	}
	u32 := func(at int) int { return int(binary.LittleEndian.Uint32(data[at:])) }
	kernel, ramdisk, dtb := u32(8), u32(16), u32(1648)
	if u32(36) != page || u32(24) != 0 || u32(1632) != 0 || page+pages(kernel)+pages(ramdisk)+pages(dtb) > len(data) || !named.Match(data[64:576]) {
		return nil, errors.New("安装镜像的结构和预期不同")
	}
	at := page
	next := func(n int) []byte { part := data[at : at+n]; at += pages(n); return part }
	i := &Installer{sealed: data, kernel: next(kernel)}
	packed := next(ramdisk)
	i.dtb = next(dtb)
	tree, err := xz(packed, "-dc")
	if err != nil {
		return nil, err
	}
	i.Files, err = unpack(tree)
	return i, err
}

// Put adds the file NAME, or puts it in the place of the one there.
func (i *Installer) Put(name string, mode uint32, data []byte) {
	i.Files[name] = Entry{regular | mode, data}
	for name = path.Dir(name); name != "."; name = path.Dir(name) {
		if _, there := i.Files[name]; !there {
			i.Files[name] = Entry{Mode: folder | 0o755}
		}
	}
}

// Remove takes NAME away, and all that is in it.
func (i *Installer) Remove(name string) {
	for have := range i.Files {
		if have == name || strings.HasPrefix(have, name+"/") {
			delete(i.Files, have)
		}
	}
}

// Kernel is the kernel as it runs.
func (i *Installer) Kernel() ([]byte, error) {
	z, err := gzip.NewReader(bytes.NewReader(i.kernel))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	_, err = out.ReadFrom(z)
	return out.Bytes(), err
}

// DeviceTree is the one the kernel gets.
func (i *Installer) DeviceTree() []byte { return i.dtb }

// Pack makes the image again, sealed and as long as it was. Its kernel's command line names the new file system: the installer knows by that
// which one it runs, and keeps that one on the tablet.
func (i *Installer) Pack() ([]byte, error) {
	ramdisk, err := xz(pack(i.Files), "-9e", "-T0", "--block-size=32MiB", "--check=crc32", "-c") // the kernel reads no other check
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(ramdisk)
	out := bytes.Clone(i.sealed[:page])
	at := named.FindIndex(out[:576])
	copy(out[at[1]-64:], hex.EncodeToString(sum[:]))
	binary.LittleEndian.PutUint32(out[16:], uint32(len(ramdisk)))
	id := sha1.New()
	for _, part := range [][]byte{i.kernel, ramdisk, nil, nil, i.dtb} {
		id.Write(part)
		binary.Write(id, binary.LittleEndian, uint32(len(part)))
		out = pad(append(out, part...), page)
	}
	copy(out[576:608], id.Sum(make([]byte, 0, 32)))
	return reseal(i.sealed, out)
}

func pages(n int) int { return (n + page - 1) / page * page }

func pad(b []byte, to int) []byte { return append(b, make([]byte, (to-len(b)%to)%to)...) }

// xzProgram is where xz is. Git for Windows brings one along that is not on the search path.
func xzProgram() string {
	if runtime.GOOS == "windows" {
		if git, err := exec.LookPath("git"); err == nil {
			theirs := filepath.Join(filepath.Dir(filepath.Dir(git)), "mingw64", "bin", "xz.exe")
			if _, err := os.Stat(theirs); err == nil {
				return theirs
			}
		}
	}
	return "xz"
}

// xz runs the program of that name: Go has no library of its own for it.
func xz(data []byte, flags ...string) ([]byte, error) {
	run := exec.Command(xzProgram(), append([]string{"--format=xz"}, flags...)...)
	var out, says bytes.Buffer
	run.Stdin, run.Stdout, run.Stderr = bytes.NewReader(data), &out, &says
	if err := run.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("缺 xz 程序：Mac 上运行 brew install xz，Windows 上安装 Git for Windows")
		}
		return nil, fmt.Errorf("xz：%w：%s", err, strings.TrimSpace(says.String()))
	}
	return out.Bytes(), nil
}

const last = "TRAILER!!!"

// unpack reads an archive in cpio's newc format.
func unpack(data []byte) (map[string]Entry, error) {
	damaged := errors.New("安装器的文件系统损坏")
	files := map[string]Entry{}
	for at := 0; len(data)-at >= 110 && string(data[at:at+6]) == "070701"; {
		var v [13]int
		for n := range v {
			x, err := strconv.ParseUint(string(data[at+6+8*n:at+14+8*n]), 16, 32)
			if err != nil {
				return nil, damaged
			}
			v[n] = int(x)
		}
		mode, size, length := v[1], v[6], v[11]
		start := (at + 110 + length + 3) &^ 3
		if length < 1 || start+size > len(data) {
			return nil, damaged
		}
		name := string(data[at+110 : at+110+length-1])
		if name == last {
			return files, nil
		}
		if kind := mode & kinds; kind != regular && kind != folder && kind != link || v[2] != 0 || v[3] != 0 || v[4] != 1 {
			return nil, fmt.Errorf("安装器的文件系统里有不认识的 %s", name)
		}
		files[name] = Entry{uint32(mode), data[start : start+size]}
		at = (start + size + 3) &^ 3
	}
	return nil, damaged
}

// pack is FILES in cpio's newc format, each folder before what it holds.
func pack(files map[string]Entry) []byte {
	var out []byte
	add := func(number int, name string, e Entry) {
		// number, mode, uid, gid, links, time, size, device (2), its own device (2), length of the name, check sum
		out = append(out, "070701"...)
		for _, v := range []uint32{uint32(number), e.Mode, 0, 0, 1, 0, uint32(len(e.Data)), 0, 0, 0, 0, uint32(len(name) + 1), 0} {
			out = fmt.Appendf(out, "%08x", v)
		}
		out = pad(append(append(out, name...), 0), 4)
		out = pad(append(out, e.Data...), 4)
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for n, name := range names {
		add(n+1, name, files[name])
	}
	add(0, last, Entry{})
	return out
}
