// SPDX-License-Identifier: GPL-2.0-or-later

package journal

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"padctl/internal/fastboot"
)

func TestRecord(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "backup")
	if r, err := Last(parent, "one"); r != nil || err != nil {
		t.Fatal(r, err)
	}
	before := &fastboot.State{Product: "piano", Slots: map[string]fastboot.Slot{"b": {Started: fastboot.Yes, Barred: fastboot.No}}}
	var made []*Record
	for _, tablet := range []string{"one", "one", "two"} { // within one second: each has its own folder
		r, err := New(parent, Record{Tablet: tablet, Route: Slot, Image: "sum", Before: before})
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, r)
	}
	if made[0].Folder() == made[1].Folder() {
		t.Fatal("a folder was used twice")
	}
	for _, c := range []struct {
		step Step
		open bool
	}{{Writing, false}, {Written, false}, {Switching, true}, {Switched, true}, {Undoing, true}, {Undone, false}, {Running, false}, {Saved, false}, {Handed, false}} {
		if err := made[1].Mark(c.step); err != nil {
			t.Fatal(err)
		}
		r, err := Last(parent, "one")
		if err != nil || r.Folder() != made[1].Folder() || r.Step() != c.step || r.Open() != c.open || !r.Had(Prepared) {
			t.Fatalf("%s: %+v %v", c.step, r, err)
		}
		if r.Before.Slots["b"].Started != fastboot.Yes || r.Image != "sum" {
			t.Fatalf("%+v", r.Before)
		}
	}
	if r, _ := Last(parent, "two"); r.Had(Writing) {
		t.Error("another tablet's installation")
	}
	if r, err := Last(parent, "three"); r != nil || err != nil {
		t.Error(r, err)
	}
	// What an interrupted write leaves beside it does not count, and a record that is damaged is not passed over.
	os.WriteFile(filepath.Join(made[1].Folder(), ".install.json-1"), []byte("{"), 0o600)
	if r, err := Last(parent, "one"); err != nil || r.Step() != Handed {
		t.Error(r, err)
	}
	os.WriteFile(filepath.Join(made[2].Folder(), file), []byte("{"), 0o600)
	if _, err := Last(parent, "one"); err == nil {
		t.Error("a damaged record was passed over")
	}
}

func TestFiles(t *testing.T) {
	r, err := New(t.TempDir(), Record{Tablet: "one"})
	if err != nil {
		t.Fatal(err)
	}
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	for _, name := range []string{"b", "a"} {
		if err := r.Keep(name, []byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Keep("a", []byte("other")); err == nil {
		t.Error("written over")
	}
	if err := r.Seal(map[string]string{"a": sum("a"), "b": sum("other")}); err == nil || !strings.Contains(err.Error(), "b") {
		t.Error("a copy that differs:", err)
	}
	if err := r.Seal(map[string]string{"a": sum("a"), "b": sum("b")}); err != nil {
		t.Fatal(err)
	}
	if list, _ := os.ReadFile(filepath.Join(r.Folder(), sums)); string(list) != sum("a")+"  a\n"+sum("b")+"  b\n" {
		t.Errorf("%s", list)
	}
}
