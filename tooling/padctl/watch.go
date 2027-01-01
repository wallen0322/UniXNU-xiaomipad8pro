// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"padctl/internal/config"
	"padctl/internal/journal"
	"padctl/internal/link"
)

// page is what the tablet's screen shows: the message of setup_server.py, as far as a computer needs it.
type page struct {
	Screen, Mode, Detail, Step string
	Percent                    int
	Stage                      text
	Note                       *string
}

// text is in the two languages of the tablet's screen, or plain.
type text string

func (t *text) UnmarshalJSON(raw []byte) error {
	var both struct{ ZH string }
	if json.Unmarshal(raw, &both) == nil {
		*t = text(both.ZH)
	}
	return nil
}

// UnmarshalJSON: detail is the text of an error, and of a step in two languages.
func (s *page) UnmarshalJSON(raw []byte) error {
	type plain page
	var both struct {
		Detail json.RawMessage
		*plain
	}
	both.plain = (*plain)(s)
	if err := json.Unmarshal(raw, &both); err != nil {
		return err
	}
	var words text
	if json.Unmarshal(both.Detail, &s.Detail) != nil && json.Unmarshal(both.Detail, &words) == nil {
		s.Detail = string(words)
	}
	return nil
}

var (
	errOld   = errors.New("平板上的安装器版本太旧，不能边装边看：先用 padctl update tablet 更新一次")
	errBlank = errors.New("安装器还没有画面")
)

// seen is what the screen of the installer shows now. It only looks.
func seen(l *link.Link) (page, error) {
	var s page
	if err := l.Watch(); err != nil {
		return s, errOld
	}
	return shown(l)
}

func shown(l *link.Link) (page, error) {
	var s page
	out, err := l.Run("cat "+live+"/screen.json 2>/dev/null || :", nil, 10*time.Second)
	if err != nil {
		return s, err
	}
	if out == "" {
		return s, errBlank
	}
	return s, json.Unmarshal([]byte(out), &s)
}

// words is a line for the screen S.
func (s page) words() string {
	switch s.Screen {
	case "progress":
		line := fmt.Sprintf("%d%%", s.Percent)
		if s.Stage != "" {
			line += " " + string(s.Stage)
		}
		if s.Detail != "" {
			line += "：" + s.Detail
		}
		return line
	case "welcome":
		return "平板停在安装器首页"
	case "wifi":
		return "平板停在连 Wi-Fi 那一页"
	case "error":
		zh, _, _ := strings.Cut(s.Detail, " / ")
		return "平板报错：" + zh
	case "done":
		return "平板上做完了"
	case "host_busy":
		return "安装器在等电脑"
	}
	return "平板停在安装器的“" + s.Screen + "”页"
}

// keepLog copies the installer's log, without names and numbers of the owner's, into FOLDER.
func keepLog(l *link.Link, folder string) (string, error) {
	name := filepath.Join(folder, "install-"+time.Now().Format("150405.000")+".log")
	_, err := l.Pull(live+"/install.log", name)
	return name, err
}

// accompany says what the new installer does until it has ended, one way or the other. L is the link to it, nil while the tablet is off the
// cable; the one returned is the caller's to close.
func accompany(l *link.Link, port string, record *journal.Record) (*link.Link, error) {
	said, heard, asked := "", time.Now(), false
	for ; ; time.Sleep(pause) {
		if l == nil {
			fresh, err := reach(port, silence)
			if err != nil {
				return nil, fmt.Errorf("平板重启后没等到安装器：%w\n看平板屏幕停在哪儿；长按电源键重启，还能照常进 macOS", err)
			}
			l, asked = fresh, false
		}
		var s page
		err := error(nil)
		if !asked {
			err = l.Watch()
			asked = err == nil
		}
		if err == nil {
			s, err = shown(l)
		}
		if err != nil {
			if time.Since(heard) > silence {
				return l, fmt.Errorf("%w\n看平板屏幕停在哪儿", err)
			}
			if errors.Is(err, link.ErrGone) { // the cable moved, or the tablet restarts only now
				l.Close()
				l = nil
			}
			continue
		}
		heard = time.Now()
		if line := s.words(); line != said {
			said = line
			fmt.Println(line)
		}
		if s.Screen == "progress" || s.Screen == "host_busy" {
			continue
		}
		name, err := keepLog(l, record.Folder())
		if err != nil {
			name = "没存下来：" + err.Error()
		}
		switch {
		case s.Screen != "done":
			return l, fmt.Errorf("更新没做完，停在平板屏幕上。日志：%s", name)
		case s.Note != nil && *s.Note != "":
			return l, fmt.Errorf("装好了，但启动标记没写成（%s）：照平板屏幕上的提示做。日志：%s", *s.Note, name)
		}
		fmt.Println("更新完成，平板会自己重启进 macOS，可以拔线了。日志：" + name)
		return l, nil
	}
}

// showLog says what the installer on the tablet does, and copies its log here.
func showLog(c *config.Config, o options) error {
	l, err := reach(o.port, 10*time.Second)
	if err != nil {
		return err
	}
	defer l.Close()
	s, err := seen(l)
	if err != nil {
		return err
	}
	fmt.Println(s.words())
	folder := filepath.Join(filepath.Dir(c.Install.Backup), "logs")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	name, err := keepLog(l, folder)
	if err != nil {
		return err
	}
	fmt.Println("日志：" + name)
	return nil
}

// ask runs COMMAND in the installer on the tablet and prints what it says.
func ask(o options, command string) error {
	l, err := reach(o.port, 10*time.Second)
	if err != nil {
		return err
	}
	defer l.Close()
	if err := l.Watch(); err != nil {
		return errOld
	}
	out, err := l.Run(command, nil, 5*time.Minute)
	if out != "" {
		fmt.Println(out)
	}
	return err
}
