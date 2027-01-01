// SPDX-License-Identifier: GPL-2.0-or-later

// Package link talks to the installer on the tablet over its USB serial port: framed shell commands, and files pushed with them.
// The other end is tooling/installer/server.
package link

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const product = "Piano RAM installer" // the name its USB gadget has (tooling/installer/maintenance/usb-diag)

// Link is an open port. It is not for two goroutines at a time.
type Link struct {
	port    io.ReadWriteCloser
	lines   chan string
	session uint32
	count   int
	watch   bool
}

var callout = regexp.MustCompile(`"IOCalloutDevice" = "([^"]+)"`)

// Ports are the serial ports of installers on USB. Ports of other devices are left alone: nothing is sent to them.
func Ports() []string {
	if runtime.GOOS != "darwin" {
		found, _ := filepath.Glob("/dev/serial/by-id/*" + strings.ReplaceAll(product, " ", "_") + "*")
		return found
	}
	out, err := exec.Command("/usr/sbin/ioreg", "-r", "-l", "-w0", "-n", product).Output()
	if err != nil {
		return nil
	}
	var found []string
	for _, m := range callout.FindAllStringSubmatch(string(out), -1) {
		found = append(found, m[1])
	}
	return found
}

// Wait waits for the one installer to appear and opens it.
func Wait(limit time.Duration) (*Link, error) {
	for end := time.Now().Add(limit); ; time.Sleep(time.Second) {
		switch ports := Ports(); {
		case len(ports) == 1:
			return Open(ports[0])
		case len(ports) > 1:
			return nil, errors.New("连了不止一台在安装的平板，只留一台")
		case time.Now().After(end):
			return nil, fmt.Errorf("%v 内没等到平板上的安装器", limit)
		}
	}
}

// OpenWithin opens the port at PATH, which may take up to LIMIT to appear: the installer makes it when it has started.
func OpenWithin(path string, limit time.Duration) (*Link, error) {
	for end := time.Now().Add(limit); ; time.Sleep(time.Second) {
		l, err := Open(path)
		if err == nil || time.Now().After(end) {
			return l, err
		}
	}
}

// Open opens the serial port at PATH as a raw line.
func Open(path string) (*Link, error) {
	// Without O_NONBLOCK the open would wait for a carrier, which this port never has.
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("打不开 %s：%w", path, err)
	}
	if err := syscall.SetNonblock(fd, false); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	port := os.NewFile(uintptr(fd), path)
	option := "-F"
	if runtime.GOOS == "darwin" {
		option = "-f"
	}
	if out, err := exec.Command("stty", option, path, "raw", "-echo", "115200").CombinedOutput(); err != nil {
		port.Close()
		return nil, fmt.Errorf("设置 %s 失败：%w：%s", path, err, strings.TrimSpace(string(out)))
	}
	return New(port), nil
}

// New is a link over an open port.
func New(port io.ReadWriteCloser) *Link {
	l := &Link{port: port, lines: make(chan string, 64), session: rand.Uint32()}
	go func() {
		defer close(l.lines)
		for r := bufio.NewReader(port); ; {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			l.lines <- strings.TrimRight(line, "\r\n")
		}
	}()
	return l
}

func (l *Link) Close() error { return l.port.Close() }

// Watch has the commands from now on only look: the installer does not take them for a computer at work and keeps its screen to the user.
// An installer from before this project's 0.0.1 does not answer them: ErrSlow.
func (l *Link) Watch() error { return l.as(true, 5*time.Second) }

// Work has the commands do something again. One link serves for both: a closed one still reads, and would take the answers of the next.
func (l *Link) Work() error { return l.as(false, 20*time.Second) }

func (l *Link) as(watch bool, limit time.Duration) error {
	l.watch, l.count = watch, 0
	_, err := l.Run(":", nil, limit)
	return err
}

// Ended waits for the other end to leave the cable, and says whether it has.
func (l *Link) Ended(limit time.Duration) bool {
	for end := time.Now().Add(limit); ; {
		if _, err := l.read(end); err != nil {
			return errors.Is(err, ErrGone)
		}
	}
}

func (l *Link) token() string {
	kind := "I"
	if l.watch {
		kind = "W"
	}
	return fmt.Sprintf("%s%d-%d", kind, l.session, l.count)
}

var (
	ErrSlow = errors.New("平板没有及时回答")
	ErrGone = errors.New("和平板的连接断了")
)

func (l *Link) write(data []byte, end time.Time) error {
	done := make(chan error, 1)
	go func() { _, err := l.port.Write(data); done <- err }()
	select {
	case err := <-done:
		if err != nil { // a port whose tablet restarts is still open here, and refuses every write from then on
			return fmt.Errorf("%w（%v）", ErrGone, err)
		}
		return nil
	case <-time.After(time.Until(end)):
		return ErrSlow
	}
}

func (l *Link) read(end time.Time) (string, error) {
	select {
	case line, ok := <-l.lines:
		if !ok {
			return "", ErrGone
		}
		return line, nil
	case <-time.After(time.Until(end)):
		return "", ErrSlow
	}
}

// settle waits until the other end takes this link's commands. One that stopped in the middle of an upload left a reader waiting for the
// rest of a line: the newline ends that, but the reader takes what follows with it. Its END says so, and the empty command goes again.
func (l *Link) settle(end time.Time) error {
	token := l.token()
	probe := []byte("\n" + token + " :\n")
	if err := l.write(probe, end); err != nil {
		return err
	}
	for {
		line, err := l.read(end)
		if err != nil {
			return err
		}
		if line == "END "+token+" 0" {
			return nil
		}
		if strings.HasPrefix(line, "END I") || strings.HasPrefix(line, "END W") {
			if err := l.write(probe, end); err != nil {
				return err
			}
		}
	}
}

// Run runs a shell command on the tablet and returns what it printed. With DATA, the command prints READY and then reads DATA.
func (l *Link) Run(command string, data []byte, limit time.Duration) (string, error) {
	end := time.Now().Add(limit)
	if strings.Contains(command, "\n") {
		return "", errors.New("命令里有换行")
	}
	if l.count == 0 {
		if err := l.settle(end); err != nil {
			return "", err
		}
	}
	l.count++
	token := l.token()
	if err := l.write([]byte(token+" "+command+"\n"), end); err != nil {
		return "", err
	}
	var out []string
	for begun := false; ; {
		line, err := l.read(end)
		if err != nil {
			return "", err
		}
		switch {
		case line == "BEGIN "+token:
			begun = true
		case !begun:
		case data != nil && line == "READY":
			if err := l.write(data, end); err != nil {
				return "", err
			}
			data = nil
		case strings.HasPrefix(line, "END "+token+" "):
			text := strings.TrimSpace(strings.Join(out, "\n"))
			if code, err := strconv.Atoi(line[len("END "+token+" "):]); err != nil || code != 0 {
				return "", fmt.Errorf("平板上的命令失败（%s）：%s", line[strings.LastIndexByte(line, ' ')+1:], text)
			}
			return text, nil
		default:
			out = append(out, line)
		}
	}
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func encode(chunk []byte) []byte {
	line := make([]byte, base64.StdEncoding.EncodedLen(len(chunk))+1)
	base64.StdEncoding.Encode(line, chunk)
	line[len(line)-1] = '\n'
	return line
}
