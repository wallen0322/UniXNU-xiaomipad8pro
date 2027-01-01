#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
"""Opt-in PianoAdmin policies for a local test tablet. Default: inspect only.

Use sudo python3 -I policy.py {enable,disable} RIGHT for one right at a time.
Only authd's public security(1) interface is used. No offline database editing.
"""
import argparse
from contextlib import contextmanager
import os
from pathlib import Path
import plistlib
import re
import stat
import subprocess
import sys
import uuid


RIGHTS = ('system.preferences', 'system.install.software')
BACKUPS = Path('/private/var/db/piano-admin')
FACTORY = Path('/System/Library/Security/authorization.plist')
BUNDLE = Path('/Library/Security/SecurityAgentPlugins/PianoAdmin.bundle')
CLI = Path('/usr/local/bin/piano-fp-cli')
SECURITY = '/usr/bin/security'
BUNDLE_ID = 'com.unixnu.PianoAdmin'
MECHANISMS = ['PianoAdmin:check,privileged', 'PianoAdmin:confirm', 'PianoAdmin:verify,privileged']


class Refused(Exception):
    pass


def require(ok, message):
    if not ok:
        raise Refused(message)


def equal(a, b):
    # plist booleans are not interchangeable with integers.
    return plistlib.dumps(a) == plistlib.dumps(b)


def definition(row, private=False):
    require(isinstance(row, dict), 'authorizationdb did not return a dictionary')
    fields = dict(row)
    for key in ('created', 'modified'):  # authd regenerates its timestamps on writes
        if key in fields:
            require(type(fields.pop(key)) in (int, float), 'invalid authorizationdb timestamp')
    if private:
        # authd records the creating process on new rights. These fields are
        # never ignored on a factory right or accepted from the backup.
        if 'identifier' in fields or 'requirement' in fields:
            identifier = fields.pop('identifier', '')
            requirement = fields.pop('requirement', '')
            require(identifier == 'com.apple.security' and
                    requirement == 'identifier "com.apple.security" and anchor apple',
                    'unexpected creator of a private right')
    return fields


def shipped_rule(factory):
    """Expand only the defaults emitted by Apple's RC_USER reader (authd/rule.c)."""
    require(isinstance(factory, dict), 'missing Apple definition')
    row = {'version': 0, 'tries': 10000, 'timeout': 2147483647,
           'authenticate-user': True, 'session-owner': False, **factory}
    require(type(row['version']) is int and row['version'] >= 0 and
            isinstance(row.get('comment', ''), str), 'invalid factory metadata')
    return row


def apple_rule(right, factory):
    require(right in RIGHTS, 'unsupported right')
    expected = {'class': 'user', 'authenticate-user': True, 'group': 'admin', 'allow-root': True,
                'session-owner': False, 'tries': 10000, 'shared': right == RIGHTS[0],
                'timeout': 2147483647 if right == RIGHTS[0] else 900}
    row = shipped_rule(factory)
    policy = {k: v for k, v in row.items() if k not in ('comment', 'version')}
    require(equal(policy, expected), f'{right}: unsupported Apple policy or additional restrictions')
    return row


def names(right):
    require(right in RIGHTS, 'unsupported right')
    return 'com.unixnu.piano.fingerprint.' + right, 'com.unixnu.piano.original.' + right


def rules(right, original, tag):
    fp, password = names(right)
    require(isinstance(tag, str) and re.fullmatch('[a-f0-9]{32}', tag), 'invalid backup marker')
    marker = f'PianoAdmin {right} {tag}'
    # Both alternatives are authd user rules. A successful mechanism still
    # has to supply an authenticated user that macOS finds in group admin.
    # authd's _evaluate_class_user returns success for zero-timeout
    # preauthorization without invoking the mechanisms. In a 1-of-2 rule
    # this also skips the password delegate. Use the shortest positive
    # whole-second lifetime and never share this credential across clients.
    return {
        password: {**original, 'comment': marker + ' original'},
        fp: {'class': 'user', 'authenticate-user': True, 'group': 'admin',
             'shared': False, 'session-owner': False, 'allow-root': False, 'timeout': 1,
             'tries': 1, 'mechanisms': MECHANISMS, 'version': 2, 'comment': marker + ' fingerprint'},
        right: {'class': 'rule', 'k-of-n': 1, 'rule': [fp, password],
                'version': original['version'], 'comment': marker},
    }


def matches(live, expected, private=False):
    if live is None or expected is None:
        return live is expected
    return equal(definition(live, private), expected)


def inspect(db, right, original, plan):
    fp, password = names(right)
    live = db.read(right)
    active = plan and matches(live, plan[right])
    require(active or matches(live, original), f'{right}: existing policy differs, refusing to overwrite')
    present = []
    for key in (fp, password):
        child = db.read(key)
        if child is None:
            require(not active, 'active policy has a missing delegate')
        else:
            require(plan and matches(child, plan[key], private=True), f'{key}: collision or changed delegate')
            present.append(key)
    return 'enabled' if active else 'partial' if present else 'original'


def restore(db, right, original, plan, attempted=None):
    # Restore the public right first. A crash afterwards leaves no references
    # to half-removed policies and disable can finish the remaining cleanup.
    # A failed publication may have been normalized differently on read-back.
    # During that transaction only, reclaim our uniquely tagged writes. A
    # subsequent disable always requires the full snapshot to match.
    def ours(key, live):
        if attempted is not None:
            return key in attempted and isinstance(live, dict) and live.get('comment') == plan[key]['comment']
        return matches(live, plan[key], private=key != right)

    live = db.read(right)
    if not matches(live, original):
        require(ours(right, live), 'policy changed before restore')
        if attempted is None:
            require(inspect(db, right, original, plan) == 'enabled', 'changed before restore')
        require(equal(db.read(right), live), 'policy changed before restore')
        db.write(right, original)
    require(matches(db.read(right), original), 'could not verify original policy, preserving delegates')
    for key in names(right):
        child = db.read(key)
        if child is None or (attempted is not None and not ours(key, child)):
            continue
        require(matches(db.read(right), original) and ours(key, child),
                'policy changed during restore')
        db.remove(key)
        require(db.read(key) is None, f'{key}: removal did not persist')
    require(inspect(db, right, original, plan) == 'original', 'incomplete restore')


def manage(db, right, action):
    require(action in ('check', 'enable', 'disable') and right in RIGHTS, 'unknown action or right')
    backup = db.backup(right)
    legacy = updated = False
    if backup is None:
        original = apple_rule(right, db.factory(right))
        plan = None
    else:
        require(isinstance(backup, dict) and set(backup) == {'right', 'original', 'tag'} and
                backup['right'] == right, 'invalid policy backup')
        original = definition(backup['original'])
        require(equal(apple_rule(right, original), original), 'unexpected saved policy')
        plan = rules(right, original, backup['tag'])
        # Permit recovery of an exact v1 installation, including an interrupted
        # one. Never publish a legacy delegate or overwrite an unknown policy.
        fp = names(right)[0]
        previous = dict(plan[fp], version=1, timeout=0)
        if matches(db.read(fp), previous, private=True):
            plan[fp] = previous
            legacy = True
        # An OS update with a higher rule version makes authd replace our right
        # with Apple's. Leave that one alone: only our delegates and the guard
        # are left to remove, and the backup describes the previous OS.
        live = db.read(right)
        if not matches(live, plan[right]) and not matches(live, original):
            current = shipped_rule(db.factory(right))
            if matches(live, current):
                original = current
                updated = True

    status = inspect(db, right, original, plan)
    if action == 'check':
        return 'legacy-' + status if legacy else status
    if action == 'disable':
        if status != 'original':
            restore(db, right, original, plan)
        db.guard(right, False)
        return 'original'
    require(not legacy, 'legacy fingerprint policy, run disable before enabling the new policy')
    require(status != 'partial', 'unfinished deployment, run disable before retrying')
    require(equal(original, apple_rule(right, db.factory(right))), 'Apple policy changed since the last backup')
    db.ready()
    if status == 'enabled':
        db.guard(right, True)
        return status
    if backup is None or updated:
        raw = db.read(right)
        require(matches(raw, original), 'original changed before backup')
        record = {'right': right, 'original': raw, 'tag': uuid.uuid4().hex}
        if updated:
            db.retire(right, backup['tag'])
        db.save(right, record)
        saved = db.backup(right)
        require(saved is not None and equal(saved, record), 'could not verify backup')
        plan = rules(right, original, record['tag'])
    db.guard(right, True)
    attempted = set()
    try:
        for key, row in plan.items():
            if key == right:
                require(all(matches(db.read(k), plan[k], private=True) for k in names(right)),
                        'a delegate changed before publication')
                db.ready()
            require(matches(db.read(key), original if key == right else None), f'{key}: changed before write')
            attempted.add(key)
            db.write(key, row)
            require(matches(db.read(key), row, private=key != right), f'{key}: read-back mismatch')
        require(inspect(db, right, original, plan) == 'enabled', 'could not verify deployment')
    except BaseException:
        restore(db, right, original, plan, attempted)
        db.guard(right, False)
        raise
    return 'enabled'


def command(*args, data=b'', missing=False):
    result = subprocess.run(args, input=data, capture_output=True, timeout=30, cwd='/',
                            env={'LC_ALL': 'C', 'PATH': '/usr/bin:/bin:/usr/sbin:/sbin'})
    if result.returncode and missing and not result.stdout and result.stderr.strip() == b'NO (-60005)':
        return None  # AuthorizationRightGet reports errAuthorizationDenied for an absent right.
    require(not result.returncode, f'{args[0]} {args[1]} failed ({result.returncode})')
    return result.stdout


def trusted(path, directory=False):
    for part in (*reversed(path.parents), path):
        info = part.lstat()
        kind = stat.S_ISDIR(info.st_mode) if directory or part != path else (
            stat.S_ISREG(info.st_mode) and info.st_nlink == 1)
        require(kind and info.st_uid == 0 and not (info.st_mode & 0o022), f'unsafe ownership or path: {part}')
        # A named ACL can grant writes even on an otherwise protected path.
        acl = command('/bin/ls', '-lde', str(part)).splitlines()[1:]
        require(all(b' deny ' in ace for ace in acl), f'unexpected access list: {part}')


def unmanaged():
    status = command('/usr/bin/profiles', 'status', '-type', 'enrollment').decode('utf-8')
    lines = {line.strip() for line in status.splitlines() if line.strip()}
    require(lines == {'Enrolled via DEP: No', 'MDM enrollment: No'}, 'managed or unknown enrollment status')
    for location in ('Preferences', 'Managed Preferences', 'Managed Preferences/*'):
        for service in ('security.smartcard', 'extensiblesso'):
            require(not any(Path('/Library').glob(f'{location}/com.apple.{service}*.plist')),
                    'smart card or SSO configuration detected')


class Tablet:
    def guard(self, right, active):
        # Keep the userland installer from replacing a live mechanism.
        # The original rule remains backed up after successful removal.
        guard = BACKUPS / ('active.' + right)
        if active:
            if not guard.exists():
                with open(guard, 'xb') as out:
                    os.fsync(out.fileno())
        else:
            guard.unlink(missing_ok=True)
        os.fsync(self.lock)

    def factory(self, right):
        trusted(FACTORY)
        return plistlib.loads(FACTORY.read_bytes())['rights'][right]

    def ready(self):
        unmanaged()
        info = BUNDLE / 'Contents/Info.plist'
        executable = BUNDLE / 'Contents/MacOS/PianoAdmin'
        for path in (info, executable, CLI):
            trusted(path)
        metadata = plistlib.loads(info.read_bytes())
        require(metadata.get('CFBundleIdentifier') == BUNDLE_ID and
                metadata.get('CFBundleExecutable') == executable.name, 'unexpected PianoAdmin bundle')
        for binary, identifier in ((BUNDLE, BUNDLE_ID), (CLI, 'com.unixnu.piano-fp-cli')):
            command('/usr/bin/codesign', '--verify', '--strict', f'-R=identifier "{identifier}"', str(binary))
        command(str(CLI), 'admin-check')

    def read(self, key):
        data = command(SECURITY, 'authorizationdb', 'read', key, missing=True)
        return None if data is None else plistlib.loads(data)

    def write(self, key, value):
        require(key in RIGHTS or key in {k for r in RIGHTS for k in names(r)}, 'unrecognised right')
        command(SECURITY, 'authorizationdb', 'write', key, data=plistlib.dumps(value))

    def remove(self, key):
        require(key in {k for r in RIGHTS for k in names(r)}, 'can only remove private delegates')
        command(SECURITY, 'authorizationdb', 'remove', key)

    def backup(self, right):
        path = BACKUPS / (right + '.plist')
        try:
            info = path.lstat()
        except FileNotFoundError:
            return None
        trusted(path)
        require(stat.S_IMODE(info.st_mode) == 0o600, 'backup is not private')
        return plistlib.loads(path.read_bytes())

    def save(self, right, record):
        path = BACKUPS / (right + '.plist')
        # Exclusive creation, fsync and a read-back all precede the first write to authd.
        with open(path, 'xb') as out:
            plistlib.dump(record, out)
            out.flush()
            os.fsync(out.fileno())
        os.fsync(self.lock)

    def retire(self, right, tag):
        # Keep the backup of the previous OS under its own marker. An
        # interruption before the next save leaves Apple's rule and no backup,
        # as before the first enable.
        old = BACKUPS / f'{right}.{tag}.plist'
        require(not os.path.lexists(old), f'{old.name} already exists')
        os.rename(BACKUPS / (right + '.plist'), old)
        os.fsync(self.lock)

    @contextmanager
    def session(self, action):
        import fcntl
        if action != 'check':
            BACKUPS.mkdir(mode=0o700, exist_ok=True)
        elif not BACKUPS.exists():
            yield
            return
        trusted(BACKUPS, directory=True)
        require(stat.S_IMODE(BACKUPS.lstat().st_mode) == 0o700, 'unsafe backup directory')
        self.lock = os.open(BACKUPS, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        try:
            fcntl.flock(self.lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            yield
        finally:
            os.close(self.lock)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', nargs='?', choices=('check', 'enable', 'disable'), default='check')
    parser.add_argument('right', nargs='?', choices=RIGHTS)
    args = parser.parse_args()
    if args.action != 'check' and not args.right:
        parser.error('select exactly one administrator right')
    if sys.platform != 'darwin' or os.uname().machine not in ('arm64', 'arm64e') or os.geteuid() != 0 or not sys.flags.isolated:
        parser.error('run locally on the test tablet using sudo python3 -I')
    os.umask(0o077)
    db = Tablet()
    try:
        with db.session(args.action):
            for right in ([args.right] if args.right else RIGHTS):
                print(right, manage(db, right, args.action))
    except (OSError, Refused, ValueError, KeyError, TypeError, plistlib.InvalidFileException,
            subprocess.SubprocessError) as exc:
        parser.exit(1, f'Stopped: {exc}. Existing backups are kept in {BACKUPS}.\n')


if __name__ == '__main__':
    main()
