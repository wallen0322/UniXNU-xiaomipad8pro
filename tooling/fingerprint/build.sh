#!/bin/bash
# SPDX-License-Identifier: BSD-2-Clause-Patent
# Only build the broker and the enrollment tool. The matched OS image
# includes them through configs/userland.toml. No private assets at build time.
set -euo pipefail
src="$(cd "$(dirname "$0")" && pwd)"
out="${1:-$src/../../out/piano-fingerprint}"
mkdir -p "$out"
tmp="$(mktemp -d "$out/.build.XXXXXXXX")"
trap 'rm -f "$tmp/piano-fpd" "$tmp/piano-fp-cli"; rmdir "$tmp"' EXIT
flags=(-target arm64e-apple-macos26.0 -isysroot "$(xcrun --sdk macosx --show-sdk-path)"
       -std=gnu17 -Wall -Wextra -Werror -O2 -I "$src/../../package/PianoFingerprint")
ipc=("$src/piano_ipc.c" "$src/piano_ipc_policy.c")
xcrun --sdk macosx clang "${flags[@]}" "$src/piano_fp_cli.c" "${ipc[@]}" -lbsm -lpam -o "$tmp/piano-fp-cli"
xcrun --sdk macosx clang "${flags[@]}" -fblocks "$src/piano_fpd.c" "$src/piano_fp_client.c" \
    "$src/piano_gfpia.c" "$src/piano_fp_db.c" "${ipc[@]}" \
    -lbsm -framework IOKit -framework CoreFoundation -framework OpenDirectory -framework SystemConfiguration \
    -framework Security -o "$tmp/piano-fpd"
for binary in piano-fpd piano-fp-cli; do
    codesign --force --sign - --identifier "com.unixnu.$binary" --pagesize 4096 "$tmp/$binary"
    codesign --verify --strict "$tmp/$binary"
    mv "$tmp/$binary" "$out/$binary"
done
