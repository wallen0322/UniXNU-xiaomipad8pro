# SPDX-License-Identifier: BSD-2-Clause-Patent
"""Synthetic files only. No actual firmware, local user lookup, daemon or tablet."""
import hashlib
import importlib.util
import os
from pathlib import Path
import shutil
import struct
import subprocess
import tempfile
import unittest
from unittest import mock

HERE = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location('stage_assets', HERE / 'stage-assets.py')
assets = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(assets)


def sample(root, installed=False):
    image = bytearray(128)
    image[:7] = b'\x7fELF\x02\x01\x01'
    struct.pack_into('<HHI', image, 16, 3, 183, 1)
    struct.pack_into('<Q', image, 32, 64)
    struct.pack_into('<HHH', image, 52, 64, 56, 1)
    struct.pack_into('<II6Q', image, 64, 1, 0, 120, 0, 0, 8, 8, 1)
    files = {assets.IMAGE: image}
    for index, (name, size) in enumerate(assets.PAYLOADS):
        data = bytearray(size)
        struct.pack_into('<I', data, 0x44, index)
        if index == 0:
            data[0x278] = 4
        if name.startswith('1113-'):
            struct.pack_into('<III', data, 0x7d008, int(name[-1]), 0x124ff4, 1111)
        if name == '1014':
            path = b'/data/vendor_de/0/fpdata\0'
            data[0x70:0x70 + len(path)] = path
        files[f'init/payload-{name}.bin'] = data
    for name in assets.SEEDS:
        files[name] = b'calibration fixture'
    for name, data in files.items():
        path = root / ('qtee-storage' if installed and name in assets.SEEDS else '') / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
    return files


class Workspace(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.src, self.dst = self.root / 'original', self.root / 'private package'


class Staging(Workspace):
    def test_only_static_assets_in_both_layouts(self):
        for installed in (False, True):
            src, dst = self.src / str(installed), self.dst.with_name(str(installed))
            files = sample(src, installed)
            data = src / ('qtee-storage' if installed else '') / 'data/vendor_de/0/fpdata'
            forbidden = [src / 'owner', src / 'metadata.v1', data / 'backup_finger_0.so', data / 'auth_token.so']
            for path in forbidden:
                path.write_bytes(b'do not touch')
            opens = []
            original = Path.open

            def record(path, *args, **kwargs):
                opens.append(path)
                return original(path, *args, **kwargs)

            with mock.patch.object(Path, 'open', record):
                assets.stage(src, dst, installed)
            self.assertFalse(set(forbidden).intersection(opens))
            self.assertEqual(len(files), 16)
            self.assertEqual({p.relative_to(dst).as_posix() for p in dst.rglob('*') if p.is_file()}, {*files, 'SHA256SUMS'})
            expected = ''.join(f'{hashlib.sha256(data).hexdigest()}  {name}\n' for name, data in files.items())
            self.assertEqual((dst / 'SHA256SUMS').read_bytes(), expected.encode())
            if os.name == 'posix':
                for path in (dst, *dst.rglob('*')):
                    self.assertEqual(path.stat().st_mode & 0o777, 0o700 if path.is_dir() else 0o600)
            with self.assertRaises(ValueError):
                assets.stage(src, dst, installed)

    def test_no_partial_output(self):
        files = sample(self.src)
        for name, data in files.items():
            path = self.src / name
            path.unlink()
            with self.subTest(name=name), self.assertRaises(FileNotFoundError):
                assets.stage(self.src, self.dst)
            self.assertFalse(self.dst.exists())
            path.write_bytes(data)
        with self.assertRaises(ValueError):
            assets.stage(self.src, self.src / 'private')
        with mock.patch.object(assets, 'private_file', side_effect=OSError('write failed')), self.assertRaises(OSError):
            assets.stage(self.src, self.dst)
        self.assertEqual(list(self.root.iterdir()), [self.src])

    def test_reject_invalid_layout_fields(self):
        files = sample(self.src)
        for name, at in ((assets.IMAGE, 4), (assets.IMAGE, 54), (assets.IMAGE, 96),
                         ('init/payload-1000.bin', 0x278), ('init/payload-1001.bin', 0x44),
                         ('init/payload-1113-asp-0.bin', 0x7d008), ('init/payload-1113-palm-2.bin', 0x7d010),
                         ('init/payload-1014.bin', 0x6c), ('init/payload-1014.bin', 0x70), (assets.SEEDS[0], None)):
            path = self.src / name
            data = bytearray(files[name])
            if at is None:
                data.clear()
            else:
                data[at] ^= 0xff
            path.write_bytes(data)
            with self.subTest(name=name, at=at), self.assertRaises(ValueError):
                assets.stage(self.src, self.dst)
            self.assertFalse(self.dst.exists())
            path.write_bytes(files[name])

    def test_reject_hard_link_and_no_mixed_layouts(self):
        sample(self.src)
        with self.assertRaises(FileNotFoundError):
            assets.stage(self.src, self.dst, True)
        os.link(self.src / assets.SEEDS[0], self.root / 'alias')
        with self.assertRaises(ValueError):
            assets.stage(self.src, self.dst)

    def test_no_symlink_directory(self):
        sample(self.src)
        # Use a real POSIX directory symlink or the equivalent lstat response on Windows.
        if os.name == 'nt':
            original = Path.lstat

            def symlink(path):
                if path == self.src / 'init':
                    return os.stat_result((0o120777, *([0] * 9)))
                return original(path)

            with mock.patch.object(Path, 'lstat', symlink), self.assertRaises(ValueError):
                assets.stage(self.src, self.dst)
            return
        (self.src / 'init').rename(self.root / 'other')
        (self.src / 'init').symlink_to(self.root / 'other')
        with self.assertRaises(ValueError):
            assets.stage(self.src, self.dst)


# Replace only the fixed system locations and OS queries in a scratch copy of
# the Bash script. The closed list, hashing, comparisons and publication run.
FAKE = r'''
piano="$PWD/system"
daemon="$PWD/piano-fpd.sh"
cli="$PWD/piano-fp-cli.sh"
id() { if [[ $# == 1 ]]; then echo 0; else echo 501; fi; }
dscl() { printf 'UniqueID: 501\nGeneratedUID: 12345678-1234-1234-1234-123456789ABC\n'; }
ls() { echo 'fixture without ACL'; }
stat() {
    local file=$3 permission=600 length=0
    if [[ -d $file ]]; then permission=700; else length=$(wc -c < "$file"); fi
    if [[ $2 == %z ]]; then echo "$((length))"; return; fi
    if [[ -e badmode && $file == */init/payload-1001.bin ]]; then permission=666; fi
    echo "0 $permission 1 $((length))"
}
if ! command -v shasum >/dev/null; then shasum() { sha256sum; }; fi
'''


class Install(Workspace):
    def setUp(self):
        super().setUp()
        sample(self.src)
        assets.stage(self.src, self.dst)
        self.base = self.root / 'system/fingerprint'
        self.base.parent.mkdir()
        for tool in ('piano-fpd.sh', 'piano-fp-cli.sh'):
            executable = self.root / tool
            executable.write_text('#!/bin/sh\nexit 1\n')
            executable.chmod(0o755)
        script = (HERE / 'install.sh').read_text()
        start, stop = script.index('piano=/private/'), script.index('fail()')
        self.script = self.root / 'install.sh'
        self.script.write_bytes((script[:start] + FAKE + script[stop:]).encode())

    def run_install(self, ok):
        bash = os.environ.get('TEST_BASH') or shutil.which('bash')
        self.assertTrue(bash, 'Bash required for the simulated tablet install')
        result = subprocess.run([bash, './install.sh', 'fixture', self.dst.name], cwd=self.root,
                                text=True, capture_output=True, timeout=60)
        self.assertEqual(result.returncode == 0, ok, (result.stdout, result.stderr))
        self.assertFalse((self.base.parent / '.fingerprint-install').exists())

    def test_publish_once_retain_seeds_and_refuse_rebinding(self):
        self.run_install(True)
        self.assertEqual((self.base / 'owner').read_bytes(), b'501 12345678-1234-1234-1234-123456789ABC\n')
        seed = self.base / 'qtee-storage' / assets.SEEDS[0]
        seed.write_bytes(b'updated by TA')
        (self.base / 'metadata.v1').write_bytes(b'untouched')
        (self.base / 'owner').write_bytes(b'501 12345678-1234-1234-1234-123456789abc\n')
        self.run_install(True)
        (self.base / 'owner').write_bytes(b'503 12345678-1234-1234-1234-123456789ABC\n')
        self.run_install(False)
        self.assertEqual(seed.read_bytes(), b'updated by TA')
        self.assertEqual((self.base / 'metadata.v1').read_bytes(), b'untouched')
        self.assertTrue((self.base / 'owner').read_bytes().startswith(b'503 '))

    def test_install_refuses_tampering(self):
        (self.root / 'badmode').touch()
        self.run_install(False)
        (self.root / 'badmode').unlink()
        sums = self.dst / 'SHA256SUMS'
        original = sums.read_bytes()
        sums.write_bytes(original + b'0' * 64 + b'  ../../other\n')
        self.run_install(False)
        sums.write_bytes(original)
        (self.dst / assets.SEEDS[0]).write_bytes(b'altered')
        self.run_install(False)
        self.assertFalse(self.base.exists())


if __name__ == '__main__':
    unittest.main()
