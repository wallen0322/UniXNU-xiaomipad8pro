// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unicode/utf8"
)

// ErrSignature is a package of somebody else, or a changed one.
var ErrSignature = errors.New("签名不是你的密钥签的：不能安装")

// Seal is package.json's bytes for M, signed with KEY.
func Seal(m Manifest, key *ecdsa.PrivateKey) ([]byte, error) {
	if err := m.Check(); err != nil {
		return nil, err
	}
	text, err := encode(m, " ")
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(text)
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		return nil, err
	}
	raw, err := encode(map[string]string{"manifest": string(text), "signature": base64.StdEncoding.EncodeToString(sig)}, "")
	if err != nil {
		return nil, err
	}
	// What was sealed must open: the tablet would only say so after the download.
	if _, err := Unseal(raw, &key.PublicKey); err != nil {
		return nil, fmt.Errorf("签好的包自检没过：%w", err)
	}
	return raw, nil
}

// Unseal is the manifest in package.json's bytes RAW. Nothing of it is looked at before the signature holds under PUBLIC.
func Unseal(raw []byte, public *ecdsa.PublicKey) (Manifest, error) {
	// A map, not a struct: encoding/json matches a struct's fields without regard to case, the tablet does not.
	box, err := decode(raw)
	if err != nil {
		return nil, fmt.Errorf("这不是更新包：%w", err)
	}
	text, ok := box["manifest"].(string)
	signature, ok2 := box["signature"].(string)
	if !ok || !ok2 {
		return nil, errors.New("这不是更新包：没有清单或签名")
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return nil, errors.New("这不是更新包：签名不是 Base64")
	}
	sum := sha256.Sum256([]byte(text))
	if !ecdsa.VerifyASN1(public, sum[:], sig) {
		return nil, ErrSignature
	}
	m, err := decode([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("清单读不了：%w", err)
	}
	return m, Manifest(m).Check()
}

// ReadManifest reads an unsigned manifest.
func ReadManifest(raw []byte) (Manifest, error) {
	m, err := decode(raw)
	return m, err
}

func decode(raw []byte) (map[string]any, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("不是 UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF || m == nil {
		return nil, errors.New("应为一个 JSON 对象")
	}
	return m, nil
}

func encode(v any, indent string) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", indent)
	err := e.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}

// NewKey makes the signing key at PATH and its public half beside it. It never replaces one: the tablets know the old public half.
func NewKey(path, public string) error {
	for _, p := range []string{path, public} {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("%s 已经有了：平板认的是它，不能覆盖", p)
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	pub, err := PublicPEM(&key.PublicKey)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := create(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return err
	}
	return create(public, pub, 0o644)
}

// PublicPEM is KEY as `openssl ec -pubout` writes it.
func PublicPEM(key *ecdsa.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), err
}

// PrivateKey reads the signing key, which nobody else on this Mac may be able to read.
func PrivateKey(path string) (*ecdsa.PrivateKey, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("没有签名密钥：%w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s 别的用户也能读：先运行 chmod 600", path)
	}
	block, err := readPEM(path)
	if err != nil {
		return nil, err
	}
	if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return key, p256(key.Curve, path)
	}
	if any, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if key, ok := any.(*ecdsa.PrivateKey); ok {
			return key, p256(key.Curve, path)
		}
	}
	return nil, fmt.Errorf("%s 不是 P-256 私钥", path)
}

// PublicKey reads the public half.
func PublicKey(path string) (*ecdsa.PublicKey, error) {
	block, err := readPEM(path)
	if err != nil {
		return nil, err
	}
	any, err := x509.ParsePKIXPublicKey(block.Bytes)
	if key, ok := any.(*ecdsa.PublicKey); err == nil && ok {
		return key, p256(key.Curve, path)
	}
	return nil, fmt.Errorf("%s 不是 P-256 公钥", path)
}

func readPEM(path string) (*pem.Block, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for block, rest := pem.Decode(raw); block != nil; block, rest = pem.Decode(rest) {
		if block.Type != "EC PARAMETERS" { // what openssl writes first without -noout
			return block, nil
		}
	}
	return nil, fmt.Errorf("%s 不是 PEM 文件", path)
}

func p256(curve elliptic.Curve, path string) error {
	if curve != elliptic.P256() {
		return fmt.Errorf("%s 不是 P-256 密钥", path)
	}
	return nil
}

func create(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}
