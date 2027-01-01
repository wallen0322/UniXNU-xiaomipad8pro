// SPDX-License-Identifier: GPL-2.0-or-later

package image

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const size = 64 << 10

// Made is a small image sealed as avbtool seals one.
func made() []byte {
	data := make([]byte, size)
	copy(data, "ANDROID!")
	binary.LittleEndian.PutUint32(data[40:], 2)
	binary.LittleEndian.PutUint32(data[8:], 6)
	binary.LittleEndian.PutUint32(data[36:], page)
	copy(data[64:], "rdinit=/init "+mark)
	copy(data[page:], "kernel")
	const payload = 2 * page
	salt := []byte("salt")
	sum := sha256.Sum256(append(append([]byte{}, salt...), data[:payload]...))
	note := make([]byte, 16+8+32+16+60)
	binary.BigEndian.PutUint64(note, 2)
	binary.BigEndian.PutUint64(note[16:], payload)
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
	binary.BigEndian.PutUint64(footer[12:], payload)
	binary.BigEndian.PutUint64(footer[20:], payload)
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

func TestPatch(t *testing.T) {
	old := made()
	got, err := Patch(old, []File{{"init", 0o755, []byte("#!/bin/sh\n")}, {"opt/a.py", 0o644, []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(old) || string(got[page:page+6]) != "kernel" || sealed(got) != nil {
		t.Error("the image around the files changed")
	}
	length := binary.LittleEndian.Uint32(got[16:])
	files := string(got[2*page : 2*page+length])
	if !strings.HasPrefix(files, "070701") || !strings.Contains(files, "init\x00") || !strings.Contains(files, "#!/bin/sh\n") || length%4 != 0 {
		t.Errorf("%q", files)
	}
	if _, err := Patch(old, []File{{"big", 0o644, make([]byte, size)}}); err == nil || !strings.Contains(err.Error(), "放不进") {
		t.Error(err)
	}
	signed := made()
	signed[2*page+31] = 2
	if _, err := Patch(signed, nil); err == nil || !strings.Contains(err.Error(), "签名") {
		t.Error(err)
	}
	old[36] = 1
	if _, err := Patch(old, nil); err == nil {
		t.Error("an image of another structure was changed")
	}
}
