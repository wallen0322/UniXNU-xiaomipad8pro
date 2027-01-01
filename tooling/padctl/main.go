// SPDX-License-Identifier: GPL-2.0-or-later

// Command padctl installs, updates and looks after native macOS on one owner's tablet, from that owner's Mac.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"padctl/internal/config"
	"padctl/internal/fastboot"
	"padctl/internal/link"
	"padctl/internal/pack"
	"padctl/internal/tablet"
)

const usage = `padctl：你自己的平板 macOS 安装和更新工具

做安装包
  padctl build                        把自己的界面、驱动和程序做成安装包

装系统
  padctl status                       看平板现在是什么状态（只读）
  padctl install                      启动安装器，备份原系统的启动部分，传安装文件
  padctl push                         安装器已经在运行时，重新备份和传文件
  padctl fastboot                     让平板进 fastbootd，只装了 macOS 也可以
  padctl back                         离开 fastboot，正常启动；安装停在半路时把槽位换回来

更新
  padctl update tablet                平板在安装器里、插着线：换成这台 Mac 上的新版，数据保留
  padctl update check                 看你的仓库有没有新版本
  padctl update get                   下载新版本并校验，不安装

排查（平板在安装器里、插着线）
  padctl log                          看安装器正在做什么，把它的日志存到这台 Mac
  padctl run 'COMMAND'                在安装器里执行一条命令

发布（维护用）
  padctl key new                      生成更新签名密钥，只做一次
  padctl package sign MANIFEST.json   给更新清单签名，放进本机仓库
  padctl package verify [FILE.tar]    校验更新包：不给文件就查本机仓库里的
  padctl package export FILE.tar      导出成一个文件，放 U 盘用
  padctl package release FOLDER       导出成一个文件夹，只给这台平板用，别公开

选项
  --config FILE    用别的配置文件（默认 tooling/padctl/padctl.toml）
  --serial S       连了多台设备时选一台
  --port PATH      指定安装器的串口
  --yes            不再询问，直接开始
`

type options struct {
	serial, port string
	yes          bool
}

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
	var o options
	flags.StringVar(&o.serial, "serial", "", "")
	flags.StringVar(&o.port, "port", "", "")
	flags.BoolVar(&o.yes, "yes", false, "")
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
	if len(words) > 1 && (command == "key" || command == "package" || command == "update") {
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
	case "build":
		if err := wants(0, 0); err != nil {
			return err
		}
		return build(c)
	case "status", "install", "push", "fastboot", "back":
		if err := wants(0, 0); err != nil {
			return err
		}
		return map[string]func(*config.Config, options) error{"status": status, "install": install, "push": push, "fastboot": enter, "back": back}[command](c, o)
	case "update tablet":
		if err := wants(0, 0); err != nil {
			return err
		}
		return updateTablet(c, o)
	case "log":
		if err := wants(0, 0); err != nil {
			return err
		}
		return showLog(c, o)
	case "run":
		if err := wants(1, 1); err != nil {
			return err
		}
		return ask(o, file)
	case "update check", "update get":
		if err := wants(0, 0); err != nil {
			return err
		}
		return update(c, store, command == "update get")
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
	case "package export", "package release":
		if err := wants(1, 1); err != nil {
			return err
		}
		public, err := pack.PublicKey(c.Update.PublicKey())
		if err != nil {
			return err
		}
		if command == "package release" {
			return show(store.WriteFolder(c.Tablet.Unit, file, public))
		}
		return show(store.WriteTar(c.Tablet.Unit, file, public))
	}
	return fmt.Errorf("没有 %s 这个命令，运行 padctl 看用法", command)
}

func status(c *config.Config, o options) error {
	t, err := find(c, o)
	if err != nil {
		if len(link.Ports()) == 1 {
			fmt.Println("平板在：安装器\n更新 macOS：padctl update tablet。传文件：padctl push。进 fastbootd：padctl fastboot")
			return nil
		}
		return err
	}
	fmt.Println("平板在：" + t.Mode.String())
	if t.Mode != tablet.Android {
		var why error
		if t.Mode == tablet.Fastbootd {
			_, why = recorded(c, t)
		}
		_, all, err := inspect(c, t)
		if err != nil {
			return err
		}
		if err := unfinished(c, t); err != nil {
			return err
		}
		if !fastboot.ReadyFromMemory(all) {
			return errNotReady
		}
		if t.Mode == tablet.Bootloader || why != nil || !fastboot.Ready(all) {
			if why != nil {
				fmt.Printf("不从 %s 槽启动：%v\n", config.Target, why)
			}
			fmt.Println("可以安装，安装器会从内存启动。这次只读取了状态，没有写入")
			return nil
		}
		fmt.Printf("可以安装，安装器会写进 %s。这次只读取了状态，没有写入\n", tablet.Installer)
		return nil
	}
	if err := checkAndroid(t, c.Tablet.Product); err != nil {
		return err
	}
	slot, seen, err := look(c, t)
	if err != nil {
		return err
	}
	if err := returned(c, t); err != nil {
		return err
	}
	fmt.Printf("系统：%s\n槽位：%s\n", seen[slot].System, slot)
	if slot != config.Home {
		return fmt.Errorf("%s。这次已记下当前版本", fastboot.Move(config.Home))
	}
	if _, why := seen.basis(config.Home); why != nil {
		fmt.Printf("不能从 %s 槽启动安装器：%v\n可以运行 padctl install，它会从内存启动安装器，不写平板\n", config.Target, why)
		return nil
	}
	fmt.Println("可以运行 padctl install，它会先重启进 fastbootd，再检查两个槽位")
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
	m.Stamp(time.Now().Unix())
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
