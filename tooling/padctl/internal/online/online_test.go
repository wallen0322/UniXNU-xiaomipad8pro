// SPDX-License-Identifier: GPL-2.0-or-later

package online

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"padctl/internal/pack"
)

type owner struct {
	key    *ecdsa.PrivateKey
	public *ecdsa.PublicKey
}

func keys(t *testing.T) owner {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.pem")
	if err := pack.NewKey(path, path+".pub"); err != nil {
		t.Fatal(err)
	}
	key, err := pack.PrivateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	return owner{key, &key.PublicKey}
}

// release signs a package at time SIGNED and returns the folder a release would hold.
func (o owner) release(t *testing.T, version string, signed int64) string {
	t.Helper()
	store := pack.Store(t.TempDir())
	blobs := filepath.Join(string(store), "blobs")
	os.Mkdir(blobs, 0o755)
	add := func(s string) string {
		h := sha256.Sum256([]byte(s))
		name := hex.EncodeToString(h[:])
		os.WriteFile(filepath.Join(blobs, name), []byte(s), 0o644)
		return fmt.Sprintf(`{"sha256":%q,"bytes":%d}`, name, len(s))
	}
	m, err := pack.ReadManifest(fmt.Appendf(nil, `{"schema":1,"unit":"pad1","version":%q,"esp":{"first_lba":1,"blocks":1},"default":"macos",
		"menu":[{"id":"macos","type":"xnu","path":"k"}],"system":{"k":%s,"k.adt":%s,"k.trustcache":%s},"files":{},
		"userland":{"archive":%s,"apply":%s,"stage":"x"}}`, version,
		add(strings.Repeat("kernel "+version, 200000)), add("adt"), add("trust"), add("tar"), add("sh")))
	if err != nil {
		t.Fatal(err)
	}
	if signed != 0 {
		m.Stamp(signed)
	}
	if _, err := store.Offer(m, o.key); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(t.TempDir(), "release")
	if _, err := store.WriteFolder("pad1", folder, o.public); err != nil {
		t.Fatal(err)
	}
	return folder
}

func TestFetch(t *testing.T) {
	o := keys(t)
	folder := o.release(t, "one", 100)
	var ranges []string
	cut := true
	files := http.FileServer(http.Dir(folder))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if at := r.Header.Get("Range"); at != "" {
			ranges = append(ranges, at)
		}
		info, err := os.Stat(filepath.Join(folder, r.URL.Path))
		if err == nil && info.Size() > 1<<20 && cut { // the connection breaks once in the middle of the large piece
			cut = false
			w.Header().Set("Content-Length", fmt.Sprint(info.Size()))
			data, _ := os.ReadFile(filepath.Join(folder, r.URL.Path))
			w.Write(data[:1<<20])
			panic(http.ErrAbortHandler)
		}
		files.ServeHTTP(w, r)
	}))
	defer server.Close()
	source, store := Source{server.URL, server.Client()}, pack.Store(t.TempDir())
	raw, m, err := source.Latest("pad1", o.public)
	if err != nil {
		t.Fatal(err)
	}
	var done, total int64
	report, err := source.Fetch(store, raw, m, o.public, func(d, n int64) { done, total = d, n })
	if err != nil || report.Pieces != 5 || done != total || total == 0 {
		t.Fatal(report, done, total, err)
	}
	if len(ranges) != 1 || ranges[0] == "bytes=0-" {
		t.Error("the download did not go on where it broke:", ranges)
	}
	if _, err := store.Verify("pad1", o.public); err != nil {
		t.Error(err)
	}
	if left, _ := filepath.Glob(filepath.Join(string(store), "blobs/*.part")); len(left) != 0 {
		t.Error(left)
	}
	// The next version shares four pieces: only the new one travels.
	have, err := store.Held("pad1", o.public)
	if err != nil {
		t.Fatal(err)
	}
	folder, total = o.release(t, "two", 200), 0
	files = http.FileServer(http.Dir(folder))
	raw, m, err = source.Latest("pad1", o.public)
	if err != nil {
		t.Fatal(err)
	}
	if newer, err := Newer(m, have); !newer || err != nil {
		t.Fatal(newer, err)
	}
	if _, err := source.Fetch(store, raw, m, o.public, func(_, n int64) { total = n }); err != nil || total != int64(len("kernel two")*200000) {
		t.Error(total, err)
	}
}

func TestAServerThatLies(t *testing.T) {
	o, other := keys(t), keys(t)
	folder := o.release(t, "one", 100)
	server := httptest.NewServer(http.FileServer(http.Dir(folder)))
	defer server.Close()
	source, store := Source{server.URL, server.Client()}, pack.Store(t.TempDir())
	raw, m, err := source.Latest("pad1", o.public)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := source.Latest("pad1", other.public); err == nil {
		t.Error("another owner's signature passed")
	}
	if _, _, err := source.Latest("pad2", o.public); err == nil {
		t.Error("another tablet's package passed")
	}
	// A piece of the right length with other contents: refused, and the package that was there stays.
	for _, p := range must(m.Pieces()) {
		if p.Bytes == 3 {
			os.WriteFile(filepath.Join(folder, p.SHA256), []byte("xyz"), 0o644)
		}
	}
	if _, err := source.Fetch(store, raw, m, o.public, func(int64, int64) {}); err == nil {
		t.Error("a changed piece passed")
	}
	if have, err := store.Held("pad1", o.public); have != nil || err != nil {
		t.Error("a package with a changed piece was taken:", have, err)
	}
	os.Remove(filepath.Join(folder, "package.json"))
	if _, _, err := source.Latest("pad1", o.public); err != ErrNone {
		t.Error(err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestNewer(t *testing.T) {
	at := func(n int64) pack.Manifest {
		m := pack.Manifest{"version": json.Number("1")}
		if n > 0 {
			m.Stamp(n)
		}
		return m
	}
	for _, c := range []struct {
		now, have pack.Manifest
		newer, ok bool
	}{
		{at(5), nil, true, true}, {at(5), at(4), true, true}, {at(5), at(5), false, true},
		{at(5), at(6), false, false}, {at(0), at(6), false, false}, {at(5), at(0), true, true},
	} {
		if newer, err := Newer(c.now, c.have); newer != c.newer || (err == nil) != c.ok {
			t.Error(c, newer, err)
		}
	}
}

func TestNoUnsafeRedirect(t *testing.T) {
	c := GitHub("a/b")
	if c.URL != "https://github.com/a/b/releases/latest/download" {
		t.Error(c.URL)
	}
	to, _ := http.NewRequest(http.MethodGet, "http://example.invalid/", nil)
	if c.Client.CheckRedirect(to, nil) == nil {
		t.Error("a redirect to http was followed")
	}
}
