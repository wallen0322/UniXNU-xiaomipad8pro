# padctl

你自己的安装和更新工具，在 Mac 上运行，用 Go 写。

| 命令 | 作用 | 写平板吗 |
| --- | --- | --- |
| `padctl status` | 看平板现在的状态、能不能安装 | 不写 |
| `padctl install` | 启动安装器，备份，传安装文件 | 写空着的 `boot_b` 和启动槽位 |
| `padctl push` | 安装器已经在运行时，重新备份和传文件 | 不写分区 |
| `padctl back` | 从 fastboot 回安卓 | 需要时改启动槽位 |
| `padctl update check` / `get` | 看你的仓库有没有新版本 / 下载并校验 | 不写，也不安装 |
| `padctl key new` | 生成你的更新签名密钥，已有时拒绝覆盖 | 不写 |
| `padctl package sign` / `verify` / `export` / `release` | 签名、校验、导出更新包 | 不写 |

## 安装的过程

1. 安卓要在 A 槽，并且 B 槽的固件能在它之后启动。安卓在 B 槽时，先运行一次 `padctl status` 记下版本，再在平板的系统更新里装一次更新；没有更新时，重装当前版本的完整包。
2. `padctl install` 核对安装文件，在官方安装器里补上本仓库改过的文件，再让平板重启进 fastbootd。
3. 输入“安装”后，安装器写进 `boot_b` 并从那里启动。安卓所在的 A 槽不写。
4. 安装器一启动就把启动槽位改回 A（`tooling/installer/boot_slot.py home`），之后重启会回到安卓。它没启动起来时，引导程序试几次后退回 A 槽。
5. 分区表和 A 槽的启动镜像备份到 `private/backup/`，再传安装文件。清空数据要在平板屏幕上确认。

从另一个槽启动，也会启动那个槽的固件。固件的防回滚号比用过的低时，平板会再也开不了机。小米官方包里 3.0.3.0、3.0.9.0、4.0.5.0 和 4.0.6.0（国行）的号都是 1，可以互相接着启动。其他版本没有查过，和安卓不同版本时 `install` 会拒绝；查过后加进 [slots.go](slots.go) 的 `rollback`。

## 回到从前

开机时启动菜单停 3 秒，只装 macOS 时也一样。在里面进“工具”，打开常驻的安装器，选“恢复 Android”：原来的分区表和启动镜像会还原，数据会清空，不需要电脑，也不需要安卓还在。模拟平板上测过，真机上还没有。

## 还没有做

- 平板上的新安装界面。
- 平板上的更新程序改从你的仓库下载，以及更新后退回上一版。
- 安装过程还没有在真机上跑过。启动槽位的改动在虚拟机里用安装器自己的内核测过。

## 维护

- 属于你的设置都在 [padctl.toml](padctl.toml)。写错的项会报错，不会被忽略。
- 更新包的格式见 [MANIFEST.md](../pipeline/MANIFEST.md)，和平板上的更新程序相同。测试会把两边的判断逐项对照，少数更严格的地方在测试里标明。签名时间记在 `signed` 里，比手里旧的包会被拒绝。
- 在线更新：把 `padctl package release` 导出的文件传到 GitHub Release，在 `padctl.toml` 的 `[release]` 填仓库名。
- 编译：在这个目录运行 `go build -o padctl .`。依赖已放在 `vendor/`，不用联网。
- 测试：`bash tooling/padctl/tests/test-padctl.sh`。
