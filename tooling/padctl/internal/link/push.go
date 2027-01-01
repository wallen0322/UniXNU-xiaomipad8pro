// SPDX-License-Identifier: GPL-2.0-or-later

package link

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"padctl/internal/image"
)

const (
	chunk    = 2 << 20
	largest  = 128 << 20  // larger files are Apple's system images: the tablet fetches those, its memory does not hold them
	headroom = 1536 << 20 // of its memory, for the installer itself
	patience = 2 * time.Minute
)

// File is one the installer may need, with the sum the release lists for it.
type File struct {
	Path, Name, SHA256 string
	Size               int64
}

// Bundle collects the installer image and what lies in cache/ beside it. A file that no list names, or that differs from it, is an error.
func Bundle(installer *image.Image) ([]File, error) {
	files := []File{{installer.Path, "installer.img", installer.SHA256, installer.Size}}
	folder := filepath.Dir(installer.Path)
	cache := filepath.Join(folder, "cache")
	known, err := image.Sums(filepath.Join(folder, image.SumsName))
	if err != nil {
		return nil, err
	}
	if more, err := image.Sums(filepath.Join(cache, "CACHE-SHA256SUMS")); err == nil {
		for name, sum := range more {
			if have := known[name]; have != "" && have != sum {
				return nil, fmt.Errorf("两份校验表里的 %s 不一样", name)
			}
			known[name] = sum
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	err = filepath.WalkDir(cache, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if errors.Is(err, fs.ErrNotExist) && p == cache {
				return nil // the tablet can fetch all of it
			}
			return err
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(d.Name(), ".part") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > largest {
			return nil
		}
		relative, err := filepath.Rel(cache, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(relative)
		sum, err := Sum(p)
		if err != nil {
			return err
		}
		want := known[name]
		switch {
		case name == image.SumsName || name == "CACHE-SHA256SUMS": // the lists themselves
			want = sum
		case path.Dir(name) == "uefi": // named by its content
			want = path.Base(name)
		}
		if want != sum {
			return fmt.Errorf("cache/%s 和校验表不一致，或校验表里没有它", name)
		}
		files = append(files, File{p, name, sum, info.Size()})
		return nil
	})
	return files, err
}

// Sum is the SHA-256 of the file at PATH.
func Sum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Folder collects every file of FOLDER, by its name there. Where a list in it names one, the two must agree.
func Folder(folder string) ([]File, error) {
	known, err := image.Sums(filepath.Join(folder, image.SumsName))
	if err != nil {
		return nil, err
	}
	var files []File
	err = filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(d.Name(), ".part") {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(folder, p)
		if err != nil {
			return err
		}
		sum, err := Sum(p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(relative)
		if want := known[name]; want != "" && want != sum || path.Dir(name) == "uefi" && path.Base(name) != sum {
			return fmt.Errorf("%s 和校验表不一致", name)
		}
		files = append(files, File{p, name, sum, info.Size()})
		return nil
	})
	return files, err
}

// Push puts FILES where the installer looks for them, and then lets its screen go on.
func (l *Link) Push(files []File, root string, progress func(sent, total int64)) error {
	if err := l.Put(files, root, progress); err != nil {
		return err
	}
	return l.Release(root)
}

// Release gives the installer's screen back to the user: it waits while installer-host is there. That is removed after this command's own mark
// has put it back.
func (l *Link) Release(root string) error {
	_, err := l.Run(fmt.Sprintf("echo ok >%s; (sleep 0.2; rm -f %s; : >%s) >/dev/null 2>&1 &",
		quote(root+"/piano/cache/CACHE-READY"), quote(root+"/installer-host"), quote(root+"/piano/host-cache-done")), nil, patience)
	return err
}

// Put puts FILES where the installer looks for them, each checked on the tablet. ROOT is the tablet's /run. A second Put sends only what is
// missing.
func (l *Link) Put(files []File, root string, progress func(sent, total int64)) error {
	cache := root + "/piano/cache"
	free, err := l.Run("mkdir -p "+quote(cache)+" && df -Pk "+quote(root)+" | awk 'NR==2 {print $4}'", nil, patience)
	if err != nil {
		return err
	}
	room, err := strconv.ParseInt(free, 10, 64)
	if err != nil {
		return fmt.Errorf("读不到平板的剩余内存：%q", free)
	}
	var total, sent int64
	for _, f := range files {
		total += f.Size
	}
	if total > room<<10-headroom {
		return fmt.Errorf("平板内存放不下这些文件（%d MB）：不传了，让平板用 Wi-Fi 下载", total/1e6)
	}
	for _, f := range files {
		to := cache + "/" + f.Name
		sum := "sha256sum " + quote(to) + " 2>/dev/null | cut -d' ' -f1"
		have, err := l.Run("mkdir -p "+quote(path.Dir(to))+"; "+sum, nil, patience)
		if err != nil {
			return err
		}
		if have != f.SHA256 {
			if err := l.send(f, to, func(n int64) { progress(sent+n, total) }); err != nil {
				return fmt.Errorf("传 %s：%w", f.Name, err)
			}
		}
		sent += f.Size
		progress(sent, total)
	}
	return nil
}

func (l *Link) send(f File, to string, progress func(int64)) error {
	in, err := os.Open(f.Path)
	if err != nil {
		return err
	}
	defer in.Close()
	part := to + ".part"
	if _, err := l.Run(": >"+quote(part), nil, patience); err != nil {
		return err
	}
	buffer := make([]byte, chunk)
	for done := int64(0); ; {
		n, err := io.ReadFull(in, buffer)
		if n > 0 {
			if _, err := l.Run("printf 'READY\\n'; head -n 1 | base64 -d >>"+quote(part), encode(buffer[:n]), patience); err != nil {
				return err
			}
			done += int64(n)
			progress(done)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return err
		}
	}
	_, err = l.Run(fmt.Sprintf(`[ "$(sha256sum %s | cut -d' ' -f1)" = %s ] && mv -f %s %s || { rm -f %s; echo 收到的内容不对; exit 1; }`,
		quote(part), f.SHA256, quote(part), quote(to), quote(part)), nil, patience)
	return err
}

// Pull copies the file or partition FROM, on the tablet, to a new file TO, and checks it against the tablet's own sum, which it returns.
func (l *Link) Pull(from, to string) (string, error) {
	about, err := l.Run("wc -c <"+quote(from)+"; sha256sum "+quote(from)+" | cut -d' ' -f1", nil, patience)
	if err != nil {
		return "", err
	}
	var size int64
	var want string
	if _, err := fmt.Sscan(about, &size, &want); err != nil {
		return "", fmt.Errorf("读不到 %s：%q", from, about)
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer out.Close()
	h := sha256.New()
	for n := int64(0); n*chunk < size; n++ {
		text, err := l.Run(fmt.Sprintf("dd if=%s bs=%d skip=%d count=1 2>/dev/null | gzip -1 | base64 | tr -d '\\n'; echo", quote(from), chunk, n), nil, patience)
		if err != nil {
			return "", err
		}
		part, err := gzip.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(text)))
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(part, chunk)); err != nil {
			return "", err
		}
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return "", fmt.Errorf("从平板读回的 %s 内容不对", path.Base(from))
	}
	return want, errors.Join(out.Sync(), out.Close())
}
