#!/bin/bash
# SPDX-License-Identifier: GPL-2.0-or-later
# padctl: its Go tests, offline from vendor/, then the built program once through a key, a package and its export.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v go >/dev/null || { echo 'SKIP: no Go toolchain'; exit 0; }
W=$(mktemp -d)
trap 'chmod -R u+w "$W"; rm -rf "$W"' EXIT
export GOCACHE=$W/cache GOPATH=$W/go GOFLAGS=-mod=vendor GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0
[ -z "$(gofmt -l ./*.go internal screen)" ] || { echo 'FAIL: gofmt'; exit 1; }
go vet ./...
go test ./...
go build -trimpath -o "$W/padctl" .
GOOS=linux GOARCH=arm64 go vet . ./screen
GOOS=linux GOARCH=arm64 go build -trimpath -o "$W/screen" ./screen   # what shows on the tablet

mkdir "$W/mac" "$W/mac/store" "$W/mac/store/blobs"
ln -s "$PWD/../installer" "$W/installer"
sed -e 's|private/update/signing-key.pem|key.pem|' -e 's|private/update/store|store|' -e 's|private/bundle|install|' -e 's|private/install|released|' -e 's|private/payload|payload|' -e 's|private/backup|backup|' padctl.toml > "$W/mac/padctl.toml"
python3 - "$W/mac" <<'PY'
import hashlib, json, sys
from pathlib import Path
home = Path(sys.argv[1])
def add(data):
    sha = hashlib.sha256(data).hexdigest()
    (home / 'store/blobs' / sha).write_bytes(data)
    return {'sha256': sha, 'bytes': len(data)}
system = {name: add(name.encode()) for name in ('kernel.macho', 'kernel.macho.adt', 'kernel.macho.trustcache')}
(home / 'manifest.json').write_text(json.dumps({
    'schema': 1, 'unit': 'pad1', 'version': 'test-1', 'esp': {'first_lba': 1, 'blocks': 1}, 'default': 'macos',
    'menu': [{'id': 'macos', 'type': 'xnu', 'path': 'kernel.macho'}], 'system': system, 'files': {},
    'userland': {'archive': add(b'tar'), 'apply': add(b'sh'), 'stage': 'x'}}))
PY
pad() { (cd "$W/mac" && "$W/padctl" "$@"); }
refuses() { local why=$1; shift; if out=$(pad "$@" 2>&1); then echo "FAIL: $* passed"; exit 1; fi; grep -qF "$why" <<<"$out" || { echo "FAIL: $*: $out"; exit 1; }; }
refuses '没有签名密钥' package sign manifest.json
pad key new >/dev/null
refuses '不能覆盖' key new
pad package sign manifest.json | grep -qF '5 个文件'
pad package export out.tar >/dev/null
pad package verify out.tar | grep -qF 'pad1，版本 test-1'
printf x | dd of="$W/mac/out.tar" bs=1 seek=2100 conv=notrunc 2>/dev/null
refuses '' package verify out.tar
refuses '参数个数' package export
pad package release out >/dev/null
[ "$(ls "$W/mac/out" | wc -l)" -eq 6 ]
refuses '[release]' update check
refuses '没找到安装镜像' build

# An installation from Android to the end against a stand-in tablet, whose installer runs the real server script.
python3 tests/stand-in-tablet.py "$W" "$PWD/../installer/server" &
T=$!
trap 'kill $T 2>/dev/null; chmod -R u+w "$W"; rm -rf "$W"' EXIT
for _ in $(seq 100); do [ -s "$W/port" ] && break; sleep 0.1; done
PATH=$W/bin:$PATH

# Android in slot b: nothing is done to the tablet, but what runs there is written down. Then an update that moved it to slot a.
echo OS4.0.5.0.XPYCNXM > "$W/system"
refuses '装一次更新' install --yes
echo a > "$W/vars/current-slot"
pad status | grep -qF '可以运行 padctl install'
echo OS5 > "$W/system"
refuses '还没有查过' install --yes   # nobody has read this system's anti-rollback number
echo OS4.0.6.0.XPYCNXM > "$W/system"
! grep -v ' devices$' "$W/log" | grep -qE '^fastboot|reboot' || { echo 'FAIL: restarted for a refusal'; exit 1; }
refuses '已取消' install --port "$(cat "$W/port")" </dev/null
[ -e "$W/android" ] && [ ! -e "$W/flashed" ] || { echo 'FAIL: written without a yes'; exit 1; }

: > "$W/log"
pad install --yes --port "$(cat "$W/port")" > "$W/said" 2>&1 || { cat "$W/said"; echo 'FAIL: install'; exit 1; }
grep -qF '可以拔线' "$W/said"
sed -n 's/^fastboot -s AAA //p' "$W/log" | grep -v getvar | sed "s|boot_b .*|boot_b IMAGE|" > "$W/did"
printf '%s\n' 'flash boot_b IMAGE' 'set_active b' 'reboot' | diff "$W/did" - || { echo 'FAIL: what was done to the tablet'; exit 1; }
python3 ../build/support/avbtool.py info_image --image "$W/flashed" | grep -q 'Partition Name:  *boot$'
cp "$W/flashed" "$W/boot.img"   # the name avbtool looks for
python3 ../build/support/avbtool.py verify_image --image "$W/boot.img" >/dev/null
cmp "$W/mac/install/installer.img" "$W/flashed"   # the one that stays on the tablet is the one that runs
cmp "$W/mac/install/installer.img" "$W/run/piano/cache/installer.img"
cmp "$W/mac/install/cache/kernel.tar.zst" "$W/run/piano/cache/kernel.tar.zst"
(cd "$W"/mac/backup/2* && shasum -a 256 -c SHA256SUMS >/dev/null && [ "$(wc -l < SHA256SUMS)" -eq 5 ])
cmp "$W"/mac/backup/2*/vendor_boot_a.img "$W/dev/disk/by-partlabel/vendor_boot_a"

# macOS alone: no adb. From the installer that stays on the tablet into fastbootd, and the installer again from there, by the record.
[ -f ../installer/fastbootd.py ]
echo a > "$W/vars/current-slot"; touch "$W/off"
refuses '没找到平板' status
refuses '打开安装器' fastboot
: > "$W/log"
pad fastboot --port "$(cat "$W/port")" | grep -qF '已经在 fastbootd 里'
grep -q '^installer' "$W/log"
pad status | grep -qF '可以安装'
echo 'Xiaomi/piano/piano:16/X/OS4.0.7.0.XPYCNXM:user/release-keys' > "$W/vars/system-fingerprint"
refuses '和记录的' install --yes
rm "$W/vars/system-fingerprint"
mv "$W/mac/backup/slots.json" "$W/slots.json"
refuses '版本记录' install --yes
mv "$W/slots.json" "$W/mac/backup/slots.json"
rm "$W/flashed"
pad install --yes --port "$(cat "$W/port")" > "$W/said" 2>&1 || { cat "$W/said"; echo 'FAIL: install from fastbootd'; exit 1; }
cmp "$W/mac/install/installer.img" "$W/flashed"
pad back >/dev/null
[ -e "$W/android" ]
pad fastboot | grep -qF '已经在 fastbootd 里'   # from Android
echo b > "$W/vars/current-slot"   # where an installer that never ran leaves it
pad back | grep -qF '已切回 a 槽'
[ -e "$W/android" ]
rm "$W/android"; echo b > "$W/vars/current-slot"; echo yes > "$W/vars/slot-successful:b"
pad back | grep -qF '槽位没换'   # Android is at home in b
echo 'ok: padctl'
