// SPDX-License-Identifier: GPL-2.0-or-later

// Package image checks an installer image before it goes to the tablet: that it is the installer, whole, and as its list says.
package image

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	page = 4096
	mark = "piano.installer=1" // on the installer's kernel command line, and on no other image's
	most = 256 << 20
)

// SumsName is the list of SHA-256 sums that lies beside the image.
const SumsName = "PREBUILT-SHA256SUMS"

// Image is a checked installer image.
type Image struct {
	Path   string
	Size   int64
	SHA256 string
}

// Open checks the installer image at PATH against the list beside it, and its own seal.
func Open(path string) (*Image, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("没找到安装镜像：%w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > most {
		return nil, fmt.Errorf("%s 不是安装镜像", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	sums, err := Sums(filepath.Join(filepath.Dir(path), SumsName))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	switch want := sums[filepath.Base(path)]; want {
	case got:
	case "":
		return nil, fmt.Errorf("%s 里没有 %s", SumsName, filepath.Base(path))
	default:
		return nil, errors.New("安装镜像和校验表不一致：下载不完整或已损坏，重新下载")
	}
	if err := sealed(data); err != nil {
		return nil, fmt.Errorf("安装镜像不对：%w", err)
	}
	return &Image{path, int64(len(data)), got}, nil
}

var sumLine = regexp.MustCompile(`^([0-9a-fA-F]{64}) [ *](\S+)$`)

// Sums reads a list as sha256sum writes it: name -> sum.
func Sums(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("没找到校验表：%w", err)
	}
	defer f.Close()
	sums := map[string]string{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if m := sumLine.FindStringSubmatch(strings.TrimRight(lines.Text(), "\r")); m != nil {
			sums[m[2]] = strings.ToLower(m[1])
		}
	}
	return sums, lines.Err()
}

// sealed checks that DATA is the installer as an Android v2 boot image whose AVB footer covers it: the bootloader starts no other from a
// partition without complaint.
func sealed(data []byte) error {
	if len(data) < 2*page || !bytes.HasPrefix(data, []byte("ANDROID!")) || binary.LittleEndian.Uint32(data[40:]) != 2 {
		return errors.New("不是 v2 启动镜像")
	}
	if !bytes.Contains(data[:page], []byte(mark)) {
		return errors.New("里面不是安装器")
	}
	footer := data[len(data)-64:]
	if !bytes.HasPrefix(footer, []byte("AVBf")) {
		return errors.New("没有封口")
	}
	size, at, length := binary.BigEndian.Uint64(footer[12:]), binary.BigEndian.Uint64(footer[20:]), binary.BigEndian.Uint64(footer[28:])
	all := uint64(len(data))
	if size > all || at > all || length > all-at || length < 256 {
		return errors.New("封口损坏")
	}
	salt, sum, err := hash(data[at:at+length], size)
	if err != nil {
		return err
	}
	h := sha256.New()
	h.Write(salt)
	h.Write(data[:size])
	if !bytes.Equal(h.Sum(nil), sum) {
		return errors.New("内容和封口不一致")
	}
	return nil
}

// hash finds in the vbmeta BOX the salt and the sum of the boot image, whose length has to be SIZE there too.
func hash(box []byte, size uint64) (salt, sum []byte, err error) {
	damaged := errors.New("封口损坏")
	if !bytes.HasPrefix(box, []byte("AVB0")) {
		return nil, nil, damaged
	}
	authentication, first, count := binary.BigEndian.Uint64(box[12:]), binary.BigEndian.Uint64(box[96:]), binary.BigEndian.Uint64(box[104:])
	rest := uint64(len(box) - 256)
	if authentication > rest || first > rest-authentication || count > rest-authentication-first {
		return nil, nil, damaged
	}
	for notes := box[256+authentication+first:][:count]; len(notes) >= 16; {
		kind, body := binary.BigEndian.Uint64(notes), binary.BigEndian.Uint64(notes[8:])
		if body > uint64(len(notes)-16) {
			break
		}
		note := notes[16 : 16+body]
		notes = notes[16+body:]
		if kind != 2 {
			continue
		}
		const fixed = 8 + 32 + 4*4 + 60
		if len(note) < fixed {
			return nil, nil, damaged
		}
		name, salted, summed := binary.BigEndian.Uint32(note[40:]), binary.BigEndian.Uint32(note[44:]), binary.BigEndian.Uint32(note[48:])
		tail := note[fixed:]
		if uint64(name)+uint64(salted)+uint64(summed) > uint64(len(tail)) || binary.BigEndian.Uint64(note) != size || summed != sha256.Size ||
			string(bytes.TrimRight(note[8:40], "\x00")) != "sha256" || string(tail[:name]) != "boot" {
			return nil, nil, damaged
		}
		return tail[name : name+salted], tail[name+salted : name+salted+summed], nil
	}
	return nil, nil, errors.New("封口里没有镜像的校验值")
}
