#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-or-later
# Copyright (c) 2026, Leo Zhang. All rights reserved.
"""The first login after an upgrade, with the boot tasks PianoHelper's own table and the kit's manifest name: the real table is
compiled, its system rows are resolved to their sources, and those of this directory run on the model of test_account_agents.py."""
from pathlib import Path
import subprocess
import sys
import tempfile
import tomllib
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import test_account_agents as model  # noqa: E402

ROOT = Path(__file__).resolve().parents[4]
JOBS = ROOT / 'tooling/userland/startup-jobs'


def boot_scripts():
    """The scripts of this directory that PianoHelper starts as root at boot: {source name: its row's flags}."""
    with tempfile.TemporaryDirectory() as folder:
        program = Path(folder) / 'table'
        subprocess.run(['xcrun', 'clang', '-I', JOBS, JOBS / 'test-scheduler.c', '-o', program], check=True, timeout=120)
        rows = [line.split('\t') for line in subprocess.check_output([program, 'inventory'], text=True, timeout=30).splitlines()]
    manifest = tomllib.loads((ROOT / 'configs/userland.toml').read_text())
    source = {file['dest']: file.get('source') for unit in manifest['unit'] if unit['default_on'] for file in unit.get('file', [])}
    started = {source.get(row[11]): int(row[2]) for row in rows if row[0] == 'system' and int(row[2]) & 1}
    return {Path(path).name: flags for path, flags in started.items() if path and Path(path).parent == Path('tooling/userland/icloud')}


class FirstLogin(unittest.TestCase):
    def test_every_agent_is_there_when_the_desktop_comes_up(self):
        scripts = boot_scripts()
        with tempfile.TemporaryDirectory() as folder:
            tablet = model.Tablet(folder, u501=model.seeded())
            if model.AGENTS.name in scripts:
                self.assertEqual(tablet.boot(), 0, tablet.said)
            self.assertEqual(tablet.session(), sorted(model.JOBS))

    def test_only_account_agents_run_at_boot(self):
        self.assertEqual(boot_scripts(), {model.AGENTS.name: 3})   # AT_LOAD | ONLY_ONCE


class ComputerName(unittest.TestCase):
    def test_model_display_strings(self):
        for table in ('k27-adt.toml', 'k273-adt.toml'):
            with self.subTest(table=table), (ROOT / 'configs' / table).open('rb') as stream:
                product = tomllib.load(stream)['adt']['product']['string']
                self.assertEqual(product['product-name'], 'Xiaomi Pad 8 Pro')
                self.assertEqual(product['product-description'], product['product-name'])

    def test_automatic_naming_is_neither_installed_nor_scheduled(self):
        with (ROOT / 'configs/userland.toml').open('rb') as stream:
            units = tomllib.load(stream)['unit']
        sources = {f.get('source') for unit in units for f in unit.get('file', ())}
        self.assertNotIn(model.NAME.relative_to(ROOT).as_posix(), sources)
        self.assertNotIn(model.NAME.stem, (JOBS / 'tasks.h').read_text(encoding='utf-8'))


if __name__ == '__main__':
    unittest.main()
