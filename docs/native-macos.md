<!-- SPDX-License-Identifier: GPL-2.0-or-later -->
# 小米平板 8 Pro 的 macOS 桌面

本项目基于上游 v1.3.7（`413466e9b`）。以下行为需要用本仓库构建的组件在平板上验证。

移植前可查阅[上游与参考项目](upstream-tracking.md)，其中列出了五个仓库、各自的跟进重点和可直接交给助手的巡检提示词。

## 桌面与输入

- 登录后，“平板设置”默认在菜单栏仅显示一个图标。键盘连接告警仍可显示。已保存的个人选项优先。
- 打开「所有设置 → 菜单栏」可单独恢复各项读数，或选择「把这一页恢复成默认」回到精简布局。
- macOS 自己有的设置都在“系统设置”里，“平板设置”只留 macOS 没有的。没有欢迎教程。安装器仍按安装配置创建账户或运行 Apple 设置助理，macOS 的应用授权流程不变。
- 开机后先到 macOS 的登录窗口输入密码。想自动登录，在「系统设置 → 用户与群组」里打开。
- 账户初始化和开机任务保留系统及用户的窗口恢复、Siri 和辅助功能选项。旧版本已改过的设置不会自动重置。
- 接上悬浮键盘，在文本框中输入时不显示浮动编辑条。菜单栏仍能手动调出软键盘。取下键盘后，在触控模式下收起软键盘，编辑条应重新出现。
- 保留已有锁屏选择。可在「所有设置 → 触控锁屏 → 锁屏界面」选择「macOS 锁屏」。该选项使用 Mac 密码，面容功能会停用。

## 机型与电脑名称

[当前配置](../configs/k273-adt.toml)与[一加平板 2 Pro](https://github.com/yzddmr6/onepluspad-2pro-macos/blob/main/boards/erhai/board.toml)采用相同的 `Mac17,11 / K114cAP` 机型。项目的[触控驱动说明](drivers/touch.md)记录了内置触屏的识别方式。产品名称和描述显示 `MacBook Pro`，内置屏幕显示 `Built-in Retina Display`，芯片显示 `Snapdragon 8 Elite`。电脑名称由 macOS 管理。若旧版已加后缀，可在「系统设置 → 通用 → 关于本机」中改名。

## 检查 Finder、Xcode 和 Computer Use

用正在登录的普通用户在平板上运行[只读检查脚本](../tooling/native/check-macos.command)。可单独复制脚本，在终端输入 `/bin/sh ` 后把文件拖进去并回车。脚本无需安装 Xcode 或管理员权限。可以分别在原系统和新安装的系统中运行，比较以下结果。

- **Finder**　若根目录列出重名条目，先别删。[旧版叠加挂载](https://github.com/mccding/Snapdragon8Elite-Hackintosh/blob/v1.0.1-rc/tooling/pool/pool-live-check.py#L9-L32)可能把两层目录都列出来。新安装使用同一 APFS 容器内的 System 和 Data 卷组。脚本分别检查容器、挂载标记、目录枚举和文件标识。同一容器本身不能证明映射正常。
- **Xcode**　[系统卷默认只读](https://support.apple.com/en-mz/guide/security/seca6147599e/web)。检查安装位置、用户开发目录、独立命令行工具收据，以及最近 2,000 行安装日志中的报错类别。其他安装也可能留下同样的报错。[命令行工具安装失败的报告](https://github.com/mccding/Snapdragon8Elite-Hackintosh/issues/57)不能直接解释完整版 Xcode 的问题。安装器还会在合并 Data 模板后检查应用程序、资源库和用户目录。
- **Computer Use**　先核对构建号。旧 Beta `26C5035r` 有[反复授权报告](https://github.com/openai/codex/issues/67463)。[Apple 从 27.3 Beta 2 开始调整控制权限](https://developer.apple.com/news/?id=oqng0zjk)。本分支默认安装 [27.3.1（26C91）](../tooling/repro/pins.json)。脚本检查常用位置的助手版本与本地签名，列出关键服务的明确停用项。签名通过仍需实际授权。

脚本只打印限定的状态和版本，不输出原始日志、个人路径、账户或卷标识，不查询或重置隐私授权。它不会修改平板。只读检查无法验证应用实际写入、授权是否持久或云端同步。

### 组件安装与权限的判断

| 现场信号 | 应验证的行为 |
| --- | --- |
| MobileAsset 创建 MetalToolchain 目录时返回 Cocoa 642 和 POSIX 30 | 核对 `/System/Library/AssetsV2` 的实际挂载和 Data 目录。用 Xcode 下载 Metal 工具链，再用离线编译器编译一个着色器。运行时 Metal 成功只能验证运行时。 |
| `system_installd` 返回 `PKInstallErrorDomain 100` | 安装服务拒绝了请求。另查 `/Library/Apple`、系统回执目录与两个组件的收据。需在干净安装上确认 `xcodebuild -checkFirstLaunchStatus` 返回 0，单凭该错误码无法定位到卷或密码。 |
| 重启后辅助功能、录屏预检均允许，但仍提示授权 | 记录系统构建和助手版本。在 26C5035r 上确实存在新版 AX 目标应用常量缺失的情况。需用同一版助手在新系统复验窗口读取、点击和读回结果，不能用开关状态代替。 |

[内核改动](../patches/k27-full-volume/0002-data-firmlinks-for-assets-and-pkg.patch)只给采用 Preboot 的完整卷布局补上 `/System/Library/AssetsV2` 和 `/pkg` 两个映射，继续使用已有的目录和挂载检查。`/Library/Apple` 通过原有的 `/Library` 映射访问。新装时按[系统清单核对 Data 目标](../tooling/persist/volumes/verify-data.sh)。升级脚本发现目录冲突时保留现有文件和旧版本标记，目录问题解决后可在下次开机重试。

生效需要[重新构建内核](ci.md#phase-3-standalone-kernel-build)并配套打包。官方预编译内核不含本分支补丁。仅替换系统卷也不会替换已经安装在旧 Data 卷的模板同步脚本。这些改动不适用于直接修改 mccding 的旧版叠加挂载。

### 显示与拖窗

[mccding 的 144 Hz 配置](https://github.com/mccding/Snapdragon8Elite-Hackintosh/blob/v1.0.1-rc/drivers/NativeGopDisplay/tests/test_dyn_refresh_host.cpp#L173-L183)只列出一档。本分支可在「系统设置 → 显示器」或「Piano Monitor → 刷新率」选择驱动公布的档位，最高 144 Hz。[各档使用固定时序](../package/NativeGopDisplay/GopRefresh.h)。脚本读取当前 GOP 档位和可用的最近一次面板测量值。它们都不能给出拖动窗口的实际帧率。

先在相同分辨率、亮度和内容下对比 60、120、144 Hz。用高对比窗口匀速来回拖动，再停住。若系统录屏逐帧可见旧轮廓，优先查合成与画面更新。若录屏干净而肉眼仍能看到，再对照面板响应与扫描输出。录屏可能丢帧，两项结果都需要交叉验证。先避开[3600×2403 与 144 Hz 的已知缩放回退](release-notes/v1.3.5.md)。

### 自适应 30–120 Hz（实验功能）

本分支需要配套构建 PianoDpu、piano-power-settings、piano-panel-rate 和 Piano Monitor。功能默认关闭。打开「Piano Monitor → 刷新率 → 自适应 30–120 Hz」，也可以在 Piano Monitor 的「显示与手电筒」页开启。界面先确认内屏已切到 120 Hz，再保存选择。旧驱动和旧服务不显示开关。实验用的 `piano-dpu-still=1` 与该策略互斥。

macOS「系统设置 → 显示器」继续显示固定档。自适应期间 macOS 看到的基准是 120 Hz。[驱动](../package/PianoDpu/DpuStill.h)在两路显示控制器上同步调整帧间消隐时间，采用分档调节。手动切到 60、90 或 144 Hz 会退出自适应。选了 144 Hz 时，上游会在使用触控笔或显示大小超出 144 Hz 能力时临时改为 120 Hz，面板会注明原因并保留 144 Hz 的选择。此时打开自适应，会把选择改为 120 Hz。要锁定 120 Hz，在 Piano Monitor 关闭开关。睡眠期间沿用原有息屏策略。

| 场景 | 亮屏目标 |
| --- | --- |
| 触摸、移动光标、拖窗、手写或频繁更新 | 120 Hz。正在扫描的长帧先完成，再恢复高刷。 |
| 连续约 1 秒的稳定画面提交 | 24 fps 对应 48 Hz，25 fps 对应 50 Hz，30 fps 对应 60 Hz。48、50、60 fps 保持 120 Hz：降到同频后，每次换帧要等两次扫描，会跳帧。 |
| 120 Hz 下连续 90 帧没有活动 | 30 Hz。内容中断约 250 毫秒后，视频策略先撤销，再进入静止倒计时。 |

[节奏判断](../package/PianoDpu/DpuCadence.h)使用内屏的内容提交时间。窗口动画也可能满足相同节奏。播放器或合成器若持续提交 120 fps，即使视频本身只有 24 fps，面板也可能维持 120 Hz。

实机核对时先关掉动态壁纸和录屏，静置 5 秒，再移动光标，运行 [check-macos.command](../tooling/native/check-macos.command)。它会列出最近一次持续至少半秒、已经结束的降频区间，分别按两路硬件帧计数和经过时间计算平均扫描频率。两侧都应接近 30 Hz。再用相同步骤检查视频播放、拖窗恢复、睡眠唤醒和手动 144 Hz。若有闪屏、停在低刷或左右读数持续不一致，关闭自适应并保留诊断结果。

## 验证

在仓库根目录运行 `bash tooling/native/test-check-macos.sh` 可用模拟挂载、日志、服务和助手状态验证脚本。

在装有 Xcode 的 Apple 芯片 Mac 上，从仓库根目录执行以下测试，无需连接平板。

```sh
bash tooling/native/piano-monitor-app/Panel/tests/run-panel-host.sh
bash tooling/native/piano-power-settings/tests/run-power-settings-host.sh
bash tooling/native/piano-panel-rate/tests/run-panel-rate-host.sh
bash tooling/native/piano-osk/tests/run-osk-host.sh
```

实机验收时分别记录以下结果。

| 项目 | 检查内容 |
| --- | --- |
| 桌面 | 新用户首次登录、已有用户偏好、菜单栏读数开关、重新登录 |
| 输入 | 键盘连接、取下、再连接、睡眠唤醒、手动调出软键盘 |
| 电源 | 在「电量与性能」比较充电器输入、整机用电和电池净功率。记录充电器类型、输入电压和电流、起始电量与温度。拔线后输入读数应消失。 |
| Finder | 检查系统盘的常用目录是否各出现一次，确认个人目录可保存文件并在重启后重新打开。 |
| Xcode | 分开验证命令行工具安装和完整版 Xcode 的首次启动、安装组件、在用户目录构建空白 macOS 项目。若失败，记录弹窗中的目标目录和错误类别。 |
| Codex | 按系统提示分别允许屏幕读取和操作测试应用。试读空白文本编辑窗口并输入测试文字，退出并重开客户端后复测。注意区分「每次询问」和授权未保留。 |
| App Store 与 iCloud | 在信任的测试环境中下载免费应用，重启后验证 App Store 能识别并打开。用第二台设备双向修改 iCloud Drive 的测试文件，确认两边同步。 |

## 硬件与升级

充电页显示实测输入功率和当前充电模式。若驱动的有效读数显示自动限流低于设定电流，会同时列出两者。充电泵工作时显示充电器侧的输入电流上限，与「充电器输入」的实测功率分开显示。驱动不公布充电泵的温度限流，面板按驱动的温度档位推算：电池电流已接近该档上限时，才显示「温度保护」。

使用原装头和线直连，等协商稳定后在「电量与性能」选择「复制这些数据」，即可带上这些读数。若只看到约 7 W，先看是「充电器输入」还是「充入电池」，再核对充电模式和温度保护。「小米快充协商」只显示本次连接中已确认的 MiPPS 结果。协商中、旧版驱动或拔线时可能没有这一行。验证通过也可能在 5 V 充电。[充电驱动](drivers/charging.md)继续执行原有协议、限流与温控。

[侧键指纹解锁](drivers/fingerprint.md)是可选实验功能，默认保留原生锁屏。启用后通过 PianoUnlock 验证已登录账户，保留 CDSP 和 FastRPC 的默认配置。指纹和 NPU 的并行运行尚待实测。

[sudo 和管理员指纹授权](fingerprint-authorization.md)可以单独启用。系统设置和安装器的适配只覆盖两项指定权限。保留系统的密码验证，不改变隐私权限、App Store 或钥匙串。

[更新器](../tooling/update/stage_system.py)仍指向上游。安装上游版本可能覆盖本分支的定制组件。自有更新渠道与保留数据升级需要单独构建和验证。
