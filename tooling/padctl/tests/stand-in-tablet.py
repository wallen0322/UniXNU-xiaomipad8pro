#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-or-later
"""stand-in-tablet.py FOLDER SERVER [small]: a tablet for test-padctl.sh and faults_test.go. FOLDER/bin has an adb and a fastboot that write down in
FOLDER/log what they are told and keep the tablet's state in files of FOLDER:

    mode                 android, fastbootd, bootloader, installer or off
    active, told         the active slot; what fastbootd says it is, which it keeps to itself after a set_active
    started-X, barred-X  the slots' marks. fastbootd answers the first the wrong way round, as the tablet's does
    system, starts       the Android and its count of starts
    vars/NAME            another answer to a question; an empty file is a variable it does not know
    before-WORD          shell commands that run before fastboot does WORD: a fault
    never                the installer does not start: the bootloader goes back to slot a by itself
    old                  the installer is one from before 0.0.1, which does not answer a computer that only looks, until the tablet restarts
    refuses              why cable_update.py fails
    shows                what the screen of the installer shows after its restart, one message a line
    flashed, booted      the image written to boot_b, and the one started from memory

FOLDER/port names a terminal on which SERVER, the installer's own script, answers with FOLDER/run in the place of /run, and FOLDER/sys and
FOLDER/dev likewise. FOLDER/mac/install becomes an installation bundle of a few MB, or of a few KB when it is to be small."""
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
UNIT = 1 << 12 if sys.argv[3:] == ['small'] else 1 << 20
COMMON = '''#!/bin/sh
cd '@' || exit 9
echo "${0##*/} $*" >>log
mode=$(cat mode)
for v; do :; done
gone() { echo 'FAILED (Status read failed (No such device))' >&2; exit 1; }
no() { echo "FAILED (remote: '$1')" >&2; exit 1; }
restart() {
  case $1 in
    bootloader) echo bootloader >mode ;;
    fastboot) echo fastbootd >mode; cat active >told ;;
    *) if [ "$(cat active)" = a ]; then echo android >mode
       elif [ -f never ] || [ ! -s flashed ]; then echo yes >barred-b; echo a >active; echo android >mode
       else echo yes >barred-b; echo a >active; echo b >from; echo installer >mode; cp flashed dev/disk/by-partlabel/boot_b; fi ;;
  esac
}
'''
ADB = COMMON + '''case "$*" in
  devices) echo 'List of devices attached'; [ "$mode" != android ] || printf 'AAA\\tdevice\\n'; exit ;;
esac
[ "$mode" = android ] || gone
case "$*" in
  *' reboot '*) restart "$v" ;;
  *'getprop ro.product.device') cat product ;;
  *'getprop ro.boot.flash.locked') echo 0 ;;
  *'getprop sys.boot_completed') echo 1 ;;
  *'getprop ro.boot.slot_suffix') echo "_$(cat active)" ;;
  *'getprop ro.build.version.incremental') cat system ;;
  *'settings get global boot_count') cat starts ;;
esac
'''
FASTBOOT = COMMON + '''case "$*" in
  devices) case $mode in fastbootd) printf 'AAA\\tfastboot\\n' ;; bootloader) [ -f unseen ] || printf 'AAA\\tfastboot\\n' ;; esac; exit ;;
esac
case $mode in fastbootd|bootloader) ;; *) gone ;; esac
[ ! -f "before-$3" ] || . "./before-$3"
say() { [ -n "$1" ] && echo "$v: $1" >&2 || no 'Unknown variable'; }
case "$3" in
  getvar)
    if [ -f "vars/$v" ]; then say "$(cat "vars/$v")"; exit; fi
    case $v in
      all) printf '(bootloader) serialno:AAA\\n(bootloader) product:%s\\n' "$(cat product)" >&2 ;;
      product) say "$(cat product)" ;;
      is-userspace) [ "$mode" = fastbootd ] && say yes || say no ;;
      current-slot) [ "$mode" = fastbootd ] && say "$(cat told)" || say "$(cat active)" ;;
      slot-successful:?) is=$(cat "started-${v#*:}")
        if [ "$mode" = fastbootd ]; then [ "$is" = yes ] && say no || say yes; else say "$is"; fi ;;
      slot-unbootable:?) say "$(cat "barred-${v#*:}")" ;;
      system-fingerprint) [ "$mode" = fastbootd ] && say "Xiaomi/piano/piano:15/X/$(sed 's/NXM$//' system):user/release-keys" || say '' ;;
      *) say '' ;;
    esac ;;
  set_active) echo "$v" >active; echo "$v" >told; echo no >"started-$v"; echo no >"barred-$v" ;;
  flash) cp "$v" flashed ;;
  boot) [ "$mode" = bootloader ] || no 'unknown command'; cp "$v" booted; echo a >from; echo installer >mode ;;
  reboot) restart "$4" ;;
esac
'''
# In the place of the installer's fastbootd.py, which restarts the tablet it runs on, and of its boot_slot.py state.
ASK = '#!/bin/sh\necho "installer $*" >>"@/log"\necho fastbootd >"@/mode"; cat "@/active" >"@/told"\n'
STATE = '''#!/bin/sh
cd '@' || exit 9
[ "$(cat mode)" = installer ] || exit 1
[ ! -f state ] || { cat state; exit; }
sum() { shasum -a 256 $1 | cut -d' ' -f1; }
echo '[{"level": "a line of its own"}]'
printf '{"tablet": "%.12s", "started": "%s", "next": "%s", "stopped": "%s", "target": "%s"}\\n' "$(printf %s "$(cat serial)" | sum)" \\
  "$(cat from)" "$(cat next)" "$(cat stopped)" "$(sum dev/disk/by-partlabel/boot_b)"
'''

# Both computers' python3: the tablet's does what cable_update.py would, and the Mac's collects an update without the network.
PYTHON = '''#!/bin/sh
case "$*" in
  *cable_update.py*)
    echo "installer $(basename "$1") $2" >>"@/log"; ls "@/run/piano/cache" >"@/cached"
    echo 'SAYS files 50%'; sleep 0.2; echo 'SAYS env_files 100%'
    [ ! -f "@/refuses" ] || { echo "ValueError: $(cat "@/refuses") / in English"; exit 1; } ;;
  *piano-installer.json*) echo 1.3.7 ;;
  *stage_system.py*)
    mkdir -p "$6/uefi"; cp -L "$4"/* "$6/"
    printf module >"$6/uefi/$(printf module | shasum -a 256 | cut -d' ' -f1)"; echo '{"version": "0.0.1"}' >"$6/prebuilt-manifest.json"
    cd "$6" && shasum -a 256 prebuilt-manifest.json installer.img kernel.tar.zst >PREBUILT-SHA256SUMS ;;
  *) PATH=${PATH#*:} exec python3 "$@" ;;
esac
'''
REBOOT = '''#!/bin/sh
echo "installer reboot" >>"@/log"; rm -rf "@/run/piano" "@/run/installer-host" "@/old"; sleep 0.3
mkdir -p "@/run/piano/live"; echo 'STEP check' >"@/run/piano/live/install.log"
while read -r line; do echo "$line" >"@/live.new"; mv "@/live.new" "@/run/piano/live/screen.json"; sleep 0.3; done <"@/shows"
'''


def installer():
    """A small image sealed by the repository's own avbtool."""
    data = bytearray(3 * UNIT)
    data[:8], data[40] = b'ANDROID!', 2
    struct.pack_into('<8I', data, 8, UNIT, 0, UNIT, 0, 0, 0, 0, 4096)
    data[64:64 + 32] = b'rdinit=/init piano.installer=1'.ljust(32, b'\0')
    data[4096:] = os.urandom(len(data) - 4096)
    path = W / 'mac/install/installer.img'
    path.write_bytes(data)
    subprocess.run([sys.executable, REPO / 'tooling/build/support/avbtool.py', 'add_hash_footer', '--image', path, '--partition_name',
                    'boot', '--partition_size', str(max(4 * UNIT, 1 << 17)), '--algorithm', 'NONE', '--salt', '00' * 32], check=True)
    return path


def main():
    for folder in ('bin', 'vars', 'run', 'sys/block/sda', 'sys/block/sde', 'dev/disk/by-partlabel', 'mac/install/cache'):
        (W / folder).mkdir(parents=True)
    sgdisk = '#!/bin/sh\necho "table of $2" >"${1#--backup=}"\n'
    for name, text in (('adb', ADB), ('fastboot', FASTBOOT), ('sgdisk', sgdisk), ('ask-fastbootd', ASK), ('ask-state', STATE), ('python3', PYTHON), ('reboot', REBOOT)):
        (W / 'bin' / name).write_text(re.sub(r'(?<!\$)@', lambda _: str(W), text))   # not the one of "$@"
        (W / 'bin' / name).chmod(0o755)
    image, kernel = installer(), W / 'mac/install/cache/kernel.tar.zst'
    kernel.write_bytes(os.urandom(5 * UNIT))
    (W / 'mac/install/PREBUILT-SHA256SUMS').write_text(
        ''.join(f'{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n' for p in (image, kernel)))
    for name, value in {'mode': 'android', 'active': 'a', 'told': 'a', 'started-a': 'yes', 'started-b': 'yes', 'barred-a': 'no', 'barred-b': 'no',
                        'product': 'piano', 'serial': 'AAA', 'system': 'OS4.0.6.0.XPYCNXM', 'starts': '42', 'from': 'a', 'next': 'a', 'stopped': '',
                        'vars/unlocked': 'yes', 'vars/slot-count': '2', 'vars/snapshot-update-status': 'none', 'vars/is-logical:boot_b': 'no',
                        'vars/partition-size:boot_b': hex(image.stat().st_size), 'vars/partition-size:userdata': '0x1CF8000000'}.items():
        (W / name).write_text(value + '\n')
    for name in ('boot_a', 'init_boot_a', 'vendor_boot_a', 'boot_b'):
        (W / 'dev/disk/by-partlabel' / name).write_bytes(name.encode() * (UNIT // 4))

    ours, theirs = pty.openpty()
    tty.setraw(theirs)
    script = Path(sys.argv[2]).read_text().replace('export PATH=', f'export PATH={W}/bin:/sbin:', 1)   # where a Mac has sha256sum
    server = subprocess.Popen(['/bin/sh', '-c', script], stdin=subprocess.PIPE, stdout=ours)
    (W / 'port.new').write_text(os.ttyname(theirs))
    (W / 'port.new').rename(W / 'port')
    rest = b''
    while data := os.read(ours, 1 << 16):
        *lines, rest = (rest + data).split(b'\n')
        for line in lines:
            if line.startswith(b'W') and (W / 'old').exists():
                continue
            if line[:1] in (b'I', b'W') and b' ' in line:
                line = re.sub(rb'(?<![\w.])/(run|sys/block|dev/disk)/', os.fsencode(W) + rb'/\1/', line)
                line = line.replace(b"'/run'", b"'" + os.fsencode(W / 'run') + b"'")
            for asked, answers in ((b'fastbootd.py', 'bin/ask-fastbootd'), (b'boot_slot.py state', 'bin/ask-state')):
                line = line.replace(b'python3 /opt/piano/src/tooling/installer/' + asked, os.fsencode(W / answers))
            server.stdin.write(line + b'\n')
        server.stdin.flush()


main()
