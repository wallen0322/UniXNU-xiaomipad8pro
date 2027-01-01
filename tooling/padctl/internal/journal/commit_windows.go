// SPDX-License-Identifier: GPL-2.0-or-later

package journal

import (
	"os"
	"syscall"
	"unsafe"
)

var moveFileExW = syscall.NewLazyDLL("kernel32.dll").NewProc("MoveFileExW")

// Windows cannot sync a directory opened with os.Open. Request write-through
// on the same-directory rename after Replace has synced and closed the file.
func commitFile(temp, path string) error {
	const (
		replaceExisting = 0x1
		writeThrough    = 0x8
	)
	from, err := syscall.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	ok, _, err := moveFileExW.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), replaceExisting|writeThrough)
	if ok == 0 {
		return &os.LinkError{Op: "MoveFileExW", Old: temp, New: path, Err: err}
	}
	return nil
}
