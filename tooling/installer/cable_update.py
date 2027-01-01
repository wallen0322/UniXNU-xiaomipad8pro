# SPDX-License-Identifier: GPL-2.0-or-later
"""The tablet's half of `padctl update tablet` (tooling/padctl/cable.go). It runs in the installer that is on the tablet, an earlier
version's, beside which the computer has put a whole update: /run/piano/cache, made by tooling/update/stage_system.py, and this file.

  cable_update.py VERSION   put the new installer and the update's files on the ESP, and have the next start go on with the update

What is done is what an update from macOS does (stage_system.py), by the installer's own means: the files in EFI/UniXNU/Cache, the new
environment in the place of the running one (environment.py update_installer), a note that starts the update once by itself. macOS and boot_a
are not touched. Stopped anywhere, the tablet starts as before."""
import os
from pathlib import Path
import sys

SOURCE = '/opt/piano/src/tooling/installer'
CACHE = '/run/piano/cache'
ESP_CACHE = 'EFI/UniXNU/Cache'
NOT_FOR_THE_ESP = ('installer.img', 'CACHE-READY', 'cable_update.py')   # the first is unpacked there

if __name__ == '__main__':
    sys.path.insert(0, SOURCE)

import environment  # noqa: E402
from layout import need  # noqa: E402
import tablet  # noqa: E402


class Said(tablet.Events):
    """One line for each thing begun, and for each tenth of it. padctl prints them."""
    last = None

    def line(self, *words):
        if words != self.last:
            self.last = words
            print('SAYS', *words, flush=True)

    def status(self, key, done=0, total=None, unit=None):
        self.line(key, *([f'{done * 10 // total * 10}%'] if total else []))

    def transferred(self, name, done, total):
        if total:
            self.line(name, f'{done * 10 // total * 10}%')


class Update(tablet.TabletInstaller):
    def files(self):
        """What goes on the ESP, by the name it gets there."""
        root = self.path(CACHE)
        return {path.relative_to(root).as_posix(): path for path in sorted(root.rglob('*'))
                if path.is_file() and path.name not in NOT_FOR_THE_ESP and not path.name.endswith('.part')}

    def update_installer(self):
        need('update' in self.modes(), '平板上没有能更新的 macOS（没有改动） / There is no macOS here that can be updated (nothing was written)', 'no-macos')
        self.check_power()
        files = self.files()
        with self.esp(write=True) as root:
            (root / environment.AUTO_UPDATE).unlink(missing_ok=True)   # of an update that did not get to run
            place = root / ESP_CACHE
            for path in sorted(place.rglob('*'), reverse=True):   # an earlier update's
                if path.is_dir():
                    if not any(path.iterdir()):
                        path.rmdir()
                elif path.relative_to(place).as_posix() not in files:
                    path.unlink()
            image = self.path(CACHE + '/installer.img').stat().st_size
            self.need_room(root, [*(path.stat().st_size for name, path in files.items() if not (place / name).is_file()), 2 * image])
            total = sum(path.stat().st_size for path in files.values())
            done = 0
            for name, path in files.items():
                self.put(root, f'{ESP_CACHE}/{name}', path)   # read back; one that is there stays
                done += path.stat().st_size
                self.events.transferred('files', done, total)
        super().update_installer()


def main(version):
    release = dict(version=version, sums_url=f'file://{CACHE}/PREBUILT-SHA256SUMS', image_url=f'file://{CACHE}/installer.img')
    Update('update-installer', target_release=release, events=Said(), auto_continue=dict(mode='update', version=version, source='cable')).run()


if __name__ == '__main__':
    main(sys.argv[1])
