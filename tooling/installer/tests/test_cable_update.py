# SPDX-License-Identifier: GPL-2.0-or-later
"""An update from a computer over the cable, from the installer that is on the tablet to the end: cable_update.py puts the new installer and the
update's files on the ESP, and the next start goes on by itself, keeps the data and shows a watching computer how far it is."""
import json
from pathlib import Path
import re
import shlex
import subprocess
import sys
from unittest import mock

from tablet_files import OWN, Case, Fastboot, Release, Shell, sha, tablet
import cable_update
import environment
import setup_server as setup
import test_environment
import transfer

NEW = test_environment.Release('0.0.1')
OLD = '1.3.7'
MODULE = b'a module of the boot menu'
FILES = {'prebuilt-manifest.json': b'{"version": "0.0.1"}', 'piano-prebuilt-kernel.tar.zst': b'kernel' * 999, 'uefi/' + sha(MODULE): MODULE,
         'apple/26C91/kernelcache': b'kernelcache' * 999}


class OldShell(Shell):
    """Its piano-self-image is the real one, for an installer that is made here: it takes a new one apart, and knows itself on the ESP."""
    def own(self):
        return OWN in (self.t.root / 'proc/cmdline').read_text()

    def run(self, command, timeout=600, quiet=False):
        question = re.fullmatch(r'if (piano-self-image .*); then echo present; fi', command)
        if not question or self.own():
            return super().run(command, timeout, quiet)
        try:
            self.simple([str(self.path(word)) if word == environment.STARTED_FROM else word for word in shlex.split(question[1])])
            return 'present'
        except RuntimeError:
            return ''

    def simple(self, words):
        if words[0] != 'piano-self-image' or '--any' not in words and self.own():
            return super().simple(words)
        done = subprocess.run([sys.executable, '-c', test_environment.SELF_IMAGE, self.t.root / 'etc/piano-installer.json',
                               self.t.root / 'proc/cmdline', tablet.REPO / 'tooling/installer/piano-self-image', *words[1:]],
                              capture_output=True, text=True)
        if done.returncode:
            raise RuntimeError(done.stderr.strip())
        return ''


class Updating(Case):
    """A tablet with macOS of an earlier version alone, and its installer."""
    def setUp(self):
        super().setUp()
        self.t = self.tablet()
        self.app(self.t, 'install', 'macos', release=Release(self.t, version=OLD)).run()
        self.esp = self.t.data('esp')
        self.macos = self.t.data('macos_data').read_bytes()
        patcher = mock.patch.object(tablet.LocalFastboot, 'variable', self.variable)
        patcher.start()
        self.addCleanup(patcher.stop)

    def variable(self, name, real=tablet.LocalFastboot.variable):
        return hex(len(NEW.image)) if name == 'partition-size:boot_a' else real(Fastboot(Shell(self.t), tablet.CFG['disk']), name)

    def start(self, version='0.0.1'):
        """The next start of the installer: the messages for its screen."""
        self.t.reset()
        (self.t.root / 'etc/piano-installer.json').write_text(json.dumps(dict(version=version, url='https://release.example/installer.img')))
        shell, sent, release = Shell(self.t), [], Release(self.t, version=version)
        module = release.module() | dict(offline_ready=lambda mode, **options: True)
        self.addCleanup(mock.patch.stopall)
        mock.patch.object(tablet.macos_release, 'release', lambda: release.macos).start()
        server = setup.Server(lambda line: sent.append(json.loads(line)), net='/nonexistent/piano-net', release=dict(version=version, macos=release.macos),
                              installer=lambda mode, **options: tablet.TabletInstaller(mode, work=self.folder / f'new{version}{len(sent)}', **options),
                              installer_options=dict(shell=shell, fastboot=Fastboot(shell, tablet.CFG['disk']), assembly=module),
                              reboot=lambda action: None, mark=lambda: None)
        server.online = lambda: False
        server.start()
        if server.worker:
            server.worker.join(20)
        return sent

    def live(self, name):
        return (self.t.root / setup.LIVE.lstrip('/') / name).read_bytes()


class Cable(Updating):
    def setUp(self):
        super().setUp()
        self.cache = self.t.root / cable_update.CACHE.lstrip('/')
        files = FILES | {'installer.img': NEW.image, 'CACHE-READY': b'{}', 'cable_update.py': b'', 'left.part': b'half'}
        files['PREBUILT-SHA256SUMS'] = ''.join(f'{sha(data)}  {name}\n' for name, data in files.items() if '/' not in name).encode()
        for name, data in files.items():
            (self.cache / name).parent.mkdir(parents=True, exist_ok=True)
            (self.cache / name).write_bytes(data)
        self.sums = files['PREBUILT-SHA256SUMS']
        for patcher in (mock.patch.object(transfer, 'HOST_CACHE_DIR', self.cache), mock.patch.object(transfer, '_internal_mounts_enabled', lambda: False),
                        mock.patch.object(transfer, '_usb_partitions', lambda: [])):
            patcher.start()
            self.addCleanup(patcher.stop)

    def put(self):
        """What `cable_update.py 0.0.1` does in the old installer."""
        self.t.reset()
        self.t.log.clear()
        shell, module = OldShell(self.t), Release(self.t, version=OLD).module()
        module.update({name: getattr(transfer, name) for name in ('download', 'Progress', 'parse_sha256sums')})
        made = dict(shell=shell, fastboot=Fastboot(shell, tablet.CFG['disk']), assembly=module, work=self.folder / f'cable{self.made}')
        self.made += 1
        real = cable_update.Update
        with mock.patch.object(cable_update, 'Update', lambda mode, **options: real(mode, **options, **made)):
            cable_update.main('0.0.1')

    def test_from_the_old_installer_to_the_new_macos(self):
        old_boot = self.t.boot()
        (self.esp / 'EFI/UniXNU/Cache/uefi').mkdir(parents=True, exist_ok=True)
        (self.esp / 'EFI/UniXNU/Cache/uefi' / ('b' * 64)).write_bytes(b'of an earlier version')
        self.put()
        held = {name.removeprefix('EFI/UniXNU/Cache/'): data for name, data in self.t.files().items() if name.startswith('EFI/UniXNU/Cache/')}
        self.assertEqual(held, FILES | {'PREBUILT-SHA256SUMS': self.sums})
        self.assertEqual(environment.installer_directory((self.esp / environment.MENU).read_text()), NEW.directory)
        for name, data in NEW.files.items():
            self.assertEqual((self.esp / NEW.directory / name).read_bytes(), data, name)
        self.assertEqual(json.loads((self.esp / environment.AUTO_UPDATE).read_text()), dict(mode='update', version='0.0.1', source='cable'))
        self.assertEqual(self.t.log, [('next-boot', 'maintenance')])
        self.assertEqual((self.t.boot(), self.t.data('macos_data').read_bytes()), (old_boot, self.macos))

        sent = self.start()
        self.assertEqual([m['screen'] for m in sent if m['screen'] != 'progress'], ['done'], sent[-1])
        self.assertEqual(sent[-1]['mode'], 'update')
        self.assertEqual(self.t.data('macos_data').read_bytes(), self.macos)   # the user's data
        self.assertNotEqual(self.t.boot(), old_boot)
        self.assertIn(('next-boot', 'menu'), self.t.log)
        self.assertNotIn('table', [entry[0] for entry in self.t.log])
        versions = [json.loads(data)['version'] for name, data in self.t.files().items() if name.endswith('/VERSION')]
        self.assertEqual(versions, ['0.0.1'])
        self.assertFalse((self.esp / environment.AUTO_UPDATE).exists())
        self.assertFalse((self.esp / 'EFI/UniXNU/Cache/piano-prebuilt-kernel.tar.zst').exists())
        # The computer on the cable saw the same, and the whole log.
        self.assertEqual(json.loads(self.live('screen.json')), sent[-1])
        self.assertRegex(self.live('install.log'), rb'(?s)STEP check.*STEP download.*STEP boot')

    def test_again_after_a_stop_anywhere(self):
        """A cut at any write leaves a tablet that starts as before, or the whole new installer; the same command does the rest."""
        self.t.changes = 0
        self.put()
        whole = self.t.files()
        for cut in range(0, self.t.changes, 3):
            with self.subTest(cut=cut):
                self.setUp()
                before = environment.installer_directory((self.esp / environment.MENU).read_text())
                self.t.reset()
                self.t.changes = 0
                with mock.patch.object(self.t, 'reset', lambda: None):
                    self.t.cut = cut
                    with self.assertRaises(Exception):
                        self.put()
                self.t.reset()
                directory = environment.installer_directory((self.esp / environment.MENU).read_text())
                self.assertIn(directory, (before, NEW.directory))
                if directory == NEW.directory:
                    self.assertEqual({name: (self.esp / directory / name).read_bytes() for name in NEW.files}, NEW.files)
                self.assertEqual(self.t.data('macos_data').read_bytes(), self.macos)
                self.put()
                self.assertEqual({n: d for n, d in self.t.files().items() if n in whole and 'backup' not in n and 'install.log' not in n}.keys(),
                                 {n for n in whole if 'backup' not in n and 'install.log' not in n})

    def test_what_stops_it_before_anything_is_written(self):
        before = self.t.files()
        self.t.power(10, False)
        with self.assertRaisesRegex(ValueError, '10%'):
            self.put()
        self.t.power(80, False)
        with mock.patch.object(tablet.TabletInstaller, 'modes', lambda self, esp=None: ['install']), self.assertRaisesRegex(ValueError, 'no macOS here'):
            self.put()
        self.assertEqual(self.t.files(), before)

    def test_another_version_than_the_one_asked_for_does_not_start_by_itself(self):
        self.put()
        self.assertEqual([m['screen'] for m in self.start(version='0.0.2')], ['welcome'])

    def test_what_a_watching_computer_gets_of_a_page_with_networks(self):
        server = setup.Server(lambda line: None, installer_options=dict(shell=Shell(self.t)))
        server.send(dict(screen='wifi', networks=[dict(ssid='the neighbours')]))
        self.assertEqual(json.loads(self.live('screen.json')), dict(screen='wifi'))
