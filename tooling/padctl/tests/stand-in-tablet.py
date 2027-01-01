#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-or-later
"""stand-in-tablet.py FOLDER SERVER: a tablet for test-padctl.sh. FOLDER/bin has an adb and a fastboot that write down what they are told
and keep the tablet's state in FOLDER/vars, FOLDER/system names the Android on it, and FOLDER/flashed is what was written last; FOLDER/port names a terminal on which SERVER, the installer's own script, answers with
FOLDER/run in the place of /run, and FOLDER/sys and FOLDER/dev likewise. FOLDER/mac/install becomes a small installation bundle."""
import hashlib
import os
from pathlib import Path
import pty
import re
import struct
import subprocess
import sys
import tty

REPO = Path(__file__).resolve().parents[3]
W = Path(sys.argv[1])
ADB = '''#!/bin/sh
cd '@' || exit 9
echo "adb $*" >>log
case "$*" in
  devices) echo 'List of devices attached'; [ ! -f android ] || [ -f off ] || printf 'AAA\\tdevice\\n' ;;
  *'reboot fastboot') rm android ;;
  *'getprop ro.product.device') echo piano ;;
  *'getprop ro.boot.flash.locked') echo 0 ;;
  *'getprop sys.boot_completed') echo 1 ;;
  *'getprop ro.boot.slot_suffix') echo "_$(cat vars/current-slot)" ;;
  *'getprop ro.build.version.incremental') cat system ;;
esac
'''
FASTBOOT = '''#!/bin/sh
cd '@' || exit 9
echo "fastboot $*" >>log
for v; do :; done
case "$*" in
  devices) [ -f android ] || [ -f off ] || printf 'AAA\\tfastboot\\n' ;;
  *' getvar '*) [ -f "vars/$v" ] && echo "$v: $(cat "vars/$v")" >&2 || { echo "getvar:$v FAILED (remote: 'Unknown variable')" >&2; exit 1; } ;;
  *' set_active '*) echo "$v" >vars/current-slot ;;
  *' flash '*) cp "$v" flashed ;;
  *' reboot') [ "$(cat vars/current-slot)" != a ] || : >android ;;
esac
'''

# In the place of the installer's fastbootd.py, which restarts the tablet it runs on. FOLDER/off is a tablet that neither adb nor fastboot sees.
ASK = '#!/bin/sh\necho "installer $*" >>"@/log"\nrm -f "@/off" "@/android"\necho fastbootd\n'


def installer():
    """A small image sealed by the repository's own avbtool."""
    data = bytearray(3 << 20)
    data[:8], data[40] = b'ANDROID!', 2
    struct.pack_into('<8I', data, 8, 1 << 20, 0, 1 << 20, 0, 0, 0, 0, 4096)
    data[64:64 + 32] = b'rdinit=/init piano.installer=1'.ljust(32, b'\0')
    data[4096:] = os.urandom(len(data) - 4096)
    path = W / 'mac/install/installer.img'
    path.write_bytes(data)
    subprocess.run([sys.executable, REPO / 'tooling/build/support/avbtool.py', 'add_hash_footer', '--image', path, '--partition_name',
                    'boot', '--partition_size', str(4 << 20), '--algorithm', 'NONE', '--salt', '00' * 32], check=True)
    return path


def main():
    for folder in ('bin', 'vars', 'run', 'sys/block/sda', 'sys/block/sde', 'dev/disk/by-partlabel', 'mac/install/cache'):
        (W / folder).mkdir(parents=True)
    sgdisk = '#!/bin/sh\necho "table of $2" >"${1#--backup=}"\n'
    for name, text in (('adb', ADB), ('fastboot', FASTBOOT), ('sgdisk', sgdisk), ('ask-fastbootd', ASK)):
        (W / 'bin' / name).write_text(text.replace('@', str(W)))
        (W / 'bin' / name).chmod(0o755)
    image, kernel = installer(), W / 'mac/install/cache/kernel.tar.zst'
    kernel.write_bytes(os.urandom(5 << 20))
    (W / 'mac/install/PREBUILT-SHA256SUMS').write_text(
        ''.join(f'{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n' for p in (image, kernel)))
    for name, value in {'product': 'piano', 'is-userspace': 'yes', 'unlocked': 'yes', 'current-slot': 'b', 'slot-unbootable:a': 'no',
                        'slot-successful:a': 'yes', 'snapshot-update-status': 'none',
                        'partition-size:boot_b': hex(image.stat().st_size)}.items():
        (W / 'vars' / name).write_text(value + '\n')
    for name in ('boot_a', 'init_boot_a', 'vendor_boot_a'):
        (W / 'dev/disk/by-partlabel' / name).write_bytes(name.encode() * 300000)
    (W / 'system').write_text('OS4\n')
    (W / 'android').touch()

    ours, theirs = pty.openpty()
    tty.setraw(theirs)
    script = Path(sys.argv[2]).read_text().replace('export PATH=', f'export PATH={W}/bin:/sbin:', 1)   # where a Mac has sha256sum
    server = subprocess.Popen(['/bin/sh', '-c', script], stdin=subprocess.PIPE, stdout=ours)
    (W / 'port').write_text(os.ttyname(theirs))
    rest = b''
    while data := os.read(ours, 1 << 16):
        *lines, rest = (rest + data).split(b'\n')
        for line in lines:
            if line.startswith(b'I') and b' ' in line:
                line = re.sub(rb'(?<![\w.])/(run|sys/block|dev/disk)/', os.fsencode(W) + rb'/\1/', line)
                line = line.replace(b"'/run'", b"'" + os.fsencode(W / 'run') + b"'")
            line = line.replace(b'python3 /opt/piano/src/tooling/installer/fastbootd.py', os.fsencode(W / 'bin/ask-fastbootd'))
            server.stdin.write(line + b'\n')
        server.stdin.flush()


main()
