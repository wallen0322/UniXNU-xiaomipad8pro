# 小米平板 8 Pro 侧键指纹解锁

**当前为实验功能，默认关闭。** 此分支还没有在平板上验证。目标是首次手动登录后，已锁定的平板亮屏时，轻触侧键即可通过 PianoUnlock 解锁。请保留可用的账户密码和可启动的原镜像。

| 场景 | 本分支的行为 |
|---|---|
| 已锁屏，内屏从灭到亮 | 账户和锁定状态明确时自动请求一次新扫描，采集窗口最长约 6 秒。出现提示后轻触侧键，无需先点图标。 |
| 屏幕亮着时手动锁定 | 不自动扫描，避免按锁屏键时马上解锁。可点指纹图标再触摸。 |
| 启用了面容和指纹 | 唤醒时优先指纹。扫描结束仍未解锁，可手动重试或使用面容、PIN、手势、密码。 |
| 无人触摸、休眠、账户变化 | 超时不计作指纹错误。休眠、换人或失去窗口会撤销本次验证。连续五次不匹配需重新手动验证。 |
| 重启、注销或无法确认控制台账户 | 先手动验证。登录窗口若只报告系统账户，指纹保持停用。 |
| 本地交互式 sudo、部分系统设置与安装器操作 | 可分别试用[指纹授权](../fingerprint-authorization.md)，不依赖 PianoUnlock。 |
| 原生 Aqua 锁屏、FileVault、其他 App、钥匙串、购买 | 沿用现有验证方式。暂不支持熄屏单次按键同时唤醒和解锁。 |

## 传感器需要的文件从哪来

**不需要 root，也不需要旧系统或安卓用户数据。** 传感器的安全应用和三个模型都在平板自己的安卓系统分区里，装 macOS 时这些分区会保留。安装器读出它们，放进新系统的 `/private/var/piano/fingerprint`，归属记录写成安装时建的账户，并加上启动参数 `piano-fingerprint=1`。装完后只剩录入手指这一步。

| 文件 | 来源 |
|---|---|
| `firmware/gfpia.mdt` | modem 分区 `image/gfpia.mdt` 和 `gfpia.b00` 起的各段，合成一个完整文件。由高通安全环境自己验签。 |
| `models/cap-s.bin`、`cap-t.bin`、`palm.bin` | odm 分区 `lib64/libgf_hal.so` 里的三个数据表。用哪个由传感器自己报告。 |

启动传感器的命令由服务现场生成，不再需要从旧系统抓取的初始化文件。校准由安全应用首次启动时从传感器的出厂数据建立，存在 `qtee-storage`。如果安卓分区缺文件，安装器只记一条日志并继续安装，指纹保持停用。

**保留数据的更新**也会补上这套文件。安装器写不了要保留的数据卷，所以把文件和 SHA-256 清单放进 EFI 分区的 `EFI/UniXNU/Update/fingerprint.tar`，macOS 启动时由 `piano-update` 核对后放好，再删掉这个包：

- 只补缺少的文件。已经齐全的一套不会改动，即使安卓里的版本不同。剩下的文件与安卓里的版本不同时不混用，只记日志。
- 指纹记录、校准、已有的账户绑定，以及锁屏、sudo、管理员三个开关都不会改动。
- 没有归属记录、没有录入过指纹，而且本机只有一个账户时，才把传感器归给它。有多个账户时用下面的 `install.sh` 指定。
- 中途断电或出错不影响启动，下次启动接着做。结果在系统日志里，搜索 `fingerprint files`。

安装时没建账户，或想在现有系统上补装，可手动提取。输入是上表两个来源，输出必须是不存在的新目录。

```sh
python3 tooling/fingerprint/goodix_files.py libgf_hal.so modem分区的image目录 ./piano-fp-private
```

输出只属于这台平板，不要上传或与他人共用。

## 构建与启用

在 Mac 上按[本项目构建说明](../building.md)准备匹配的 K27 环境。旧的精简 SDK 如缺少私有 BSD 头文件，请按[精简 SDK 说明](../../tooling/k27/kext-sdk.md)使用新的输出目录重新生成。可先单独检查组件。

```sh
python3 tooling/fingerprint/tests/test_goodix_files.py
bash tooling/k27/build-native-piano-fingerprint.sh
bash tooling/fingerprint/build.sh
bash tooling/fingerprint/pam/build.sh
bash tooling/fingerprint/admin/build.sh
bash tooling/native/piano-unlock/tests/run-unlock-host.sh
```

用本项目安装器装的系统不用做下面的参数和 `install.sh` 两步。自己打测试镜像时，给构建环境添加 `PIANO_EXTRA_ARGS="${PIANO_EXTRA_ARGS:-} piano-fingerprint=1"` 并导出该变量。按原构建流程重建内核集合、完整用户空间及信任缓存，保留默认的 CDSP 和 FastRPC。仅更新桌面应用不会安装驱动与服务。不要在旧版上混装另一套解锁程序。

在新系统上确认 `ioreg -r -c PianoFingerprint` 能列出服务。在目标账户的本地桌面终端运行，先验证传感器。没有归属记录时，先把 [install.sh](../../tooling/fingerprint/install.sh) 和私有目录放到当前路径，执行 `sudo /bin/bash ./install.sh "$(id -un)" ./piano-fp-private`。

```sh
/usr/local/bin/piano-fp-cli status
/usr/local/bin/piano-fp-cli init
sudo /usr/local/bin/piano-fp-cli enroll Thumb
/usr/local/bin/piano-fp-cli verify
```

再用未录入的手指执行一次 `verify`，确认会拒绝。安装脚本用本地 UID 和目录服务 UUID 绑定一个账户。重复安装保留已有校准和模板，账户或固件冲突会停止。脚本不会自行修改登录规则。

录入中锁屏或切换用户后，原任务应取消。返回原账户后用 `list` 核对没有新增指纹，再重新录入。若传感器服务断开，本次操作会失败。服务恢复后可重新发起请求，程序不会自动重放写操作。

**使用 PianoUnlock 是单独的选择。** 先用 `sudo /usr/local/bin/piano-unlock-ctl status` 检查。已启用同一账户的 PIN 或手势就跳过设置。首次选择该锁屏时，可用 `sudo /usr/local/bin/piano-unlock-ctl setup-pin "$(id -un)" -` 交互设置。该命令会建立加密凭据库，启用项目的登录插件并关闭自动登录。先确认手动登录与系统密码可用，再开启指纹。

```sh
/usr/local/bin/piano-unlock-ctl set-prefs --prefer-native-lock 0
sudo /usr/local/bin/piano-fp-cli lock-on
```

先在 PianoUnlock 手动验证一次，再锁屏、熄屏和唤醒。若冷启动时系统还未分配控制台账户，登录后可能还需要手动解锁一次。可用 `sudo /usr/local/bin/piano-fp-cli lock-off` 关闭指纹。若要同时恢复系统登录规则，使用现有的 `sudo /usr/local/bin/piano-unlock-ctl disable-authdb`，并恢复原先的锁屏偏好。去掉启动参数可停用驱动。

## 实现和验收边界

- 代码源自 [hlf1997 的移植](../../package/PianoFingerprint/UPSTREAM)。传感器由 Goodix 安全应用处理。服务使用随机挑战、已录入的指纹编号和账户归属检查。没有 Apple 安全隔区或独立的 KeyMint 令牌校验，不等同于 [Apple Touch ID](https://support.apple.com/guide/security/biometric-security-sec067eb0c9e/web)。
- 只有本机的 `piano-unlockd` 可请求锁屏验证。它复用[已有凭据管理](../../tooling/native/piano-unlock/Face/README.md)，手动认证后将登录密码留在锁定内存页，解锁前再次检查系统账户。指纹服务本身不接收密码。独立的 sudo 和管理员插件不使用锁屏凭据，也不模拟按键或覆盖系统设置。
- 驱动向内核申请低地址缓冲区，复用本项目的 SCM 调度和共享内存接口。没有借用 CDSP 保留区。若分配失败，指纹驱动停止启动。仍需验证真实安全应用、锁屏时的账户归属和系统唤醒时序。
- 实机验收应比较启用前后的相同 NPU 推理任务，检查实际 DSP 后端、键盘连接、冷启动、睡眠后连续解锁、未录入的手指、切换账户以及扫描途中手动登录。若无法确认账户或传感器状态，继续使用手动登录。
