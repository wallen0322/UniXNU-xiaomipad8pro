# 用侧键指纹验证 sudo 和管理员操作

**实验功能，默认关闭，尚未完成平板实测。** 请在本分支的完整测试镜像上试用。先完成[传感器安装、录入与正反验证](drivers/fingerprint.md)，确认密码可用。可以保留 Apple 锁屏，无需启用 PianoUnlock、设置 PIN 或保存密码。

每次需要验证时，系统通知显示发起方。先核对操作，再选「使用指纹」并轻触侧键。默认按钮为「使用密码」。插件每次调用传感器都会重新扫描，锁屏解锁的结果不能批准命令或安装。已有 sudo 时间戳或系统授权仍按系统规则生效。

| 可选入口 | 触发条件 |
|---|---|
| 本地 sudo | 当前账户在本机图形会话的前台交互终端直接运行普通命令或 `sudo -v`。SSH、后台、非交互、管道输入和未识别的参数组合不提供指纹选项。原有 sudoers 规则仍生效。 |
| 系统设置 | 由 Apple 系统设置本身发起 `system.preferences`。 |
| 安装器 | 由 Apple 安装器本身发起 `system.install.software`。 |

后两项只面向当前本机管理员。由其他进程代办、使用细分权限或明确要求密码的请求沿用系统路径。Apple 的[授权插件接口](https://developer.apple.com/documentation/security/extending-authorization-services-with-plug-ins)负责传递验证结果，系统复核管理员组。涉及受保护的权限、隐私与安全性开关、钥匙串、Apple 账户和购买时，仍需按原提示验证。没有注册为 Apple Touch ID，也没有 Apple 安全隔区的保障。

## 启用前

在 Mac 上按[构建说明](drivers/fingerprint.md)生成一套匹配的内核、用户空间和信任缓存。带上同一版本的部署脚本。在平板的本机终端进入可信的源码目录。管理员脚本需要 Python 3。工具遇到未知系统策略、受管设备或不安全的文件权限时会停止。请保留原设置，不要放宽目录权限或关闭系统保护。

**先保留一扇已取得管理员权限的独立终端，并备好可回退的系统。** 预检无法保证 sudo 或系统进程一定能加载插件。模块缺失或系统拒绝加载时，可能连密码流程也无法启动。仅在测试期间保持该终端打开，验证成功后关闭。

## 按需选择

在平板上逐行执行，只启用需要的入口。任何一步报错就停止。

### sudo

```sh
sudo /usr/local/bin/piano-fp-cli sudo-on
sudo /bin/bash -p tooling/fingerprint/sudo-local.sh check
sudo /bin/bash -p tooling/fingerprint/sudo-local.sh enable
sudo -k
sudo -v
```

部署工具只在 Apple 的 [sudo 配置](https://github.com/apple-oss-distributions/sudo/blob/main/pam.d/sudo)包含本地入口、且原配置可识别时管理 `/private/etc/pam.d/sudo_local` 中的项目条目。重复最后两行，分别验证密码、已录入指纹与未录入手指。选密码、按 Ctrl-C、识别失败或服务离线时，已加载的 PAM 模块交还原认证流程。

### 系统设置和安装器

```sh
sudo /usr/local/bin/piano-fp-cli admin-on
sudo python3 -I tooling/fingerprint/admin/policy.py check
sudo python3 -I tooling/fingerprint/admin/policy.py enable system.preferences
sudo python3 -I tooling/fingerprint/admin/policy.py enable system.install.software
```

最后两行可单独选用。工具先检查原厂规则、备份到 `/private/var/db/piano-admin`，再逐项写入和回读。只接受与出厂策略匹配的规则，保留原管理员认证分支。不会改写全局 `authenticate`、`system.privilege.admin` 或登录规则。若系统禁止修改或策略已被其他软件改动，请保留原策略。

指纹分支使用 1 秒的非共享凭据有效期，避免 [authd 的零超时预授权处理](https://github.com/apple-oss-distributions/Security/blob/main/OSX/authd/engine.m)直接跳过验证。原密码分支沿用系统有效期。`check` 显示 `legacy-enabled` 或 `legacy-partial` 时，先对对应权限执行下方的 `disable`，确认恢复为 `original` 后再启用。脚本只恢复与备份标记和旧版规则完全匹配的配置。

在系统设置和可信的安装器中分别试验指纹、密码和取消。取消应终止请求。再试一次显示通知时锁屏，确认旧请求不能凭解锁动作完成。未出现指纹选项时先看请求是否由助手进程代办或使用了其他权限。不要为扩大适用范围而修改全局授权规则。

两类管理操作共用连续五次不匹配的临时限制，锁屏单独计数。验证成功后清零。触发限制时改用密码，确认账户后重新运行对应的 `sudo-on` 或 `admin-on`。计数只保留在服务进程内。

若传感器没有列出任何指纹，而本机仍有录入记录，服务会拒绝匹配、录入和启用，但保留记录与开关。传感器重新列出指纹后自动恢复。确认指纹已丢失时，用 `sudo /usr/local/bin/piano-fp-cli delete-all` 清除记录，再重新录入和启用。

## 关闭与升级

更新、降级、替换或移除认证模块前，先撤下已启用的系统策略，然后关闭服务开关。仅执行已经启用的部分。关闭不会删除指纹或重置锁屏。

```sh
sudo /bin/bash -p tooling/fingerprint/sudo-local.sh disable
sudo /usr/local/bin/piano-fp-cli sudo-off
sudo python3 -I tooling/fingerprint/admin/policy.py disable system.preferences
sudo python3 -I tooling/fingerprint/admin/policy.py disable system.install.software
sudo /usr/local/bin/piano-fp-cli admin-off
```

若 sudo 无法启动，请在预留的 root 终端中去掉前缀 `sudo` 执行恢复命令。确认原密码验证正常后再更新。部署脚本遇到策略漂移会保留备份并停止。不要删除备份、活动标记或插件文件来强制更新。旧版安装器可能没有这些检查。

系统更新若带来更高版本的规则，macOS 会用新的原厂规则替换本项目的条目，指纹入口随之失效，`check` 显示 `partial`。对该权限执行一次 `disable`，脚本保留新的原厂规则，只移除自己的附属规则和活动标记。之后再 `enable` 会重新备份新规则，旧备份改名保留。若当前规则既不是本项目写入的，也不是原厂规则，脚本仍会停止。

如果写入期间断电，确认没有其他编辑进程后可重试 `disable`。如果有人移动过管理标记或重复添加指纹规则，脚本会保留文件并报错。请先核对 `sudo_local`，确认指纹条目已经移除，再更新模块。
