// SPDX-License-Identifier: GPL-2.0-or-later

package image

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const size = 64 << 10

// Made is a small image sealed as avbtool seals one.
func made() []byte { return with(nil) }

// With is one that has a file system, packed.
func with(ramdisk []byte) []byte {
	data := make([]byte, size)
	copy(data, "ANDROID!")
	binary.LittleEndian.PutUint32(data[40:], 2)
	binary.LittleEndian.PutUint32(data[8:], 6)
	binary.LittleEndian.PutUint32(data[36:], page)
	binary.LittleEndian.PutUint32(data[16:], uint32(len(ramdisk)))
	copy(data[64:], "rdinit=/init "+mark+" piano.initrd_sha256="+strings.Repeat("0", 64)+" panic=10")
	copy(data[page:], "kernel")
	copy(data[2*page:], ramdisk)
	payload := 2*page + pages(len(ramdisk))
	salt := []byte("salt")
	sum := sha256.Sum256(append(append([]byte{}, salt...), data[:payload]...))
	note := make([]byte, 16+8+32+16+60)
	binary.BigEndian.PutUint64(note, 2)
	binary.BigEndian.PutUint64(note[16:], uint64(payload))
	copy(note[24:], "sha256")
	binary.BigEndian.PutUint32(note[56:], 4)
	binary.BigEndian.PutUint32(note[60:], uint32(len(salt)))
	binary.BigEndian.PutUint32(note[64:], uint32(len(sum)))
	note = append(append(append(note, "boot"...), salt...), sum[:]...)
	binary.BigEndian.PutUint64(note[8:], uint64(len(note)-16))
	box := make([]byte, 256)
	copy(box, "AVB0")
	binary.BigEndian.PutUint64(box[104:], uint64(len(note)))
	box = append(box, note...)
	copy(data[payload:], box)
	footer := data[size-64:]
	copy(footer, "AVBf")
	binary.BigEndian.PutUint64(footer[12:], uint64(payload))
	binary.BigEndian.PutUint64(footer[20:], uint64(payload))
	binary.BigEndian.PutUint64(footer[28:], uint64(len(box)))
	return data
}

func write(t *testing.T, data []byte, list string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "installer.img")
	if list == "" {
		sum := sha256.Sum256(data)
		list = hex.EncodeToString(sum[:]) + "  installer.img\n"
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), SumsName), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpen(t *testing.T) {
	got, err := Open(write(t, made(), ""))
	if err != nil || got.Size != size || len(got.SHA256) != 64 {
		t.Fatal(got, err)
	}
	for _, c := range []struct {
		name   string
		change func([]byte)
		list   string
		says   string
	}{
		{"not the sum in the list", nil, strings.Repeat("0", 64) + "  installer.img\n", "重新下载"},
		{"not in the list", nil, strings.Repeat("0", 64) + "  other.img\n", "没有 installer.img"},
		{"another boot image", func(d []byte) { copy(d[64:], make([]byte, 64)) }, "", "不是安装器"},
		{"a v4 image", func(d []byte) { d[40] = 4 }, "", "v2"},
		{"no seal", func(d []byte) { d[size-64] = 0 }, "", "没有封口"},
		{"a changed kernel under the old seal", func(d []byte) { d[page] ^= 1 }, "", "和封口不一致"},
		{"a seal that points outside", func(d []byte) { d[size-64+20] = 0xff }, "", "封口损坏"},
		{"a seal longer than the file", func(d []byte) { d[size-64+28] = 0xff }, "", "封口损坏"},
		{"a seal without the hash", func(d []byte) { d[2*page+256+7] = 9 }, "", "没有镜像的校验值"},
		{"a hash longer than its note", func(d []byte) { d[2*page+256+16+48] = 0xff }, "", "封口损坏"},
	} {
		data := made()
		if c.change != nil {
			c.change(data)
		}
		if _, err := Open(write(t, data, c.list)); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, err := Open(filepath.Join(t.TempDir(), "installer.img")); err == nil {
		t.Error("an absent image was opened")
	}
}

// No damage to the seal may crash the check.
func FuzzSealed(f *testing.F) {
	f.Add(made())
	f.Fuzz(func(t *testing.T, data []byte) { _ = sealed(data) })
}

func TestInstaller(t *testing.T) {
	packed := func(files map[string]Entry) []byte {
		out, err := xz(pack(files), "--check=crc32", "-c")
		if err != nil {
			t.Skip(err)
		}
		return out
	}
	old := with(packed(map[string]Entry{
		"bin": {folder | 0o755, nil}, "bin/sh": {link | 0o777, []byte("busybox")}, "bin/busybox": {regular | 0o755, []byte("box")},
		"opt": {folder | 0o755, nil}, "opt/src": {folder | 0o755, nil}, "opt/src/gone.py": {regular | 0o644, []byte("old")},
		"opt/src.txt": {regular | 0o644, []byte("stays")}}))
	i, err := TakeApart(old)
	if err != nil {
		t.Fatal(err)
	}
	i.Remove("opt/src")
	i.Put("opt/src/deep/new.py", 0o644, []byte("new"))
	i.Put("bin/busybox", 0o755, []byte("another box"))
	got, err := i.Pack()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(old) || string(got[page:page+6]) != "kernel" || sealed(got) != nil {
		t.Error("the image around the files changed")
	}
	sum := sha256.Sum256(got[2*page : 2*page+binary.LittleEndian.Uint32(got[16:])])
	if line := string(bytes.TrimRight(got[64:576], "\x00")); line != "rdinit=/init "+mark+" piano.initrd_sha256="+hex.EncodeToString(sum[:])+" panic=10" {
		t.Error("the command line does not name the file system: ", line)
	}
	again, err := TakeApart(got)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Entry{
		"bin": {folder | 0o755, nil}, "bin/sh": {link | 0o777, []byte("busybox")}, "bin/busybox": {regular | 0o755, []byte("another box")},
		"opt": {folder | 0o755, nil}, "opt/src": {folder | 0o755, nil}, "opt/src/deep": {folder | 0o755, nil},
		"opt/src/deep/new.py": {regular | 0o644, []byte("new")}, "opt/src.txt": {regular | 0o644, []byte("stays")}}
	if len(again.Files) != len(want) {
		t.Error(again.Files)
	}
	for name, e := range want {
		if have := again.Files[name]; have.Mode != e.Mode || !bytes.Equal(have.Data, e.Data) {
			t.Errorf("%s: %o %q", name, have.Mode, have.Data)
		}
	}
	noise := make([]byte, size)
	rand.NewChaCha8([32]byte{}).Read(noise)
	i.Put("big", 0o644, noise)
	if _, err := i.Pack(); err == nil || !strings.Contains(err.Error(), "放不进") {
		t.Error(err)
	}
	signed := with(packed(nil))
	at := 2*page + pages(int(binary.LittleEndian.Uint32(signed[16:])))
	signed[at+31] = 2
	if i, err = TakeApart(signed); err != nil {
		t.Fatal(err)
	}
	if _, err := i.Pack(); err == nil || !strings.Contains(err.Error(), "签名") {
		t.Error(err)
	}
	if _, err := TakeApart(with([]byte("no archive"))); err == nil {
		t.Error("a file system that is none was read")
	}
	for _, damage := range []string{"070701", strings.Repeat("0", 200), string(pack(map[string]Entry{"a": {regular, []byte("abc")}})[:114])} {
		if _, err := unpack([]byte(damage)); err == nil {
			t.Errorf("%.20q was read", damage)
		}
	}
}
