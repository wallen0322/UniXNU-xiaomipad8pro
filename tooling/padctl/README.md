# padctl

你自己的安装和更新工具，在 Mac 上运行，用 Go 写。目前是第一块：

| 命令 | 作用 | 写平板吗 |
| --- | --- | --- |
| `padctl status` | 看 fastboot 里的平板能不能全新安装 | 不写，只用 `getvar` |
| `padctl key new` | 生成你的更新签名密钥，已有时拒绝覆盖 | 不写 |
| `padctl package sign` | 核对清单和每个文件后签名，放进本机仓库 | 不写 |
| `padctl package verify` | 校验签名和每个文件 | 不写 |
| `padctl package export` | 把更新包导出成一个文件 | 不写 |

全新安装、更新和回退还没有做。

- 属于你的设置都在 [padctl.toml](padctl.toml)。写错的项会报错，不会被忽略。
- 更新包的格式见 [MANIFEST.md](../pipeline/MANIFEST.md)，和平板上的更新程序相同。测试会把两边的判断逐项对照，少数更严格的地方在测试里标明。
- 编译：在这个目录运行 `go build -o padctl .`。依赖已放在 `vendor/`，不用联网。
- 测试：`bash tooling/padctl/tests/test-padctl.sh`。
