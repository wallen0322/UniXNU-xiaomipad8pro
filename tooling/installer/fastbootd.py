#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-or-later
"""Restart the tablet into fastbootd, the fastboot in Android's recovery, as `adb reboot fastboot` does: the request in misc that Android's
init writes, and a restart into recovery. Some computers cannot read the bootloader's own fastboot over USB and do read this one.

An installation leaves all that recovery needs: Android's kernel stays in boot_a, whose selector steps aside for a start into recovery
(firmware/selector/bootflag.h), and no installation writes init_boot, vendor_boot, recovery or super. With macOS alone it is there too.

    fastbootd.py            ask for it and restart (tooling/padctl, over USB); refused while the disk is being written
    fastbootd.py restart    only the restart"""
import ctypes
import os
import subprocess
import sys
import time

import board
from layout import CFG, need
from local import LocalFastboot, LocalSerial, no_hold, starts

MISC = '/dev/disk/by-partlabel/misc'
SECTOR = 4096
# bootloader_message (Android's bootable/recovery, bootloader_message.h): command, status, recovery, stage. What follows is not ours.
COMMAND, FIELDS = b'boot-fastboot', 32 + 32 + 768 + 32
RESTART2 = (142, 0xfee1dead, 672274793, 0xa1b2c3d4)   # arm64's reboot(2), its magic numbers and LINUX_REBOOT_CMD_RESTART2


def request(shell, fastboot):
    """Write the request and read it back. Arguments left there for recovery go: they could be those of a wipe."""
    no_hold(shell)
    need(starts(fastboot.marks()) == board.SLOT, '平板下次不是从 A 槽启动，进不了 fastbootd（平板没有改动） / The next start is not slot A, so there is no '
         'fastbootd (nothing was written)', 'home-slot')
    with shell.path(MISC).open('rb') as misc:
        old = misc.read(SECTOR)
    need(len(old) == SECTOR, 'misc 分区读不出来（平板没有改动） / misc cannot be read (nothing was written)', 'misc')
    new = COMMAND.ljust(FIELDS, b'\0') + old[FIELDS:]
    fastboot.writable('misc')
    with shell.path(MISC).open('r+b', buffering=0) as misc:
        need(misc.write(new) == SECTOR, 'misc 没写完整 / misc was not written whole', 'misc')
        os.fsync(misc.fileno())
        misc.seek(0)
        need(misc.read(SECTOR) == new, 'misc 读回的内容不一致 / misc reads back differently', 'misc')


def restart():
    os.sync()
    call, *numbers = RESTART2
    ctypes.CDLL(None, use_errno=True).syscall(ctypes.c_long(call), *map(ctypes.c_ulong, numbers), ctypes.c_char_p(b'recovery'))
    raise OSError(ctypes.get_errno(), 'the kernel did not restart')


def main():
    shell = LocalSerial()
    no_hold(shell)
    need(shell.run('blockdev --getro ' + CFG['disk']) == '1', '平板正在写入，等它完成 / The tablet is writing: wait until it is done', 'busy')
    boot = shell.path('/dev/disk/by-partlabel/boot_a')
    from tablet import TabletInstaller   # late: only this way in needs it
    need(TabletInstaller.android_boot(boot), 'boot_a 里没有安卓的内核，进不了 fastbootd / boot_a has no Android kernel, so there is no fastbootd',
         'no-recovery')
    request(shell, LocalFastboot(shell, CFG['disk']))
    # After the answer has gone over USB.
    subprocess.Popen([sys.executable, __file__, 'restart'], start_new_session=True, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                     stderr=subprocess.DEVNULL)
    print('fastbootd')


if __name__ == '__main__':
    if sys.argv[1:] == ['restart']:
        time.sleep(2)
        restart()
    else:
        main()
