# padctl

你自己的安装和更新工具，在 Mac 上运行，用 Go 写。

| 命令 | 作用 | 写平板吗 |
| --- | --- | --- |
| `padctl build` | 把自己的界面、驱动和程序做成安装包 | 不写 |
| `padctl status` | 看平板现在的状态、能不能安装 | 不写 |
| `padctl install` | 启动安装器，备份，传安装文件 | 两个槽都能证明可以启动时，写空着的 `boot_b` 和启动槽位；否则从内存启动，不写 |
| `padctl push` | 安装器已经在运行时，重新备份和传文件 | 不写分区 |
| `padctl fastboot` | 让平板进 fastbootd，从安卓或从安装器 | 从安装器进时写 `misc` 里的启动请求 |
| `padctl back` | 离开 fastboot，正常启动 | 只在安装停在换槽半路时，把启动槽位换回 A |
| `padctl update tablet` | 插着线更新 macOS，保留数据。平板要先停在安装器里 | 写：新的安装器和更新文件，然后由新安装器更新系统 |
| `padctl log` | 看安装器正在做什么，把它的日志存到 `private/logs/` | 不写 |
| `padctl run '命令'` | 在安装器里执行一条命令，排查用 | 看是什么命令 |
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
- 开机菜单和开机画面也是自己的：在 Mac 上用 `tooling/firmware/build-fd.sh --bundled-sprites` 编译，再用 `tooling/firmware/release-uefi.py` 做成一个文件夹，交给 `payload/build --uefi`。不给的话用的还是上游的开机菜单，最后会列出哪些改动没进去。
- 安装器的内核、系统程序和字体不变。
- 反馈按钮不再把日志发给上游，更新只看你自己的仓库。

刷进平板的镜像和传过去的是同一个，安装完常驻在平板里的也是它。需要 `go`、`git`、`xz` 和 `python3`。

### 在 Windows 上打包

内核、驱动和程序只能在 Mac 上编译（`payload/build` 要用苹果的编译工具和 SDK）。编译好以后，`padctl build` 这一步在 Windows 上也能做，改界面或安装脚本时不用回到 Mac：

1. 装 Go、Git for Windows 和 Python 3.12，拉下这个仓库。
2. 从 Mac 把 `private/install` 和 `private/payload` 两个文件夹拷到仓库的 `private/` 里。驱动或内核改了，要重新拷 `payload`。
3. 在 `tooling\padctl` 里运行 `go build -o padctl.exe .`，再运行 `.\padctl.exe build`。

同一个提交在两边打出来的安装器，文件内容相同；界面程序会随 Go 的版本不同，所以整个镜像的校验值可能不一样。做好的包要整个文件夹一起用，`installer.img` 和 `cache` 不能各拿一边的。

`padctl install` 在 Windows 上能从官方 FASTBOOT 启动安装器。备份和传文件要把平板接回 Mac，运行 `padctl push`。

## 安装的过程

安装器有两条启动路线，`padctl install` 自己选：

- **从 B 槽启动**：在 fastbootd 里把安装器写进空着的 `boot_b`，再切到 B 槽。切槽会连 B 槽的 XBL、ABL（官方 FASTBOOT 就在里面）和 TZ 一起换上，B 槽的固件要是坏的，平板就进不了官方 FASTBOOT。所以只有下面的条件全部满足才走这条。
- **从内存启动**：用官方 FASTBOOT 的 `fastboot boot`，不写平板，不换槽。上一条的条件差一个，就自动改走这条。这台电脑读不到官方 FASTBOOT 时，会告诉你在 Windows 上运行哪一条命令。

切到 B 槽要满足的条件，平板没回答也算不满足，`--yes` 跳不过：

| 看什么 | 要是什么 | 从哪里知道 |
| --- | --- | --- |
| 机型、解锁、槽位数 | `piano`、已解锁、2 个 | 平板现在的回答 |
| 当前槽位 | A | 平板现在的回答 |
| A 和 B 的启动标记 | 都正常启动过，都没有标成不能启动 | 平板现在的回答 |
| 系统更新 | `none`，没有在合并或等重启 | 平板现在的回答 |
| 安卓 | 还装着。换回 A 槽会清掉 A 的启动标记，只有安卓会补 | 安卓数据分区大于 16 GiB |
| `boot_b` | 是真正的分区，大小和镜像相同 | 平板现在的回答 |
| B 槽里是哪一版固件 | 这台 Mac 见过平板从 B 槽启动，之后 A 槽没有再更新过 | `private/backup/slots.json` 里的版本记录 |
| 两版固件的防回滚号 | 相同 | 从小米官方完整包里读出来的，见 [slots.go](slots.go) 的 `rollback` |

装过系统更新的平板一般走内存路线：安卓更新完会把旧的槽标成不能启动，更新写到一半时也是这样标，从外面分不出来。

过程：

1. 核对 `private/bundle/`，检查平板，输入“安装”确认。
2. 走 B 槽时，先把平板的全部回答和槽位状态写进 `private/backup/<时间>/`，再写 `boot_b`；写之前、切槽之前各重新核对一遍，变了就停。每一步都先记进 `install.json` 再做。
3. 安装器启动后先确认下次启动回 A 槽：从 `boot_b` 启动时，它把 B 标成不能启动，由引导程序自己换回 A（`tooling/installer/boot_slot.py home`）。做不到就不让安装。
4. 电脑通过 USB 问安装器：是不是刚才那台平板、下次启动是不是 A、`boot_b` 读回来的校验值对不对。有一项不对就什么都不传。
5. 备份所有分区表和启动镜像，读回来校验，再传安装文件。每次备份都是新文件夹，不覆盖旧的。清空数据要在平板屏幕上确认。

原来的 `boot_b`：从内存启动时会备份。从 B 槽启动时备份不了，因为小米的 fastbootd 不让读分区（`Fetch is not allowed on user build`）；它是 B 槽旧安卓的启动镜像，小米同版本的官方完整包里有同样的一份。

停在半路时：

| 停在哪里 | 平板会怎样 | 怎么办 |
| --- | --- | --- |
| 写 `boot_b` 时断开或断电 | 还是从 A 槽进安卓 | 重来 |
| 切槽时断开 | 可能只换了一半 | 别重启，插好线运行 `padctl back`。这台电脑读不到平板时，接到另一台电脑运行 `fastboot set_active a`，再运行 `fastboot reboot` |
| 切槽成功，安装器没启动 | 引导程序试几次后退回 A 槽。卡住不动时长按电源键 | 停在 FASTBOOT 就运行 `padctl back` |
| 安装器启动了，标记 B 槽失败 | 安装器拒绝安装，屏幕上写原因 | 重启会再试一次。还是这样就进官方 FASTBOOT（电源 + 音量下），运行 `padctl back`，或像上面那样用另一台电脑 |

`padctl back` 只认这台 Mac 上这台平板的安装记录。没有记录、机型不对、标记看不清或有系统更新没完成时，它不换槽；当前是没启动过的 B 槽而又没有记录时，连重启也不做。只要见过安卓正常运行，旧的安装记录就算结束，不会再拿来换槽。

换回 A 槽后，先进安卓桌面停几分钟：换槽清掉了 A 的启动标记，没有它引导程序只启动 A 槽 7 次。

小米官方包里 3.0.3.0、3.0.9.0、4.0.5.0 和 4.0.6.0（国行）的防回滚号都是 1，可以互相接着启动。别的版本没有查过，不会切槽；从官方包里读过才能加进表里。这个工具只写 `boot_b`，不碰 XBL、ABL、TZ 和 devcfg，也不会锁回 Bootloader。

## 更新

两种更新走的是同一套：更新都由平板上的安装器来做，只换内核、驱动和程序，macOS 的系统盘和数据不动。

**在线更新。** macOS 里点“安装与更新”，或者在开机菜单的“选项 › 工具”里点“检查更新”。它从你的仓库的 Release 找比现在高的版本，所以要先发布。

**插线更新。** 不用网络，也不用先发布：

1. 让平板进安装器：macOS 里点“安装与更新”，或者开机菜单 › 选项 › 工具。插上线。
2. 在 Mac 上运行 `padctl update tablet`。

它先在 Mac 上备齐全部文件（安装包里没有的，是苹果的内核和 UEFI 模块，第一次约 40 MB，存在 `private/update/cable/`），再备份平板的分区表和启动镜像，把文件传过去，由平板上的 [cable_update.py](../installer/cable_update.py) 写进 EFI 分区。平板重启进新的安装器，由它自己装完。Mac 上一直显示进度；报错时日志自动存进 `private/backup/<时间>/`。

平板上的安装器是旧版（1.3.7）也能这样更新。中途断线、断电都不影响现在的 macOS：换启动项之前，旧的那份一直在。再运行一次会接着来。

开机菜单那一段没有 USB 连接，Mac 上看不到；卡在那里时看平板屏幕。

## 回到从前

开机时启动菜单停 3 秒，只装 macOS 时也一样。在里面点“选项 › 工具”，打开常驻的安装器，选“恢复成安卓”：原来的分区表和启动镜像会还原，数据会清空，不需要电脑，也不需要安卓还在。模拟平板上测过，真机上还没有。

## 进 fastboot

平板有两种 fastboot。官方 FASTBOOT（电源 + 音量下）能用 `fastboot boot` 从内存启动安装器，有的 Mac 读不出它的 USB。fastbootd 在安卓的 recovery 里，没有 `fastboot boot`，但能写分区和换槽位。

只装 macOS 也能进 fastbootd，因为安装不动 recovery，`boot_a` 里也留着安卓的内核：

1. 开机时的启动菜单里点“选项 › 工具”，打开常驻的安装器。按住“工具”一秒进的是备用的旧页面，那里也有 Fastboot。
2. 点屏幕下方的“fastboot”，或连上 Mac 运行 `padctl fastboot`。
3. 在 fastbootd 里运行 `padctl install`。只有 macOS 时会改从内存启动。还装着安卓时按 `private/backup/slots.json` 里的记录核对，和平板报出的系统版本对不上也改从内存启动。

常驻的安装器开着时，`padctl push` 不经过 fastboot 就能用。启动菜单也进不去时，只剩官方 FASTBOOT，需要一台读得出它的电脑。

## 还没有做

- 你的仓库里还没有发布，所以平板上“检查更新”现在什么都找不到。
- 1.3.7 在真机上装过一次，只装 macOS。插线更新和在线更新只在模拟平板上跑通过，真机上还没有。从安卓进 fastbootd 再回安卓在真机上试过，从安装器进还没有。
- 切槽和引导程序自己换回 A 槽，是照小米的引导程序和 fastbootd 的机器码写的，用模拟平板测过，真机上还没有。切槽要写好几个分区表和启动 LUN，不是一步完成的，断在中间只能靠 `padctl back` 补完。

## 维护

- 属于你的设置都在 [padctl.toml](padctl.toml)。写错的项会报错，不会被忽略。
- 更新包的格式见 [MANIFEST.md](../pipeline/MANIFEST.md)，和平板上的更新程序相同。测试会把两边的判断逐项对照，少数更严格的地方在测试里标明。签名时间记在 `signed` 里，比手里旧的包会被拒绝。
- 在线更新：`padctl update` 从 `padctl.toml` 的 `[release]` 里填的仓库取更新包。`padctl package release` 导出的包里有这台平板专属的启动文件和设备树，只能放私人的地方，不要传到公开的 Release。
- 编译：在这个目录运行 `go build -o padctl .`。依赖已放在 `vendor/`，不用联网。
- 测试：`bash tooling/padctl/tests/test-padctl.sh`。其中 [faults_test.go](faults_test.go) 让模拟平板在每一步出错，并核对发给它的每一条命令。设 `PIANO_UI_FONT` 为 NotoSansCJKsc-Regular.otf 的路径，界面的测试才会跑。
- 看界面：`go run ./screen --headless --font 字体`，从标准输入读安装器的消息，`{"shot":"x.png"}` 存成图片。
