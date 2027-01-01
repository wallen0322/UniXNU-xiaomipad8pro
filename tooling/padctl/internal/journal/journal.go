// SPDX-License-Identifier: GPL-2.0-or-later

// Package journal writes down what an installation has done to a tablet, each step before it is taken, so that a later run knows what may have
// happened when one was cut off. An installation has a folder of its own, which also gets what is copied from the tablet; none is ever reused.
package journal

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"padctl/internal/fastboot"
)

// Step is how far an installation is. What a step does to the tablet may have happened as soon as it is written down.
type Step string

const (
	Prepared  Step = "prepared"  // the tablet has not been changed
	Writing   Step = "writing"   // the installer is being written to the other slot's boot partition
	Written   Step = "written"   // fastboot has confirmed that
	Switching Step = "switching" // the other slot is being made the active one
	Switched  Step = "switched"  // its marks show it
	Undoing   Step = "undoing"   // the slot of Android and macOS is being made the active one again
	Undone    Step = "undone"    // its marks show it
	Returned  Step = "returned"  // an Android has been seen running afterwards
	Running   Step = "running"   // the installer has answered from this tablet, and the next start goes to the slot of Android and macOS
	Saved     Step = "saved"     // what is copied from the tablet is on the computer, and was read back there
	Handed    Step = "handed"    // the installer has its files: the rest happens on the tablet
)

// Route is how the installer got to run.
type Route string

const (
	Slot   Route = "other-slot" // from the other slot's boot partition
	Memory Route = "memory"     // from memory, through the bootloader's fastboot
	Found  Route = "found"      // it ran already
)

const (
	file = "install.json"
	sums = "SHA256SUMS"
)

type event struct {
	Step Step      `json:"step"`
	At   time.Time `json:"at"`
}

// Record is one installation on one tablet.
type Record struct {
	Tablet  string            `json:"tablet"` // tablet.Key
	Route   Route             `json:"route"`
	Image   string            `json:"installer_sha256"`
	Systems map[string]string `json:"systems,omitempty"` // slot: the Android whose firmware is in it
	Before  *fastboot.State   `json:"before,omitempty"`  // what the tablet said before anything was done to it
	Notes   []string          `json:"notes,omitempty"`
	Steps   []event           `json:"steps"`
	folder  string
}

// New starts R in a new folder under PARENT.
func New(parent string, r Record) (*Record, error) {
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, err
	}
	name := filepath.Join(parent, time.Now().Format("2006-01-02-150405"))
	r.folder = name
	for n := 2; ; n++ {
		err := os.Mkdir(r.folder, 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || n > 99 {
			return nil, err
		}
		r.folder = fmt.Sprintf("%s-%d", name, n)
	}
	r.Steps = nil
	return &r, r.Mark(Prepared)
}

// Mark writes down that the installation is at STEP. It returns once the disk has it.
func (r *Record) Mark(step Step) error {
	r.Steps = append(r.Steps, event{step, time.Now()})
	raw, err := json.MarshalIndent(r, "", "  ")
	if err == nil {
		err = Replace(filepath.Join(r.folder, file), append(raw, '\n'))
	}
	if err != nil {
		return fmt.Errorf("安装记录写不了，没有继续：%w", err)
	}
	return nil
}

// Step is the last one written down.
func (r *Record) Step() Step { return r.Steps[len(r.Steps)-1].Step }

// Had is whether STEP was reached at any time.
func (r *Record) Had(step Step) bool {
	for _, e := range r.Steps {
		if e.Step == step {
			return true
		}
	}
	return false
}

// Open is whether the other slot may still be the active one because of this installation.
func (r *Record) Open() bool {
	switch r.Step() {
	case Switching, Switched, Undoing:
		return true
	}
	return false
}

// Folder is where the record is.
func (r *Record) Folder() string { return r.folder }

// Keep writes DATA to a new file of the record's folder.
func (r *Record) Keep(name string, data []byte) error {
	path := filepath.Join(r.folder, name)
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s 已经有了，不覆盖", path)
	}
	return Replace(path, data)
}

// Seal reads the files NAMES of the folder back, compares them with the sums they should have, and lists them in SHA256SUMS.
func (r *Record) Seal(names map[string]string) error {
	var list []string
	for name, want := range names {
		f, err := os.Open(filepath.Join(r.folder, name))
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return err
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != want {
			return fmt.Errorf("备份的 %s 读回来不一样", name)
		}
		list = append(list, want+"  "+name+"\n")
	}
	sort.Slice(list, func(i, j int) bool { return list[i][66:] < list[j][66:] })
	return r.Keep(sums, []byte(strings.Join(list, "")))
}

// Last is the newest installation on TABLET under PARENT, or on any tablet when that is "", nil when there is none. A record that cannot be read is an error: what it says may
// be what matters.
func Last(parent, tablet string) (*Record, error) {
	paths, err := filepath.Glob(filepath.Join(parent, "*", file))
	if err != nil {
		return nil, err
	}
	var last *Record
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		r := &Record{folder: filepath.Dir(path)}
		if err := json.Unmarshal(raw, r); err != nil || len(r.Steps) == 0 || r.Tablet == "" {
			return nil, fmt.Errorf("安装记录 %s 读不懂。别删它：删了就没法知道槽位换没换过。确定那次安装停在换槽上时，"+
				"在平板的 FASTBOOT 里依次运行 fastboot set_active a 和 fastboot reboot", path)
		}
		if (tablet == "" || r.Tablet == tablet) && (last == nil || r.Steps[0].At.After(last.Steps[0].At)) {
			last = r
		}
	}
	return last, nil
}

// Replace puts DATA at PATH whole or not at all, also when the power fails.
func Replace(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // gone after the rename
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	folder, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(folder.Sync(), folder.Close())
}
