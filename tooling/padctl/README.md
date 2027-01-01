# padctl

你自己的安装和更新工具，在 Mac 上运行，用 Go 写。

| 命令 | 作用 | 写平板吗 |
| --- | --- | --- |
| `padctl build` | 把自己的界面、驱动和程序做成安装包 | 不写 |
| `padctl status` | 看平板现在的状态、能不能安装 | 不写 |
| `padctl install` | 启动安装器，备份，传安装文件 | 写空着的 `boot_b` 和启动槽位 |
| `padctl push` | 安装器已经在运行时，重新备份和传文件 | 不写分区 |
| `padctl fastboot` | 让平板进 fastbootd，从安卓或从安装器 | 从安装器进时写 `misc` 里的启动请求 |
| `padctl back` | 离开 fastboot，正常启动 | 需要时改启动槽位 |
| `padctl update check` / `get` | 看你的仓库有没有新版本 / 下载并校验 | 不写，也不安装 |
| `padctl key new` | 生成你的更新签名密钥，已有时拒绝覆盖 | 不写 |
| `padctl package sign` / `verify` / `export` / `release` | 签名、校验、导出更新包 | 不写 |

## 安装包里有什么

`padctl build` 从上游发布的安装器出发（`padctl.toml` 的 `[build] released`），换上这个仓库的内容，做成 `private/bundle/`：

- 平板上的界面换成 [screen/](screen)，用 Go 写，直接画在屏幕上。
- 安装程序的源文件全部换成仓库里的。它们仍是 Python：分区、备份、组装系统这些写盘的步骤在真机上用过，没有重写。
- 驱动和程序用 [payload/build](payload/build) 从这个仓库编译的，安装器只认这一份的校验值。
- macOS 的内核也可以用自己编译的：`tooling/kernel/daily-kernel.sh` 编好后，把 `--kernel-path` 给出的文件交给 `payload/build --kernel`。内核用的补丁和仓库里的对不上时会拒绝。
- 小米的文件不在安装包里。快充密钥、音响保护和指纹的文件，安装时从平板自己的安卓分区读出来。缺哪个就跳过哪个，不影响安装。
- 安装器的内核、系统程序和字体不变。
- 反馈按钮不再把日志发给上游，更新只看你自己的仓库。

刷进平板的镜像和传过去的是同一个，安装完常驻在平板里的也是它。需要 `go`、`xz` 和 `python3`。

## 安装的过程

1. 安卓要在 A 槽，并且 B 槽的固件能在它之后启动。安卓在 B 槽时，先运行一次 `padctl status` 记下版本，再在平板的系统更新里装一次更新；没有更新时，重装当前版本的完整包。
2. `padctl install` 核对 `private/bundle/`，再让平板重启进 fastbootd。
3. 输入“安装”后，安装器写进 `boot_b` 并从那里启动。安卓所在的 A 槽不写。
4. 安装器一启动就把启动槽位改回 A（`tooling/installer/boot_slot.py home`），之后重启会回到安卓。它没启动起来时，引导程序试几次后退回 A 槽。
5. 分区表和 A 槽的启动镜像备份到 `private/backup/`，再传安装文件。清空数据要在平板屏幕上确认。

从另一个槽启动，也会启动那个槽的固件。固件的防回滚号比用过的低时，平板会再也开不了机。小米官方包里 3.0.3.0、3.0.9.0、4.0.5.0 和 4.0.6.0（国行）的号都是 1，可以互相接着启动。其他版本没有查过，和安卓不同版本时 `install` 会拒绝；查过后加进 [slots.go](slots.go) 的 `rollback`。

## 回到从前

开机时启动菜单停 3 秒，只装 macOS 时也一样。在里面进“工具”，打开常驻的安装器，选“恢复 Android”：原来的分区表和启动镜像会还原，数据会清空，不需要电脑，也不需要安卓还在。模拟平板上测过，真机上还没有。

## 进 fastboot

平板有两种 fastboot。官方 FASTBOOT（电源 + 音量下）能用 `fastboot boot` 从内存启动安装器，有的 Mac 读不出它的 USB。fastbootd 在安卓的 recovery 里，没有 `fastboot boot`，但能写分区和换槽位，`padctl` 用的是它。

只装 macOS 也能进 fastbootd，因为安装不动 recovery，`boot_a` 里也留着安卓的内核：

1. 开机时的启动菜单里进“工具”，打开常驻的安装器。
2. 点屏幕下方的“fastboot”，或连上 Mac 运行 `padctl fastboot`。
3. 在 fastbootd 里运行 `padctl install`，会从 `boot_b` 重新启动安装器。没有安卓可问，所以按 `private/backup/slots.json` 里的记录核对两个槽位。

常驻的安装器开着时，`padctl push` 不经过 fastboot 就能用。启动菜单也进不去时，只剩官方 FASTBOOT，需要一台读得出它的电脑。

## 还没有做

- 你的仓库里还没有发布，所以平板上“检查新版本”现在什么都找不到。更新后退回上一版也还没有。
- 安装过程还没有在真机上跑过。从安卓进 fastbootd 再回安卓在真机上试过，从安装器进还没有。做好的安装包在虚拟机里用它自己的内核启动过：改回启动槽位、认出自己、用触摸走到联网这一步。

## 维护

- 属于你的设置都在 [padctl.toml](padctl.toml)。写错的项会报错，不会被忽略。
- 更新包的格式见 [MANIFEST.md](../pipeline/MANIFEST.md)，和平板上的更新程序相同。测试会把两边的判断逐项对照，少数更严格的地方在测试里标明。签名时间记在 `signed` 里，比手里旧的包会被拒绝。
- 在线更新：把 `padctl package release` 导出的文件传到 GitHub Release，在 `padctl.toml` 的 `[release]` 填仓库名。
- 编译：在这个目录运行 `go build -o padctl .`。依赖已放在 `vendor/`，不用联网。
- 测试：`bash tooling/padctl/tests/test-padctl.sh`。设 `PIANO_UI_FONT` 为 NotoSansCJKsc-Regular.otf 的路径，界面的测试才会跑。
- 看界面：`go run ./screen --headless --font 字体`，从标准输入读安装器的消息，`{"shot":"x.png"}` 存成图片。
