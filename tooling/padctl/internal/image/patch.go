// SPDX-License-Identifier: GPL-2.0-or-later

package image

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

// File replaces one in the installer's file system.
type File struct {
	Name string // without the leading /
	Mode uint32 // permissions
	Data []byte
}

// Patch is the installer image DATA with FILES over those it has, sealed again. The kernel unpacks every archive of the initial file system
// in turn, so a small one after the released one is enough: that one is neither unpacked nor packed again.
func Patch(data []byte, files []File) ([]byte, error) {
	if err := sealed(data); err != nil {
		return nil, err
	}
	u32 := func(at int) int { return int(binary.LittleEndian.Uint32(data[at:])) }
	kernel, ramdisk, second, dtbo, dtb := u32(8), u32(16), u32(24), u32(1632), u32(1648)
	pages := func(n int) int { return (n + page - 1) / page * page }
	if u32(36) != page || second != 0 || dtbo != 0 || page+pages(kernel)+pages(ramdisk)+pages(dtb) > len(data) {
		return nil, errors.New("安装镜像的结构和预期不同")
	}
	at := page
	next := func(n int) []byte { part := data[at : at+n]; at += pages(n); return part }
	parts := [][]byte{next(kernel), append(pad(bytes.Clone(next(ramdisk)), 4), archive(files)...), {}, {}, next(dtb)}

	out := bytes.Clone(data[:page])
	binary.LittleEndian.PutUint32(out[16:], uint32(len(parts[1])))
	id := sha1.New()
	for _, part := range parts {
		id.Write(part)
		binary.Write(id, binary.LittleEndian, uint32(len(part)))
		out = pad(append(out, part...), page)
	}
	copy(out[576:608], id.Sum(make([]byte, 0, 32)))
	return reseal(data, out)
}

func pad(b []byte, to int) []byte { return append(b, make([]byte, (to-len(b)%to)%to)...) }

// archive is FILES as cpio's newc format has them.
func archive(files []File) []byte {
	var out []byte
	add := func(number int, name string, mode uint32, data []byte) {
		// number, mode, uid, gid, links, time, size, device (2), its own device (2), length of the name, check sum
		out = append(out, "070701"...)
		for _, v := range []uint32{uint32(number), mode, 0, 0, 1, 0, uint32(len(data)), 0, 0, 0, 0, uint32(len(name) + 1), 0} {
			out = fmt.Appendf(out, "%08X", v)
		}
		out = pad(append(append(out, name...), 0), 4)
		out = pad(append(out, data...), 4)
	}
	for i, f := range files {
		add(i+1, f.Name, 0o100000|f.Mode, f.Data)
	}
	add(0, "TRAILER!!!", 0, nil)
	return out
}

// reseal is BODY in an image as long as OLD, with OLD's seal made to fit it.
func reseal(old, body []byte) ([]byte, error) {
	foot := len(old) - 64
	size, at, length := binary.BigEndian.Uint64(old[foot+12:]), binary.BigEndian.Uint64(old[foot+20:]), binary.BigEndian.Uint64(old[foot+28:])
	box := bytes.Clone(old[at : at+length])
	if binary.BigEndian.Uint32(box[28:]) != 0 { // a signature, which only its owner can make again
		return nil, errors.New("安装镜像带签名，不能改")
	}
	if len(body)+len(box) > foot {
		return nil, errors.New("改过的安装镜像放不进启动分区")
	}
	salt, sum, err := hash(box, size)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	h.Write(salt)
	h.Write(body)
	copy(sum, h.Sum(nil))
	note := box[bytes.Index(box, []byte("sha256\x00"))-8:]
	binary.BigEndian.PutUint64(note, uint64(len(body)))

	out := make([]byte, len(old))
	copy(out, body)
	copy(out[len(body):], box)
	copy(out[foot:], old[foot:])
	binary.BigEndian.PutUint64(out[foot+12:], uint64(len(body)))
	binary.BigEndian.PutUint64(out[foot+20:], uint64(len(body)))
	return out, sealed(out)
}
