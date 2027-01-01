// SPDX-License-Identifier: GPL-2.0-or-later

package main

import (
	"errors"
	"fmt"

	"padctl/internal/config"
	"padctl/internal/online"
	"padctl/internal/pack"
)

// update looks for a newer package in the owner's releases, and with GET fetches it into the store. It installs nothing.
func update(c *config.Config, store pack.Store, get bool) error {
	if c.Release.Repo == "" {
		return errors.New("还没设置更新地址：在 padctl.toml 的 [release] 里填 repo")
	}
	public, err := pack.PublicKey(c.Update.PublicKey())
	if err != nil {
		return err
	}
	have, err := store.Held(c.Tablet.Unit, public)
	if err != nil {
		return err
	}
	source := online.GitHub(c.Release.Repo)
	raw, latest, err := source.Latest(c.Tablet.Unit, public)
	if errors.Is(err, online.ErrNone) {
		fmt.Println(err)
		return nil
	}
	if err != nil {
		return err
	}
	newer, err := online.Newer(latest, have)
	if err != nil {
		return err
	}
	if !newer {
		fmt.Printf("已经是最新：%s\n", latest.Text("version"))
		return nil
	}
	fmt.Printf("有新版本：%s %s\n", latest.Text("version"), latest.Text("subject"))
	if !get {
		fmt.Println("运行 padctl update get 下载")
		return nil
	}
	return show(source.Fetch(store, raw, latest, public, meter("下载")))
}
