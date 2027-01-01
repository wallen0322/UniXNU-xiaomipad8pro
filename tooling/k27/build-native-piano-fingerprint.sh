#!/bin/bash
# SPDX-License-Identifier: BSD-2-Clause-Patent
# hlf1997, Snapdragon8Elite-Hackintosh PR #18. See docs/drivers/fingerprint.md.
set -euo pipefail
D=$(cd "$(dirname "$0")/../.." && pwd)
P=$D/package/PianoFingerprint
W=$D/package/PianoPower
O="$D/out/native-kexts/PianoFingerprint"
mkdir -p "$O/host-tests"
"${CXX:-c++}" -std=c++20 -Wall -Wextra -Werror -I "$D/package/include" \
    "$P/tests/fingerprint_host.cpp" -o "$O/host-tests/fingerprint_host"
"$O/host-tests/fingerprint_host"
bash "$P/tests/run-userland.sh"

. "$D/tooling/k27/k27-sdk-env.sh" headers
if [ -n "${PIANO_K27_SDK:-}" ] && [ ! -f "$PIANO_K27_SDK/xnu/bsd/sys/namei.h" ]; then
    echo "PianoFingerprint needs the updated private BSD headers. Regenerate the SDK per tooling/k27/kext-sdk.md." >&2
    exit 1
fi
python3 "$D/tooling/k27/build-native-kext.py" PianoFingerprint \
    "$P/PianoFingerprint.cpp" "$P/PianoFingerprintUserClient.cpp" \
    "$P/PianoFingerprintQtee.cpp" "$P/PianoFingerprintStorage.cpp" \
    "$W/QcomRpmh.c" "$W/Sm8750Scm.c" "$D/tooling/k27/NativeKextGlue.cpp" \
    -I "$P" -I "$W" -I "$D/package/common" -I "$K27_HEADER_ROOT/storage-abi/include" \
    ${K27_PRIVATE_HEADERS:+-I "$K27_PRIVATE_HEADERS"} ${PIANO_K27_SDK:+-I "$PIANO_K27_SDK/xnu/bsd"} \
    --obj "${K27_OBJ:-k27-native-obj}"
[ ! -f "$KERNEL" ] || python3 "$D/tooling/k27/check-kext-imports.py" "$O/objects.json" "$KERNEL" \
    --library-prefix _sm8750_scm_owner --library-prefix _sm8750_scm_beat \
    --library-prefix _sm8750_scm_bridged --library-prefix _sm8750_scm_waitq
