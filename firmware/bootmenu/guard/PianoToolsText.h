/* SPDX-License-Identifier: BSD-2-Clause-Patent */
#ifndef PIANO_TOOLS_TEXT_H
#define PIANO_TOOLS_TEXT_H

/* The Tools pages in Chinese. PianoTools.c writes its lines in English, with
 * values in them. PianoToolsTr replaces the parts of a line that stand here,
 * the longest first. What does not stand here stays English.
 * tooling/firmware/bake-guard-font.py bakes the glyphs of every text here. */
typedef struct {
  CONST CHAR16  *En, *Zh;
} PIANO_PHRASE;

STATIC CONST PIANO_PHRASE mPhrases[] = {
  /* The list and what the pages share */
  { L"Tools", L"工具" },
  { L"Back", L"返回" },
  { L"Cancel", L"取消" },
  { L"Confirm", L"确定" },
  { L"Default Boot OS (macOS / HyperOS / Ubuntu)", L"默认启动哪个系统" },
  { L"Recovery & Bootloop Guard (0x4A)", L"恢复与启动保护" },
  { L"Hardware & Boot Health", L"硬件与启动状态" },
  { L"Install, update and maintenance", L"安装、更新与维护" },
  { L"USB Mass Storage Mode", L"磁盘模式（用 USB 线接电脑）" },
  { L"UEFI Shell", L"命令行" },
  { L"Tap to open    Vol/Arrows + Power/Enter    L: language", L"点一下打开，也可以用音量键选择、电源键确定" },
  { L"Tap, or Vol/Arrows + Power/Enter    Esc: back", L"点一下选择，也可以用音量键选择、电源键确定" },
  { L"Tap twice, or Vol/Arrows + Power/Enter    Esc: back", L"点一下选中，再点一下执行，也可以用音量键选择、电源键确定" },
  { L"Opening the installer...", L"正在打开安装工具…" },
  { L"The installer did not open", L"安装工具没有打开" },
  { L"The installer is not on this tablet", L"平板里没有安装工具" },
  { L"macOS did not start last time; see Recovery & Bootloop Guard", L"macOS 上次没有启动成功，可以在“恢复与启动保护”里处理" },

  /* Default system */
  { L"Default Boot OS Switcher  (SDAM 0x7100[0x49])", L"默认启动哪个系统" },
  { L"Set default OS: macOS (factory 0x00)", L"默认启动 macOS" },
  { L"Set default OS: HyperOS (Android)", L"默认启动 HyperOS（安卓）" },
  { L"Set default OS: Ubuntu", L"默认启动 Ubuntu" },
  { L"Clear pending one-shot flag", L"取消“只启动一次”" },
  { L"Boot HyperOS once (cold reboot now)", L"现在重启，这一次进 HyperOS" },
  { L"Boot Ubuntu once (cold reboot now)", L"现在重启，这一次进 Ubuntu" },
  { L"SDAM 0x7149 unreadable (SPMI error)", L"读不到启动设置" },
  { L"Raw 0x7149: ", L"设置值 " },
  { L"Owner: ours", L"格式正确" },
  { L"Owner: FOREIGN", L"格式不认识" },
  { L"EE0 write: yes", L"可以修改" },
  { L"EE0 write: no", L"不能修改" },
  { L"Current default OS: ", L"现在默认启动：" },
  { L"Pending one-shot:   ", L"只启动一次：" },
  { L"None", L"没有" },
  { L"Next boot: HyperOS (once)", L"下次进 HyperOS" },
  { L"Next boot: macOS (once)", L"下次进 macOS" },
  { L"Next boot: Ubuntu (once)", L"下次进 Ubuntu" },
  { L"Foreign (untouched)", L"不认识，没有改动" },
  { L"Foreign (read-only)", L"不认识，只能查看" },
  { L"Windows (reserved, boots macOS)", L"Windows（没有使用，会启动 macOS）" },
  { L"Toggle default OS with read-back verification", L"改完会再读一遍，确认已经写好" },
  { L"Action unavailable for current SDAM state", L"现在不能做这一项" },
  { L"Default OS -> ", L"默认启动已改为 " },
  { L" verified)", L"，已核对)" },
  { L"Write failed: ", L"没有写成：" },
  { L"One-shot cleared", L"已取消“只启动一次”" },
  { L"Clear failed: ", L"没有清除：" },
  { L"Refused reboot: Pogo teardown failed: ", L"没有重启，键盘保护壳停不下来：" },
  { L"Refused reboot: Pogo keyboard teardown failed", L"没有重启，键盘保护壳停不下来" },
  { L"Reboot to HyperOS failed: ", L"没有重启到 HyperOS：" },
  { L"Reboot to Ubuntu failed: ", L"没有重启到 Ubuntu：" },

  /* Recovery */
  { L"Recovery and boot guard", L"恢复与启动保护" },
  { L"Clear boot failure counts", L"清零启动失败次数" },
  { L"Boot macOS Rollback (not staged on ESP)", L"启动上一版 macOS（没有安装）" },
  { L"Boot previous macOS", L"启动上一版 macOS" },
  { L"Boot macOS Diagnostic (not configured)", L"启动 macOS 诊断模式（没有安装）" },
  { L"Boot macOS Diagnostic", L"启动 macOS 诊断模式" },
  { L"Enter ABL Fastboot (cold reboot)", L"重启到 Fastboot（接电脑用）" },
  { L"Temporary boot", L"这次是临时启动，不记录失败次数" },
  { L"Failed starts: ", L"启动失败次数：" },
  { L"Previous stage none", L"没有上次的记录" },
  { L"Previous stage stage0", L"上次停在开机的第一步" },
  { L"Previous stage uefi", L"上次停在启动菜单" },
  { L"Previous stage darwinboot", L"上次停在载入 macOS" },
  { L"Previous stage xnu", L"上次已经进入 macOS" },
  { L"Previous stage foreign", L"上次的记录不认识" },
  { L"SDAM 0x714A unreadable (SPMI error)", L"读不到启动失败次数" },
  { L"Raw 0x714A: ", L"记录值 " },
  { L"Count: ", L"失败次数 " },
  { L"ROLLBACK=1", L"正在用上一版" },
  { L"ROLLBACK=0", L"正在用当前版本" },
  { L"LAST_FAIL=1", L"上次启动失败" },
  { L"LAST_FAIL=0", L"上次启动正常" },
  { L"State: ", L"状态：" },
  { L"Clean / Idle (0 failed attempts)", L"正常，没有失败" },
  { L"Armed (1 fail -> rollback next)", L"失败过 1 次，再失败就启动上一版" },
  { L"Tripped (>=2 fails -> halt next)", L"失败过 2 次，下次会停住" },
  { L"Rollback active (2 fails -> halt next)", L"正在用上一版，再失败会停住" },
  { L"Halted earlier (count=0, LAST_FAILED)", L"之前停住过" },
  { L"Foreign byte (read-only bypass)", L"不认识，只能查看" },
  { L"Rollback payload: present", L"上一版 macOS：有" },
  { L"Rollback payload: missing", L"上一版 macOS：没有" },
  { L"Diag entry: present", L"诊断模式：有" },
  { L"Diag entry: missing", L"诊断模式：没有" },
  { L"Inspect/clear guard or launch recovery payload", L"macOS 连续启动失败时，可以在这里恢复" },
  { L"Option not available on this ESP/hardware state", L"现在不能用这一项" },
  { L"Clear any failed attempts and launch the selected recovery entry?", L"清零失败次数，并启动选中的系统？" },
  { L"Boot failure counts cleared", L"启动失败次数已清零" },
  { L"ABL fastboot reset failed: ", L"没有重启到 Fastboot：" },

  /* Health */
  { L"Hardware & Boot Health  (Read-Only)", L"硬件与启动状态" },
  { L"SDAM 0x7148 (Restart):   ", L"上次重启原因：" },
  { L"SDAM 0x7149 (BootFlag):  ", L"默认启动设置：" },
  { L"SDAM 0x714A (Guard):     ", L"启动失败记录：" },
  { L"unreadable", L"读不到" },
  { L"Normal", L"正常" },
  { L"Recovery", L"恢复模式" },
  { L"Bootloader (Fastboot)", L"Fastboot" },
  { L"RTC", L"定时开机" },
  { L"dm-verity", L"系统校验失败" },
  { L"Custom/Other", L"其他" },
  { L"(code ", L"(代码 " },
  { L"warm=1", L"热重启" },
  { L"warm=0", L"冷重启" },
  { L"default=", L"默认 " },
  { L"once=", L"只启动一次：" },
  { L"ESP Payloads:  ", L"已安装：" },
  { L"macOS=OK", L"macOS 有" },
  { L"macOS=MISSING", L"macOS 没有" },
  { L"Rollback=OK", L"上一版 macOS 有" },
  { L"Rollback=none", L"上一版 macOS 没有" },
  { L"Maint=OK", L"安装工具 有" },
  { L"Maint=none", L"安装工具 没有" },
  { L"ESP Extras:    ", L"附带文件：" },
  { L"Shell=ESP", L"命令行 有" },
  { L"Shell=FV", L"命令行 有（内置）" },
  { L"Shell=none", L"命令行 没有" },
  { L"PogoFW=OK", L"键盘保护壳文件 有" },
  { L"PogoFW=missing", L"键盘保护壳文件 没有" },
  { L"EE0=yes", L"启动设置 可以修改" },
  { L"EE0=no", L"启动设置 不能修改" },
  { L"Pogo Cover:    ", L"键盘保护壳：" },
  { L"READY & ATTACHED", L"已接上" },
  { L"READY (detached)", L"没有接上" },
  { L"STARTING", L"正在准备" },
  { L"FALLBACK (buttons/USB)", L"不能用，请用按键或 USB 键盘" },
  { L"(reason=", L"(原因 " },
  { L"  (reason=ready)", L"" },
  { L"Power/Batt:    ", L"电源：" },
  { L"batt=yes", L"电池 有" },
  { L"batt=no", L"电池 没有" },
  { L"charger=yes", L"充电器 已接" },
  { L"charger=no", L"充电器 没接" },
  { L"TypeC-VBUS=attached", L"USB 口 有电" },
  { L"TypeC-VBUS=unplugged", L"USB 口 没电" },
  { L"ChargerEx unavailable  |  SPMI ", L"读不到电池    " },
  { L"UEFI Memory:   ", L"内存：" },
  { L" MiB RAM  (", L" MiB  (" },
  { L" MiB free, ", L" MiB 空闲，" },
  { L" MiB BS, ", L" MiB 启动程序在用，" },
  { L" descs)", L" 段)" },
  { L"GetMemoryMap unavailable", L"读不到" },
  { L"Display GOP:   ", L"屏幕：" },
  { L"(pixels/line ", L"(每行像素 " },
  { L"Read-only hardware & boot diagnostics", L"这里只能查看，不会改动任何东西" },
  { L"R: refresh    Tap Back, or Power/Enter/Esc", L"点“返回”，或者按电源键返回" },

  /* Maintenance */
  { L"Maintenance OS  (Self-Contained Linux + Agent Channel)", L"安装、更新与维护" },
  { L"Install, update or maintain (Linux on the ESP)", L"打开安装工具" },
  { L"Launch Maintenance Linux (not staged on ESP)", L"打开安装工具（没有安装）" },
  { L"Payload: Image, initrd.gz, piano.dtb [OK]", L"安装工具已经准备好" },
  { L"Payload: NOT STAGED (build ESP with --maint-from boot-ram-maintenance.img)", L"平板里没有安装工具，需要接电脑安装" },
  { L"A computer reaches it over its USB serial port (maint-session.py)", L"打开以后，可以用 USB 线连接电脑" },
  { L"Safety: storage unmounted by default; 600 s idle watchdog -> fastboot", L"10 分钟没有操作，会自动进入 Fastboot" },
  { L"Boot Maintenance Linux from ESP or enter ABL Fastboot", L"安装、更新和修复都在安装工具里做" },

  /* Mass storage */
  { L"USB Mass Storage Mode  (Confirmation Required)", L"磁盘模式：电脑会把平板当成一块磁盘" },
  { L"WARNING: Exposes RAW UFS LUN 0 (GPT, ESP, macOS, Android) over USB!", L"注意：电脑能直接改写平板里的所有系统和资料！" },
  { L"Host writes can corrupt partitions. Prefer the installer or maintenance Linux.", L"写错会让平板开不了机，平时请用安装工具" },
  { L"Previous USB MSD teardown failed. Fastboot remains suspended.", L"上次没有正常断开，Fastboot 还停着" },
  { L"Fastboot USB yield protocol unavailable.", L"现在不能用磁盘模式" },
  { L"USB MSD and UFS LUN 0 ready.", L"已经准备好" },
  { L"USB MSD protocol or UFS LUN 0 unavailable.", L"现在不能用磁盘模式" },
  { L"Cancel (Return to Tools)", L"取消" },
  { L"CONFIRM: Enable USB Mass Storage (Raw UFS LUN 0)", L"确定，打开磁盘模式" },
  { L"Default is Cancel; explicitly choose CONFIRM to enable", L"选了“确定”才会打开" },
  { L"USB MASS STORAGE ACTIVE  (Raw UFS LUN 0)", L"磁盘模式已打开" },
  { L"Eject/unmount on the host Mac BEFORE exiting!", L"退出以前，请先在电脑上推出这块磁盘！" },
  { L"Press Volume Up or Esc to stop USB Mass Storage", L"推出以后，按音量加键退出" },
  { L"USB Mass Storage active on UFS LUN 0", L"" },
  { L"Volume Up / Esc / Backspace: disconnect and return", L"这一页不能点屏幕，请按音量加键退出" },
  { L"USB MSD refused: fastboot suspend failed (", L"没有打开，Fastboot 停不下来 (" },
  { L"USB MSD teardown failed. Fastboot suspended (", L"没有正常断开，Fastboot 还停着 (" },
  { L"USB MSD result ", L"磁盘模式的结果：" },
  { L". Fastboot resume failed (", L"，Fastboot 没有恢复 (" },
  { L"USB Mass Storage failed (", L"磁盘模式出错 (" },
  { L"). Fastboot resumed.", L")，Fastboot 已恢复" },
  { L"USB Mass Storage stopped cleanly. Fastboot resumed.", L"已经正常断开" },

  /* Shell */
  { L"UEFI Shell  (Local File & Diagnostic Console)", L"命令行" },
  { L"Source: Shell.efi on the ESP", L"用的是平板里的命令行程序" },
  { L"Source: Built-in Firmware Volume (Shell.efi)", L"用的是启动程序自带的命令行" },
  { L"Note: Typing commands requires a USB keyboard or serial console.", L"要接 USB 键盘才能输入，没有键盘请不要打开" },
  { L"Type 'exit' in UEFI Shell to return cleanly to Tools.", L"输入 exit 就会回到这里" },
  { L"Launch UEFI Shell", L"打开命令行" },
  { L"Launch UEFI Shell or return to Tools", L"" },
  { L"UEFI Shell image not found", L"找不到命令行程序" },
  { L"Refused Shell: Pogo teardown failed: ", L"没有打开，键盘保护壳停不下来：" },
  { L"Shell LoadImage failed: ", L"打不开命令行：" },
};

STATIC BOOLEAN PianoWordChar (CHAR16 C)
{
  return (C >= L'0' && C <= L'9') || (C >= L'A' && C <= L'Z') || (C >= L'a' && C <= L'z');
}

/* A phrase starts and ends where a word does: "None" is not in "Nonesuch". */
STATIC VOID PianoToolsTr (CONST CHAR16 *In, CHAR16 *Out, UINTN Count)
{
  UINTN   Used   = 0;
  CHAR16  Before = 0;

  while (*In != 0 && Used + 1 < Count) {
    CONST PIANO_PHRASE  *Best = NULL;
    UINTN               Length = 0;

    for (UINTN i = 0; i < ARRAY_SIZE (mPhrases); ++i) {
      CONST CHAR16  *En = mPhrases[i].En;
      UINTN         n = 0;
      while (En[n] != 0 && En[n] == In[n])
        ++n;
      if (En[n] == 0 && n > Length && !(PianoWordChar (Before) && PianoWordChar (In[0])) &&
          !(PianoWordChar (In[n - 1]) && PianoWordChar (In[n]))) {
        Best   = &mPhrases[i];
        Length = n;
      }
    }
    if (Best == NULL) {
      Before = Out[Used++] = *In++;
      continue;
    }
    for (CONST CHAR16 *Zh = Best->Zh; *Zh != 0 && Used + 1 < Count; )
      Out[Used++] = *Zh++;
    In    += Length;
    Before = In[-1];
  }
  Out[Used] = 0;
}
#endif
