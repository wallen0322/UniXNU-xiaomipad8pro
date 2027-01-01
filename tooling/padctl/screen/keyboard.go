// SPDX-License-Identifier: GPL-2.0-or-later

package main

// A keyboard that is plugged in, with the keys of the United States: Linux's key codes, and what they type with and without Shift.

var typed = map[int]string{
	2: "1!", 3: "2@", 4: "3#", 5: "4$", 6: "5%", 7: "6^", 8: "7&", 9: "8*", 10: "9(", 11: "0)", 12: "-_", 13: "=+",
	16: "qQ", 17: "wW", 18: "eE", 19: "rR", 20: "tT", 21: "yY", 22: "uU", 23: "iI", 24: "oO", 25: "pP", 26: "[{", 27: "]}",
	30: "aA", 31: "sS", 32: "dD", 33: "fF", 34: "gG", 35: "hH", 36: "jJ", 37: "kK", 38: "lL", 39: ";:", 40: "'\"", 41: "`~", 43: `\|`,
	44: "zZ", 45: "xX", 46: "cC", 47: "vV", 48: "bB", 49: "nN", 50: "mM", 51: ",<", 52: ".>", 53: "/?", 57: "  ",
	55: "**", 71: "77", 72: "88", 73: "99", 74: "--", 75: "44", 76: "55", 77: "66", 78: "++", 79: "11", 80: "22", 81: "33", 82: "00", 83: "..", 98: "//",
}

var keyNames = map[int]string{1: "esc", 14: "backspace", 15: "tab", 28: "enter", 96: "enter", 103: "up", 105: "left", 106: "right", 108: "down",
	114: "down", 115: "up"}

type keyboard struct{ left, right, caps bool }

func (k *keyboard) read(kind, code, value int, send func(input)) {
	if kind != 1 {
		return
	}
	down := value > 0
	switch code {
	case 42:
		k.left = down
	case 54:
		k.right = down
	case 58:
		if value == 1 {
			k.caps = !k.caps
		}
	}
	shift := k.left || k.right
	if name := keyNames[code]; name != "" {
		switch {
		case name == "tab" && shift:
			name = "up"
		case name == "enter" && value == 2:
			return // it is still held
		}
		if down {
			send(input{kind: "down", key: name})
		} else {
			send(input{kind: "up", key: name})
		}
		return
	}
	if text := typed[code]; text != "" && down {
		if text[0] >= 'a' && text[0] <= 'z' && k.caps {
			shift = !shift
		}
		if shift {
			send(input{kind: "text", key: text[1:]})
		} else {
			send(input{kind: "text", key: text[:1]})
		}
	}
}
