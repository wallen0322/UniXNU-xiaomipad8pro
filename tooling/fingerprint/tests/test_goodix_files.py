# SPDX-License-Identifier: BSD-2-Clause-Patent
"""Synthetic files only. No actual firmware, local user lookup, daemon or tablet."""
import hashlib
import importlib.util
import os
from pathlib import Path
import shutil
import struct
import subprocess
import sys
import tempfile
import unittest

HERE = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location('goodix_files', HERE / 'goodix_files.py')
assets = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(assets)


def elf(rows, sections=()):
    """A 64-bit ARM ELF header with the program headers ROWS, as segments() gives them, and SECTIONS at 4096."""
    head = struct.pack('<7s9xHHIQQQIHHHHHH', assets.ELF64, 3, 183, 1, 0, 64, 4096 if sections else 0, 0, 64, 56, len(rows), 64, len(sections), 0)
    return head + b''.join(struct.pack('<II6Q', kind, 5, offset, address, address, size, size, 4096) for kind, offset, address, size in rows)


def model(path):
    return bytes((i * 3 + len(path)) & 0xff for i in range(251)) * 1300


def library(symbols=None):
    """A libgf_hal.so with the three models among other symbols, 0x10000 further in memory than in the file."""
    data, names, table, at = bytearray(1 << 21), b'\0', bytes(24), 0x8000
    for path, (name, size) in assets.MODELS.items():
        for label, length in ((name + '_len', 4), ((symbols or {}).get(name, name), size)):
            table += struct.pack('<IBBHQQ', len(names), 17, 0, 1, at + 0x10000, length)
            names += label.encode() + b'\0'
            data[at:at + length] = model(path)[:length]
            at += length
    data[0x5000:0x5000 + len(table)], data[0x6000:0x6000 + len(names)] = table, names
    section = lambda kind, place, size, link, step: struct.pack('<IIQQQQIIQQ', 0, kind, 0, 0, place, size, link, 0, 8, step)  # noqa: E731
    sections = [section(0, 0, 0, 0, 0), section(11, 0x5000, len(table), 2, 24), section(3, 0x6000, len(names), 0, 0)]
    head = elf([(1, 0, 0, 0x4000), (1, 0x8000, 0x18000, len(data) - 0x8000)], sections)
    data[:len(head)], data[4096:4096 + 192] = head, b''.join(sections)
    return bytes(data)


def parts():
    """The secure application as Android has it: the header's file and one of each segment, some of which lie in others."""
    rows = [(0, 0, 0, 64 + 56 * 5), (1, 4096, 0, 3000), (1, 8192, 8192, 500), (2, 8292, 8292, 100), (0, 12288, 0, 40)]
    header = elf(rows)
    body = {1: bytes(range(250)) * 12, 2: b'r' * 100 + b'd' * 100 + b'r' * 300, 3: b'd' * 100, 4: b'h' * 40}
    return {'gfpia.mdt': header + b'h' * 40, 'gfpia.b00': header, **{f'gfpia.b{i:02}': data for i, data in body.items()}}


class Workspace(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.src, self.dst = self.root / 'android', self.root / 'private package'
        self.src.mkdir()
        (self.src / 'libgf_hal.so').write_bytes(library())
        for name, data in parts().items():
            (self.src / name).write_bytes(data)

    def take(self):
        return subprocess.run([sys.executable, '-I', HERE / 'goodix_files.py', self.src / 'libgf_hal.so', self.src, self.dst],
                              capture_output=True, text=True, timeout=60)


class Files(Workspace):
    def test_the_private_folder(self):
        result = self.take()
        self.assertEqual(result.returncode, 0, result.stderr)
        found = {p.relative_to(self.dst).as_posix(): p.read_bytes() for p in self.dst.rglob('*') if p.is_file()}
        sums = found.pop('SHA256SUMS').decode()
        self.assertEqual(sums, ''.join(f'{hashlib.sha256(found[name]).hexdigest()}  {name}\n' for name in assets.FILES))
        whole = found.pop(assets.IMAGE)
        self.assertEqual(found, {path: model(path)[:size] for path, (_, size) in assets.MODELS.items()})
        self.assertEqual((len(whole), whole[4096:7096], whole[8192:8692], whole[-40:]),
                         (12328, parts()['gfpia.b01'], parts()['gfpia.b02'], b'h' * 40))
        for path in (self.dst, *self.dst.rglob('*')):
            self.assertEqual(path.stat().st_mode & 0o777, 0o700 if path.is_dir() else 0o600)
        self.assertNotEqual(self.take().returncode, 0)   # an existing folder is never replaced

    def test_nothing_is_written_when_a_part_is_missing_or_of_another_size(self):
        for name, data in parts().items():
            for other in (None, data[:-1] if name != 'gfpia.mdt' else data[:80]):
                (self.src / name).unlink()
                if other is not None:
                    (self.src / name).write_bytes(other)
                with self.subTest(name=name, bytes=other and len(other)):
                    self.assertNotEqual(self.take().returncode, 0)
                    self.assertFalse(self.dst.exists())
                (self.src / name).write_bytes(data)

    def test_a_library_without_a_model(self):
        name = '__asp_CAP_T_2_bin'
        with self.assertRaisesRegex(ValueError, 'has not models/cap-t.bin'):
            assets.models(library({name: '__asp_Cap_X_2_bin'}))
        whole = library()
        for data in (b'', whole[:63], b'\x7fELF\x01' + whole[5:], whole[:4096]):
            with self.assertRaises(ValueError):
                assets.models(data)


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
    if [[ -e badmode && $file == */models/cap-t.bin ]]; then permission=666; fi
    echo "0 $permission 1 $((length))"
}
if ! command -v shasum >/dev/null; then shasum() { sha256sum; }; fi
'''


class Install(Workspace):
    def setUp(self):
        super().setUp()
        self.assertEqual(self.take().returncode, 0)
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

    def test_publish_once_retain_calibration_and_refuse_rebinding(self):
        self.run_install(True)
        self.assertEqual((self.base / 'owner').read_bytes(), b'501 12345678-1234-1234-1234-123456789ABC\n')
        seed = self.base / 'qtee-storage/data/vendor_de/0/fpdata/gf_calibration.so'
        seed.write_bytes(b'updated by TA')
        (self.base / 'metadata.v1').write_bytes(b'untouched')
        (self.base / 'owner').write_bytes(b'501 12345678-1234-1234-1234-123456789abc\n')
        self.run_install(True)
        (self.base / 'owner').write_bytes(b'503 12345678-1234-1234-1234-123456789ABC\n')
        self.run_install(False)
        self.assertEqual(seed.read_bytes(), b'updated by TA')
        self.assertEqual((self.base / 'metadata.v1').read_bytes(), b'untouched')
        self.assertTrue((self.base / 'owner').read_bytes().startswith(b'503 '))

    def test_the_installers_folder_gets_its_owner(self):
        self.run_install(True)
        (self.base / 'owner').unlink()
        self.run_install(True)
        self.assertEqual((self.base / 'owner').read_bytes(), b'501 12345678-1234-1234-1234-123456789ABC\n')

    def test_install_refuses_tampering(self):
        (self.root / 'badmode').touch()
        self.run_install(False)
        (self.root / 'badmode').unlink()
        sums = self.dst / 'SHA256SUMS'
        original = sums.read_bytes()
        sums.write_bytes(original + b'0' * 64 + b'  ../../other\n')
        self.run_install(False)
        sums.write_bytes(original)
        (self.dst / 'models/palm.bin').write_bytes(bytes(298120))
        self.run_install(False)
        self.assertFalse(self.base.exists())


if __name__ == '__main__':
    unittest.main()
