// SPDX-License-Identifier: GPL-2.0-or-later

package main

import "testing"

func TestGoes(t *testing.T) {
	rollback["newer"] = 2
	defer delete(rollback, "newer")
	for _, c := range []struct {
		other, system string
		want          bool
	}{
		{"OS4.0.5.0.XPYCNXM", "OS4.0.6.0.XPYCNXM", true},
		{"OS4.0.6.0.XPYCNXM", "OS4.0.5.0.XPYCNXM", true},
		{"not read", "not read", true}, // the same system
		{"not read", "OS4.0.6.0.XPYCNXM", false},
		{"OS4.0.5.0.XPYCNXM", "not read", false},
		{"not read", "nor this", false},
		{"", "OS4.0.6.0.XPYCNXM", false},
		{"OS4.0.5.0.XPYCNXM", "newer", false},
	} {
		if got := goes(c.other, c.system); got != c.want {
			t.Errorf("goes(%q, %q) = %v", c.other, c.system, got)
		}
	}
}
