#!/bin/sh
# SPDX-License-Identifier: BSD-2-Clause-Patent
# Copyright (c) 2026 yzddMr6 and contributors. All rights reserved.
# Copyright (c) 2026, Leo Zhang. All rights reserved.
# Origin: https://github.com/yzddmr6/onepluspad-2pro-macos image/erhai-persist.sh (d1a5973c485aaa1561314a8c45beb81eb17af7e3) at
# 8ba1bacd308cd8c9f370867ffa0f331450a854c4, adapted for Piano (NOTICE.md next to this file).
#
# Legacy tool, excluded from installation and startup. Running this script can change both the computer name and the local
# hostname. It acts once per Data volume when the computer name is unset or still matches the product name.
#
# XXXX is what tells the tablets apart to the kernel too (package/include/PianoUnitMac.h): the last two bytes of the Wi-Fi address
# iBoot's property carries, or, where that is one of the shared placeholders 02:50:49:41:4e:01 to 04, the hardware serial's hash.
set -u
MODEL='Xiaomi Pad 8 Pro'
STATE=/private/var/db/piano-userland/computer-name
[ ! -f "$STATE" ] || exit 0

say() { /usr/bin/logger -t piano-computer-name "$*"; }

name=$(/usr/sbin/scutil --get ComputerName 2>/dev/null) || name=$MODEL   # none is set yet
if [ "$name" = "$MODEL" ]; then
  chosen=$(/usr/sbin/ioreg -p IODeviceTree -n chosen -r -d 1) || exit 1
  suffix=$(printf '%s\n' "$chosen" | /usr/bin/sed -n 's/.*"mac-address-wifi0" = <\([0-9a-fA-F]\{12\}\)>.*/\1/p' |
    /usr/bin/grep -v '^025049414e0[1-4]$' | /usr/bin/cut -c 9-12)
  if [ -z "$suffix" ]; then
    serial=$(printf '%s\n' "$chosen" | /usr/bin/sed -n 's/.*"piano-hw-serial" = <"\([0-9a-fA-F]\{8\}\)">.*/\1/p')
    [ -z "$serial" ] || suffix=$(printf '%s' "$serial" | /usr/bin/tr A-F a-f | /sbin/md5 -q | /usr/bin/cut -c 1-4)
  fi
  [ -n "$suffix" ] || { say 'the device tree has neither a Wi-Fi address nor a serial of this tablet'; exit 0; }
  suffix=$(printf '%s' "$suffix" | /usr/bin/tr a-f A-F)
  /usr/sbin/scutil --set ComputerName "$MODEL ($suffix)" && /usr/sbin/scutil --set LocalHostName "Xiaomi-Pad-8-Pro-$suffix" || exit 1
  say "named $MODEL ($suffix)"
fi
/bin/mkdir -p "${STATE%/*}" && : > "$STATE"
