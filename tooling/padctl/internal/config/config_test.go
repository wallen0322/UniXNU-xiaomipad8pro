// SPDX-License-Identifier: GPL-2.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShippedFile(t *testing.T) {
	c, err := Load("../../padctl.toml")
	if err != nil {
		t.Fatal(err)
	}
	if c.Tablet.Product != "piano" || c.Tablet.Slot != "a" || !filepath.IsAbs(c.Update.Key) || !strings.HasSuffix(c.Update.PublicKey(), "/signing-key.pub") {
		t.Fatal(c)
	}
}

func TestMistakesAreNamed(t *testing.T) {
	good := "[tablet]\nproduct='piano'\nslot='a'\nunit='pad1'\n[install]\nbundle='b'\nbackup='c'\n[build]\nreleased='r'\npayload='p'\n[update]\nkey='k.pem'\nstore='/s'\n"
	for _, c := range []struct{ from, to, says string }{
		{"", "", ""},
		{"slot=", "slott=", "tablet.slott"},
		{"slot='a'", "slot='b'", "只能是 a"},
		{"slot='a'", "slot='c'", "只能是 a"},
		{"slot='a'", "slot='A'", "只能是 a"},
		{"slot='a'\n", "", "只能是 a"},
		{"unit='pad1'", "unit='../x'", "tablet.unit"},
		{"product='piano'", "", "tablet.product"},
		{"store='/s'", "", "缺 install、build 或 update"},
		{"bundle='b'", "", "缺 install、build 或 update"},
		{"payload='p'", "", "缺 install、build 或 update"},
		{"bundle='b'", "bundle='r'", "不能是同一个文件夹"},
		{"store='/s'", "store='/s'\n[release]\nrepo='https://github.com/a/b'", "release.repo"},
		{"[update]", "[update", "读不了"},
	} {
		path := filepath.Join(t.TempDir(), "padctl.toml")
		if err := os.WriteFile(path, []byte(strings.Replace(good, c.from, c.to, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if c.says == "" {
			if err != nil || got.Update.Key != filepath.Join(filepath.Dir(path), "k.pem") || got.Update.Store != "/s" {
				t.Error(got, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%q: %v", c.to, err)
		}
	}
}

// The installer on the tablet has its slot written into it. Both sides must mean the same one.
func TestSlotOfTheInstaller(t *testing.T) {
	board, err := os.ReadFile("../../../installer/board.py")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(board), "\nSLOT = '"+Home+"'") {
		t.Errorf("tooling/installer/board.py has another SLOT than %q", Home)
	}
}
