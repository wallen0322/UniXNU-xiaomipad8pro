// SPDX-License-Identifier: GPL-2.0-or-later

//go:build !windows

package journal

import (
	"errors"
	"os"
	"path/filepath"
)

func commitFile(temp, path string) error {
	if err := os.Rename(temp, path); err != nil {
		return err
	}
	folder, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(folder.Sync(), folder.Close())
}
