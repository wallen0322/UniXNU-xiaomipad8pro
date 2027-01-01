# Native macOS on the Xiaomi Pad 8 Pro

macOS 27.3.1 (26C91) running natively on the Xiaomi Pad 8 Pro (`piano`, Snapdragon 8 Elite, SM8750). A project for personal use, now at version **0.0.4**.

[简体中文](README.md) · English

> [!CAUTION]
> Installing erases the tablet and can leave it unable to start. Back up important files to another device first. **Never use a flashing script with `lock` in its name, and never lock the bootloader again.**

## Aims

- Use macOS's own features in their own places. What macOS does not have is in Tablet Settings in the menu bar.
- Make the tablet's hardware work: fingerprint, cameras, fast charging, high refresh rates, keyboard and pen.
- Be able to go back to the stock Android at any time.

## Install, update and restore

All of it is done with [padctl](tooling/padctl/README.md) (in Chinese):

- `padctl build` makes the installer, `padctl install` starts it, and the rest happens on the tablet's screen.
- An update keeps the accounts, apps and files.
- To go back to Android, open the installer from Tools in the start menu and choose to restore Android. This erases the data.

[Installation](docs/INSTALL.en.md) · [FAQ](docs/FAQ.en.md) · [Native features](docs/native-macos.md)

## Hardware and features

✅ works · 🟡 partly · 🧪 experimental · ❌ not supported

The states below are from the test records of the base version 1.3.7 ([records](docs/STATUS.md)). They are still to be checked one by one on this tablet.

### System and storage

| State | Feature | Evidence and notes |
| :---: | --- | --- |
| ✅ | CPU and RAM | All eight Oryon cores online on 16 GB and 24 GB reference units. |
| ✅ | [UFS 4.0](docs/drivers/ufs.md) and APFS | Cold-boots macOS from internal UFS storage; virtual-GPT hidden `ESP` block device backs Desktop-invisible update staging. |
| ✅ | Boot memory and multi-OS picker | Reclaims **+344 MiB** after PIL idle checks (16.23 GB usable on 16 GB units, 24.7 GB on 24 GB units); 3-second 5-logo [multi-OS menu](tooling/installer/menu_config.py) supports up to 4 OSes. |
| ✅ | 64-bit 16 KiB user pages | 16 KiB pages for 64-bit userland processes (4 KiB kernel); verified on `macOS 27.3.1` with Safari, Chrome, VS Code, Discord, Bun and WPS Office. |
| ✅ | [PianoGunyah and piano-vm](docs/drivers/gunyah.md) | Native arm64 Linux VMs (1 GiB default RAM with virtio console, disk and networking); verified 5/5 guest boots on hardware. |

### Graphics, display and input

| State | Feature | Evidence and notes |
| :---: | --- | --- |
| ✅ | [Internal display](docs/drivers/display.md) and UBWC5 | 3200×2136 up to 120 Hz (120 fps in Chrome TestUFO) with manual brightness, auto-rotation and zero-error UBWC5 lossless compressed scanout. |
| ✅ | Colour, scaling and instant wake | True Tone, Night Shift and five exact-eighth HiDPI scales (5/8–9/8) verified; touch, magnetic keyboard, trackpad and power button wake idle/off displays immediately, with static high-res wallpaper by default. |
| ✅ | Adreno 830 and [DirectMetal v1.3.4](docs/directmetal-directinfer.md) | Native 4-ring PM4 submission, out-of-process multi-core shader compilation, `256×8` surface fence table and SMMU mappings (`smmu_faults=0`); supports Metal 3 / Metal 4 core paths (Argument Buffers Tier 2, Read-Write Textures Tier 2 with VS/FS/CS 32-bit storage-image atomics, ICB, Mesh/Object shaders, 64 KiB Sparse Textures & Placement Sparse, `CompactResidentTable` + `EARLY_Z`/LRZ) and compute raytracing, with full Photos, Preview, Photo Booth, WPS and CapCut compatibility. |
| ✅ | [Touch](docs/drivers/touch.md), virtual trackpad and [iPad-style OSK](docs/on-screen-keyboard.md) | Automatic BOE and CSOT Y-axis calibration, 120 Hz touch (8.33 ms interval), 4-finger double-tap full-screen virtual trackpad, teardrop selection handles & copy/paste bar, 3-finger fullscreen pull, opt-in Liquid Glass PIN/pattern Lock Screen, and frosted `TouchBoard` with pinch-to-float mini mode, split-thumb mode, key flicks and quick wake pill. |
| ✅ | [Pogo keyboard and trackpad](docs/drivers/keyboard.md) | Typing, brightness keys, 6 ms paced trackpad input, display wake and closed-cover built-in touch sleep on external monitors verified. |
| 🟡 | [Xiaomi Focus Pen](docs/drivers/stylus.md) | Since `v1.3.7` the panel's numbers are read from the tablet's own HyperOS; earlier releases cannot write; hover, pressure, tilt and both side buttons are implemented, pending tablet verification. |

### Media, connectivity and power

| State | Feature | Evidence and notes |
| :---: | --- | --- |
| ✅ | [4K60 hardware decode](docs/drivers/video.md) | H.264 and HEVC Main10 (including zero-copy Level 6.1) reach 59.99 fps with zero late frames across both HyperOS `OS3.0.303` and `OS4.0.5` firmware. |
| ✅ | AV1 and VP9 hardware decode | Native hardware decode for AV1 (8-bit and Main 10-bit 4:2:0 P010) and VP9 verified across browser playback and codec test streams. |
| ✅ | H.264 / HEVC hardware encode | VideoToolbox H.264 and HEVC (including Main10) hardware encoding verified across 480p and 1080p self-test and playback runs. |
| ✅ | [Four speakers and built-in mic](docs/drivers/audio.md) | 400 kHz hardware I²C quad-speaker amplifiers, volume keys, built-in mic recording and 10/10 cold-boot external acoustic capture tests passed. |
| ✅ | [Front and rear cameras](docs/drivers/camera.md) | Camera system extension pre-trusted out of the box; Photo Booth preview works immediately, FaceTime and Magnifier detect both cameras, with tuned front AE/AWB under overhead indoor lighting. |
| ✅ | [Wi-Fi](docs/drivers/wifi.md) and [AirDrop](docs/drivers/wifi-awdl.md) | WCN7860 association, rejoin and background-scan power saving verified; BLE discovery and native `awdl0` run by default with 2.4 GHz idle listening to keep 5 GHz Wi-Fi uninterrupted. |
| ✅ | [Bluetooth](docs/drivers/bluetooth.md) | Keyboard, mouse and peripheral pairing verified, with UART RX interrupt sleep while awaiting controller replies. |
| ✅ | [USB-C host](docs/drivers/usb-host.md) and [DisplayPort](docs/drivers/displayport.md) | USB-C docks, USB peripherals/storage, DisplayPort Alt Mode (with DSC 1.2a high-refresh 4K / 5K negotiation) and extended-desktop touch alignment verified on hardware. |
| 🟡 | [System sleep and wake](docs/power.md) | Display-off wake, clamshell sleep and Wi-Fi/Bluetooth coordination work reliably; deeper PSCI CPU power collapse towards Android standby draw remains in progress. |
| ✅ | [USB-PD fast charging](docs/drivers/charging.md), battery and [sensors](package/PianoSensors/README.md) | Accurate battery telemetry, signed `±W` power readout, direct/dock 9 V PD fast charging, 80% ChargeLimit 9 V VSYS bypass, 5 V reset teardown protection and 6 Mac HID thermal/power sensors verified on hardware. |
| ❌ | Fingerprint and FairPlay DRM | Fingerprint unlock and FairPlay DRM-protected streaming playback are unsupported. |

### Local AI and heterogeneous inference

| State | Feature | Evidence and notes |
| :---: | --- | --- |
| ✅ | [Hexagon V79 NPU · FastRPC](docs/drivers/ane.md#8-tests) | Built-in Core ML / NPU bridge and `libcdsprpc` runtime; `PianoFastrpc` mounts on-device `ext4`/`EROFS` DSP partitions read-only out of the box with `{SH0, MC0, ACV}` RPMh peak bandwidth voting during active sessions, powering Apple Live Text, Subject Lift and saliency detection on the DSP (4/4 self-tests in 0.12 s), with 41 GB/s zero-copy HVX read bandwidth measured in unsigned PD. |
| ✅ | On-device LLMs · Adreno 830 GPU | **`40 GiB` per-connection GPU VA window** (19,456 MiB default shared memory budget on 24 GB units, adjustable via `machdep.piano_gpu_memory_limit_mib`), per-connection **GPU compute hold leases** (`NativeAdrenoMethodComputeHold`, lifting burst compute throughput after idle from `2.8–9.5` to **`33.7–34.6 GB/s`**), unprivileged **DRAM/LLCC peak hold leases** (`machdep.piano_dram_hold_ms`) and `simdgroup_matrix` 8×8 lowering; verified on 24 GB hardware running 14.5 GiB `Qwen4-35B-A3B` (`-ngl 99` full GPU offload) with zero refusals, alongside CPU + GPU + NPU hybrid inference in [DirectInfer](https://github.com/lenzhang/DirectInfer). |

**Graphics and thermal notes:** Explicit `imageblock` / general tile shaders and render-stage raytracing remain disabled to avoid unsupported hardware paths (compute raytracing is active). Sustained heavy 3D or LLM workloads warm the tablet chassis noticeably. [Earlier issues](docs/known-issues.md)

## Build from source

The boot path is ABL → BootShim → UEFI → UniXNU picker → DarwinBoot → XNU with native drivers. Start with the [architecture](docs/architecture.md), [repository map](docs/PROJECT-MAP.md) and [driver index](docs/drivers/README.md).

1. For the [Mac build](docs/BUILD.en.md#host), prepare an Apple silicon Mac, full Xcode, Python 3.11+, ~90 GiB of build space and separate backup storage. Check out the release commit, set `UNIXNU_RESEARCH` to your dependency directory, check the host and fetch pinned dependencies:

   ```sh
   bash tooling/repro/check-host.sh
   python3 scripts/fetch-pins.py --dry-run
   python3 scripts/fetch-pins.py
   ```

2. Follow the [kernel and driver recipe](docs/building.md) with your own KDK, headers, `ld-classic` and IPSW inputs (preview stages with `bash tooling/repro/fetch-and-build.sh --dry-run`; [Linux builds](docs/linux-build.md) also compile the kernel and drivers).
3. To package `installer.img` and per-OS host bundles, pair the kernel and kexts from one build with the UEFI recipe, signed userland and `DirectMetal` pack; see [maintenance packaging and checks](docs/maintenance-release.md), the [CI workflow](.github/workflows/build.yml) and [DirectMetal pack integration](docs/directmetal-directinfer.md).

## Version

The numbers start at 0.0.1 and are not those of the base version. 0.0.1 is based on 1.3.7 (`413466e9b`). [Notes of 0.0.4](docs/release-notes/v0.0.4.en.md) · [Notes of 0.0.3](docs/release-notes/v0.0.3.en.md) · [Notes of 0.0.2](docs/release-notes/v0.0.2.en.md) · [Notes of 0.0.1](docs/release-notes/v0.0.1.en.md) · [Changes of the base version](CHANGELOG.en.md) · [Following upstream](docs/upstream-tracking.md)

## Licences

Experimental software without warranty, not affiliated with Apple, Qualcomm or Xiaomi. Use of macOS is subject to Apple's software licence. Do not distribute images that contain Apple software, vendor firmware or data of one device.

The default licence is [GPL-2.0-or-later](LICENSE), parts are [BSD-2-Clause-Patent](LICENSES/BSD-2-Clause-Patent.txt). Origins, copyrights and exceptions are in [NOTICE](NOTICE.md).
