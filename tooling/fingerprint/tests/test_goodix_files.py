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
dscl() {
    if [[ $2 == -list ]]; then printf '_mbsetupuser 248\nnobody -2\nroot 0\n'; cat "$PWD/accounts"; return; fi
    printf 'UniqueID: 501\nGeneratedUID: 12345678-1234-1234-1234-123456789ABC\n'
}
# The power goes before step $CUT of those that change the disk.
steps=0
step() { steps=$((steps + 1)); [[ $steps != "${CUT:-}" ]] || kill -9 $$; }
mkdir() { step; command mkdir "$@"; }
mv() { step; command mv "$@"; }
head() { step; command head "$@"; }
rm() { step; command rm "$@"; }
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


class Prepared(Workspace):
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


class Install(Prepared):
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


class Missing(Prepared):
    """install.sh --missing, as piano-update runs it at a start of macOS."""
    OWNER = b'501 12345678-1234-1234-1234-123456789ABC\n'

    def setUp(self):
        super().setUp()
        self.accounts('owner 501')

    def accounts(self, *lines):
        (self.root / 'accounts').write_text(''.join(line + '\n' for line in lines))

    def place(self, cut=None):
        bash = os.environ.get('TEST_BASH') or shutil.which('bash')
        result = subprocess.run([bash, './install.sh', '--missing', self.dst.name], cwd=self.root, text=True, capture_output=True,
                                timeout=60, env={**os.environ, 'CUT': str(cut or '')})
        return result.returncode, result.stdout + result.stderr

    def look(self, folder=None):
        """{path: (bytes, mode, time of the last change)} of the sensor's folder."""
        folder = folder or self.base
        return {p.relative_to(folder).as_posix(): (p.read_bytes() if p.is_file() else None, p.stat().st_mode, p.stat().st_mtime_ns)
                for p in folder.rglob('*')} if folder.exists() else None

    def whole(self):
        return all((self.base / name).is_file() and (self.base / name).read_bytes() == (self.dst / name).read_bytes() for name in assets.FILES)

    def enrolled(self, owner=b'501 12345678-1234-1234-1234-123456789ABC\n'):
        """A tablet whose fingers are enrolled: what belongs to its user, and what the sensor's program wrote."""
        self.assertEqual(self.place()[0], 0)
        theirs = {'owner': owner, 'metadata.v1': b'fingers', 'qtee-storage/data/vendor_de/0/fpdata/gf_calibration.so': b'calibration',
                  'qtee-storage/persist/data/template': b'template'}
        for name, data in theirs.items():
            (self.base / name).write_bytes(data)
        return theirs

    def test_an_update_from_before_the_sensor(self):
        code, said = self.place()
        self.assertEqual((code, self.whole()), (0, True), said)
        self.assertEqual((self.base / 'owner').read_bytes(), self.OWNER)
        for path in (self.base, *self.base.rglob('*')):
            self.assertEqual(path.stat().st_mode & 0o777, 0o700 if path.is_dir() else 0o600, path)
        self.assertTrue((self.base / 'qtee-storage/data/vendor_de/0/fpdata').is_dir())
        self.assertTrue((self.base / 'qtee-storage/persist/data').is_dir())
        before = self.look()
        self.assertEqual((self.place()[0], self.look()), (0, before))

    def test_a_whole_set_stays_as_it_is(self):
        for owner in (self.OWNER, b'502 another account\n'):
            with self.subTest(owner):
                self.enrolled(owner)
                before = self.look()
                self.assertEqual((self.place()[0], self.look()), (0, before))
                shutil.copytree(self.dst, self.root / 'kept')
                model = self.dst / 'models/palm.bin'            # an Android with other files
                model.write_bytes(model.read_bytes()[::-1])
                self.sums()
                self.assertEqual((self.place()[0], self.look()), (0, before))
                shutil.rmtree(self.dst)
                (self.root / 'kept').rename(self.dst)
                shutil.rmtree(self.base)

    def sums(self):
        (self.dst / 'SHA256SUMS').write_text(''.join(
            f'{hashlib.sha256((self.dst / name).read_bytes()).hexdigest()}  {name}\n' for name in assets.FILES))

    def test_an_incomplete_set_gets_what_it_lacks(self):
        for gone in (['models/palm.bin'], ['firmware/gfpia.mdt', 'models/cap-s.bin'], list(assets.FILES)):
            with self.subTest(gone):
                theirs = self.enrolled()
                for name in gone:
                    (self.base / name).unlink()
                if len(gone) == len(assets.FILES):
                    shutil.rmtree(self.base / 'models')
                before = self.look()
                self.assertEqual((self.place()[0], self.whole()), (0, True))
                after = self.look()
                self.assertEqual({name: after[name] for name in theirs}, {name: before[name] for name in theirs})
                self.assertEqual({name: after[name] for name in before if before[name][0] is not None},
                                 {name: seen for name, seen in before.items() if seen[0] is not None})
                shutil.rmtree(self.base)

    def test_no_set_is_made_of_two_android_versions(self):
        self.enrolled()
        (self.base / 'models/palm.bin').unlink()
        (self.base / 'firmware/gfpia.mdt').write_bytes(b'of another version')
        before = self.look()
        code, said = self.place()
        self.assertEqual((code, self.look()), (1, before))
        self.assertIn('existing firmware or model differs: firmware/gfpia.mdt', said)

    def test_a_damaged_package_changes_nothing(self):
        self.enrolled()
        (self.base / 'models/palm.bin').unlink()
        before = self.look()
        whole = (self.dst / 'models/palm.bin').read_bytes()
        for other in (b'x' + whole[1:], whole[:-1], None):
            (self.dst / 'models/palm.bin').unlink()
            if other is not None:
                (self.dst / 'models/palm.bin').write_bytes(other)
                (self.dst / 'models/palm.bin').chmod(0o600)
            for there in (before, None):
                self.assertEqual((self.place()[0], self.look()), (1, there))
                shutil.move(self.base, self.root / 'aside') if there else shutil.move(self.root / 'aside', self.base)
            (self.dst / 'models/palm.bin').touch(0o600)

    def test_the_sensor_is_given_to_nobody_on_a_guess(self):
        self.accounts('one 501', 'two 502')
        code, said = self.place()
        self.assertEqual((code, self.whole(), (self.base / 'owner').exists()), (1, True, False))
        self.assertIn('no account is recorded', said)
        before = self.look()
        self.assertEqual((self.place()[0], self.look()), (1, before))
        (self.base / 'metadata.v1').write_bytes(b'fingers')     # of whom?
        self.accounts('one 501')
        self.assertEqual((self.place()[0], (self.base / 'owner').exists()), (1, False))
        (self.base / 'metadata.v1').unlink()
        self.assertEqual((self.place()[0], (self.base / 'owner').read_bytes()), (0, self.OWNER))

    def test_after_a_cut_at_any_step_the_next_start_goes_on(self):
        for begin in ('nothing', 'incomplete'):
            cut = 0
            while True:
                cut += 1
                theirs = {}
                if begin == 'incomplete':
                    theirs = self.enrolled()
                    shutil.rmtree(self.base / 'models')
                    (self.base / 'firmware/gfpia.mdt').unlink()
                code, _ = self.place(cut)
                for name in assets.FILES:       # whole or not there
                    if (self.base / name).exists():
                        self.assertEqual((self.base / name).read_bytes(), (self.dst / name).read_bytes(), (begin, cut, name))
                if begin == 'nothing' and self.base.exists():
                    self.assertTrue(self.whole() and (self.base / 'owner').read_bytes() == self.OWNER, cut)
                self.assertEqual((self.place()[0], self.whole()), (0, True), (begin, cut))
                self.assertEqual({name: (self.base / name).read_bytes() for name in theirs}, theirs)
                self.assertFalse((self.base.parent / '.fingerprint-install').exists())
                shutil.rmtree(self.base)
                if code == 0:
                    break
                self.assertEqual(code, -9)
            self.assertGreater(cut, 15)


if __name__ == '__main__':
    unittest.main()
