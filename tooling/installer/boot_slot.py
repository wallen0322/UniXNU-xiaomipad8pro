# SPDX-License-Identifier: BSD-2-Clause-Patent
# Copyright (c) 2026 yzddmr6
# Origin: https://github.com/yzddmr6/onepluspad-2pro-macos 8ba1bacd308cd8c9f370867ffa0f331450a854c4, tools/installer/boot_slot.py.
# Changed: paths and names, and leave().
"""Mark slot A as started successfully in the GPT that holds boot_a. fastboot flash clears the mark, a partition
written directly keeps whatever it had, and only Android sets it: without it ABL starts slot A 7 times and then stops in
fastboot.

A table that marks neither slot active, or both, gets slot A as its one active slot when the bootloader started from A: the
installation has just written boot_a and read it back. Only then boot_b's entry changes too, by its active bit; boot_b does not.

The installer environment runs this file, `boot_slot.py ESP_DEVICE`. In both copies of the table it changes the eight A/B
bits of boot_a's entry, that bit of boot_b's and the two CRCs over them, or nothing at all.

`boot_slot.py home` has the bootloader go back to slot A when the installer was started from boot_b (tooling/padctl): any restart then leads
to slot A, and the installer finds the slots as it wants them.

`boot_slot.py state` tells the computer which tablet this is and how its slots stand, before anything is copied. It only reads."""
from collections import namedtuple
from contextlib import closing
from dataclasses import dataclass
import hashlib
import json
import mmap
import os
import re
import struct
import sys
import zlib

import board
from layout import CFG, need
import local
from local import ABL_CMDLINE, HOLD, SUCCESSFUL, UNBOOTABLE, LocalFastboot, LocalSerial, cmdline_words, no_hold

TOOL = '/opt/piano/src/tooling/installer/boot_slot.py'
ESP_MOUNT = '/run/boot-slot-esp'
SAVED = 'EFI/UniXNU/Installer/backup/lun4-gpt'
FAILED = '/run/piano/home-failed'   # why go_home() did not do it
# UEFI 2.10, tables 5.5 and 5.6.
HEADER = struct.Struct('<8sIIIIQQQQ16sQIII')
Header = namedtuple('Header', 'signature revision size crc reserved lba other first last guid entries count entry_size '
                              'entries_crc')
ENTRY = struct.Struct('<16s16sQQQ72s')
Entry = namedtuple('Entry', 'kind guid first last attributes name')
# Byte 6 of the attributes, ABL's A/B bits (edk2 QcomModulePkg, PartitionTableUpdate.h): priority 48-49, active 50,
# retries left 51-53, successful 54, unbootable 55. MARKED is what fastboot flash leaves, 0x3F, and successful.
SLOT = 48 + 6
MARKED = 0x7F
ACTIVE = 1 << 50
INSTALLER_MARK = b'piano.installer=1'   # on the installer's kernel command line (tablet.py)
WARNING = '''WARNING boot_a is not marked as started successfully: {}.
The installation is complete and the tablet starts as usual, but without the mark the bootloader starts slot A only 7 times.
If the tablet later stops in fastboot, run: fastboot --set-active=a && fastboot reboot
没能把 boot_a 标记为“启动成功”。安装已完成，平板照常启动，但没有这个标记时引导程序只启动 A 槽 7 次。
以后如果停在 fastboot，运行：fastboot --set-active=a && fastboot reboot'''
INACTIVE = 'WARNING slot A is not the one active slot'
NOT_ACTIVE = INACTIVE + ''': {}.
Everything is written, but the bootloader may not start slot A. Restart into fastboot and run on a computer:
fastboot --set-active=a && fastboot reboot
没能把 A 槽设为唯一的启动槽。安装内容已全部写入，但引导程序可能不启动 A 槽。
请重启到 fastboot，在电脑上运行：fastboot --set-active=a && fastboot reboot'''
DAMAGED = ('Do not restart or power off the tablet: {}. The other copy of the partition table is complete. Report this in an '
           'issue. 不要重启或关机：分区表有一份没能恢复，另一份完整，请提 Issue。')


class Damaged(Exception):
    """A copy of the table does not read back as it was before."""


class Disk:
    """Whole sectors of a block device. O_DIRECT takes both directions past the page cache, which BLKFLSBUF does not
    promise: it leaves pages in use. fsync then has the device write out its own cache."""

    def __init__(self, path, sector):
        self.sector = sector
        self.fd = os.open(path, os.O_RDWR | os.O_DIRECT)

    def close(self):
        os.close(self.fd)

    def read(self, lba, count):
        # O_DIRECT needs an aligned buffer; an anonymous mapping starts on a page.
        with mmap.mmap(-1, count * self.sector) as buffer:
            need(os.preadv(self.fd, [buffer], lba * self.sector) == len(buffer), f'short read at sector {lba}')
            return buffer[:]

    def write(self, lba, data):
        with mmap.mmap(-1, len(data)) as buffer:
            buffer[:] = data
            need(os.pwrite(self.fd, buffer, lba * self.sector) == len(data), f'short write at sector {lba}')

    def flush(self):
        os.fsync(self.fd)


@dataclass(frozen=True)
class Copy:
    """One of the two copies of the table: the sector of its header and the sectors of its entries."""
    header: bytes
    entries: bytes

    @property
    def fields(self):
        return Header._make(HEADER.unpack_from(self.header))

    def runs(self):
        return (self.fields.entries, self.entries), (self.fields.lba, self.header)

    def find(self, name):
        """(number, entry) of the only partition called NAME."""
        size = self.fields.entry_size
        entries = [Entry._make(ENTRY.unpack_from(self.entries, i * size)) for i in range(self.fields.count)]
        found = [(number, e) for number, e in enumerate(entries, 1)
                 if e.name.decode('utf-16-le', 'replace').split('\0')[0] == name]
        need(len(found) == 1, f'the GPT has {len(found)} partitions named {name}')
        return found[0]

    def slot_offset(self, number):
        return (number - 1) * self.fields.entry_size + SLOT

    def slot(self, number):
        return self.entries[self.slot_offset(number)]

    def with_slots(self, values):
        """This copy with the slot byte of each partition number in VALUES."""
        entries = bytearray(self.entries)
        for number, value in values.items():
            entries[self.slot_offset(number)] = value
        header = bytearray(self.header)
        struct.pack_into('<I', header, 88, zlib.crc32(entries[:self.fields.count * self.fields.entry_size]))
        struct.pack_into('<I', header, 16, header_crc(header, self.fields.size))
        return Copy(bytes(header), bytes(entries))

    def others(self, numbers):
        """Every byte but the two CRCs and the slot bytes of the partitions NUMBERS."""
        entries = bytearray(self.entries)
        for number in numbers:
            entries[self.slot_offset(number)] = 0
        return self.header[:16], self.header[20:88], self.header[92:], bytes(entries)


def header_crc(header, size):
    return zlib.crc32(header[:16] + bytes(4) + header[20:size])


def read_copy(disk, lba):
    """The copy whose header is at LBA, with both its CRCs checked."""
    header = disk.read(lba, 1)
    h = Header._make(HEADER.unpack_from(header))
    need(h.signature == b'EFI PART' and HEADER.size <= h.size <= disk.sector and h.crc == header_crc(header, h.size) and
         h.lba == lba and h.entry_size >= ENTRY.size, f'the GPT header at sector {lba} is damaged')
    size = h.count * h.entry_size
    entries = disk.read(h.entries, -(-size // disk.sector))
    need(h.entries_crc == zlib.crc32(entries[:size]), f'the GPT entries at sector {h.entries} are damaged')
    return Copy(header, entries)


def write_copy(disk, copy, numbers):
    """Write the sectors of COPY that the slot bytes of the partitions NUMBERS and the CRCs are in."""
    for at in sorted({copy.slot_offset(number) // disk.sector for number in numbers}):
        disk.write(copy.fields.entries + at, copy.entries[at * disk.sector:(at + 1) * disk.sector])
    disk.write(copy.fields.lba, copy.header)
    disk.flush()


def put_back(disk, copies, numbers):
    for copy in copies:
        try:
            write_copy(disk, copy, numbers)
            same = read_copy(disk, copy.fields.lba) == copy
        except (OSError, ValueError):
            same = False
        if not same:
            raise Damaged(f'the partition table copy at sector {copy.fields.lba} could not be put back')


def both_copies(disk):
    """(backup, primary), which hold the same and do not overlap."""
    primary = read_copy(disk, 1)
    backup = read_copy(disk, primary.fields.other)
    need(backup.fields.other == 1, 'the two GPT headers do not point at each other')
    need(backup.entries == primary.entries, 'the two copies of the GPT differ')
    sectors = [lba + i for copy in (backup, primary) for lba, data in copy.runs() for i in range(len(data) // disk.sector)]
    need(len(set(sectors)) == len(sectors), 'the two copies of the GPT overlap')
    return backup, primary


def change(disk, copies, values):
    """Give the partitions in VALUES their slot bytes in COPIES, (backup, primary) of DISK. A ValueError leaves the table as it was."""
    backup, primary = copies
    undo = []
    try:
        # One copy at a time, each read back before the other is touched; the first again once both are written.
        for copy, write in ((backup, True), (primary, True), (backup, False)):
            # The copy in doubt goes back first, while the other one is complete.
            undo = [copy] + [c for c in undo if c is not copy]
            if write:
                write_copy(disk, copy.with_slots(values), values)
            now = read_copy(disk, copy.fields.lba)
            need(all(now.slot(n) == value for n, value in values.items()) and now.others(values) == copy.others(values),
                 f'the GPT copy at sector {copy.fields.lba} reads back differently')
    except Exception as error:
        put_back(disk, undo, values)
        raise ValueError(f'{error}; the partition table was put back as it was') from error


def mark(disk, boot_a, keep, started=''):
    """Mark BOOT_A, (number, first sector, last sector) as the kernel has it, in both copies of DISK's table, after
    KEEP(copies) has saved them. STARTED is the slot suffix the bootloader gave the kernel. Returns what was done, '' when nothing was
    written. A ValueError leaves the table as it was."""
    copies = both_copies(disk)
    primary = copies[1]
    number, entry = primary.find('boot_a')
    need((number, entry.first, entry.last) == boot_a, 'boot_a is elsewhere in the GPT than the kernel has it')
    other, entry_b = primary.find('boot_b')
    a, b = (bool(e.attributes & ACTIVE) for e in (entry, entry_b))
    if not a and local.starts(dict(a=primary.slot(number), b=primary.slot(other))) == 'a':
        return ''   # leave(): A has the mark already, and the bootloader makes it the active one with all its tries
    need(a or not b, 'slot B is the active one')
    need((a and not b) or started == '_a', 'the table marks ' + ('both slots' if b else 'neither slot') + ' active, and the bootloader does '
         'not say that it started slot A')
    values = {number: MARKED, **({other: primary.slot(other) & ~(ACTIVE >> 48)} if b else {})}
    if all(primary.slot(n) == value for n, value in values.items()):
        return ''
    keep(copies)
    change(disk, copies, values)
    return 'marked as started successfully' + ('' if a and not b else ' and made the one active slot')


def leave(disk, slot):
    """Mark SLOT, 'a' or 'b', the active one, as not to be started again, in both copies of DISK's table. Its firmware has just started this
    installer. At the next start the bootloader finds the mark and goes to the other slot, which must have started successfully.

    Nothing else is changed here, and no slot is made active by this program: on this tablet that takes the A/B bits, the types of every pair of
    partitions (ABL and the trusted system among them) and the boot LUN with XBL, together. With the bits alone the bootloader finds that they
    do not fit ("Boot lun: %x and BootableSlot: %s do not match") and stays in fastboot. It changes all of them itself (SetActiveSlot), for a
    slot that is unbootable or out of tries. A power cut before, between or after these writes leaves a table it can start from.

    Returns whether anything was written. A ValueError leaves the table as it was."""
    copies = both_copies(disk)
    primary = copies[1]
    other = 'ba'['ab'.index(slot)]
    numbers = {name: primary.find('boot_' + name)[0] for name in 'ab'}
    marks = {name: primary.slot(number) for name, number in numbers.items()}
    need([name for name, mark in marks.items() if mark & local.ACTIVE] == [slot], f'slot {slot} is not the one active slot')
    need(marks[other] & (SUCCESSFUL | UNBOOTABLE) == SUCCESSFUL,
         f'slot {other} is not marked as started successfully, so the bootloader would not go back to it')
    value = marks[slot] & ~SUCCESSFUL | UNBOOTABLE
    need(local.starts({**marks, slot: value}) == other, f'the bootloader would not go back to slot {other}')
    if marks[slot] == value:
        return False
    change(disk, copies, {numbers[slot]: value})
    return True


def keep_on_esp(shell, esp_device, disk, sector, copies):
    """Save the sectors of COPIES on the ESP, each run in a file named after its first sector, and read them back. DISK, which
    they are from, is opened to writes with the ESP's: an environment may start with every disk read-only."""
    shell.run(f'blockdev --setrw {disk} && blockdev --setrw {CFG["disk"]} && mkdir -p {ESP_MOUNT} && '
              f'mount -t vfat -w {esp_device} {ESP_MOUNT}', quiet=True)
    try:
        directory = shell.path(ESP_MOUNT) / SAVED
        directory.mkdir(parents=True, exist_ok=True)
        for lba, data in (run for copy in copies for run in copy.runs()):
            path = directory / f'sector-{lba}.bin'
            with path.open('wb') as stream:
                stream.write(data)
                stream.flush()
                os.fsync(stream.fileno())
            with closing(Disk(path, sector)) as saved:
                need(saved.read(0, len(data) // sector) == data, f'{path.name} reads back differently')
    finally:
        shell.run(f'sync; umount {ESP_MOUNT}', quiet=True)


def boot_disk(shell, name='boot_a'):
    """(disk, its sector size, (number, first sector, last sector)) of the partition NAME as the kernel has it."""
    node = LocalFastboot(shell, CFG['disk']).sysfs(name)
    uevent = dict(line.split('=', 1) for line in (node / 'uevent').read_text().splitlines())
    disk = re.sub(r'\d+$', '', uevent['DEVNAME'])
    sector = int(shell.path(f'/sys/class/block/{disk}/queue/logical_block_size').read_text())
    # sysfs counts in 512-byte units whatever the disk's sector size.
    first, count = (int((node / key).read_text()) * 512 // sector for key in ('start', 'size'))
    return disk, sector, (int(uevent['PARTN']), first, first + count - 1)


def started_slot(shell):
    """The slot suffix the bootloader gave this kernel, '' when it gave none."""
    cmdline = shell.path(ABL_CMDLINE)
    return cmdline_words(cmdline.read_text()).get('androidboot.slot_suffix', '') if cmdline.is_file() else ''


def mark_live(shell, esp_device):
    """mark() on the disk the kernel has boot_a on."""
    name, sector, boot_a = boot_disk(shell)
    started = started_slot(shell)
    with closing(Disk(shell.path('/dev/' + name), sector)) as disk:
        return mark(disk, boot_a, lambda copies: keep_on_esp(shell, esp_device, '/dev/' + name, sector, copies), started)


def starts_a(shell):
    """Whether the bootloader starts slot A next, by the table alone. An active slot A without a try left is one it does not start."""
    try:
        return local.starts(LocalFastboot(shell, CFG['disk']).marks()) == 'a'
    except Exception:
        return False


def request(channel, esp_device):
    """Run this file in the installer environment behind CHANNEL: None when boot_a is marked, 'inactive' when the bootloader may not start
    slot A, 'unmarked' when it does without the mark. A RuntimeError means a damaged table, with the tablet kept running."""
    report = channel.run(f'python3 {TOOL} {esp_device}')
    print(report, flush=True)
    return 'inactive' if report.startswith(INACTIVE) else 'unmarked' if report.startswith('WARNING') else None


def main(shell, esp_device):
    hold = shell.path(HOLD)
    if hold.exists():
        sys.exit(hold.read_text())
    try:
        done = mark_live(shell, esp_device)
        print(f'boot_a {done} in both copies of the GPT; the sectors before are on the ESP in {SAVED}'
              if done else 'boot_a is already marked as started successfully; the GPT was not written')
    except Damaged as error:
        hold.write_text(DAMAGED.format(error))
        sys.exit(hold.read_text())
    except Exception as error:
        print((WARNING if starts_a(shell) else NOT_ACTIVE).format(error))


def carried(path):
    """Whether the boot partition at PATH holds the installer."""
    with path.open('rb') as stream:
        page = stream.read(4096)
    return page.startswith(b'ANDROID!') and INSTALLER_MARK in page


def go_home(shell):
    """Have the bootloader start board.SLOT again when this installer was started from the other slot. Whatever goes wrong is left in FAILED,
    which stops an installation (tablet.py connect()): the slot this tablet starts from is then not known to be the one that is written."""
    other = 'ba'['ab'.index(board.SLOT)]
    failed = shell.path(FAILED)
    failed.unlink(missing_ok=True)
    try:
        no_hold(shell)
        slots = LocalFastboot(shell, CFG['disk'])
        if not carried(shell.path(f'/dev/disk/by-partlabel/boot_{other}')) or other not in slots.table_slots():
            print(f'the installer was not started from slot {other}; the GPT was not written')
            return
        name, sector, _ = boot_disk(shell)
        closed = shell.run(f'blockdev --getro /dev/{name}').strip() != '0'
        shell.run(f'blockdev --setrw /dev/{name}')
        try:
            with closing(Disk(shell.path('/dev/' + name), sector)) as disk:
                done = leave(disk, other)
        finally:
            if closed:
                shell.run(f'blockdev --setro /dev/{name}')
        need(local.starts(slots.marks()) == board.SLOT, f'the table does not show that slot {board.SLOT} starts next')
    except Damaged as error:
        shell.path(HOLD).write_text(DAMAGED.format(error))
        sys.exit(shell.path(HOLD).read_text())
    except Exception as error:
        failed.write_text(f'{error}\n')
        sys.exit(f'the bootloader was not told to go back to slot {board.SLOT}: {error}')
    print(f'slot {other} ' + ('is now' if done else 'was already') + f' marked as unbootable: the bootloader goes back to slot {board.SLOT}')


def state(shell):
    """What a computer checks the installer it talks to by (tooling/padctl/install.go meet): the tablet, by the hash of its serial number that
    the computer keeps too; the slot the bootloader started it from, and the one that starts next; why nothing may go on, if so; and the sum of
    the boot partition it may have written."""
    def text(name):
        path = shell.path(name)
        return path.read_text().strip() or name if path.exists() else ''
    slots, other = LocalFastboot(shell, CFG['disk']), 'ba'['ab'.index(board.SLOT)]
    with shell.path(f'/dev/disk/by-partlabel/boot_{other}').open('rb') as stream:
        digest = hashlib.file_digest(stream, 'sha256').hexdigest()
    return dict(tablet=hashlib.sha256(slots.serialno().encode()).hexdigest()[:12], started=started_slot(shell).removeprefix('_'),
                next=local.starts(slots.marks()) or '', stopped=text(HOLD) or text(FAILED), target=digest)


if __name__ == '__main__':
    if sys.argv[1] == 'home':
        go_home(LocalSerial())
    elif sys.argv[1] == 'state':
        print(json.dumps(state(LocalSerial())))
    else:
        main(LocalSerial(), sys.argv[1])
