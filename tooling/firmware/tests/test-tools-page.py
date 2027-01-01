#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
"""The boot menu's Tools pages and the start picture, on the host.

  - every character of the menu's texts has its glyph (bake-guard-font.py --check);
  - tools_page.c drives Menu.c, PianoTools.c and the loop of Main.c as setup-mu.sh stages them. It needs the checkouts of a firmware build
    (UNIXNU_RESEARCH, else unixnu-research) and is skipped without them;
  - the default start picture is the macOS logo where the macOS start draws it (needs Pillow).

test-tools-page.py --pictures DIR also writes the pages as PNG files (needs Pillow).
"""
import os
import platform
import re
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
RESEARCH = Path(os.environ.get('UNIXNU_RESEARCH') or ROOT / 'unixnu-research')
PACKAGE = RESEARCH / 'UniXNU/package/UniXNUPkg'
LIB = PACKAGE / 'Library/UniXNULib'
PICTURES = None


class ToolsPage(unittest.TestCase):
    def test_glyphs(self):
        subprocess.run([sys.executable, '-B', ROOT / 'tooling/firmware/bake-guard-font.py', '--check'], check=True)

    def test_pages(self):
        mde = next(iter(sorted((RESEARCH / 'UniXNU/out/feeds').glob('mu_basecore-*/MdePkg'))), None)
        staged = LIB / 'PianoPicker/guard/PianoToolsPage.inc'
        if platform.machine() != 'arm64' or mde is None or not staged.is_file():
            self.skipTest('needs an arm64 host and the checkouts of a firmware build')
        bridge = (ROOT / 'firmware/bootmenu/guard/PianoBridge.inc').read_text()
        idle = re.search(r'#define PIANO_TOOLS_IDLE_SECONDS (\d+)', bridge)[1]
        with tempfile.TemporaryDirectory() as tmp:
            tmp = Path(tmp)
            (tmp / 'PianoPicker').mkdir()
            (tmp / 'PianoPicker/touch').symlink_to(ROOT / 'firmware/bootmenu/touch')
            # The selector's record is at an address of the tablet.
            menu = (LIB / 'Menu.c').read_text()
            self.assertEqual(menu.count('(volatile UINT64 *)UEFI_PICKER_RECORD_ADDRESS'), 1)
            (tmp / 'Menu.c').write_text(menu.replace('(volatile UINT64 *)UEFI_PICKER_RECORD_ADDRESS',
                                                     '({ extern UINT64 selector_record[]; selector_record; })'))
            # The loop of the start menu, without the log and the guard's disk access before it.
            loop = (LIB / 'Main.c').read_text()
            (tmp / 'loop.c').write_text(
                '#include "Internal.h"\n#include "PianoPicker/piano_tools_logic.h"\n#include "PianoPicker/touch/confirm.h"\n'
                '#include "piano_gh_wdt.h"\n'
                'EFI_STATUS PianoMenuBegin (UNIXNU_CONFIG *Config, UNIXNU_UI *Ui);\nEFI_STATUS PianoTerminal (BOOLEAN ForceFastboot);\n'
                'EFI_STATUS PianoStart (EFI_HANDLE Image, UNIXNU_CONFIG *Config, UNIXNU_ENTRY *Entry, UINTN Index);\n'
                + loop[loop.index('EFI_STATUS\nEFIAPI\nUniXNURun ('):])
            subprocess.run(
                [os.environ.get('CC', 'cc'), '-std=gnu11', '-fshort-wchar', '-fno-builtin', '-Wall', '-Werror',
                 '-Wno-unused-function', '-O1', '-g', '-fsanitize=address,undefined', '-fno-sanitize-recover=all',
                 '-DPIANO_TOOLS_UNIXNULIB', '-DPIANO_GH_WDT_HOST', f'-DIDLE_SECONDS={idle}',
                 *(f'-I{d}' for d in (LIB, tmp, PACKAGE / 'Include', mde / 'Include', mde / 'Include/AArch64')),
                 tmp / 'Menu.c', LIB / 'PianoTools.c', LIB / 'PianoPicker/piano_tools_logic.c', tmp / 'loop.c',
                 Path(__file__).with_name('tools_page.c'), '-o', tmp / 'tools_page'], check=True)
            subprocess.run([tmp / 'tools_page', *([tmp] if PICTURES else [])], check=True)
            if PICTURES:
                from PIL import Image
                for page in sorted(tmp.glob('*.bgrx')):
                    Image.frombytes('RGB', (3200, 2136), page.read_bytes(), 'raw', 'BGRX').save(
                        PICTURES / (page.stem + '.png'))

    def test_start_picture(self):
        try:
            from PIL import Image
        except ImportError:
            self.skipTest('needs Pillow')
        logo = ROOT / 'tooling/installer/boot-logo.pblg'
        with tempfile.TemporaryDirectory() as tmp:
            header = Path(tmp) / 'logo.h'
            subprocess.run([sys.executable, '-B', ROOT / 'tooling/firmware/bake-splash-logo.py', '--input', logo,
                            '--output', header, '--size', '360'], check=True, stdout=subprocess.DEVNULL)
            rgb = bytes(int(b, 16) for b in re.findall(r'0x([0-9a-fA-F]{2})\b', header.read_text()))
        square = Image.frombytes('RGB', (360, 360), rgb)
        # BootManager.c centres the square. BootLogoPlace (firmware/patches/darwinboot) has the logo at 1520, 970.
        left, top, right, bottom = Image.frombytes('L', (153, 188), logo.read_bytes()[32:]).getbbox()
        x, y = 1520 - (3200 - 360) // 2, 970 - (2136 - 360) // 2
        self.assertEqual(square.getbbox(), (x + left, y + top, x + right, y + bottom))
        self.assertTrue(all(r == g == b for r, g, b in zip(rgb[::3], rgb[1::3], rgb[2::3])))


if __name__ == '__main__':
    if sys.argv[1:2] == ['--pictures']:
        PICTURES = Path(sys.argv[2])
        PICTURES.mkdir(parents=True, exist_ok=True)
        del sys.argv[1:3]
    unittest.main()
