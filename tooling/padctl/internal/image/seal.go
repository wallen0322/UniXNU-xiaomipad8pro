// SPDX-License-Identifier: GPL-2.0-or-later

package image

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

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
