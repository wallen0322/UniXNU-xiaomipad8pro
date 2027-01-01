#!/bin/bash
# SPDX-License-Identifier: GPL-2.0-or-later
# padctl: its Go tests, offline from vendor/, then the built program once through a key, a package and its export.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v go >/dev/null || { echo 'SKIP: no Go toolchain'; exit 0; }
W=$(mktemp -d)
trap 'chmod -R u+w "$W"; rm -rf "$W"' EXIT
export GOCACHE=$W/cache GOPATH=$W/go GOFLAGS=-mod=vendor GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0
[ -z "$(gofmt -l main.go internal)" ] || { echo 'FAIL: gofmt'; exit 1; }
go vet ./...
go test ./...
go build -trimpath -o "$W/padctl" .
GOOS=linux GOARCH=arm64 go build -trimpath -o "$W/padctl-tablet" .   # the maintenance system on the tablet

mkdir "$W/home" "$W/home/store" "$W/home/store/blobs"
sed -e 's|private/update/signing-key.pem|key.pem|' -e 's|private/update/store|store|' padctl.toml > "$W/home/padctl.toml"
python3 - "$W/home" <<'PY'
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
pad() { (cd "$W/home" && "$W/padctl" "$@"); }
refuses() { local why=$1; shift; if out=$(pad "$@" 2>&1); then echo "FAIL: $* passed"; exit 1; fi; grep -qF "$why" <<<"$out" || { echo "FAIL: $*: $out"; exit 1; }; }
refuses '没有签名密钥' package sign manifest.json
pad key new >/dev/null
refuses '不能覆盖' key new
pad package sign manifest.json | grep -qF '5 个文件'
pad package export out.tar >/dev/null
pad package verify out.tar | grep -qF 'pad1，版本 test-1'
printf x | dd of="$W/home/out.tar" bs=1 seek=2100 conv=notrunc 2>/dev/null
refuses '' package verify out.tar
refuses '参数个数' package export
refuses '没有 flash 这个命令' flash
echo 'ok: padctl'
