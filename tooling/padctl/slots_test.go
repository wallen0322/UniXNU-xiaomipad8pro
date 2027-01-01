// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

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

func TestBasis(t *testing.T) {
	const five, six = "OS4.0.5.0.XPYCNXM", "OS4.0.6.0.XPYCNXM"
	type seen struct {
		slot, system string
		starts       int
	}
	for _, c := range []struct {
		name string
		seen []seen
		says string // why it is not known, "" when it is
	}{
		{"an update from b to a", []seen{{"b", five, 40}, {"b", five, 41}, {"a", six, 42}}, ""},
		{"and used since", []seen{{"b", five, 41}, {"a", six, 42}, {"a", six, 60}}, ""},
		{"nothing", nil, "a 槽"},
		{"never seen in b", []seen{{"a", six, 42}}, "b 槽"},
		{"a start between them was not seen", []seen{{"b", five, 41}, {"a", six, 43}}, "启动过别的"},
		{"another system in a since", []seen{{"b", five, 41}, {"a", six, 42}, {"a", "OS4.0.7.0.XPYCNXM", 50}}, "启动过别的"},
		{"data erased since", []seen{{"b", five, 41}, {"a", six, 42}, {"a", six, 3}}, "启动过别的"},
		{"back in b and away again, unseen", []seen{{"b", five, 41}, {"a", six, 42}, {"b", five, 50}, {"a", six, 55}}, "启动过别的"},
		{"back in b and away again", []seen{{"b", five, 41}, {"a", six, 42}, {"b", five, 50}, {"a", six, 51}}, ""},
		{"no counts", []seen{{"b", five, 0}, {"a", six, 0}}, "启动次数"},
		{"a system nobody has read", []seen{{"b", five, 41}, {"a", "OS5.0.0.0.XPYCNXM", 42}}, "官方包"},
	} {
		s := sights{}
		for _, x := range c.seen {
			s.see(x.slot, x.system, x.starts)
		}
		systems, err := s.basis("a")
		if c.says == "" && (err != nil || systems["b"] != five || systems["a"] != six) || c.says != "" && (err == nil || !strings.Contains(err.Error(), c.says)) {
			t.Errorf("%s: %v %v", c.name, systems, err)
		}
	}
	// What an older padctl wrote has no counts: it is read, and proves nothing.
	var old map[string]sights
	if err := json.Unmarshal([]byte(`{"k":{"a":"`+six+`","b":"`+five+`"}}`), &old); err != nil || old["k"]["b"].System != five {
		t.Fatal(old, err)
	}
	if _, err := old["k"].basis("a"); err == nil {
		t.Error("a record without counts was enough")
	}
}

func TestNames(t *testing.T) {
	const print = "Xiaomi/piano/piano:15/AQ3A.250226.002/OS4.0.6.0.XPYCN:user/release-keys" // OS4.0.6.0.XPYCNXM's recovery
	for system, want := range map[string]bool{"OS4.0.6.0.XPYCNXM": true, "OS4.0.5.0.XPYCNXM": false, "OS4.0.6.0.WPYCNXM": false, "": false} {
		if names(print, system) != want {
			t.Error(system)
		}
	}
	if names("", "OS4.0.6.0.XPYCNXM") || names("Xiaomi/piano", "OS4.0.6.0.XPYCNXM") {
		t.Error("no version is no match")
	}
}
