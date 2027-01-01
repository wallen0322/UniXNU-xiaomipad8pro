#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
"""Exercise the deployment script on synthetic files, never the host's PAM."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parents[1] / 'sudo-local.sh'
STOCK = b'''# sudo: auth account password session
auth       include        sudo_local
auth       sufficient     pam_smartcard.so
auth       required       pam_opendirectory.so
account    required       pam_permit.so
password   required       pam_deny.so
session    required       pam_permit.so
'''
RULE = b'auth sufficient /usr/local/lib/pam_piano_fp.so'
ORIGINAL = b'# Settings to keep\n\n#auth sufficient pam_tid.so'  # missing final LF

# Use a copy in a fresh directory. Change fixed system roots in that copy
# only. The deployed script has no root or command override parameters.
QUERIES = r'''
private="$PWD/private"
usr="$PWD/usr"
library="$PWD/Library"
id() { echo 0; }
ls() {
    echo 'fixture'
    if [[ -e acl && $2 == */usr/local ]]; then echo 'acl'; fi
}
stat() {
    local file=$3 mode=644 links=1 uid=0
    if [[ -d $file || $file == */piano-fp-cli.sh ]]; then mode=755; fi
    if [[ -e writable && $file == */usr/local/lib ]]; then mode=775; fi
    if [[ -e badowner && $file == */pam_piano_fp.so ]]; then uid=501; fi
    if [[ -e linked && $file == */sudo_local ]]; then links=2; fi
    echo "$uid 0 $mode $links 200"
}
profiles() {
    [[ "$*" == 'status -type enrollment' ]] || return 1
    if [[ -e unknown ]]; then return 1; fi
    echo 'Enrolled via DEP: No'
    if [[ -e managed ]]; then echo 'MDM enrollment: Yes'; else echo 'MDM enrollment: No'; fi
}
codesign() {
    [[ $1 == --verify && $2 == --strict ]] || return 1
    if [[ $4 == "$module" ]]; then
        [[ ! -e invalid-signature && $3 == '-R=identifier "com.unixnu.pam-piano-fp"' ]]
    elif [[ $4 == "$cli" ]]; then
        [[ ! -e invalid-cli && $3 == '-R=identifier "com.unixnu.piano-fp-cli"' ]]
    else
        return 1
    fi
}
'''
# Exercise the real lockf on macOS. Git Bash has Perl but no lockf or flock.
LOCKF = r'''
fixture_lockf() {
    [[ "$*" == '-s -t 0 9' ]] || return 1
    if command -v flock >/dev/null; then
        flock -n 9
    else
        perl -T -MFcntl=:flock -e '
            open my $lock, ">&=9" or die $!;
            flock($lock, LOCK_EX | LOCK_NB) or die $!;
        '
    fi
}
'''
PROBE = b'''#!/bin/bash
[[ $1 == pam-preflight && $# == 1 ]] || exit 1
echo preflight >> probes
if [[ -e change ]]; then echo '# external change' > private/etc/pam.d/sudo_local; fi
if [[ -e fail-before ]]; then exit 1; fi
if [[ -e contend ]] && grep -q 'pam_piano_fp.so' private/etc/pam.d/sudo_local 2>/dev/null; then
    "$BASH" -p ./simulate.sh disable > contender.log 2>&1 && exit 1
fi
if [[ -e fail-after ]] && grep -q 'pam_piano_fp.so' private/etc/pam.d/sudo_local 2>/dev/null; then exit 1; fi
exit 0
'''


class SudoLocal(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.pam = self.root / 'private/etc/pam.d'
        self.pam.mkdir(parents=True)
        self.local = self.pam / 'sudo_local'
        self.sudo = self.pam / 'sudo'
        self.sudo.write_bytes(STOCK)
        self.module = self.root / 'usr/local/lib/pam_piano_fp.so'
        self.module.parent.mkdir(parents=True)
        self.module.write_bytes(b'fixture')
        self.cli = self.root / 'usr/local/bin/piano-fp-cli.sh'
        self.cli.parent.mkdir(parents=True)
        self.cli.write_bytes(PROBE)
        self.cli.chmod(0o755)
        script = SCRIPT.read_text()
        start, end = script.index('private=/private'), script.index('pam=$private/')
        queries = QUERIES
        if sys.platform != 'darwin':
            script = script.replace('/usr/bin/lockf', 'fixture_lockf')
            queries += LOCKF
        script = script[:start] + queries + script[end:]
        script = script.replace('cli=$usr/local/bin/piano-fp-cli\n', 'cli=$usr/local/bin/piano-fp-cli.sh\n')
        self.script = self.root / 'simulate.sh'
        self.script.write_bytes(script.encode())

    def invoke(self, action, ok=True):
        bash = os.environ.get('TEST_BASH') or shutil.which('bash')
        self.assertTrue(bash)
        before = self.sudo.read_bytes()
        work = set(self.pam.parent.glob('.piano-sudo-edit*'))
        result = subprocess.run([bash, '-p', './simulate.sh', action], cwd=self.root,
                                capture_output=True, timeout=45)
        self.assertEqual(result.returncode == 0, ok, (result.stdout, result.stderr))
        self.assertEqual(self.sudo.read_bytes(), before)
        if result.returncode != 77:  # interrupted before EXIT cleanup
            self.assertEqual(set(self.pam.parent.glob('.piano-sudo-edit*')), work)
        return result

    def test_upgrade_guard(self):
        script = (SCRIPT.parents[1] / 'userland/install.sh').read_text()
        start = script.index('# A missing module can prevent PAM')
        guard = script[start:script.index('SIGNED_BUNDLES=$(staged_signed_bundles)', start)]
        header = 'R=. STATE=. MODE=--live MANIFEST=manifest.tsv\nsay() { echo "$1"; }\n'
        (self.root / 'upgrade.sh').write_bytes((header + guard).encode())
        receipt = b'piano-fingerprint\tfile\t1\t0755\troot\twheel\tabc\tfiles/pam\t/usr/local/lib/pam_piano_fp.so\t-\n'
        (self.root / 'receipt.tsv').write_bytes(receipt)
        manifest = self.root / 'manifest.tsv'
        bash = os.environ.get('TEST_BASH') or shutil.which('bash')

        def check(data, allowed):
            manifest.write_bytes(data)
            result = subprocess.run([bash, '-p', './upgrade.sh'], cwd=self.root, capture_output=True, timeout=20)
            self.assertEqual(result.returncode, 0 if allowed else 1, result)
            if not allowed:
                self.assertIn(b'disable the sudo', result.stdout)
        check(b'', True)
        self.local.write_bytes(RULE)
        check(receipt, True)
        check(b'', False)
        check(receipt.replace(b'abc', b'def'), False)
        self.local.unlink()
        folder = self.root / 'private/var/db/piano-admin'
        folder.mkdir(parents=True)
        for right in ('system.preferences', 'system.install.software'):
            marker = folder / ('active.' + right)
            marker.touch()
            check(b'', False)
            marker.unlink()
        check(b'', True)

    def test_absent_and_emergency_disable(self):
        self.invoke('check')
        self.assertFalse(self.local.exists())
        self.invoke('enable')
        self.assertEqual(self.local.read_bytes().splitlines()[1:], [RULE])
        self.assertEqual((self.root / 'probes').read_bytes().splitlines(), [b'preflight'] * 3)
        self.invoke('enable')
        self.assertEqual(self.local.read_bytes().count(RULE), 1)
        self.module.unlink()
        self.cli.unlink()
        self.sudo.write_bytes(b'# changed during an upgrade\n')
        self.invoke('disable')
        self.assertFalse(self.local.exists())
        self.invoke('disable')

    def test_round_trip_and_preserve_new_entries(self):
        self.local.write_bytes(ORIGINAL)
        self.local.chmod(0o644)
        self.invoke('enable')
        self.assertTrue(self.local.read_bytes().endswith(ORIGINAL))
        self.invoke('disable')
        self.assertEqual(self.local.read_bytes(), ORIGINAL)
        if os.name != 'nt':
            self.assertEqual(self.local.stat().st_mode & 0o777, 0o644)
        self.local.write_bytes(b'')
        self.invoke('enable')
        self.invoke('disable')
        self.assertEqual(self.local.read_bytes(), b'')
        self.invoke('enable')
        extra = b'auth required pam_smartcard.so\n'
        with self.local.open('ab') as file:
            file.write(extra)
        self.invoke('enable', False)
        self.invoke('disable')
        self.assertEqual(self.local.read_bytes(), extra)

    def test_disable_refuses_unrecognized_or_duplicate_module(self):
        self.local.write_bytes(ORIGINAL)
        self.invoke('enable')
        installed = self.local.read_bytes().removesuffix(ORIGINAL)
        for data in (b'# inserted header\n' + installed, RULE, installed + RULE,
                     installed + b'auth\tsufficient pam_piano_fp.so.2\n',
                     installed.replace(b'sufficient', b'required')):
            with self.subTest(data=data):
                self.local.write_bytes(data)
                result = self.invoke('disable', False)
                self.assertNotIn(b'Fingerprint sudo disabled', result.stdout)
                self.assertEqual(self.local.read_bytes(), data)

    def test_interrupted_publication_allows_emergency_disable(self):
        # Simulate abrupt exit after rename, without sending a real signal.
        normal = self.script.read_bytes()
        boundary = b'\nmv -f "$work/next" "$live"\n'
        self.assertEqual(normal.count(boundary), 1)
        self.script.write_bytes(normal.replace(boundary, boundary + b'trap - EXIT\nexit 77\n'))
        self.local.write_bytes(ORIGINAL)
        result = self.invoke('enable', False)
        self.assertEqual(result.returncode, 77)
        self.assertIn(RULE, self.local.read_bytes())
        self.script.write_bytes(normal)
        self.module.unlink()
        self.cli.unlink()
        self.invoke('disable')
        self.assertEqual(self.local.read_bytes(), ORIGINAL)

    def test_disable_preserves_legacy_edit_snapshot(self):
        self.invoke('enable')
        old_work = self.pam.parent / '.piano-sudo-edit'
        old_work.mkdir()
        original = old_work / 'original'
        original.write_bytes(b'# stale snapshot, do not restore')
        self.invoke('disable')
        self.assertFalse(self.local.exists())
        self.assertEqual(original.read_bytes(), b'# stale snapshot, do not restore')

    def test_concurrent_disable_cannot_interrupt_publication(self):
        (self.root / 'contend').touch()
        self.invoke('enable')
        self.assertIn(b'another edit', (self.root / 'contender.log').read_bytes())
        self.assertIn(RULE, self.local.read_bytes())
        self.invoke('disable')
        self.assertFalse(self.local.exists())

    def test_conflicting_local_method_or_unrecognized_system_policy(self):
        for line in (b'auth sufficient pam_tid.so\n', RULE, b'auth required pam_enterprise.so\n', b'# a\0b\n'):
            self.local.write_bytes(line)
            self.invoke('enable', False)
            self.assertEqual(self.local.read_bytes(), line)
        self.local.unlink()
        for data in (STOCK.replace(b'include', b'optional'),
                     STOCK.replace(b'sufficient', b'required'),
                     STOCK.replace(b'pam_opendirectory.so', b'pam_custom.so'),
                     STOCK + b'auth required pam_enterprise.so\n'):
            self.sudo.write_bytes(data)
            self.invoke('enable', False)
            self.assertFalse(self.local.exists())

    def test_unsafe_paths_or_managed_device(self):
        self.local.write_bytes(ORIGINAL)
        for path in ('linked', 'managed', 'unknown', 'acl', 'badowner', 'writable',
                     'invalid-signature', 'invalid-cli', 'usr/local/lib/pam_piano_fp.so.2',
                     'Library/Preferences/com.apple.security.smartcard.plist',
                     'Library/Managed Preferences/501/com.apple.extensiblesso.plist',
                     'private/var/db/ManagedConfigurationFiles/com.apple.pam'):
            with self.subTest(path=path):
                flag = self.root / path
                flag.parent.mkdir(exist_ok=True, parents=True)
                flag.touch()
                self.invoke('enable', False)
                self.assertEqual(self.local.read_bytes(), ORIGINAL)
                flag.unlink()

    def test_does_not_replace_concurrent_edits(self):
        self.local.write_bytes(ORIGINAL)
        (self.root / 'change').touch()
        self.invoke('enable', False)
        self.assertEqual(self.local.read_bytes(), b'# external change\n')

    def test_preflight_and_rollback(self):
        (self.root / 'fail-before').touch()
        self.invoke('enable', False)
        self.assertFalse(self.local.exists())
        (self.root / 'fail-before').unlink()
        (self.root / 'fail-after').touch()
        self.invoke('enable', False)
        self.assertFalse(self.local.exists())
        self.local.write_bytes(ORIGINAL)
        self.invoke('enable', False)
        self.assertEqual(self.local.read_bytes(), ORIGINAL)


if __name__ == '__main__':
    unittest.main()
