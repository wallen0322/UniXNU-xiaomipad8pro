// SPDX-License-Identifier: GPL-2.0-or-later

package journal

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWindowsJournalReplace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "安装记录.json")
	for _, step := range []string{"prepared", "running"} {
		if err := Replace(path, []byte(step)); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != step {
			t.Fatalf("read back %q: %v", got, err)
		}
	}
	checkFailure := func(t *testing.T) {
		t.Helper()
		var moveErr *os.LinkError
		if err := Replace(path, []byte("saved")); !errors.As(err, &moveErr) {
			t.Fatalf("expected a rename failure, got %v", err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != "running" {
			t.Fatalf("lost the previous record: %q, %v", got, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
			t.Fatalf("unexpected files after failure: %v, %v", entries, err)
		}
	}
	t.Run("in use", func(t *testing.T) {
		name, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		// Allow readers, but withhold FILE_SHARE_DELETE so the name cannot be replaced.
		h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer syscall.CloseHandle(h)
		checkFailure(t)
	})
	t.Run("read only", func(t *testing.T) {
		if err := os.Chmod(path, 0o400); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(path, 0o600)
		checkFailure(t)
	})
}
