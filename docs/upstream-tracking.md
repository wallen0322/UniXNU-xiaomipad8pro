# Upstream tracking

## 小米平板 8 Pro 的上游与参考项目

本分支从 [lenzhang 的小米平板 8 Pro 项目](https://github.com/lenzhang/UniXNU-xiaomipad8pro) 分出。评估移植时，先对照本地源码和[本分支的功能说明](native-macos.md)，再看其他项目解决了哪些问题。构建依赖的实际版本见 [feeds.toml](../feeds.toml) 和 [unixnu.lock](../unixnu.lock)。

| 仓库 | 与本分支的关系 | 重点跟进 | 首次巡检线索（2027-01-01） |
|---|---|---|---|
| [lenzhang/UniXNU-xiaomipad8pro](https://github.com/lenzhang/UniXNU-xiaomipad8pro) | 直接上游，同机型 | 系统升级、显示时序、键盘、充电与回归修复 | [光标与帧间隔的维护者回复](https://github.com/lenzhang/UniXNU-xiaomipad8pro/pull/36#issuecomment-8264139928) |
| [mccding/Snapdragon8Elite-Hackintosh](https://github.com/mccding/Snapdragon8Elite-Hackintosh) | 同机型的另一套实现 | Goodix 指纹、MiPPS 快充、触控功耗、双系统恢复 | [空闲触控负载](https://github.com/mccding/Snapdragon8Elite-Hackintosh/pull/66) · [原装充电器回落到 5 V](https://github.com/mccding/Snapdragon8Elite-Hackintosh/issues/43) |
| [UniXNU/UniXNU](https://github.com/UniXNU/UniXNU) | 共享的启动与构建框架 | macOS 版本支持、XNU、UEFI、系统服务 | [系统储存空间与电池历史](https://github.com/UniXNU/UniXNU/pull/452) |
| [yzddmr6/onepluspad-2pro-macos](https://github.com/yzddmr6/onepluspad-2pro-macos) | 一加平板 2 Pro，同为 SM8750 | 同看 `main` 和 `dev`，关注 GPU、拖窗、睡眠、NPU 和保留数据升级 | [合并光标与桌面更新](https://github.com/yzddmr6/onepluspad-2pro-macos/pull/1275) |
| [UniXNU/UniXNU-sheng](https://github.com/UniXNU/UniXNU-sheng) | 小米平板 6S Pro，跨机型参考 | Touch ID、系统设置与应用授权。6S Pro 使用 FPC1020，8 Pro 使用 Goodix，需分别验证 | [NativeTouchID 发布说明](https://github.com/UniXNU/UniXNU-sheng/releases/tag/v1.1.0) |

### 2027-01-01 对比后吸收了什么

| 来源 | 内容 | 落点 |
|---|---|---|
| mccding | 从本机 `batterysecret` 提取小米充电器密钥，由模型文件现场生成指纹启动命令 | [mipps_keys.py](../tooling/charging/mipps_keys.py)、[goodix_files.py](../tooling/fingerprint/goodix_files.py)，由安装器自动完成 |
| yzddmr6 | 逐个启动处理器核心，避免某个核心睡眠后不再醒来；只有 HE、没有 VHT 的网络不声明 VHT | [k27 0225](../patches/k27/0225-k27-the-CPUs-start-one-at-a-time.patch)、`package/PianoWifi/WifiSta.h` |
| 已持平或更新 | 摄像头与自动对焦、120 Hz、Wi-Fi 80/160 MHz、触控空闲功耗、电池历史 | 无需移植 |
| 暂未吸收 | 触控节奏（yzddmr6 PR 1190，未合并）、系统设置里的触控 ID 页面（UniXNU-sheng、mccding PR 18）、完整的深度睡眠路径（mccding PR 20、yzddmr6 `dev`） | 先在平板上确认 0225 的效果 |

以上都还没有在小米平板 8 Pro 上实测。

### 给巡检助手的提示词

> 每天北京时间 09:00 只读检查上表五个仓库。首次查最近 7 天，重要的未合并 PR 回看 30 天。之后从上次成功检查的时间继续，覆盖发布、提交、开发分支、PR、Issue、维护者回复和已开启的 Discussions。
>
> 除表中方向外，留意 Xcode、Codex Computer Use、Finder、App Store、iCloud 和应用权限。先核实本分支是否已有对应改动。区分提案、已合并和已发布，分清主机测试、其他机型实测与小米平板 8 Pro 实测。
>
> 只在出现值得移植的突破、重要回归或新实测改变判断时用中文简报。每项写明对本机的价值、验证范围、移植难度、优先级和原始链接。按仓库保存检查时间、分支提交和已报链接，检查失败时保留上次进度。没有重要变化就保持静默。不要自动合并、改动仓库或操作设备。

---

以下英文内容保留了早期图形依赖的跟踪规则。当前分支未包含文中提到的 `tooling/upstream/upstream-check.sh`。上面的项目巡检由读者自行交给助手执行。

Parts of this port are built on fast-moving upstream projects. Falling behind them costs more than
keeping up: on 2026-12-05 the Metal driver's translation layer was found to be about 9,800 commits
behind its upstream, which had meanwhile replaced the runtime we were patching and already contained
most of the performance work we had started to redo by hand. This page is the rule that prevents a
repeat.

## What we track

| Component | Upstream | Our pin lives in | Upstream pace (2026-12) |
|---|---|---|---|
| Metal translator + runtime | https://github.com/steelbrain/metal2vulkan (`master`) and the fork https://github.com/UniXNU/metal2vulkan (`development`) | the bridge manifest's `translator_commit` | ~250 commits/day, beta, API still changing |
| Metal plug-in / adapter | https://github.com/UniXNU/AdrenoMetal (`main`) | the adapter commit in the bridge manifest | ~20 commits/day |
| Vulkan driver (Turnip) | Mesa `main`, `src/freedreno` | the Mesa pin of the Turnip build | steady; a8xx work ongoing |
| Kernel-side references | Linux for this board (the mainline port), Qualcomm drivers | reference only, not linked | follow releases |
| Driver lineage | https://github.com/Droid-VM/UniXNU (`drivers/NativeMetal` and inputs) | reference | follow |

## Rules

1. **Upstream first.** Before designing or implementing any change in a tracked component, read the
   upstream state for that path (merge-base, changelog, open merge requests). A change that upstream
   already has is taken from upstream, not rewritten. This applies to our own lineage (AdrenoMetal,
   metal2vulkan) exactly as it does to Mesa and Linux.
2. **Check twice a week.** Every Monday and Thursday the upstream check runs (see below) and reports,
   per component: commits behind, days behind, upstream changes that touch paths we patch, new tags.
3. **Rebase on a schedule, not on pain.** The translator/runtime and the adapter are rebased at least
   every two weeks, and immediately when (a) upstream tags a release, (b) upstream changes a path we
   carry a patch for, or (c) the check shows more than 14 days or 3,000 translator commits behind.
   Mesa is re-pinned at least monthly and whenever a freedreno/Turnip fix for our GPU generation lands.
4. **Keep the local delta small and named.** Every local patch is classified: *upstreamable* (offer it),
   *port-specific* (keep, documented) or *temporary* (has an owner and a removal condition). The list
   lives next to the pin. A rebase that drops a patch says why.
5. **A rebase is qualified like a driver change.** Out-of-process kit on a tablet first, then the
   in-process candidate, then an image; the previous pin stays installable until the new one passes.
6. **Give back.** Fixes and measurements that are not specific to this port (tile-GPU results, missing
   features, bugs) are listed as contribution candidates at each rebase; filing them is a maintainer
   decision.

## The check

`tooling/upstream/upstream-check.sh` fetches the tracked upstreams into a scratch clone (never pushes),
compares them with the pins and prints one line per component: pin, upstream head, commits and days
behind, and the upstream commits since the pin that touch paths in our patch list. Exit status 1 means
a rule-3 threshold is exceeded.

## The whole organisation is upstream (2026-12-05)

The sibling device port for the Xiaomi Pad 6S Pro (`UniXNU-sheng`), the core repository (`UniXNU`), the per-driver
repositories and the standalone native Metal driver (`NativeMetal`) move quickly and are reference for every lane, not only
for the Metal translator. `upstream-check.sh` therefore lists every repository of the organisation by last push and marks
repositories that moved in the last week or are not in the pins file. A new repository is a direction signal: read its
README before any design or performance work in that area.
