#!/bin/bash
# SPDX-License-Identifier: BSD-2-Clause-Patent
# Build only. No installation, policy edits or authentication requests.
set -euo pipefail
src=$(cd "$(dirname "$0")" && pwd)
out="${1:-$src/../../../out/piano-fingerprint}"
mkdir -p "$out"
work=$(mktemp -d "$out/.admin.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
bundle="$work/PianoAdmin.bundle"
mkdir -p "$bundle/Contents/MacOS"
cp "$src/Info.plist" "$bundle/Contents/Info.plist"
plutil -lint "$bundle/Contents/Info.plist"
xcrun --sdk macosx clang++ -std=c++17 -Wall -Wextra -Werror "$src/tests/admin_policy_test.cpp" -o "$work/test"
"$work/test"
# The user and privileged hosts can load different slices on Apple systems.
flags=(-arch arm64 -arch arm64e -mmacosx-version-min=26.0 -isysroot "$(xcrun --sdk macosx --show-sdk-path)" -Wall -Wextra -Werror -O2)
for name in piano_ipc piano_ipc_policy; do
  xcrun --sdk macosx clang "${flags[@]}" -std=gnu17 -c "$src/../$name.c" -o "$work/$name.o"
done
xcrun --sdk macosx clang++ "${flags[@]}" -std=c++17 -fblocks -bundle \
  "$src/PianoAdmin.cpp" "$work/piano_ipc.o" "$work/piano_ipc_policy.o" \
  -framework CoreFoundation -framework Security -lbsm -Wl,-exported_symbol,_AuthorizationPluginCreate \
  -o "$bundle/Contents/MacOS/PianoAdmin"
codesign --force --sign - --identifier com.unixnu.PianoAdmin --pagesize 4096 "$bundle"
codesign --verify --all-architectures --strict -R='identifier "com.unixnu.PianoAdmin"' "$bundle"
test -s "$bundle/Contents/_CodeSignature/CodeResources"
if [[ -e "$out/PianoAdmin.bundle" ]]; then mv "$out/PianoAdmin.bundle" "$work/previous"; fi
mv "$bundle" "$out/PianoAdmin.bundle"
