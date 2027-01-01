// SPDX-License-Identifier: GPL-2.0-or-later

// Package online fetches an update package from the owner's releases. A release holds package.json and its pieces, each named by its
// SHA-256. Who serves them does not matter: the signature is the owner's, and every piece is checked against the signed list.
package online

import (
	"crypto/ecdsa"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"padctl/internal/pack"
)

const (
	maxPackage = 16 << 20
	tries      = 4
)

// Source is the folder URL of a release.
type Source struct {
	URL    string
	Client *http.Client
}

// GitHub is the newest release of REPO ("owner/name").
func GitHub(repo string) Source {
	return Source{"https://github.com/" + repo + "/releases/latest/download", &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 30 * time.Second, TLSHandshakeTimeout: 15 * time.Second},
		CheckRedirect: func(to *http.Request, via []*http.Request) error {
			if to.URL.Scheme != "https" || len(via) > 5 {
				return errors.New("下载被转到了不安全的地址")
			}
			return nil
		}}}
}

// ErrNone is a repository that has no release with a package yet.
var ErrNone = errors.New("仓库里还没有发布过更新包")

// Latest is the signed package the release offers to UNIT.
func (s Source) Latest(unit string, public *ecdsa.PublicKey) ([]byte, pack.Manifest, error) {
	reply, err := s.Client.Get(s.URL + "/package.json")
	if err != nil {
		return nil, nil, fmt.Errorf("连不上更新地址：%w", err)
	}
	defer reply.Body.Close()
	if reply.StatusCode == http.StatusNotFound {
		return nil, nil, ErrNone
	}
	if reply.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("更新地址回答 %s", reply.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(reply.Body, maxPackage+1))
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxPackage {
		return nil, nil, errors.New("package.json 太大")
	}
	m, err := pack.Unseal(raw, public)
	if err != nil {
		return nil, nil, err
	}
	if m.Text("unit") != unit {
		return nil, nil, fmt.Errorf("这个包是给 %s 的，不是 %s", m.Text("unit"), unit)
	}
	return raw, m, nil
}

// Newer is whether M was signed after HAVE, the package held now (nil for none). An older one is an error: whoever serves the files could
// otherwise offer an old version, whose signature is good, to bring back its faults.
func Newer(m, have pack.Manifest) (bool, error) {
	if have == nil {
		return true, nil
	}
	now, before := m.Signed(), have.Signed()
	switch {
	case now == 0:
		return false, errors.New("线上的包没有签名时间，不能判断新旧")
	case now < before:
		return false, fmt.Errorf("线上的 %s 比手里的 %s 还旧，不装", m.Text("version"), have.Text("version"))
	}
	return now > before, nil
}

// Fetch downloads the pieces of M that STORE lacks, goes on where it stopped before, and then makes RAW the store's package.
func (s Source) Fetch(store pack.Store, raw []byte, m pack.Manifest, public *ecdsa.PublicKey, progress func(done, total int64)) (*pack.Report, error) {
	pieces, err := m.Pieces()
	if err != nil {
		return nil, err
	}
	var missing []pack.Piece
	var done, total int64
	for _, p := range pieces {
		if !store.Has(p) {
			missing, total = append(missing, p), total+p.Bytes
		}
	}
	for _, p := range missing {
		err := store.Add(p, func(f *os.File) error { return s.piece(f, p, func(n int64) { progress(done+n, total) }) })
		if err != nil {
			return nil, fmt.Errorf("下载 %s：%w", p.SHA256[:12], err)
		}
		done += p.Bytes
	}
	return store.Adopt(raw, public)
}

// piece appends what F lacks of P. Nothing here trusts what arrives: the store checks the whole file.
func (s Source) piece(f *os.File, p pack.Piece, progress func(int64)) error {
	var last error
	for try := range tries {
		if try > 0 {
			time.Sleep(time.Duration(try) * time.Second)
		}
		at, err := f.Seek(0, io.SeekEnd)
		if err != nil {
			return err
		}
		if at == p.Bytes {
			return nil
		}
		if at > p.Bytes {
			at = 0
		}
		if last = s.rest(f, p, at, progress); last == nil {
			return nil
		}
	}
	return last
}

func (s Source) rest(f *os.File, p pack.Piece, at int64, progress func(int64)) error {
	ask, err := http.NewRequest(http.MethodGet, s.URL+"/"+p.SHA256, nil)
	if err != nil {
		return err
	}
	if at > 0 {
		ask.Header.Set("Range", fmt.Sprintf("bytes=%d-", at))
	}
	reply, err := s.Client.Do(ask)
	if err != nil {
		return err
	}
	defer reply.Body.Close()
	switch reply.StatusCode {
	case http.StatusPartialContent:
	case http.StatusOK: // from the start, whatever was asked
		at = 0
	default:
		return fmt.Errorf("服务器回答 %s", reply.Status)
	}
	if err := f.Truncate(at); err != nil {
		return err
	}
	if _, err := f.Seek(at, io.SeekStart); err != nil {
		return err
	}
	in, buffer := io.LimitReader(reply.Body, p.Bytes-at+1), make([]byte, 1<<20)
	for {
		n, err := in.Read(buffer)
		if _, err := f.Write(buffer[:n]); err != nil {
			return err
		}
		at += int64(n)
		progress(at)
		if err == io.EOF {
			if at != p.Bytes {
				return errors.New("没下完就断了")
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}
