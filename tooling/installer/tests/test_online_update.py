# SPDX-License-Identifier: GPL-2.0-or-later
"""An update that macOS asked for: the boot menu starts the installer with piano.update=1, and it goes on from there without a question, over
the network of the last time, through its own newer version to the new macOS."""
import functools
import http.server
import json
import threading
from unittest import mock

import tablet_files
from tablet_files import Fastboot, Release, Shell, tablet
import environment
import setup_server as setup
import test_cable_update
import test_environment
import transfer

NEXT = {release.version: release for release in (test_cable_update.NEW, test_environment.Release('0.0.2'))}
WIFI = dict(ssid='home', psk='a secret of the owner', proxy='')
NET = '''#!/bin/sh
here=$(dirname "$0")
case $1 in
  status) [ -f "$here/on" ] && echo '{"state": "COMPLETED", "ip": "192.168.1.9"}' || echo '{"state": "SCANNING"}' ;;
  scan) echo '{"ssid": "home", "signal": 70, "secure": true}' ;;
  connect) [ "$3 $4" = "home a secret of the owner" ] || { echo auth; exit 1; }; : >"$here/on" ;;
esac
'''


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *args):
        pass


class Online(test_cable_update.Updating):
    def setUp(self):
        super().setUp()
        self.net = self.folder / 'net/piano-net'
        self.net.parent.mkdir()
        self.net.write_text(NET)
        self.net.chmod(0o755)
        self.latest = '0.0.1'   # the newest release there is
        self.app(self.t, 'update', release=Release(self.t, version='0.0.0')).run()   # the version macOS has now
        self.macos = self.t.data('macos_data').read_bytes()
        release = self.folder / 'release'
        release.mkdir()
        web = http.server.ThreadingHTTPServer(('127.0.0.1', 0), functools.partial(Quiet, directory=release))
        threading.Thread(target=web.serve_forever, daemon=True).start()
        self.addCleanup(web.server_close)
        self.addCleanup(web.shutdown)
        self.place = f'http://127.0.0.1:{web.server_port}'
        for version, new in NEXT.items():
            (release / version).mkdir()
            (release / version / 'installer.img').write_bytes(new.image)
            (release / version / 'PREBUILT-SHA256SUMS').write_text(f'{test_cable_update.sha(new.image)}  installer.img\n')

    def find(self):
        if self.latest is None:
            raise ValueError('no way to GitHub')
        place = f'{self.place}/{self.latest}'
        return dict(version=self.latest, image_url=f'{place}/installer.img', sums_url=f'{place}/PREBUILT-SHA256SUMS')

    def begin(self, version, argument=setup.ASKED, offline=True):
        """A start of the installer of VERSION with ARGUMENT from the boot menu: the server and its messages."""
        self.t.reset()
        (self.net.parent / 'on').unlink(missing_ok=True)
        if not offline:
            (self.net.parent / 'on').touch()
        own, about = tablet_files.OWN, dict(version=version, url='https://release.example/installer.img')
        if version in NEXT:   # started from the ESP, where the update has put it
            files = NEXT[version].files
            about.update(kernel_sha256=test_cable_update.sha(files['Image']), dtb_sha256=test_cable_update.sha(files['piano.dtb']))
            own = files['cmdline'].decode().strip() + ' rdinit=/init piano.installer=1'
        (self.t.root / 'etc/piano-installer.json').write_text(json.dumps(about))
        (self.t.root / 'proc/cmdline').write_text(f'{own} androidboot.serialno=fixture {argument}\n')
        shell, sent, release = test_cable_update.OldShell(self.t), [], Release(self.t, version=version)
        module = release.module() | {name: getattr(transfer, name) for name in ('download', 'Progress', 'parse_sha256sums')}
        patcher = mock.patch.object(tablet.macos_release, 'release', lambda: release.macos)
        patcher.start()
        self.addCleanup(patcher.stop)
        runs = iter(range(100))
        self.made += 1
        name = f'online{self.made}-'
        server = setup.Server(lambda text: sent.append(json.loads(text)), net=str(self.net), release=dict(version=version, macos=release.macos),
                              installer=lambda mode, **options: tablet.TabletInstaller(mode, work=self.folder / f'{name}{next(runs)}', **options),
                              installer_options=dict(shell=shell, fastboot=Fastboot(shell, tablet.CFG['disk']), assembly=module),
                              latest_release=self.find, reboot=lambda action: None, mark=lambda: None)
        server.start()
        self.settle(server)
        return server, sent

    @staticmethod
    def settle(server):
        for name in ('checking', 'worker'):
            thread = getattr(server, name)
            if thread:
                thread.join(20)

    def act(self, server, **action):
        server.handle(action)
        self.settle(server)

    @staticmethod
    def screens(sent):
        return [name for at, name in enumerate(m['screen'] for m in sent) if not at or sent[at - 1]['screen'] != name]

    def wifi(self):
        path = self.esp / environment.WIFI
        return json.loads(path.read_text()) if path.is_file() else None

    def versions(self):
        return [json.loads(data)['version'] for name, data in self.t.files().items() if name.endswith('/VERSION')]

    def test_from_macos_to_the_new_version(self):
        server, sent = self.begin('0.0.0')
        self.assertEqual(self.screens(sent), ['welcome', 'wifi'])   # the first time it does not know the network
        self.act(server, action='wifi_connect', ssid='home', psk=WIFI['psk'])
        self.settle(server)
        self.assertEqual(self.screens(sent)[2:], ['wifi', 'welcome', 'progress', 'done'][1:], sent[-1])
        self.assertEqual((sent[-1]['mode'], self.wifi()), ('update-installer', WIFI))
        self.assertEqual(environment.installer_directory((self.esp / environment.MENU).read_text()), NEXT['0.0.1'].directory)
        self.assertEqual(self.versions(), ['0.0.0'])

        # The new installer goes on by itself. Its own request of the boot menu carries the argument as well.
        server, sent = self.begin('0.0.1')
        self.assertEqual((self.screens(sent), sent[-1].get('mode')), (['progress', 'done'], 'update'), sent[-1])
        self.assertEqual(self.versions(), ['0.0.1'])
        self.assertEqual(self.t.data('macos_data').read_bytes(), self.macos)
        self.assertNotIn(WIFI['psk'], server.log.text())
        self.assertNotIn(WIFI['psk'].encode(), b''.join(data for name, data in self.t.files().items() if name != environment.WIFI))

        # The next update asks for nothing at all.
        server, sent = self.begin('0.0.1')
        self.assertEqual((self.screens(sent), sent[-1]['update_check']['state']), (['welcome'], 'up_to_date'))
        self.latest = '0.0.2'
        server, sent = self.begin('0.0.1')
        self.assertEqual((self.screens(sent), sent[-1].get('mode')), (['welcome', 'progress', 'done'], 'update-installer'), sent[-1])

    def test_the_installer_is_the_new_one_already(self):
        """An update that stopped after its first half: the same button does the second."""
        self.begin('0.0.0', offline=False)
        (self.esp / environment.AUTO_UPDATE).unlink()
        server, sent = self.begin('0.0.1', offline=False)
        self.assertEqual((self.screens(sent), sent[-1].get('mode')), (['welcome', 'progress', 'done'], 'update'), sent[-1])
        self.assertEqual(self.versions(), ['0.0.1'])

    def test_what_it_does_not_do_by_itself(self):
        before = self.t.files()
        server, sent = self.begin('0.0.0', argument='', offline=False)   # from the boot menu's own button
        self.assertEqual(self.screens(sent), ['welcome'])
        self.assertIsNone(sent[-1]['update_check'])
        self.act(server, action='check_update')
        self.assertEqual(sent[-1]['screen'], 'confirm')
        # Another network, chosen after a check that failed: the user is at the tablet, and is asked.
        self.latest = None
        server, sent = self.begin('0.0.0', offline=False)
        self.assertEqual(sent[-1]['update_check']['state'], 'error')
        self.latest = '0.0.1'
        self.act(server, action='change_network')
        self.act(server, action='wifi_connect', ssid='home', psk=WIFI['psk'])
        self.assertEqual(sent[-1]['screen'], 'confirm')
        # Back does not begin it again.
        self.act(server, action='back')
        self.assertEqual(sent[-1]['screen'], 'welcome')
        self.assertEqual(self.t.files(), before)

    def test_a_network_that_has_changed(self):
        (self.esp / environment.WIFI).write_text(json.dumps(dict(WIFI, psk='the old one')))
        server, sent = self.begin('0.0.0')
        self.assertEqual(self.screens(sent), ['welcome', 'wifi'])
        self.act(server, action='wifi_connect', ssid='home', psk=WIFI['psk'])
        self.assertEqual((sent[-1]['screen'], sent[-1].get('mode'), self.wifi()), ('done', 'update-installer', WIFI), sent[-1])

    def test_a_low_battery_stops_it_before_anything_is_written(self):
        before = self.t.files()
        self.t.power(10, False)
        server, sent = self.begin('0.0.0', offline=False)
        self.assertEqual((sent[-1]['screen'], sent[-1]['step']), ('error', 'check'))
        self.assertEqual(self.t.files(), before)
