// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"archive/tar"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// example is a manifest like publish's, its pieces in a new store.
func example(t *testing.T) (Store, Manifest) {
	t.Helper()
	store := Store(t.TempDir())
	if err := os.Mkdir(filepath.Join(string(store), "blobs"), 0o755); err != nil {
		t.Fatal(err)
	}
	add := func(content string) map[string]any {
		sum := sha256.Sum256([]byte(content))
		p := Piece{hex.EncodeToString(sum[:]), int64(len(content))}
		if err := os.WriteFile(store.blob(p), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return map[string]any{"sha256": p.SHA256, "bytes": p.Bytes}
	}
	raw, err := json.Marshal(map[string]any{
		"schema": 1, "unit": "pad1", "version": "abcdef012-123456", "subject": "测试 <b>&", "later": map[string]any{"new": 1.5},
		"esp":     map[string]any{"first_lba": 7826432, "blocks": 524288},
		"default": "macos",
		"menu": []any{map[string]any{"id": "macos", "type": "xnu", "title": "macOS", "path": "kernel.macho", "initrd": "seed.img",
			"args": "-v piano-version=1"}},
		"system": map[string]any{"kernel.macho": add("kernel"), "kernel.macho.adt": add("adt"),
			"kernel.macho.trustcache": add("trust"), "seed.img": add("")},
		"files":    map[string]any{"EFI/UniXNU/firmware/a.bin": add("firmware")},
		"boot_a":   add("boot"),
		"userland": map[string]any{"archive": add("tar"), "apply": add("sh"), "stage": strings.Repeat("a", 64)},
		"maint": map[string]any{"args": "quiet piano.diag=maintenance",
			"files": map[string]any{"Image": add("image"), "initrd.gz": add("initrd"), "piano.dtb": add("dtb")}}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := ReadManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	return store, m
}

func keys(t *testing.T) (private, public string, key *ecdsa.PrivateKey) {
	t.Helper()
	private = filepath.Join(t.TempDir(), "new", "signing-key.pem")
	public = strings.TrimSuffix(private, ".pem") + ".pub"
	if err := NewKey(private, public); err != nil {
		t.Fatal(err)
	}
	key, err := PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return private, public, key
}

func refused(t *testing.T, err error, why string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), why) {
		t.Fatalf("refusal with %q expected, got %v", why, err)
	}
}

func TestKeyIsKept(t *testing.T) {
	private, public, key := keys(t)
	refused(t, NewKey(private, public+"2"), "不能覆盖")
	refused(t, NewKey(private+"2", public), "不能覆盖")
	if read, err := PublicKey(public); err != nil || !read.Equal(&key.PublicKey) {
		t.Fatal("the public half is of another key", err)
	}
	if info, _ := os.Stat(private); info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
	if err := os.Chmod(private, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := PrivateKey(private)
	refused(t, err, "chmod 600")
	_, err = PublicKey(private)
	refused(t, err, "公钥")
}

func TestStoreAndFile(t *testing.T) {
	store, m := example(t)
	_, _, key := keys(t)
	_, _, other := keys(t)
	made, err := store.Offer(m, key)
	if err != nil || made.Pieces != 11 {
		t.Fatal(made, err)
	}
	if _, err := store.Verify("pad1", &key.PublicKey); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Verify("pad1", &other.PublicKey); !errors.Is(err, ErrSignature) {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "update.tar")
	if _, err := store.WriteTar("pad1", file, &key.PublicKey); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyFile(file, &other.PublicKey); !errors.Is(err, ErrSignature) {
		t.Fatal(err)
	}
	// Another unit's package under this unit's name.
	if err := os.Rename(filepath.Join(string(store), "pad1"), filepath.Join(string(store), "pad2")); err != nil {
		t.Fatal(err)
	}
	_, err = store.Verify("pad2", &key.PublicKey)
	refused(t, err, "是给 pad1 的")
}

func TestChangedPieceIsNeverOffered(t *testing.T) {
	store, m := example(t)
	_, _, key := keys(t)
	if _, err := store.Offer(m, key); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(store.packageOf("pad1"))
	if err != nil {
		t.Fatal(err)
	}
	pieces, _ := m.Pieces()
	for _, p := range pieces {
		if p.Bytes == 4 { // "boot", the same size, other content
			if err := os.WriteFile(store.blob(p), []byte("b00t"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, err = store.Offer(m, key)
	refused(t, err, "和清单不一致")
	_, err = store.Verify("pad1", &key.PublicKey)
	refused(t, err, "和清单不一致")
	file := filepath.Join(t.TempDir(), "update.tar")
	_, err = store.WriteTar("pad1", file, &key.PublicKey)
	refused(t, err, "和清单不一致")
	if _, err := os.Stat(file); err == nil {
		t.Fatal("a file was left")
	}
	if after, _ := os.ReadFile(store.packageOf("pad1")); string(after) != string(before) {
		t.Fatal("the offered package changed")
	}
}

// A package file of which the tablet could read something else than what was checked.
func TestTarWithTwoMeanings(t *testing.T) {
	store, m := example(t)
	_, _, key := keys(t)
	if _, err := store.Offer(m, key); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(store.packageOf("pad1"))
	pieces, _ := m.Pieces()
	write := func(change func(add func(h tar.Header, data string))) string {
		path := filepath.Join(t.TempDir(), "x.tar")
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		w := tar.NewWriter(f)
		add := func(h tar.Header, data string) {
			h.Size, h.Mode = int64(len(data)), 0o644
			if err := w.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
		}
		add(tar.Header{Name: "package.json"}, string(raw))
		for _, p := range pieces[1:] {
			data, _ := os.ReadFile(store.blob(p))
			add(tar.Header{Name: "blobs/" + p.SHA256}, string(data))
		}
		change(add)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first, _ := os.ReadFile(store.blob(pieces[0]))
	name := "blobs/" + pieces[0].SHA256
	for _, c := range []struct {
		why    string
		change func(add func(tar.Header, string))
	}{
		{"", func(add func(tar.Header, string)) { add(tar.Header{Name: name}, string(first)) }},
		{"缺文件", func(func(tar.Header, string)) {}},
		{"重名", func(add func(tar.Header, string)) {
			add(tar.Header{Name: name}, string(first))
			add(tar.Header{Name: name}, "another")
		}},
		{"不是普通文件", func(add func(tar.Header, string)) {
			add(tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, "")
		}},
		{"没列的文件", func(add func(tar.Header, string)) {
			add(tar.Header{Name: name}, string(first))
			add(tar.Header{Name: "extra"}, "x")
		}},
		{"和清单不一致", func(add func(tar.Header, string)) { add(tar.Header{Name: name}, string(first)+"!") }},
	} {
		_, err := VerifyFile(write(c.change), &key.PublicKey)
		if c.why == "" {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		refused(t, err, c.why)
	}
}
