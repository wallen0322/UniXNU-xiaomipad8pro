#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-or-later
"""tooling/padctl/payload/build: what it decides by itself. The builds and the archives are checked by the tool on every run."""
import hashlib
from importlib.machinery import SourceFileLoader
from importlib.util import module_from_spec, spec_from_loader
import json
from pathlib import Path
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
PATH = Path(__file__).resolve().parents[1] / 'build'
LOADER = SourceFileLoader('payload_build', str(PATH))
build = module_from_spec(spec_from_loader(LOADER.name, LOADER))
LOADER.exec_module(build)

UNUSED = ''.join(f'    OSMetaClassDeclareReservedUnused( IONetworkController, {n:2});\n' for n in range(2, 9))


class Payload(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)

    def test_private_slots_replace_exactly_the_four_reserved_ones(self):
        text = build.with_private_slots('before\n' + UNUSED + 'after\n')
        private, public = text.split('#else\n')
        for word in ('outputStart', 'setInputPacketPollingEnable', 'pollInputPackets', 'networkInterfaceNotification'):
            self.assertIn(word, private)
        self.assertNotIn('Reserved', private)
        self.assertEqual('before\n' + public.replace('#endif\n', ''), 'before\n' + UNUSED + 'after\n')

    def test_another_sdk_header_is_refused(self):
        with self.assertRaisesRegex(ValueError, 'reserved slots'):
            build.with_private_slots('virtual void outputStart();\n')

    def test_a_changed_header_reaches_the_sources_behind_other_headers(self):
        files = {Path('a/Low.h'): b'', Path('a/Middle.h'): b'#include "Low.h"\n', Path('b/Driver.cpp'): b'  #  include <a/Middle.h>\n',
                 Path('b/Other.cpp'): b'// #include "Low.h"\n#include "Else.h"\n'}
        self.assertEqual(build.reached({'Low.h'}, files), {'Low.h', 'Middle.h', 'Driver.cpp'})
        self.assertEqual(build.reached(set(), files), set())

    def test_a_known_set_reaches_the_drivers_that_read_what_changed(self):
        known = {'id': 'os4', 'files': [{'name': 'adsp.mdt'}], 'mca': {'ids': {'pps': '0x21017'}}}
        self.assertEqual(build.known_set_mark(known, {**known, 'mca': {'ids': {'pps': '0x21018'}}}), '/PianoMca.c')
        self.assertEqual(build.known_set_mark(known, {**known, 'files': []}), 'make-fwset-header.py')
        self.assertEqual(build.known_set_mark({}, known), 'make-fwset-header.py')
        builders = {path.name for path in (build.REPO / 'tooling/k27').glob('build-native-*.sh') if '/PianoMca.c' in path.read_text()}
        self.assertEqual(builders, {'build-native-piano-power.sh'})

    def test_only_the_missing_kdk_is_an_accepted_xnu_error(self):
        self.assertTrue(build.KDK_ONLY.search("pmap_cs.h:82:10: fatal error: 'TrustCache/API.h' file not found"))
        self.assertTrue(build.KDK_ONLY.search("amfi.h:35:10: fatal error: 'CoreEntitlements/V2/API.h' file not found"))
        self.assertFalse(build.KDK_ONLY.search("x.c:1:10: fatal error: 'kern/thread.h' file not found"))

    def test_members_say_what_is_ours(self):
        lines = build.compared({'same': '1', 'changed': '1', 'gone': '1'}, {'same': '1', 'changed': '2', 'new': '3'})
        self.assertEqual(lines, ['ours\t2\tchanged', 'gone\t-\tgone', 'new\t3\tnew', 'release\t1 members, byte for byte'])

    def test_a_folder_of_this_computer_is_found(self):
        (self.root / 'kext').mkdir()
        (self.root / 'kext/a.o').write_bytes(b'\0/work/tree/src.cpp\0')
        (self.root / 'kext/b.o').write_bytes(b'\0/build///src.cpp\0')
        self.assertEqual(build.traces(self.root, [Path('/work/tree')]), ['kext/a.o'])

    def test_a_damaged_release_is_refused_before_anything_is_unpacked(self):
        names = (build.prebuilt.MANIFEST_NAME, *build.prebuilt.ARCHIVE_NAMES.values())
        for name in names:
            (self.root / name).write_bytes(json.dumps(dict(version='0.0.1')).encode())
        sums = [f'{hashlib.sha256((self.root / name).read_bytes()).hexdigest()}  {name}\n' for name in names]
        (self.root / build.prebuilt.SUMS_NAME).write_text(''.join(sums))
        with self.assertRaisesRegex(ValueError, 'the release is 0.0.1'):
            build.released(self.root, '1.0', self.root / 'work')
        (self.root / names[1]).write_bytes(b'cut')
        with self.assertRaisesRegex(ValueError, names[1]):
            build.released(self.root, '1.0', self.root / 'work')
        self.assertFalse((self.root / 'work').exists())


if __name__ == '__main__':
    unittest.main()
