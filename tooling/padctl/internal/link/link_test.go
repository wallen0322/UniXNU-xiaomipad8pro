// SPDX-License-Identifier: GPL-2.0-or-later

package link

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"padctl/internal/image"
)

type pipes struct {
	io.Reader
	io.WriteCloser
}

// installer runs the tablet's own server script. Its PATH is the tablet's; sha256sum is elsewhere on a Mac.
func installer(t *testing.T, change ...string) io.ReadWriteCloser {
	t.Helper()
	script, err := os.ReadFile("../../../installer/server")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.NewReplacer(change...).Replace(strings.Replace(string(script), "export PATH=", "export PATH=/sbin:", 1))
	cmd := exec.Command("/bin/sh", "-c", text)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
	return pipes{out, in}
}

func TestRun(t *testing.T) {
	l := New(installer(t))
	for _, c := range []struct{ command, data, want, fails string }{
		{"echo one; echo two", "", "one\ntwo", ""},
		{"printf 'no newline'", "", "no newline", ""},
		{"echo READY; head -n 1", "data\n", "data", ""},
		{"echo why >&2; echo so; exit 3", "", "", "3"},
		{"echo 'END I1-1 0'", "", "END I1-1 0", ""},
		{"echo " + quote("it's $HOME"), "", "it's $HOME", ""},
	} {
		var data []byte
		if c.data != "" {
			data = []byte(c.data)
		}
		got, err := l.Run(c.command, data, 10*time.Second)
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) || !strings.Contains(err.Error(), "so") {
				t.Errorf("%s: %q %v", c.command, got, err)
			}
		} else if err != nil || got != c.want {
			t.Errorf("%s: %q %v", c.command, got, err)
		}
	}
	if _, err := l.Run("echo a\necho b", nil, time.Second); err == nil {
		t.Error("two lines are two commands")
	}
	if _, err := l.Run("sleep 2", nil, 200*time.Millisecond); err != ErrSlow {
		t.Error("a slow answer:", err)
	}
}

// What only looks leaves no mark by which the installer takes the screen from the user; what works leaves it.
func TestWatch(t *testing.T) {
	run := t.TempDir()
	os.WriteFile(filepath.Join(run, "uptime"), []byte("12.34 56.78\n"), 0o644)
	l := New(installer(t, "/proc/uptime", filepath.Join(run, "uptime"), "/run/installer-", run+"/installer-"))
	marked := func() bool { _, err := os.Stat(filepath.Join(run, "installer-host")); return err == nil }
	if err := l.Watch(); err != nil {
		t.Fatal(err)
	}
	if got, err := l.Run("echo seen", nil, 10*time.Second); err != nil || got != "seen" || marked() {
		t.Fatalf("looking: %q %v, marked %v", got, err, marked())
	}
	if err := l.Work(); err != nil || !marked() {
		t.Fatalf("working: %v, marked %v", err, marked())
	}
}

// A program that stopped in the middle of an upload leaves the server waiting for data: the next one must get through.
func TestAfterAnAbandonedUpload(t *testing.T) {
	port := installer(t)
	io.WriteString(port, "I7-1 head -n 1 | cat >/dev/null\nhalf a li")
	time.Sleep(200 * time.Millisecond)
	if got, err := New(port).Run("echo here", nil, 10*time.Second); err != nil || got != "here" {
		t.Fatal(got, err)
	}
}

func TestGone(t *testing.T) {
	r, w := io.Pipe()
	w.Close()
	if _, err := New(pipes{r, discard{}}).Run("echo", nil, time.Second); err != ErrGone {
		t.Fatal(err)
	}
}

// A tablet that restarts can take its port away between two answers: the next write then finds out before any read does.
func TestGoneAtAWrite(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	if _, err := New(pipes{r, refusing{}}).Run("echo", nil, time.Second); !errors.Is(err, ErrGone) {
		t.Fatal(err)
	}
}

type refusing struct{}

func (refusing) Write([]byte) (int, error) { return 0, syscall.ENXIO }
func (refusing) Close() error              { return nil }

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
func (discard) Close() error                { return nil }

func bundle(t *testing.T) (*image.Image, string) {
	t.Helper()
	folder := t.TempDir()
	list := ""
	for name, data := range map[string]string{"installer.img": strings.Repeat("image", 1<<20), "cache/kernel.tar.zst": "kernel", "cache/it's.json": "{}"} {
		path := filepath.Join(folder, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		list += sum(data) + "  " + strings.TrimPrefix(name, "cache/") + "\n"
	}
	os.WriteFile(filepath.Join(folder, image.SumsName), []byte(list), 0o644)
	os.WriteFile(filepath.Join(folder, "cache", image.SumsName), []byte(list), 0o644)
	os.MkdirAll(filepath.Join(folder, "cache/uefi"), 0o755)
	os.WriteFile(filepath.Join(folder, "cache/uefi", sum("module")), []byte("module"), 0o644)
	return &image.Image{Path: filepath.Join(folder, "installer.img"), Size: 5 << 20, SHA256: sum(strings.Repeat("image", 1<<20))}, folder
}

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func TestPush(t *testing.T) {
	img, folder := bundle(t)
	files, err := Bundle(img)
	if err != nil || len(files) != 5 {
		t.Fatal(files, err)
	}
	run := filepath.Join(t.TempDir(), "ru n")
	os.Mkdir(run, 0o755)
	l := New(installer(t))
	var last, moves int64
	progress := func(done, total int64) {
		if done < last || done > total {
			t.Error("progress went from", last, "to", done, "of", total)
		}
		last, moves = done, moves+1
	}
	if err := l.Push(files, run, progress); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		got, err := Sum(filepath.Join(run, "piano/cache", f.Name))
		if err != nil || got != f.SHA256 {
			t.Error(f.Name, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(run, "piano/cache/CACHE-READY")); err != nil {
		t.Error(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(run, "piano/host-cache-done")); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the screen was not told that the files are there")
		}
	}
	// Again: nothing is sent, and what was damaged meanwhile is.
	os.WriteFile(filepath.Join(run, "piano/cache/kernel.tar.zst"), []byte("damage"), 0o644)
	first := moves
	last, moves = 0, 0
	if err := l.Push(files, run, progress); err != nil || moves >= first {
		t.Fatal(moves, first, err)
	}
	if got, _ := Sum(filepath.Join(run, "piano/cache/kernel.tar.zst")); got != sum("kernel") {
		t.Error("the damaged file stayed")
	}
	// A file that changed on the Mac after it was checked does not stay on the tablet.
	os.WriteFile(filepath.Join(folder, "cache/kernel.tar.zst"), []byte("other!"), 0o644)
	os.Remove(filepath.Join(run, "piano/cache/kernel.tar.zst"))
	last = 0
	if err := l.Push(files, run, progress); err == nil || !strings.Contains(err.Error(), "不对") {
		t.Error(err)
	}
	if left, _ := filepath.Glob(filepath.Join(run, "piano/cache/kernel*")); len(left) != 0 {
		t.Error(left)
	}
}

func TestPull(t *testing.T) {
	folder := t.TempDir()
	from := filepath.Join(folder, "it's boot")
	data := strings.Repeat("0123456789abcdef", 150000) + "end" // two pieces, the second one short
	os.WriteFile(from, []byte(data), 0o644)
	l := New(installer(t))
	got, err := l.Pull(from, filepath.Join(folder, "copy"))
	if err != nil || got != sum(data) {
		t.Fatal(got, err)
	}
	if copied, _ := os.ReadFile(filepath.Join(folder, "copy")); string(copied) != data {
		t.Error("the copy differs")
	}
	if _, err := l.Pull(from, filepath.Join(folder, "copy")); err == nil {
		t.Error("a backup was written over")
	}
	if _, err := l.Pull(filepath.Join(folder, "none"), filepath.Join(folder, "x")); err == nil {
		t.Error("an absent file was copied")
	}
}

func TestBundleRefuses(t *testing.T) {
	for name, change := range map[string]func(folder string) error{
		"a damaged file": func(f string) error {
			return os.WriteFile(filepath.Join(f, "cache/kernel.tar.zst"), []byte("x"), 0o644)
		},
		"a file no list names": func(f string) error { return os.WriteFile(filepath.Join(f, "cache/extra"), nil, 0o644) },
		"a module under another name": func(f string) error {
			return os.WriteFile(filepath.Join(f, "cache/uefi", sum("x")), []byte("y"), 0o644)
		},
		"lists that disagree": func(f string) error {
			return os.WriteFile(filepath.Join(f, "cache/CACHE-SHA256SUMS"), fmt.Appendf(nil, "%s  kernel.tar.zst\n", sum("x")), 0o644)
		},
	} {
		img, folder := bundle(t)
		if err := change(folder); err != nil {
			t.Fatal(err)
		}
		if _, err := Bundle(img); err == nil {
			t.Error(name, "passed")
		}
	}
	img, folder := bundle(t)
	os.RemoveAll(filepath.Join(folder, "cache"))
	if files, err := Bundle(img); err != nil || len(files) != 1 {
		t.Error("without cache/ the tablet fetches the files itself:", files, err)
	}
}
