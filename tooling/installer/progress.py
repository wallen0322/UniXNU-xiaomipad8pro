# SPDX-License-Identifier: BSD-2-Clause-Patent
# Copyright (c) 2026 yzddMr6 and contributors
# Origin: https://github.com/yzddmr6/onepluspad-2pro-macos 8ba1bacd308cd8c9f370867ffa0f331450a854c4, tools/installer/setup_server.py (the progress of a transaction).
# Changed: a file of its own.
"""How far an installation or update is: the bytes of each step, the download's rate over the last seconds, the time left."""
import time

GIB = 1 << 30
STEPS = {
    'install': ('check', 'partition', 'download', 'assemble', 'boot'),
    'reinstall-macos': ('check', 'partition', 'download', 'assemble', 'boot'),
    'update': ('check', 'download', 'assemble', 'boot'),
    'new-macos': ('check', 'download', 'assemble', 'boot'),   # an update whose macOS is not the installed one
    'update-installer': ('check', 'download', 'boot'),
    'restore-android': ('check', 'boot', 'partition'),
}
# Nominal sizes and rates are for the ETA only. The bar counts steps and the work reported within them.
NOMINAL_BYTES = dict(check=64 << 20, partition=1 << 30, download=13 * GIB, assemble=24 * GIB, boot=256 << 20)
INSTALLER_DOWNLOAD_BYTES = 96 << 20   # installer.img, sealed to boot_a's size
WRITE_RATE = 300e6
DOWNLOAD_RATE = 20e6
# On the tablet the assembly's 24 GiB take 11 minutes.
ASSEMBLE_RATE = 40e6
# A 25 KB/s link (#428) delivers one of transfer.py's 256 KiB reads in about 10 s: a shorter window reads 0 between them.
RATE_WINDOW = 10
# Under 2 s a step's span is mostly its first request's setup (name, TCP, TLS, then again after the redirect).
RATE_MIN_SPAN = 2


# Only these descriptions and numeric counts go to the screen. Never interpolate a path, URL or log line.
STATUS = {
    'power': ('检查平板', 'Device checks', '检查电量和电源', 'Checking battery and power'),
    'layout': ('检查平板', 'Storage layout', '检查存储空间', 'Checking the partition table and EFI volume'),
    'backup': ('备份', 'Boot backup', '备份原来的启动文件', 'Checking and preserving boot files'),
    'table': ('划分空间', 'Partition table', '给各个系统划分空间，写完再核对一遍', 'Writing and verifying the GPT'),
    'format': ('准备空间', 'EFI system partition', '准备存放启动文件的地方', 'Preparing and mounting the EFI volume'),
    'erase': ('准备空间', 'Storage', '清空要用的空间', 'Clearing partitions'),
    'share': ('准备空间', 'Shared volume', '准备共享空间', 'Formatting the shared volume'),
    'flash': ('启动设置', 'Boot settings', '重置启动设置', 'Initializing NVRAM'),
    'environment': ('检查安装器', 'Installer', '检查安装文件是否完整', 'Checking the installer on the EFI volume'),
    'image': ('下载安装器', 'Installer image', '下载并检查新版安装器', 'Downloading and verifying the installer'),
    'env_files': ('更新安装器', 'Installer', '写入安装文件，再核对一遍', 'Writing and verifying installer files'),
    'scratch': ('准备空间', 'Workspace', '准备临时空间', 'Checking and mounting temporary storage'),
    'clear': ('准备空间', 'macOS space', '清空给 macOS 的空间，再核对一遍', 'Clearing and checking the space macOS is written to'),
    'archives': ('下载驱动', 'Release archives', '下载并检查驱动和启动文件', 'Fetching kernel, extensions and setup files'),
    'apple': ('下载 macOS', 'macOS components', '下载并检查系统文件', 'Fetching and verifying system files'),
    'again': ('下载 macOS', 'macOS components', '有些文件存坏了，正在重新下载', 'Data went wrong on this tablet; downloading those parts again'),
    'memory': ('检查内存', 'Memory', '读到的数据不对，正在检查内存，大约半分钟',
               'This tablet returned wrong data; testing its free memory, about half a minute'),
    'decrypt': ('安装 macOS', 'System images', '解密系统文件，写进平板', 'Decrypting and writing macOS images'),
    'kernel': ('安装 macOS', 'Kernel', '解压系统内核', 'Extracting the kernel'),
    'kexts': ('安装驱动', 'Kernel extensions', '解压驱动', 'Extracting kernel extensions'),
    'setup': ('安装 macOS', 'Setup files', '解压启动文件和自带程序', 'Extracting boot files and userland'),
    'uefi': ('安装 macOS', 'UEFI firmware', '准备开机用的固件', 'Fetching and assembling firmware modules'),
    'overlay': ('设置账户', 'User data', '创建账户，放好自带程序', 'Preparing the account and userland'),
    'volumes': ('安装 macOS', 'System volumes', '创建系统盘并检查', 'Creating and checking APFS volumes'),
    'inventory': ('检查系统', 'System scan', '检查系统里的程序', 'Scanning executables on system volumes'),
    'programs': ('安装程序', 'Userland', '解压并检查自带程序', 'Extracting and scanning programs'),
    'base': ('安装 macOS', 'Kernel cache', '解压并检查系统内核', 'Extracting and verifying the kernel cache'),
    'firmware': ('安装驱动', 'Device firmware', '从平板读取硬件固件', 'Reading firmware from this tablet'),
    'link': ('安装驱动', 'Kernel extensions', '把驱动装进系统', 'Linking kernel extensions'),
    'drivers': ('安装驱动', 'Driver firmware', '复制硬件固件', 'Copying runtime firmware to the EFI tree'),
    'payload': ('启动文件', 'Boot files', '准备启动文件', 'Preparing kernel, device tree and trust cache'),
    'relocate': ('更新 macOS', 'System update', '写入新系统', 'Writing the new system volumes'),
    'shared': ('共享空间', 'Shared volume', '检查共享空间，保存更新信息', 'Checking Shared and saving update data'),
    'userland': ('安装程序', 'Userland', '写入自带程序，再核对一遍', 'Writing and verifying program files'),
    'esp': ('启动文件', 'EFI system partition', '写入启动文件，再核对一遍', 'Writing and verifying boot files'),
    'menu': ('开机菜单', 'Boot menu', '写入开机菜单并检查', 'Syncing files and verifying the menu'),
    'boot': ('启动设置', 'Boot image', '检查启动分区和备份', 'Checking the boot partition and backup'),
    'write': ('写入', 'Partition image', '正在写进平板', 'Writing the partition'),
    'verify': ('核对', 'Partition image', '读出来再核对一遍', 'Reading back and comparing data'),
    'restore': ('恢复安卓', 'Android boot images', '写回安卓的启动文件，再核对一遍', 'Restoring and verifying boot partitions'),
    'finish': ('收尾', 'Finalizing', '保存数据', 'Syncing data and unmounting volumes'),
    'readonly': ('收尾', 'Finalizing', '把存储改回只读', 'Restoring read-only access'),
}

# Each entry is one actual operation. A same-system update only prepares the boot set.
ARCHIVES = ('kernel', 'kexts', 'setup', 'uefi')
BOOT_SET = ('programs', 'base', 'firmware', 'link', 'drivers', 'payload')


def labels(key, done, total, unit):
    zh, en, detail_zh, detail_en = STATUS[key]
    count = ''
    if total or done:
        if unit == 'bytes':
            scale, suffix = (1 << 20, 'MiB') if (total or done) >= 1 << 20 else (1 << 10, 'KiB')
            count = f' · {done / scale:.1f}' + (f' / {total / scale:.1f}' if total else '') + ' ' + suffix
        else:
            count = f' · {done}' + (f' / {total}' if total else '')
    return dict(zh=zh, en=en), dict(zh=detail_zh + count, en=detail_en + count)


def nominal_rate(name):
    return dict(download=DOWNLOAD_RATE, assemble=ASSEMBLE_RATE).get(name, WRITE_RATE)


class Progress:
    """Step states, byte counts and the remaining time of one transaction."""

    def __init__(self, steps, totals, mode=None):
        self.steps = list(steps)
        self.state = {name: 'pending' for name in self.steps}
        self.done = {name: 0 for name in self.steps}
        self.total = {name: totals.get(name, NOMINAL_BYTES.get(name, 1 << 20)) for name in self.steps}
        self.initial_total = dict(self.total)
        self.started = {}
        self.finished = {}
        self.samples = {}
        self.shown = self.fraction = 0.0
        self.measured = False
        self.current = self.status_key = self.stage = self.detail = None
        self.phases = {}
        if mode == 'update':
            self.phases['assemble'] = ARCHIVES + BOOT_SET
        elif 'assemble' in self.steps:
            fresh = 'partition' in self.steps
            account = ('overlay',) if fresh else ()
            copy = () if fresh else ('relocate',)
            self.phases['assemble'] = ('decrypt', *ARCHIVES, *account, 'volumes', 'inventory', *BOOT_SET, *copy)
        if mode == 'update-installer':
            self.phases['boot'] = ('env_files', 'menu', 'finish', 'readonly')
        elif self.steps[-1] == 'boot':
            programs = ('userland',) if mode in ('update', 'new-macos') else ()
            self.phases['boot'] = ('shared', *programs, 'esp', 'menu', 'boot', 'write', 'verify', 'finish', 'readonly')

    def activate(self, name):
        if name not in self.state:
            return
        now = time.monotonic()
        index = self.steps.index(name)
        for earlier in self.steps[:index]:
            if self.state[earlier] != 'done':
                self.state[earlier] = 'done'
                self.done[earlier] = self.total[earlier]
                self.finished.setdefault(earlier, now)
        if self.current != name:
            self.current = name
            self.fraction = 0.0
            self.measured = False
            self.status_key = self.stage = self.detail = None
        self.state[name] = 'active'
        if name not in self.started:
            self.started[name] = (now, self.done[name])
            self.samples[name] = [self.started[name]]

    def update(self, name, done, total):
        if name not in self.state:
            return
        if self.state[name] == 'pending':
            self.activate(name)
        if total:
            self.total[name] = total
        self.done[name] = min(done, self.total[name])
        if total and self.current == name:
            self.measured = True
            self.fraction = self.done[name] / total
        if name != 'download':
            return
        now = time.monotonic()
        samples = self.samples[name]
        samples.append((now, self.done[name]))
        # The first sample kept is the count at the start of any window rate() can still ask for.
        while len(samples) > 1 and samples[1][0] <= now - RATE_WINDOW:
            samples.pop(0)

    def status(self, key, done=0, total=None, unit=None):
        """Report a sub-step without triggering a transaction log write or another ESP mount."""
        if key in ('decrypt', 'kernel') and self.current == 'download':
            self.activate('assemble')
        if key == 'env_files' and 'env_files' in self.phases.get('boot', ()):
            self.activate('boot')
        self.status_key = key
        self.stage, self.detail = labels(key, done, total, unit)
        phases = self.phases.get(self.current, ())
        if total and (unit == 'actions' or key == 'restore'):
            self.fraction = done / total
        elif key in phases:
            completed = phases.index(key) + (min(done / total, 1) if total else 0)
            self.fraction = completed / len(phases)

    def finish(self):
        now = time.monotonic()
        self.current = None
        self.fraction = 0.0
        self.status_key = self.stage = self.detail = None
        for name in self.steps:
            self.state[name] = 'done'
            self.done[name] = self.total[name]
            self.finished.setdefault(name, now)

    def rate(self, name):
        """Bytes a second of a running step. The download's over the last RATE_WINDOW seconds up to now (or since it
        began), so a stall or a slower network shows at once. The local steps report in a few coarse stages, minutes
        apart: their average since they began, the nominal rate until they first move."""
        if name not in self.started:
            return None
        now = time.monotonic()
        began, at_start = self.started[name]
        elapsed = now - began
        if name != 'download':
            return (self.done[name] - at_start) / elapsed if elapsed > 0 and self.done[name] > at_start else nominal_rate(name)
        if elapsed < RATE_MIN_SPAN:
            return None
        start = max(now - RATE_WINDOW, began)
        base = [done for at, done in self.samples[name] if at <= start][-1]
        return (self.done[name] - base) / (now - start)

    def message(self):
        # Steps have different units. Count completed steps plus the measured fraction of the active one.
        now = time.monotonic()
        completed = sum(state == 'done' for state in self.state.values())
        self.shown = max(self.shown, (completed + self.fraction) / len(self.steps))
        eta = 0
        steps = []
        for name in self.steps:
            state = self.state[name]
            est_s = max(5, int(self.initial_total[name] / nominal_rate(name)))
            step = dict(id=name, state=state, est_s=est_s)
            if state == 'done':
                if name in self.started:
                    end_at = self.finished.get(name, now)
                    step['elapsed_s'] = max(0, int(end_at - self.started[name][0]))
                else:
                    step['elapsed_s'] = 0
            else:
                # The running step at its measured rate, those not started at their nominal ones.
                rate = self.rate(name) if state == 'active' else nominal_rate(name)
                remaining = self.total[name] - self.done[name]
                if name == self.current and name != 'download' and not self.measured:
                    remaining *= 1 - self.fraction
                step_rem = remaining / rate if rate else None
                eta = eta + step_rem if eta is not None and step_rem is not None else None
                if state == 'active':
                    step['elapsed_s'] = max(0, int(now - self.started[name][0])) if name in self.started else 0
                    step['step_eta_s'] = None if step_rem is None else int(step_rem)
            if name == 'download' and state == 'active':
                step.update(done_bytes=self.done[name], total_bytes=self.total[name] if self.measured else None,
                            rate_bps=None if rate is None else int(rate))
            steps.append(step)
        return dict(screen='progress', percent=int(100 * self.shown + 1e-9), fraction=self.shown, stage=self.stage,
                    detail=self.detail, eta_s=None if eta is None else int(eta), steps=steps)
