// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/image/font/sfnt"
)

const samples = "../../installer/ui/samples.jsonl"

// face is the font the program ships with; set PIANO_UI_FONT to run these tests.
func face(t testing.TB) *faces {
	t.Helper()
	path := os.Getenv("PIANO_UI_FONT")
	if path == "" {
		t.Skip("PIANO_UI_FONT names no font")
	}
	f, err := openFaces(path)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// play gives FEED to a new screen: messages, and lines for the hand. It returns the exit code and the actions.
func play(t testing.TB, f *faces, feed ...any) (int, []object) {
	t.Helper()
	var in bytes.Buffer
	for _, line := range feed {
		if s, ok := line.(string); ok {
			in.WriteString(s + "\n")
			continue
		}
		data, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		in.Write(append(data, '\n'))
	}
	var got []object
	u := newUI(newCanvas(f), func(o object) {
		data, _ := json.Marshal(o)
		got = append(got, parse(data))
	})
	return rehearse(u, &in), got
}

func tap(what string) object   { return object{"tap": what} }
func type_(what string) object { return object{"key": what} }

func (o object) but(pairs ...any) object {
	n := object{}
	for k, v := range o {
		n[k] = v
	}
	for i := 0; i < len(pairs); i += 2 {
		n[pairs[i].(string)] = pairs[i+1]
	}
	return n
}

func sample(t testing.TB, screen string, want func(object) bool) object {
	t.Helper()
	data, err := os.ReadFile(samples)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		if m := parse(line); m.str("screen") == screen && (want == nil || want(m)) {
			return m
		}
	}
	t.Fatal("no sample of " + screen)
	return nil
}

func actions(all ...object) []object { return all }

func act(name string, pairs ...any) object { return object{"action": name}.but(pairs...) }

func TestScreens(t *testing.T) {
	f := face(t)
	first := sample(t, "welcome", func(m object) bool { return m.obj("installed") == nil })
	installed := sample(t, "welcome", func(m object) bool { return m.obj("installed") != nil && len(m.strs("modes")) == 4 })
	version := installed.str("version")
	here := object(installed.obj("installed"))
	boot := object{"systems": []any{"macos", "android"}, "default": "macos"}
	layouts := sample(t, "layouts", nil)
	wifi := sample(t, "wifi", nil).but("error", nil, "connecting", nil)
	confirm := sample(t, "confirm", nil)
	progress := sample(t, "progress", nil)
	failed := sample(t, "error", func(m object) bool { return m.str("feedback") == "ready" })
	done := sample(t, "done", nil)
	of := func(mode string) func(object) bool { return func(m object) bool { return m.str("mode") == mode } }
	sizes := func(pairs ...any) map[string]any { return object{}.but(pairs...) }

	for _, c := range []struct {
		name string
		feed []any
		want []object
	}{
		{"install", []any{first, tap("开始安装")}, actions(act("mode", "value", "install"))},
		{"language", []any{first, tap("English"), tap("Install"), first, tap("中文"), tap("开始安装")},
			actions(act("lang", "value", "en"), act("mode", "value", "install"), act("lang", "value", "zh"), act("mode", "value", "install"))},
		{"power", []any{first, tap("关机"), first, tap("重启")}, actions(act("poweroff"), act("reboot"))},
		{"one tap is one action", []any{first, tap("开始安装"), tap("请稍等…")}, actions(act("mode", "value", "install"))},
		{"update", []any{installed.but("version", "9.0.0"), tap("更新"), installed.but("version", "9.0.0"), tap("检查新版本")},
			actions(act("mode", "value", "update"), act("check_update"))},
		{"nothing newer", []any{installed.but("installed", here.but("version", version), "change", nil), tap("macOS 已装好"), tap("检查新版本")}, actions(act("check_update"))},
		{"other ways", []any{installed, tap("重装 macOS"), installed, tap("全新安装"), installed, tap("恢复原厂系统"), installed, tap("更换网络")},
			actions(act("mode", "value", "reinstall-macos"), act("mode", "value", "install"), act("mode", "value", "restore-android"), act("change_network"))},
		{"went no further", []any{installed.but("modes", []any{"install", "restore-android"}, "installed", here.but("finished", false)), tap("上次没有装完"), tap("继续")},
			actions(act("mode", "value", "install"))},
		{"system at the start", []any{installed.but("installed", here.but("boot", boot)), tap("开机进入"), object{"wait": 50}, tap("恢复原厂系统")},
			actions(act("mode", "value", "restore-android"))},
		{"low battery", []any{first.but("device", object(first.obj("device")).but("battery", 18, "charging", false)), tap("18%，请接充电器"), tap("先回 HyperOS 充电")},
			actions(act("reboot_android"))},
		{"both systems", []any{layouts.but("selected", "android-macos"), tap("+HyperOS"), tap("80 GB"), tap("继续")},
			actions(act("layout", "id", "android-macos", "region", "zh_CN", "sizes", sizes("android", 80., "shared", 4.)))},
		{"macOS alone", []any{layouts, tap("只装 macOS"), tap("macOS 的语言和地区"), tap("English (US)"), tap("English (US)"), tap("日本語（日本）"), tap("继续")},
			actions(act("layout", "id", "macos", "region", "ja_JP", "sizes", sizes("shared", 4.)))},
		{"more systems", []any{layouts.but("selected", "android-macos"), tap("−HyperOS"), tap("更多分配"), tap("加上"), tap("−Windows"), tap("好了"), tap("继续")},
			actions(act("layout", "id", "android-windows-macos", "region", "zh_CN", "sizes", sizes("android", 48., "windows", 48., "shared", 4.)))},
		{"no less than the least", []any{layouts.but("selected", "android-macos"), object{"press": "−HyperOS"}, object{"wait": 3000}, object{"release": 1}, tap("16 GB"), tap("继续")},
			actions(act("layout", "id", "android-macos", "region", "zh_CN", "sizes", sizes("android", 16., "shared", 4.)))},
		{"no HyperOS", []any{layouts.but("selected", "macos", "options", layouts.list("options")[:1]), tap("空间怎么分？"), tap("返回")}, actions(act("back"))},
		{"account", []any{object{"screen": "account"}, type_("leo\tpw123\b4\n")}, actions(act("account", "user", "leo", "password", "pw124", "confirm", "pw124"))},
		{"account by touch", []any{object{"screen": "account"}, tap("a"), tap("b"), tap("删除"), tap("7"), object{"tap": []any{2100, 720}}, tap("大写"), tap("Q"), tap("符号"), tap("~"), tap("'"), tap("隐藏"), tap("•••"), tap("继续")},
			actions(act("account", "user", "a7", "password", "Q~'", "confirm", "Q~'"))},
		{"a name that cannot be", []any{object{"screen": "account"}, type_("Leo\tx"), tap("继续"), tap("用户名以小写字母开头"), type_("\n")}, nil},
		{"the name stays after a fault", []any{object{"screen": "account"}, type_("root\tx\n"), object{"screen": "account", "error": "reserved"}, tap("这个用户名是系统自己用的"), type_("\n")},
			actions(act("account", "user", "root", "password", "x", "confirm", "x"), act("account", "user", "root", "password", "x", "confirm", "x"))},
		{"network", []any{wifi, tap("刷新"), wifi, tap("Home-5G"), type_("secret1"), tap("连接"), tap("还差 1 位"), type_("2"), tap("要用代理？"), type_("1.2.3.4:80\n")},
			actions(act("wifi_scan"), act("wifi_connect", "ssid", "Home-5G", "psk", "secret12", "proxy", "1.2.3.4:80"))},
		{"open network", []any{wifi, tap("咖啡馆"), tap("这个网络不用密码。"), tap("连接"), wifi.but("connecting", "咖啡馆 Wi‑Fi"), tap("正在连接…")},
			actions(act("wifi_connect", "ssid", "咖啡馆 Wi‑Fi", "psk", "", "proxy", ""))},
		{"a wrong password is corrected", []any{wifi, tap("Home-5G"), type_("password\n"), wifi.but("connecting", "Home-5G"), wifi.but("error", "auth"), tap("密码不对"), type_("1\n")},
			actions(act("wifi_connect", "ssid", "Home-5G", "psk", "password", "proxy", ""), act("wifi_connect", "ssid", "Home-5G", "psk", "password1", "proxy", ""))},
		{"no networks", []any{wifi.but("networks", []any{}), tap("没有找到网络"), tap("连接")}, nil},
		{"hold to confirm", []any{confirm, tap("按住 2 秒安装"), object{"press": "按住 2 秒安装"}, object{"wait": 1500}, object{"release": 1}, object{"press": "按住 2 秒安装"}, object{"wait": 2100},
			tap("正在开始…")}, actions(act("confirm"))},
		{"what is erased and kept", []any{confirm, tap("HyperOS 里的应用和数据"), tap("HyperOS 系统本身"), tap("原厂启动文件和分区表"), tap("返回")}, actions(act("back"))},
		{"an update needs no hold", []any{sample(t, "confirm", of("update")), tap("macOS 里的全部数据"), tap("现在更新")}, actions(act("confirm"))},
		{"way back", []any{sample(t, "confirm", of("restore-android")), tap("macOS 和平板上的全部数据"), object{"press": "按住 2 秒恢复"}, object{"wait": 2100}}, actions(act("confirm"))},
		{"shared", []any{confirm.but("mode", "update", "shared_choice", object{"keep": true, "can_merge": true, "gib": 4.}), tap("共享空间 4 GB：保留")}, actions(act("toggle_shared"))},
		{"progress", []any{progress, tap("48%"), tap("还要约 12 分钟"), tap("macOS 组件"), tap("5.6 / 13.0 GB, 48 MB/s"), progress.but("fraction", .2, "percent", 20), tap("48%"),
			object{"wait": 61000}, tap("还要约 11 分钟"), tap("更换网络或代理"), tap("正在停止下载…")}, actions(act("change_network"))},
		{"done", []any{done, tap("10 秒后自动重启。"), tap("重启进入 macOS"), object{"wait": 30000}}, actions(act("reboot"))},
		{"done by itself", []any{done, object{"wait": 9000}, tap("1 秒后自动重启。"), object{"wait": 30000}}, actions(act("reboot"))},
		{"a step is left", []any{sample(t, "done", func(m object) bool { return m.str("note") == "slot-b" }), tap("fastboot --set-active=b"), object{"wait": 30000}, tap("重启到 fastboot")}, actions(act("reboot"))},
		{"error", []any{failed, tap("停在：组装"), tap("把日志发给开发者"), tap("查看日志"), tap("返回"), tap("重启到 HyperOS"), failed, tap("关机"), failed, tap("重试")},
			actions(act("feedback"), act("reboot_android"), act("poweroff"), act("back"))},
		{"stopped", []any{sample(t, "error", func(m object) bool { return m.yes("stopped") }), tap("点「继续」可以接着安装。"), tap("继续")}, actions(act("back"))},
		{"keys alone", []any{first, object{"keycode": "enter"}, installed.but("version", "9.0.0"), object{"keycode": "down"}, object{"keycode": "up"}, object{"keycode": "enter"},
			confirm, object{"key_down": "enter"}, object{"wait": 2100}, progress, object{"key_up": "enter"}, confirm, object{"keycode": "esc"}},
			actions(act("mode", "value", "install"), act("mode", "value", "update"), act("confirm"), act("back"))},
		{"buttons of the tablet", []any{first, object{"btn_ev": []any{116, 1}}, object{"btn_ev": []any{116, 0}}, confirm, object{"btn_ev": []any{116, 1}}, object{"wait": 1000}, object{"btn_ev": []any{116, 0}},
			object{"btn_ev": []any{116, 1}}, object{"wait": 2100}, object{"btn_ev": []any{116, 0}}}, actions(act("mode", "value", "install"), act("confirm"))},
		{"mouse", []any{first, object{"rel": []any{-9999, -9999}}, object{"rel": []any{520, 1924}}, object{"mouse_btn": 1}, object{"mouse_btn": 0}}, actions(act("mode", "value", "install"))},
		{"a finger that slips away", []any{first, object{"press": "开始安装"}, object{"move": []any{2000, 300}}, object{"release": 1}}, nil},
		{"a finger that stays for the next screen", []any{confirm, object{"press": "返回"}, first, object{"release": 1}}, nil},
		{"the computer is at work", []any{object{"screen": "host_busy"}, tap("拔下数据线"), object{"keycode": "enter"}}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := face(t)
			code, got := play(t, f, c.feed...)
			if code != 0 || !reflect.DeepEqual(got, c.want) {
				t.Errorf("code %d\ngot  %v\nwant %v", code, got, c.want)
			}
		})
	}
	if code, _ := play(t, f, object{"screen": "host_busy"}, tap("关机 ")); code != 3 {
		t.Error("a label that is not there was touched")
	}
	// The system at the start is another than the one chosen: its own button says so, not the list of systems above it.
	u := newUI(newCanvas(f), func(object) {})
	raw, _ := json.Marshal(installed.but("installed", here.but("boot", boot)))
	u.show(parse(raw))
	u.draw()
	var said []object
	u.send = func(o object) { said = append(said, o) }
	u.find("default:macos").act()
	u.find("default:android").act()
	if !reflect.DeepEqual(said, actions(act("default_system", "value", "android"))) {
		t.Error(said)
	}
}

// Every message there is, in both languages, and broken ones: nothing may crash, and no text may leave its place.
func TestMessages(t *testing.T) {
	f := face(t)
	data, err := os.ReadFile(samples)
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range []bool{false, true} {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			u := newUI(newCanvas(f), func(object) {})
			u.en = en
			u.show(parse([]byte(line)))
			for _, page := range []string{"", "sizes", "regions", "log"} {
				u.page = page
				u.draw()
				for _, w := range u.words {
					if w.at.w == 0 || w.at.h == 0 { // moved out of a list
						continue
					}
					if w.at.x < 0 || w.at.y < 0 || w.at.x+w.at.w > unitsW || w.at.y+w.at.h > unitsH || w.at.x < sideW && w.at.x+w.at.w > sideW-20 {
						t.Errorf("%q at %v\n%s", w.text, w.at, line)
					}
				}
			}
		}
	}
	broken := []any{"not json", "[1,2]", `{"screen":7}`, `{"screen":"bogus"}`,
		`{"screen":"layouts","selected":"x","options":[{"id":"x","parts":[5,["macos"],["a","b","c"],["macos",1,9]]},7]}`,
		`{"screen":"layouts","selected":"x","options":[{"id":"x","parts":[["a",-5,null],["macos",0,9]]}]}`, tap("继续"),
		`{"screen":"progress","percent":"x","steps":[{"id":null},5,{"state":"active","total_bytes":1e300,"done_bytes":1e301,"elapsed_s":-1}]}`, object{"wait": 2000},
		`{"screen":"progress","fraction":7,"percent":-3,"steps":[]}`, `{"screen":"done","reboot_in":"x"}`, `{"screen":"wifi","networks":[5,{"ssid":""},{"ssid":"x","signal":"y"}]}`}
	for _, s := range []string{"welcome", "layouts", "account", "wifi", "confirm", "progress", "done", "error"} {
		broken = append(broken, object{"screen": s}, object{"wait": 50})
	}
	if code, _ := play(t, f, broken...); code != 0 {
		t.Error(code)
	}
}

func TestWrap(t *testing.T) {
	f := face(t)
	s := style{26, 1.6, false, ink}
	for _, c := range []struct {
		text string
		want []string
	}{
		{"短", []string{"短"}},
		{"一二三四五六七八九十，十一", []string{"一二三四五六七八九", "十，十一"}},
		{"one two three four five six", []string{"one two three four", "five six"}},
		{"a\n\nb", []string{"a", "", "b"}},
	} {
		if got := f.wrap(c.text, 270, s); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %q", c.text, got)
		}
	}
	for _, l := range f.wrap(strings.Repeat("Supercalifragilistic", 5)+"，字", 200, s) {
		if f.width(l, s) > 200 {
			t.Errorf("%q is too wide", l)
		}
	}
}

func TestKeyboard(t *testing.T) {
	var got string
	k := keyboard{}
	send := func(in input) { got += in.kind + ":" + in.key + " " }
	for _, e := range [][2]int{{30, 1}, {30, 0}, {42, 1}, {30, 1}, {3, 1}, {42, 0}, {58, 1}, {30, 1}, {3, 1}, {28, 1}, {28, 2}, {28, 0}, {14, 1}, {15, 1}} {
		k.read(1, e[0], e[1], send)
	}
	if want := "text:a text:A text:@ text:A text:2 down:enter up:enter down:backspace down:tab "; got != want {
		t.Errorf("%s\n%s", got, want)
	}
}

// A text of the program's own that the bold face lacks a character of would change its weight in the middle.
func TestBoldHasOurTexts(t *testing.T) {
	face, err := sfnt.Parse(bold)
	if err != nil {
		t.Fatal(err)
	}
	sources, _ := filepath.Glob("*.go")
	for _, name := range sources {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			if text, ok := n.(*ast.BasicLit); ok && text.Kind != token.INT {
				for _, r := range text.Value {
					if index, err := face.GlyphIndex(nil, r); r > ' ' && (err != nil || index == 0) {
						t.Errorf("%s: no %q in %s", name, r, text.Value)
					}
				}
			}
			return true
		})
	}
}
