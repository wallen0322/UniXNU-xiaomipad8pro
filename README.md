# 小米平板 8 Pro 原生 macOS

在小米平板 8 Pro（`piano`，骁龙 8 至尊版 SM8750）上原生运行 macOS 27.3.1（26C91）。自用项目，当前版本 **0.0.4**。

简体中文 · [English](README.en.md)

> [!CAUTION]
> 刷机会清空平板，也可能让系统无法启动。操作前把重要文件备份到另一台设备。**不要用带 `lock` 的刷机脚本，也不要重新锁定 Bootloader。**

## 目标

- 功能和入口尽量用 macOS 自己的。macOS 没有的才单独做，放在菜单栏的“平板设置”里。
- 平板自己的硬件尽量都能用：指纹、摄像头、快充、高刷、键盘和触控笔。
- 可以随时恢复成原来的安卓。

## 安装、更新和恢复

都用自己的工具 [padctl](tooling/padctl/README.md)：

- `padctl build` 做安装包，`padctl install` 启动平板上的安装器，接下来在平板屏幕上操作。
- 更新时选“更新”，账户、应用和文件都会保留。
- 想回到安卓，开机时在启动菜单的“工具”里打开安装器，选“恢复成安卓”。数据会清空。

[安装说明](docs/INSTALL.md) · [常见问题](docs/FAQ.md) · [原生功能说明](docs/native-macos.md)

## 硬件与功能支持

✅ 可用 · 🟡 部分可用 · 🧪 实验功能 · ❌ 不支持

下面的状态来自基础版本 1.3.7 的实测记录（[历次记录](docs/STATUS.zh-CN.md)），在这台平板上还要逐项验收。

### 系统与存储

| 状态 | 功能 | 实测结果与说明 |
| :---: | --- | --- |
| ✅ | CPU 与内存 | 16 GB 与 24 GB 参考机八颗 Oryon 核心全部在线。 |
| ✅ | [UFS 4.0](docs/drivers/ufs.md) 与 APFS | 内置存储冷启动 macOS，隐藏 `ESP` 虚拟 GPT 块设备支持后台无痕更新暂存。 |
| ✅ | 内存回收与多系统启动菜单 | 引导程序在 PIL 空闲检查后回收 **+344 MiB**（16 GB 机型可用 16.23 GB，24 GB 机型可用 24.7 GB）；默认 3 秒五图标[多系统菜单](tooling/installer/menu_config.py)支持最多四系统并存。 |
| ✅ | 64 位 16 KiB 用户页 | 64 位应用使用 16 KiB 页面（内核保持 4 KiB），Safari、Chrome、VS Code、Discord、Bun 与 WPS Office 真机稳定运行。 |
| ✅ | [PianoGunyah 与 piano-vm](docs/drivers/gunyah.md) | 原生启动 arm64 Linux 虚拟机（默认 1 GiB 内存，带 virtio 控制台、磁盘与网络），真机连续 5/5 次启动客户机通过。 |

### 图形、显示与输入

| 状态 | 功能 | 实测结果与说明 |
| :---: | --- | --- |
| ✅ | [内置屏幕](docs/drivers/display.md) 与 UBWC5 | 3200×2136 最高 120 Hz（Chrome TestUFO 满 120 fps），支持手动亮度、自动旋转与 UBWC5 无损压缩帧直出（零解码错误）。 |
| ✅ | 色彩、缩放与即时唤醒 | 原彩显示（True Tone）、夜览（Night Shift）与五档精确八分之一 HiDPI 缩放（5/8–9/8）实测生效；触屏、磁吸键盘、触控板与电源键可即时唤醒低刷/息屏状态，锁屏与桌面默认保持静态高清壁纸。 |
| ✅ | Adreno 830 与 [DirectMetal v1.3.4](docs/directmetal-directinfer.md) | 原生四环 PM4 直提、独立进程并行着色器编译、`256×8` 表面栅栏表与 SMMU 映射（SMMU 故障为零）；支持 Metal 3 / Metal 4 核心路径（Argument Buffers Tier 2、含 VS/FS/CS 32 位纹理原子的 Read-Write Textures Tier 2、ICB、Mesh/Object 着色器、64 KiB 稀疏纹理与 Placement Sparse、`CompactResidentTable` + `EARLY_Z`/LRZ）及计算阶段光线追踪，全面兼容照片、预览、Photo Booth、WPS 与剪映。 |
| ✅ | [触控](docs/drivers/touch.md)、虚拟触控板与 [iPad 风格软键盘](docs/on-screen-keyboard.md) | 京东方（BOE）与华星（CSOT）面板自动匹配 Y 轴校准，120 Hz 触控（8.33 ms 采样）、四指双击秒切全屏原生虚拟触控板、选字水滴拉杆/复制粘贴条、全屏三指下滑退出、可选液态玻璃大按钮 PIN/九宫格手势锁屏；毛玻璃软键盘 `TouchBoard` 支持双指捏合迷你悬浮、横屏双拇指分体、字母下滑快输数字/符号与边缘唤醒胶囊。 |
| ✅ | [Pogo 键盘与触控板](docs/drivers/keyboard.md) | 磁吸打字、亮度快捷键、触控板 6 ms 平滑帧率、息屏唤醒与外接显示器合盖休眠内屏触控防误触均已验证。 |
| 🟡 | [小米 Focus Pen](docs/drivers/stylus.md) | `v1.3.7` 起从平板自己的澎湃 OS 读取屏幕参数，更早的发布版不能书写；悬停、压感、倾斜和双侧键已实现，待真机验证。 |

### 影音、连接与电源

| 状态 | 功能 | 实测结果与说明 |
| :---: | --- | --- |
| ✅ | [4K60 硬件解码](docs/drivers/video.md) | H.264 与 HEVC Main10（含 Level 6.1 零拷贝直出）达 59.99 fps 且零迟到帧；同时兼容澎湃 `OS3.0.303` 与 `OS4.0.5` 视频固件。 |
| ✅ | AV1 与 VP9 硬件解码 | AV1（8 位与 Main 10 位 4:2:0 P010）及 VP9 原生硬件解码已打通并在浏览器与多编码测试流中验证通过。 |
| ✅ | H.264 / HEVC 硬件编码 | VideoToolbox 已接入 H.264 与 HEVC（含 Main10）原生硬件编码，480p 与 1080p 编码及回放自检通过。 |
| ✅ | [四扬声器与内置麦克风](docs/drivers/audio.md) | 400 kHz 硬件 I²C 四扬声器功放、音量键、内置麦克风录音及连续 10 次冷启动外采收音测试全部通过。 |
| ✅ | [前后摄像头](docs/drivers/camera.md) | 相机系统扩展开箱自动信任激活，Photo Booth 实时预览即开即用，FaceTime 与放大器正常识别前后摄，并已针对室内顶灯场景优化前置曝光与白平衡。 |
| ✅ | [Wi-Fi](docs/drivers/wifi.md) 与 [隔空投送（AirDrop）](docs/drivers/wifi-awdl.md) | WCN7860 联网、自动重连与关联后后台扫描省电已验证；BLE 发现与原生 `awdl0` 默认在线，空闲监听驻留 2.4 GHz 避免打断 5 GHz Wi-Fi。 |
| ✅ | [蓝牙](docs/drivers/bluetooth.md) | 蓝牙键鼠与外设配对稳定工作，支持等待控制器应答期间 UART 中断休眠省电。 |
| ✅ | [USB-C 主机](docs/drivers/usb-host.md)与 [DisplayPort](docs/drivers/displayport.md) | USB-C 扩展坞、键鼠/存储外设、DisplayPort Alt Mode（含 DSC 1.2a 4K 高刷 / 5K 协商）与多屏扩展模式内屏触控绑定均已真机验证。 |
| 🟡 | [整机睡眠与唤醒](docs/power.md) | 息屏低刷唤醒、合盖休眠与 Wi-Fi/蓝牙协同稳定工作；更深度的 PSCI CPU 电源折叠（对标 Android 待机功耗）持续优化中。 |
| ✅ | [USB-PD 快充](docs/drivers/charging.md)、电量与[传感器](package/PianoSensors/README.md) | 精准电量与带符号充放电功率显示、直连/扩展坞 9 V PD 快充、80% 电池保护 9 V VSYS 旁路直供、重启/关机前退回 5 V 保护及 6 项 Mac HID 温控/电流/电压传感器均已实测通过。 |
| 🧪 | [侧键指纹解锁](docs/drivers/fingerprint.md) | 锁屏、[sudo 和部分管理员授权](docs/fingerprint-authorization.md)可分别开启。实验功能默认关闭，尚待实机验证。 |
| ❌ | FairPlay DRM | 不支持受 FairPlay DRM 保护的流媒体播放。 |

### 本地 AI 与异构推理

| 状态 | 功能 | 实测结果与说明 |
| :---: | --- | --- |
| ✅ | [Hexagon V79 NPU · FastRPC](docs/drivers/ane.md#8-tests) | 系统内置 Core ML / NPU 桥接与 `libcdsprpc` 运行时；`PianoFastrpc` 原生只读挂载本机 `ext4`/`EROFS` DSP 分区，会话期间自动锁定 `{SH0, MC0, ACV}` 峰值带宽投票，开箱支持苹果实况文本（Live Text）、照片主体抠图与显著性检测（DSP 自检 4/4 通过，0.12 秒），unsigned PD 零拷贝 HVX 实测读带宽达 41 GB/s。 |
| ✅ | 端侧大模型 · Adreno 830 GPU | 单连接 **`40 GiB` GPU 地址窗口**（24 GB 机型默认共享内存预算 `19,456 MiB`，支持 `machdep.piano_gpu_memory_limit_mib` 动态调节）、按连接**GPU 计算保持租约**（`NativeAdrenoMethodComputeHold`，空闲突发唤醒吞吐从 `2.8–9.5` 提升至 **`33.7–34.6 GB/s`**）、免特权 **DRAM/LLCC 峰值带宽保持租约**（`machdep.piano_dram_hold_ms`）与 `simdgroup_matrix` 8×8 硬件指令；24 GB 真机已实测 14.5 GiB `Qwen4-35B-A3B` `-ngl 99` 全量 GPU 卸载生成零拒绝通过，配合 [DirectInfer](https://github.com/lenzhang/DirectInfer) 支持 CPU + GPU + NPU 混合推理。 |

**当前图形与散热边界：** 驱动为规避硬件不兼容路径，仍关闭显式 `imageblock` / 通用 tile shader 与渲染阶段光线追踪（计算阶段光线追踪可用）；长时间满载运行大型 3D 场景或本地大模型时请注意机身散热。[早期已知问题](docs/known-issues.md)

## 从源码构建

启动链为 ABL → BootShim → UEFI → UniXNU 启动菜单 → DarwinBoot → XNU 与原生驱动。可先读[系统架构](docs/architecture.md)、[仓库地图](docs/PROJECT-MAP.md)和[驱动索引](docs/drivers/README.md)。

1. 按 [Mac 构建要求](docs/BUILD.md#主机)准备 Apple 芯片 Mac、完整版 Xcode、Python 3.11+、约 90 GiB 构建空间和独立的备份空间。检出对应标签提交并将 `UNIXNU_RESEARCH` 指向依赖存放目录，在仓库根目录检查主机并拉取锁定依赖：

   ```sh
   bash tooling/repro/check-host.sh
   python3 scripts/fetch-pins.py --dry-run
   python3 scripts/fetch-pins.py
   ```

2. 按[内核与驱动构建说明](docs/building.md)准备自己的 KDK、头文件、`ld-classic` 和 IPSW 输入（可用 `bash tooling/repro/fetch-and-build.sh --dry-run` 预览构建阶段；[Linux 构建流程](docs/linux-build.md)同样支持编译内核和驱动）。
3. 构建 `installer.img` 与离线整包时，内核与 kext 须来自同一次构建，并配合 UEFI 组装清单、已签名的用户空间程序及 `DirectMetal` 驱动包，详见[维护包构建与检查](docs/maintenance-release.md)、[CI 工作流](.github/workflows/build.yml)及[增强包集成说明](docs/directmetal-directinfer.md)。

## 版本

版本号从 0.0.1 开始，和基础版本的编号无关。0.0.1 基于 1.3.7（`413466e9b`）。[0.0.4 说明](docs/release-notes/v0.0.4.md) · [0.0.3 说明](docs/release-notes/v0.0.3.md) · [0.0.2 说明](docs/release-notes/v0.0.2.md) · [0.0.1 说明](docs/release-notes/v0.0.1.md) · [基础版本的更新记录](CHANGELOG.md) · [怎样跟进上游](docs/upstream-tracking.md)

## 许可

实验软件，不提供担保，与 Apple、Qualcomm、小米均无关联。使用 macOS 须遵守 Apple 的软件许可协议。不要分发含 Apple 软件、厂商固件或单机数据的镜像。

默认采用 [GPL-2.0-or-later](LICENSE)，部分代码采用 [BSD-2-Clause-Patent](LICENSES/BSD-2-Clause-Patent.txt)。来源、版权和例外见 [NOTICE](NOTICE.md)。
