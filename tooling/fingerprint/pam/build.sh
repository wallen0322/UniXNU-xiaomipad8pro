#!/bin/bash
# SPDX-License-Identifier: BSD-2-Clause-Patent
# Build an optional sudo PAM module. Installation and activation are separate.
set -euo pipefail
src="$(cd "$(dirname "$0")" && pwd)"
out="${1:-$src/../../../out/piano-fingerprint}"
mkdir -p "$out"
work="$(mktemp -d "$out/.pam.XXXXXXXX")"
trap 'rm -f "$work/sudo_policy_test" "$work/pam_piano_fp.so"; rmdir "$work"' EXIT
cc=(xcrun --sdk macosx clang -std=gnu17 -Wall -Wextra -Werror -O2)
"${cc[@]}" "$src/tests/sudo_policy_test.c" -o "$work/sudo_policy_test"
"$work/sudo_policy_test"
module="$work/pam_piano_fp.so"
"${cc[@]}" -target arm64e-apple-macos26.0 -isysroot "$(xcrun --sdk macosx --show-sdk-path)" \
    -bundle "$src/pam_piano_fp.c" "$src/../piano_ipc.c" "$src/../piano_ipc_policy.c" \
    -Wl,-exported_symbol,_pam_sm_authenticate -Wl,-exported_symbol,_pam_sm_setcred \
    -lpam -lbsm -framework CoreFoundation -o "$module"
codesign --force --sign - --identifier com.unixnu.pam-piano-fp --pagesize 4096 "$module"
codesign --verify --strict -R='identifier "com.unixnu.pam-piano-fp"' "$module"
mv "$module" "$out/pam_piano_fp.so"
