# SPDX-License-Identifier: GPL-2.0-or-later
"""The Python side of pack/reference_test.go: what the tablet's own updater makes of a package. JSON in on stdin, JSON out.

  reference.py verdicts              manifests' texts -> for each, whether package.check takes it
  reference.py seal KEY              a manifest -> package.json
  reference.py unseal PUBLIC         package.json -> the manifest
  reference.py archive TAR PUBLIC    the package file as the updater opens it -> the SHA-256 of every piece it reads"""
import hashlib
import json
import sys
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'update'))
import package  # noqa: E402


def takes(text):
    try:
        package.check(json.loads(text))
    except (package.Bad, ValueError):
        return False
    return True


what, *args = sys.argv[1:]
if what == 'verdicts':
    print(json.dumps([takes(text) for text in json.load(sys.stdin)]))
elif what == 'seal':
    sys.stdout.buffer.write(package.seal(json.load(sys.stdin), args[0]))
elif what == 'unseal':
    print(json.dumps(package.unseal(sys.stdin.buffer.read(), args[0])))
elif what == 'archive':
    import updater
    source = updater.Archive(args[0])
    manifest = package.unseal(source.package(), args[1])
    print(json.dumps({p['sha256']: hashlib.sha256(source.blob(p['sha256']).read()).hexdigest() for p in package.pieces(manifest)}))
else:
    sys.exit(f'unknown request {what}')
