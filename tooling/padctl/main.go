// SPDX-License-Identifier: GPL-2.0-or-later

// Command padctl installs, updates and looks after native macOS on one owner's tablet, from that owner's Mac.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"padctl/internal/config"
	"padctl/internal/fastboot"
	"padctl/internal/pack"
)

const usage = `padctl：你自己的平板 macOS 安装和更新工具

  padctl status [--serial S]          看 fastboot 里的平板能不能全新安装（只读）
  padctl key new                      生成更新签名密钥，只做一次
  padctl package sign MANIFEST.json   给更新清单签名，放进仓库
  padctl package verify [FILE.tar]    校验更新包：不给文件就查仓库里的
  padctl package export FILE.tar      把仓库里的更新包导出成一个文件

  --config FILE    用别的配置文件（默认 tooling/padctl/padctl.toml）
`

// errNotReady is a tablet that answered, but cannot be installed on as it is.
var errNotReady = errors.New("现在还不能安装")

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "padctl:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("padctl", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(flags.Output(), usage) }
	path := flags.String("config", "", "")
	serial := flags.String("serial", "", "")
	var words []string
	for { // options may stand before, between and after the words
		if err := flags.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if flags.NArg() == 0 {
			break
		}
		words, args = append(words, flags.Arg(0)), flags.Args()[1:]
	}
	if len(words) == 0 {
		fmt.Print(usage)
		return nil
	}
	if *path == "" {
		found, err := config.Find()
		if err != nil {
			return err
		}
		*path = found
	}
	c, err := config.Load(*path)
	if err != nil {
		return err
	}
	command := words[0]
	if len(words) > 1 && (command == "key" || command == "package") {
		command, words = command+" "+words[1], words[1:]
	}
	file, count := "", len(words)-1
	if count == 1 {
		file = words[1]
	}
	wants := func(least, most int) error {
		if count < least || count > most {
			return fmt.Errorf("%s 的参数个数不对，运行 padctl 看用法", command)
		}
		return nil
	}
	store := pack.Store(c.Update.Store)
	switch command {
	case "status":
		if err := wants(0, 0); err != nil {
			return err
		}
		return status(c, *serial)
	case "key new":
		if err := wants(0, 0); err != nil {
			return err
		}
		if err := pack.NewKey(c.Update.Key, c.Update.PublicKey()); err != nil {
			return err
		}
		fmt.Printf("私钥：%s（只留在这台 Mac，自己备份一份）\n公钥：%s\n", c.Update.Key, c.Update.PublicKey())
		return nil
	case "package sign":
		if err := wants(1, 1); err != nil {
			return err
		}
		return sign(c, store, file)
	case "package verify":
		if err := wants(0, 1); err != nil {
			return err
		}
		public, err := pack.PublicKey(c.Update.PublicKey())
		if err != nil {
			return err
		}
		if file != "" {
			return show(pack.VerifyFile(file, public))
		}
		return show(store.Verify(c.Tablet.Unit, public))
	case "package export":
		if err := wants(1, 1); err != nil {
			return err
		}
		public, err := pack.PublicKey(c.Update.PublicKey())
		if err != nil {
			return err
		}
		return show(store.WriteTar(c.Tablet.Unit, file, public))
	}
	return fmt.Errorf("没有 %s 这个命令，运行 padctl 看用法", command)
}

func status(c *config.Config, serial string) error {
	tablet, err := fastboot.Open("fastboot", serial)
	if err != nil {
		return err
	}
	all, err := fastboot.Inspect(tablet, c.Tablet.Product, c.Tablet.Slot)
	for _, f := range all {
		fmt.Printf("[%s] %s：%s\n", f.Level, f.What, f.Found)
	}
	if err != nil {
		return err
	}
	if !fastboot.Ready(all) {
		return errNotReady
	}
	fmt.Println("可以全新安装。这次只读取了状态，没有写入。")
	return nil
}

func sign(c *config.Config, store pack.Store, file string) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	m, err := pack.ReadManifest(raw)
	if err != nil {
		return err
	}
	if unit := m.Text("unit"); unit != c.Tablet.Unit {
		return fmt.Errorf("清单是给 %q 的，配置里的平板是 %s", unit, c.Tablet.Unit)
	}
	key, err := pack.PrivateKey(c.Update.Key)
	if err != nil {
		return err
	}
	return show(store.Offer(m, key))
}

func show(r *pack.Report, err error) error {
	if err != nil {
		return err
	}
	fmt.Printf("校验通过：%s，版本 %s，%d 个文件，%.1f MB\n",
		r.Manifest.Text("unit"), r.Manifest.Text("version"), r.Pieces, float64(r.Bytes)/1e6)
	return nil
}
