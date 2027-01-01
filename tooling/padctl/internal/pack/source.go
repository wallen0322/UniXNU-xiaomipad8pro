// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"archive/tar"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const maxPackageJSON = 16 << 20

// Report is what a checked package is.
type Report struct {
	Manifest Manifest
	Pieces   int
	Bytes    int64
}

func report(m Manifest, pieces []Piece) *Report {
	r := &Report{Manifest: m, Pieces: len(pieces)}
	for _, p := range pieces {
		r.Bytes += p.Bytes
	}
	return r
}

// VerifyFile checks a package file: the signature, then every piece of it against the signed list.
func VerifyFile(path string, public *ecdsa.PublicKey) (*Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var raw []byte
	members := map[string]bool{}
	err = eachMember(f, func(h *tar.Header, r io.Reader) error {
		// The tablet reads the last of two members with one name, and follows links: what is checked here must be what it reads.
		if members[h.Name] || h.Typeflag != tar.TypeReg {
			return fmt.Errorf("包里的 %q 重名或不是普通文件", h.Name)
		}
		members[h.Name] = true
		if h.Name != "package.json" {
			return nil
		}
		if h.Size > maxPackageJSON {
			return errors.New("package.json 太大")
		}
		raw, err = io.ReadAll(r)
		return err
	})
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, errors.New("这不是更新包：没有 package.json")
	}
	m, err := Unseal(raw, public)
	if err != nil {
		return nil, err
	}
	pieces, err := m.Pieces()
	if err != nil {
		return nil, err
	}
	want := map[string]Piece{}
	for _, p := range pieces {
		want["blobs/"+p.SHA256] = p
		if !members["blobs/"+p.SHA256] {
			return nil, fmt.Errorf("包里缺文件 %s", p.SHA256)
		}
	}
	if len(members) != len(want)+1 {
		return nil, errors.New("包里有清单没列的文件")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	err = eachMember(f, func(h *tar.Header, r io.Reader) error {
		if h.Name == "package.json" {
			return nil
		}
		return want[h.Name].check(r)
	})
	return report(m, pieces), err
}

func eachMember(f io.Reader, do func(*tar.Header, io.Reader) error) error {
	t := tar.NewReader(f)
	for {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("包读不了：%w", err)
		}
		if err := do(h, t); err != nil {
			return err
		}
	}
}

func (p Piece) check(r io.Reader) error {
	sum := sha256.New()
	n, err := io.Copy(sum, r)
	if err != nil {
		return err
	}
	if n != p.Bytes || hex.EncodeToString(sum.Sum(nil)) != p.SHA256 {
		return fmt.Errorf("文件 %s 和清单不一致", p.SHA256)
	}
	return nil
}

// Store is the folder of signed packages: UNIT/package.json and the pieces they share in blobs/.
type Store string

func (s Store) blob(p Piece) string       { return filepath.Join(string(s), "blobs", p.SHA256) }
func (s Store) packageOf(u string) string { return filepath.Join(string(s), u, "package.json") }

// Verify checks UNIT's package and every piece of it.
func (s Store) Verify(unit string, public *ecdsa.PublicKey) (*Report, error) {
	raw, err := os.ReadFile(s.packageOf(unit))
	if err != nil {
		return nil, err
	}
	m, err := Unseal(raw, public)
	if err != nil {
		return nil, err
	}
	if m.Text("unit") != unit {
		return nil, fmt.Errorf("这个包是给 %s 的，不是 %s", m.Text("unit"), unit)
	}
	pieces, err := m.Pieces()
	if err != nil {
		return nil, err
	}
	return report(m, pieces), s.checkPieces(pieces)
}

func (s Store) checkPieces(pieces []Piece) error {
	errs := make([]error, len(pieces))
	gate := make(chan struct{}, runtime.NumCPU())
	var all sync.WaitGroup
	for i, p := range pieces {
		all.Add(1)
		go func() {
			defer all.Done()
			gate <- struct{}{}
			defer func() { <-gate }()
			f, err := os.Open(s.blob(p))
			if err != nil {
				errs[i] = err
				return
			}
			defer f.Close()
			errs[i] = p.check(f)
		}()
	}
	all.Wait()
	return errors.Join(errs...)
}

// Offer signs M, whose pieces are in the store already, and makes it its unit's package in one step.
func (s Store) Offer(m Manifest, key *ecdsa.PrivateKey) (*Report, error) {
	raw, err := Seal(m, key)
	if err != nil {
		return nil, err
	}
	pieces, err := m.Pieces()
	if err != nil {
		return nil, err
	}
	if err := s.checkPieces(pieces); err != nil {
		return nil, err
	}
	return report(m, pieces), replace(s.packageOf(m.Text("unit")), func(f *os.File) error {
		_, err := f.Write(raw)
		return err
	})
}

// Held is UNIT's package in the store, its signature checked; nil when there is none. Its pieces are not read.
func (s Store) Held(unit string, public *ecdsa.PublicKey) (Manifest, error) {
	raw, err := os.ReadFile(s.packageOf(unit))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Unseal(raw, public)
}

// Has is whether the store holds P whole.
func (s Store) Has(p Piece) bool {
	f, err := os.Open(s.blob(p))
	if err != nil {
		return false
	}
	defer f.Close()
	return p.check(f) == nil
}

// Add has FILL complete P in a file that keeps what an earlier, interrupted FILL wrote, and takes it into the store only when it is P.
func (s Store) Add(p Piece, fill func(*os.File) error) error {
	part := s.blob(p) + ".part"
	if err := os.MkdirAll(filepath.Dir(part), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := fill(f); err != nil {
		return err // the part stays, to go on from
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := p.check(f); err != nil {
		return errors.Join(err, os.Remove(part))
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(part, s.blob(p))
}

// Adopt makes RAW, a signed package whose pieces are all here, its unit's package.
func (s Store) Adopt(raw []byte, public *ecdsa.PublicKey) (*Report, error) {
	m, err := Unseal(raw, public)
	if err != nil {
		return nil, err
	}
	pieces, err := m.Pieces()
	if err != nil {
		return nil, err
	}
	if err := s.checkPieces(pieces); err != nil {
		return nil, err
	}
	return report(m, pieces), replace(s.packageOf(m.Text("unit")), func(f *os.File) error {
		_, err := f.Write(raw)
		return err
	})
}

// WriteFolder writes UNIT's package as a release has it: package.json and the pieces side by side in PATH, a new folder.
func (s Store) WriteFolder(unit, path string, public *ecdsa.PublicKey) (*Report, error) {
	r, err := s.Verify(unit, public)
	if err != nil {
		return nil, err
	}
	pieces, err := r.Manifest.Pieces()
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		return nil, err
	}
	for _, p := range pieces {
		if err := copyFile(filepath.Join(path, p.SHA256), s.blob(p)); err != nil {
			return nil, err
		}
	}
	return r, copyFile(filepath.Join(path, "package.json"), s.packageOf(unit))
}

func copyFile(to, from string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	return replace(to, func(f *os.File) error {
		_, err := io.Copy(f, in)
		return err
	})
}

// WriteTar writes UNIT's package as one file for a USB stick, and checks the file.
func (s Store) WriteTar(unit, path string, public *ecdsa.PublicKey) (*Report, error) {
	r, err := s.Verify(unit, public)
	if err != nil {
		return nil, err
	}
	pieces, err := r.Manifest.Pieces()
	if err != nil {
		return nil, err
	}
	err = replace(path, func(f *os.File) error {
		t := tar.NewWriter(f)
		if err := addFile(t, "package.json", s.packageOf(unit)); err != nil {
			return err
		}
		for _, p := range pieces {
			if err := addFile(t, "blobs/"+p.SHA256, s.blob(p)); err != nil {
				return err
			}
		}
		if err := t.Close(); err != nil {
			return err
		}
		_, err := VerifyFile(f.Name(), public)
		return err
	})
	return r, err
}

func addFile(t *tar.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err := t.WriteHeader(&tar.Header{Name: name, Size: info.Size(), Mode: 0o444, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err = io.Copy(t, f)
	return err
}

// replace puts what WRITE writes at PATH in one step: a reader sees the old file or the whole new one, also after a power cut.
func replace(path string, write func(*os.File) error) error {
	folder := filepath.Dir(path)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(folder, "."+strings.TrimPrefix(filepath.Base(path), ".")+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(write(f), f.Chmod(0o644), f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
