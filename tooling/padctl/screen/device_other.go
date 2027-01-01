// SPDX-License-Identifier: GPL-2.0-or-later

//go:build !linux

package main

import "errors"

func openDevice() (func([]uint32), <-chan input, error) {
	return nil, nil, errors.New("this build only runs --headless")
}
