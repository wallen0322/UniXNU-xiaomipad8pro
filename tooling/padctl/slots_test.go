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
		{"an update from b to a", []seen{{"b", five, 41}, {"a", six, 42}}, ""},
		{"and used since", []seen{{"b", five, 41}, {"a", six, 42}, {"a", six, 60}}, ""},
		{"starts between them that were not seen", []seen{{"b", five, 41}, {"a", six, 55}}, ""},
		{"data erased since", []seen{{"b", five, 41}, {"a", six, 42}, {"a", six, 3}}, ""},
		{"no counts", []seen{{"b", five, 0}, {"a", six, 0}}, ""},
		{"an older system in a before", []seen{{"a", "OS3.0.9.0.WPYCNXM", 30}, {"b", five, 41}, {"a", six, 42}}, ""},
		{"nothing", nil, "a 槽"},
		{"never seen in b", []seen{{"a", six, 42}}, "没有 b 槽"},
		{"another system in a since, which b was written for", []seen{{"b", five, 41}, {"a", six, 42}, {"a", "OS4.0.5.0.XPYCNXM", 50}}, "没有 b 槽"},
		{"the same without counts", []seen{{"b", five, 0}, {"a", six, 0}, {"a", "OS3.0.9.0.WPYCNXM", 0}}, "没有 b 槽"},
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
	// What an older padctl wrote has no counts, and counts all the same.
	var old map[string]sights
	if err := json.Unmarshal([]byte(`{"k":{"a":"`+six+`","b":"`+five+`"}}`), &old); err != nil {
		t.Fatal(err)
	}
	s := old["k"]
	s.see("a", six, 60)
	if systems, err := s.basis("a"); err != nil || systems["b"] != five {
		t.Error(systems, err)
	}
	if s.see("a", "OS4.0.7.0.XPYCNXM", 61); len(s) != 1 {
		t.Error("the record of b outlived an update")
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
