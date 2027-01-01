# SPDX-License-Identifier: BSD-2-Clause-Patent
"""The files made from this tablet's own Android, with made-up sources: no key, model or measurement in here is a real one."""
import contextlib
import hashlib
import io
from pathlib import Path
import plistlib
import struct
import sys
import tarfile
import tempfile
from types import SimpleNamespace
import unittest
from unittest import mock

HERE = Path(__file__).resolve().parent
sys.path[:0] = [str(HERE), str(HERE.parent), str(HERE.parents[1] / 'fingerprint/tests')]
import device_tree  # noqa: E402
import own_files  # noqa: E402
import test_board_files  # noqa: E402
import test_goodix_files as goodix  # noqa: E402


class OwnFiles(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        self.reader = SimpleNamespace(root=lambda partition: self.root / partition)

    def put(self, name, data):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)

    def sensor(self):
        self.put('odm_a/lib64/libgf_hal.so', goodix.library())
        for name, data in goodix.parts().items():
            self.put('modem_a/image/' + name, data)

    def quiet(self, make, *args):
        with contextlib.redirect_stdout(io.StringIO()) as log:
            return make(*args), log.getvalue()

    def test_an_android_without_them_only_leaves_notes(self):
        found, log = self.quiet(own_files.for_drivers, self.reader)
        self.assertEqual(found, {})
        self.assertIn('charger', log)
        self.assertIn('loudspeaker-protection', log)
        self.put('vendor_a/bin/batterysecret', b'not a program')
        self.put('odm_a/etc/acdbdata/Mi/Mi_acdb_cal.acdb', b'not a calibration')
        self.put('persist/audio/fsalgo_rdc.bin', b'no')
        self.assertEqual(self.quiet(own_files.for_drivers, self.reader)[0], {})
        self.sensor()
        (self.root / 'modem_a/image/gfpia.b02').unlink()
        self.assertEqual(self.quiet(own_files.fingerprint, self.reader)[0], {})

    def test_one_part_does_not_need_another(self):
        with mock.patch.object(own_files, 'charger', lambda reader: {'PianoPower/mipps-keys.bin': b'k'}):
            self.assertEqual(self.quiet(own_files.for_drivers, self.reader)[0], {'PianoPower/mipps-keys.bin': b'k'})

    def test_the_drivers_find_the_pins(self):
        pins = own_files.pins({'PianoPower/mipps-keys.bin': b'keys'})
        self.assertEqual(pins, {'piano-mipps-pin': struct.pack('<I', 4) + hashlib.sha256(b'keys').digest()})
        tree = device_tree.with_pins(test_board_files.release_tree(), pins)
        self.assertEqual(device_tree.get(device_tree._load(tree)[1], 'piano-mipps-pin'), pins['piano-mipps-pin'])
        self.assertEqual(len(pins['piano-mipps-pin']), 36)
        drivers = (HERE.parents[2] / 'package/PianoPower/PianoPower.cpp').read_text() + \
            (HERE.parents[2] / 'package/PianoAudio/AudioBoard.cpp').read_text() + \
            (HERE.parents[2] / 'package/PianoAudio/PianoAudio.cpp').read_text()
        for path, name in own_files.PINS.items():
            self.assertIn(f'"{name}"', drivers)
            self.assertIn(path, drivers)

    def overlay(self):
        path = self.root / 'overlay.tar'
        record = plistlib.dumps(dict(uid=['501'], generateduid=['12345678-1234-1234-1234-123456789ABC']))
        with tarfile.open(path, 'w') as tar:
            entry = tarfile.TarInfo(f'{own_files.USERS}/me.plist')
            entry.size = len(record)
            tar.addfile(entry, io.BytesIO(record))
        return path

    def test_the_archive_for_a_volume_that_stays(self):
        self.sensor()
        files = own_files.fingerprint(self.reader)
        data = own_files.fingerprint_archive(files)
        self.assertEqual(data, own_files.fingerprint_archive(files))
        with tarfile.open(fileobj=io.BytesIO(data)) as tar:
            self.assertEqual({m.name: tar.extractfile(m).read() for m in tar if m.name != 'SHA256SUMS'}, files)
            self.assertTrue(all((m.uid, m.gid, m.mode, m.isreg()) == (0, 0, 0o600, True) for m in tar))
            # The list as tooling/fingerprint/install.sh makes its own, to compare.
            self.assertEqual(tar.extractfile('SHA256SUMS').read().decode(), ''.join(
                f'{hashlib.sha256(files[name]).hexdigest()}  {name}\n' for name in own_files._module('g', 'tooling/fingerprint/goodix_files.py').FILES))

    def test_the_fingerprint_folder_of_the_new_volume(self):
        self.sensor()
        files = own_files.fingerprint(self.reader)
        self.assertEqual(set(files), {'firmware/gfpia.mdt', 'models/cap-s.bin', 'models/cap-t.bin', 'models/palm.bin'})
        for user, record in (('me', b'501 12345678-1234-1234-1234-123456789ABC\n'), (None, None)):
            overlay = self.overlay()
            own_files.add_fingerprint(overlay, files, user)
            with tarfile.open(overlay) as tar:
                members = {m.name: m for m in tar if m.name.startswith(own_files.FINGERPRINT)}
                self.assertTrue(all((m.uid, m.gid, m.mode) == (0, 0, 0o700 if m.isdir() else 0o600) for m in members.values()))
                for name, data in files.items():
                    self.assertEqual(tar.extractfile(f'{own_files.FINGERPRINT}/{name}').read(), data)
                owner = members.get(own_files.FINGERPRINT + '/owner')
                self.assertEqual(owner and tar.extractfile(owner).read(), record)
            # What the service asks for before it starts (tooling/fingerprint/piano_fpd.c storage_tree_safe).
            for folder in ('models', 'firmware', 'qtee-storage/data/vendor_de/0/fpdata', 'qtee-storage/persist/data'):
                self.assertTrue(members[f'{own_files.FINGERPRINT}/{folder}'].isdir())


if __name__ == '__main__':
    unittest.main()
