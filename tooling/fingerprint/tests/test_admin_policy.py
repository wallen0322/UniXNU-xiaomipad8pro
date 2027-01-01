#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
"""Exercise the admin policy transaction with synthetic rules and no host writes."""
from copy import deepcopy
import importlib.util
import os
from pathlib import Path
import plistlib
import subprocess
import tempfile
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location('admin_policy', Path(__file__).resolve().parents[1] / 'admin/policy.py')
policy = importlib.util.module_from_spec(spec)
spec.loader.exec_module(policy)
PREFS, INSTALL = policy.RIGHTS
FACTORY = {
    PREFS: {'class': 'user', 'group': 'admin', 'allow-root': True, 'shared': True, 'comment': 'Preferences'},
    INSTALL: {'class': 'user', 'group': 'admin', 'allow-root': True, 'shared': False, 'timeout': 900,
              'version': 2, 'comment': 'Installer'},
}


class Fake:
    def __init__(self):
        self.shipped = deepcopy(FACTORY)
        self.db = {key: dict(policy.apple_rule(key, row), created=1.5, modified=2.5) for key, row in FACTORY.items()}
        self.db['system.login.console'] = {'class': 'evaluate-mechanisms', 'mechanisms': ['loginwindow:login']}
        self.backups = {}
        self.guards = set()
        self.changes = []
        self.fail_at = None

    def guard(self, key, active):
        (self.guards.add if active else self.guards.discard)(key)

    def factory(self, key):
        return deepcopy(self.shipped[key])

    def read(self, key):
        return deepcopy(self.db.get(key))

    def backup(self, key):
        return deepcopy(self.backups.get(key))

    def save(self, key, row):
        if key in self.backups:
            raise AssertionError('overwriting a backup')
        self.backups[key] = deepcopy(row)

    def retire(self, key, tag):
        if f'{key}.{tag}' in self.backups:
            raise AssertionError('overwriting an old backup')
        self.backups[f'{key}.{tag}'] = self.backups.pop(key)

    def update_os(self, key, **change):
        """A higher version in authorization.plist makes authd import that row over ours."""
        self.shipped[key].update(change, version=self.shipped[key].get('version', 0) + 1)
        self.db[key] = {'tries': 10000, 'timeout': 2147483647, 'authenticate-user': True, 'session-owner': False,
                        **self.shipped[key], 'created': 8.0, 'modified': 8.5}

    def ready(self):
        if self.fail_at == 'ready':
            raise policy.Refused('no device')

    def write(self, key, row):
        if not self.guards:
            raise AssertionError('unguarded policy write')
        self.changes.append(key)
        addition = {} if key in policy.RIGHTS else {
            'identifier': 'com.apple.security', 'requirement': 'identifier "com.apple.security" and anchor apple'}
        self.db[key] = dict(deepcopy(row), created=0.0, modified=4.5, **addition)
        if self.fail_at == key:
            self.fail_at = None
            raise OSError('interrupted after write')

    def remove(self, key):
        self.changes.append(key)
        del self.db[key]
        if self.fail_at == key:
            self.fail_at = None
            raise OSError('interrupted during removal')


class PolicyTests(unittest.TestCase):
    def setUp(self):
        # Never dispatch security, profiles, codesign or any other binary.
        guard = patch.object(policy.subprocess, 'run', side_effect=AssertionError('unexpected external command'))
        self.command = guard.start()
        self.addCleanup(guard.stop)

    def test_checks_are_read_only_and_names_are_restricted(self):
        db = Fake()
        self.assertEqual(policy.manage(db, PREFS, 'check'), 'original')
        for invalid in ('system.login.console', 'system.privilege.admin', 'system.preferences.', 'authenticate',
                        'system.install.software.iap', 'system.preferences.accounts', 'sudo', '', None):
            with self.subTest(invalid=invalid), self.assertRaises(policy.Refused):
                policy.manage(db, invalid, 'enable')
        self.assertEqual((db.backups, db.changes), ({}, []))

    def test_preserve_entire_original_and_limit_scope(self):
        for target in policy.RIGHTS:
            db = Fake()
            initial = deepcopy(db.db)
            fp, fallback = policy.names(target)
            self.assertEqual(policy.manage(db, target, 'enable'), 'enabled')
            self.assertEqual(db.guards, {target})
            self.assertEqual(db.changes, [fallback, fp, target])
            self.assertEqual(db.backups[target]['original'], initial[target])
            for key in initial.keys() - {target}:
                self.assertEqual(initial[key], db.db[key])
            self.assertEqual(db.db[target]['class'], 'rule')
            self.assertEqual(db.db[target]['rule'], [fp, fallback])
            self.assertEqual(db.db[target]['k-of-n'], 1)
            for key in (fallback, fp):
                self.assertEqual(db.db[key]['class'], 'user')
                self.assertEqual(db.db[key]['group'], 'admin')
                self.assertIs(db.db[key]['authenticate-user'], True)
            for k, v in policy.definition(initial[target]).items():
                if k != 'comment':
                    self.assertEqual(v, db.db[fallback][k])
            self.assertIs(db.db[fp]['shared'], False)
            self.assertIs(db.db[fp]['allow-root'], False)
            self.assertEqual((db.db[fp]['tries'], db.db[fp]['timeout']), (1, 1))
            self.assertEqual(db.db[fp]['mechanisms'], [
                'PianoAdmin:check,privileged', 'PianoAdmin:confirm', 'PianoAdmin:verify,privileged'])
            self.assertEqual(policy.manage(db, target, 'enable'), 'enabled')
            self.assertEqual(policy.manage(db, target, 'check'), 'enabled')
            self.assertEqual(len(db.changes), 3)
            db.fail_at = 'ready'  # lost sensor or unloaded bundle must not prevent a restore
            self.assertEqual(policy.manage(db, target, 'disable'), 'original')
            self.assertEqual(db.guards, set())
            self.assertEqual(db.changes[-3:], [target, fp, fallback])
            self.assertEqual(policy.definition(db.db[target]), policy.definition(initial[target]))
            self.assertEqual(set(db.db), set(initial))
            policy.manage(db, target, 'disable')
            self.assertEqual(len(db.changes), 6)

    def test_preauthorization_does_not_short_circuit_either_delegate(self):
        # With no existing credentials, authd treats a zero-timeout user
        # delegate as successful on PreAuthorize before asking for UI.
        for target in policy.RIGHTS:
            db = Fake()
            policy.manage(db, target, 'enable')
            for name in db.db[target]['rule']:
                row = db.db[name]
                self.assertIs(type(row['timeout']), int)
                self.assertGreater(row['timeout'], 0)
                self.assertLessEqual(row['timeout'], db.backups[target]['original']['timeout'])
                self.assertIs(row['authenticate-user'], True)

    def test_legacy_timeout_can_only_be_removed_after_a_full_match(self):
        for target in policy.RIGHTS:
            for interrupted in (False, True):
                db = Fake()
                policy.manage(db, target, 'enable')
                fp, _ = policy.names(target)
                db.db[fp].update(timeout=0, version=1)
                if interrupted:
                    db.db[target] = db.backups[target]['original']
                db.changes.clear()
                self.assertEqual(policy.manage(db, target, 'check'),
                                 'legacy-partial' if interrupted else 'legacy-enabled')
                with self.assertRaisesRegex(policy.Refused, 'legacy'):
                    policy.manage(db, target, 'enable')
                db.db[fp]['shared'] = True
                with self.assertRaises(policy.Refused):
                    policy.manage(db, target, 'disable')
                self.assertEqual(db.changes, [])
                db.db[fp]['shared'] = False
                self.assertEqual(policy.manage(db, target, 'disable'), 'original')
                self.assertNotIn(fp, db.db)
                self.assertEqual(policy.manage(db, target, 'enable'), 'enabled')
                self.assertEqual((db.db[fp]['timeout'], db.db[fp]['version']), (1, 2))

    def test_reject_nonstandard_right_or_factory_even_when_both_match(self):
        for change in ({'class': 'rule'}, {'group': 'staff'}, {'authenticate-user': False},
                       {'session-owner': True}, {'password-only': True}, {'extract-password': True},
                       {'securetoken-only': True}, {'mdm': True}, {'entitled': True},
                       {'require-apple-signed': True}, {'mechanisms': ['ThirdParty:prompt']},
                       {'shared': 1}, {'timeout': 0}, {'tries': 1}, {'identifier': 'someone.else'}):
            with self.subTest(change=change):
                db = Fake()
                db.db[PREFS].update(change)
                db.shipped[PREFS].update(change)
                with self.assertRaises(policy.Refused):
                    policy.manage(db, PREFS, 'enable')
                self.assertEqual((db.backups, db.changes), ({}, []))

    def test_disable_one_keeps_the_other_upgrade_guard(self):
        db = Fake()
        for right in policy.RIGHTS:
            policy.manage(db, right, 'enable')
        policy.manage(db, INSTALL, 'disable')
        self.assertEqual(db.guards, {PREFS})

    def test_preconditions_collisions_backup_and_drift(self):
        for key in policy.names(PREFS):
            db = Fake()
            db.db[key] = db.read(PREFS)
            with self.assertRaises(policy.Refused):
                policy.manage(db, PREFS, 'enable')
            self.assertEqual(db.changes, [])
        db = Fake()
        db.fail_at = 'ready'
        with self.assertRaises(policy.Refused):
            policy.manage(db, PREFS, 'enable')
        self.assertEqual((db.backups, db.changes), ({}, []))
        for key in (*policy.names(PREFS), PREFS, 'backup'):
            db = Fake()
            policy.manage(db, PREFS, 'enable')
            row = db.backups[PREFS]['original'] if key == 'backup' else db.db[key]
            row['group'] = 'staff'
            before = deepcopy(db.db)
            for action in ('enable', 'disable', 'check'):
                with self.subTest(key=key, action=action), self.assertRaises(policy.Refused):
                    policy.manage(db, PREFS, action)
                self.assertEqual(db.db, before)

    def test_interruption_rolls_back_and_does_not_replace_backup(self):
        for step in (*policy.names(INSTALL), INSTALL):
            db = Fake()
            original = db.read(INSTALL)
            db.fail_at = step
            with self.assertRaises(OSError):
                policy.manage(db, INSTALL, 'enable')
            self.assertEqual(db.backups[INSTALL]['original'], original)
            self.assertEqual(db.guards, set())
            self.assertEqual(policy.manage(db, INSTALL, 'check'), 'original')
            self.assertEqual(policy.manage(db, INSTALL, 'enable'), 'enabled')

    def test_interrupted_cleanup_is_resumable(self):
        db = Fake()
        policy.manage(db, PREFS, 'enable')
        db.fail_at = policy.names(PREFS)[0]
        with self.assertRaises(OSError):
            policy.manage(db, PREFS, 'disable')
        self.assertEqual(policy.manage(db, PREFS, 'check'), 'partial')
        self.assertEqual(policy.manage(db, PREFS, 'disable'), 'original')

    def test_os_update_while_enabled(self):
        for target in policy.RIGHTS:
            for legacy in (False, True):
                with self.subTest(target=target, legacy=legacy):
                    db = Fake()
                    policy.manage(db, target, 'enable')
                    fp, fallback = policy.names(target)
                    if legacy:
                        db.db[fp].update(timeout=0, version=1)
                    saved = db.backup(target)
                    db.update_os(target)
                    apple = db.read(target)
                    db.changes.clear()
                    self.assertEqual(policy.manage(db, target, 'check'), 'legacy-partial' if legacy else 'partial')
                    with self.assertRaisesRegex(policy.Refused, 'run disable'):
                        policy.manage(db, target, 'enable')
                    self.assertEqual((db.changes, db.guards), ([], {target}))
                    db.fail_at = 'ready'
                    self.assertEqual(policy.manage(db, target, 'disable'), 'original')
                    self.assertEqual((db.changes, db.guards), ([fp, fallback], set()))
                    self.assertEqual(db.db[target], apple)
                    self.assertEqual(db.backups, {target: saved})
                    db.fail_at = None
                    self.assertEqual(policy.manage(db, target, 'check'), 'original')
                    self.assertEqual(policy.manage(db, target, 'enable'), 'enabled')
                    self.assertEqual(set(db.backups), {target, f"{target}.{saved['tag']}"})
                    self.assertEqual(db.backups[f"{target}.{saved['tag']}"], saved)
                    self.assertEqual(db.backups[target]['original'], apple)
                    self.assertNotEqual(db.backups[target]['tag'], saved['tag'])
                    self.assertEqual(db.db[target]['version'], apple['version'])
                    self.assertEqual(policy.manage(db, target, 'disable'), 'original')
                    self.assertEqual(policy.definition(db.db[target]), policy.definition(apple))

    def test_os_update_with_a_changed_apple_policy_can_only_be_disabled(self):
        db = Fake()
        policy.manage(db, INSTALL, 'enable')
        db.update_os(INSTALL, timeout=300)
        apple = db.read(INSTALL)
        self.assertEqual(policy.manage(db, INSTALL, 'disable'), 'original')
        self.assertEqual((db.db[INSTALL], db.guards), (apple, set()))
        backups, before = deepcopy(db.backups), deepcopy(db.db)
        with self.assertRaisesRegex(policy.Refused, 'unsupported Apple policy'):
            policy.manage(db, INSTALL, 'enable')
        self.assertEqual((db.backups, db.db), (backups, before))

    def test_os_update_never_excuses_a_foreign_policy(self):
        foreign = ({'group': 'staff'}, {'comment': 'managed by someone'}, {'version': 9}, {'allow-root': False},
                   {'class': 'rule', 'rule': ['allow']}, {'shared': 0})
        for change in foreign:
            for disabled in (False, True):
                with self.subTest(change=change, disabled=disabled):
                    db = Fake()
                    policy.manage(db, INSTALL, 'enable')
                    if disabled:
                        policy.manage(db, INSTALL, 'disable')
                    db.update_os(INSTALL)
                    db.db[INSTALL].update(change)
                    state = deepcopy((db.db, db.backups, db.guards))
                    for action in ('check', 'enable', 'disable'):
                        with self.assertRaisesRegex(policy.Refused, 'existing policy differs'):
                            policy.manage(db, INSTALL, action)
                        self.assertEqual((db.db, db.backups, db.guards), state)
        # Our own delegate name with someone else's content also stays.
        db = Fake()
        policy.manage(db, INSTALL, 'enable')
        db.update_os(INSTALL)
        db.db[policy.names(INSTALL)[1]]['group'] = 'staff'
        state = deepcopy((db.db, db.backups, db.guards))
        with self.assertRaisesRegex(policy.Refused, 'changed delegate'):
            policy.manage(db, INSTALL, 'disable')
        self.assertEqual((db.db, db.backups, db.guards), state)

    def test_interrupted_enable_after_an_os_update(self):
        for step in (*policy.names(PREFS), PREFS):
            db = Fake()
            policy.manage(db, PREFS, 'enable')
            db.update_os(PREFS)
            policy.manage(db, PREFS, 'disable')
            apple = db.read(PREFS)
            db.fail_at = step
            with self.assertRaises(OSError):
                policy.manage(db, PREFS, 'enable')
            self.assertEqual(policy.definition(db.db[PREFS]), policy.definition(apple))
            self.assertEqual((db.backups[PREFS]['original'], len(db.backups)), (apple, 2))
            self.assertEqual((policy.manage(db, PREFS, 'check'), db.guards), ('original', set()))
            self.assertEqual(policy.manage(db, PREFS, 'enable'), 'enabled')
            self.assertEqual(len(db.backups), 2)
        # A crash between setting the old backup aside and saving the new one.
        db = Fake()
        policy.manage(db, PREFS, 'enable')
        policy.manage(db, PREFS, 'disable')
        db.update_os(PREFS)
        with patch.object(db, 'save', side_effect=OSError('power lost')), self.assertRaises(OSError):
            policy.manage(db, PREFS, 'enable')
        self.assertNotIn(PREFS, db.backups)
        self.assertEqual(policy.manage(db, PREFS, 'enable'), 'enabled')

    def test_old_backup_file_is_renamed_and_never_replaced(self):
        with tempfile.TemporaryDirectory() as folder, patch.object(policy, 'BACKUPS', Path(folder)):
            db = policy.Tablet()
            db.lock = os.open(folder, os.O_RDONLY)
            self.addCleanup(os.close, db.lock)
            current, tag = Path(folder, PREFS + '.plist'), 'a' * 32
            old = Path(folder, f'{PREFS}.{tag}.plist')
            db.save(PREFS, {'first': 1})
            db.retire(PREFS, tag)
            self.assertEqual(plistlib.loads(old.read_bytes()), {'first': 1})
            db.save(PREFS, {'second': 2})
            with self.assertRaises(policy.Refused):
                db.retire(PREFS, tag)
            self.assertEqual([plistlib.loads(p.read_bytes()) for p in (old, current)], [{'first': 1}, {'second': 2}])

    def test_failed_readback_reclaims_only_our_transaction(self):
        for key in (*policy.names(PREFS), PREFS):
            db = Fake()
            original = db.read(PREFS)
            write = db.write

            def normalize(name, row):
                write(name, row)
                if name == key and row['comment'].startswith('PianoAdmin '):
                    db.db[name]['version'] += 1

            with patch.object(db, 'write', side_effect=normalize), self.assertRaisesRegex(policy.Refused, 'read-back'):
                policy.manage(db, PREFS, 'enable')
            self.assertEqual(policy.manage(db, PREFS, 'check'), 'original')
            self.assertEqual(db.backup(PREFS)['original'], original)
            self.assertTrue(all(k not in db.db for k in policy.names(PREFS)))

    def test_competing_private_name_is_never_removed(self):
        db = Fake()
        fp, fallback = policy.names(PREFS)
        outsider = {'class': 'user', 'group': 'staff', 'comment': 'some other deployment'}
        write = db.write

        def race(key, row):
            write(key, row)
            if key == fallback:
                db.db[fp] = deepcopy(outsider)

        with patch.object(db, 'write', side_effect=race), self.assertRaises(policy.Refused):
            policy.manage(db, PREFS, 'enable')
        self.assertEqual(db.db[fp], outsider)
        self.assertNotIn(fallback, db.db)
        self.assertNotIn(PREFS, db.changes)

    def test_managed_or_ambiguous_device_and_command_failure(self):
        self.command.side_effect = None
        for status in (b'', b'Enrolled via DEP: No\nMDM enrollment: Yes', b'Unknown'):
            self.command.return_value = subprocess.CompletedProcess([], 0, stdout=status, stderr=b'')
            with self.assertRaises(policy.Refused):
                policy.unmanaged()
        self.command.return_value = subprocess.CompletedProcess([], 0, stdout=b'Enrolled via DEP: No\nMDM enrollment: No\n', stderr=b'')
        with patch.object(Path, 'glob', return_value=[]):
            policy.unmanaged()
        with patch.object(Path, 'glob', return_value=[Path('test.plist')]), self.assertRaises(policy.Refused):
            policy.unmanaged()
        db = policy.Tablet()
        self.command.return_value = subprocess.CompletedProcess([], 1, stdout=b'', stderr=b'authorizationdb unavailable')
        with self.assertRaises(policy.Refused):
            db.read(PREFS)
        self.command.return_value = subprocess.CompletedProcess([], 1, stdout=b'', stderr=b'NO (-60005)\n')
        self.assertIsNone(db.read(PREFS))
        self.command.return_value = subprocess.CompletedProcess([], 0, stdout=plistlib.dumps(FACTORY[PREFS]), stderr=b'YES (0)\n')
        self.assertEqual(db.read(PREFS), FACTORY[PREFS])

    def test_bundle_identity_signature_and_opt_in_gate(self):
        db = policy.Tablet()
        info = {'CFBundleIdentifier': policy.BUNDLE_ID, 'CFBundleExecutable': 'PianoAdmin'}
        probes = []

        def probe(*args):
            probes.append(args)
            if 'admin-check' in args:
                raise policy.Refused('operator has not opted in')

        with patch.object(policy, 'unmanaged'), patch.object(policy, 'trusted') as trust, \
                patch.object(Path, 'read_bytes', return_value=plistlib.dumps(info)), \
                patch.object(policy, 'command', side_effect=probe):
            with self.assertRaisesRegex(policy.Refused, 'opted in'):
                db.ready()
            self.assertEqual(trust.call_count, 3)
            self.assertEqual(probes[-1], (str(policy.CLI), 'admin-check'))
            self.assertEqual([p[-1] for p in probes[:-1]], [str(policy.BUNDLE), str(policy.CLI)])
            self.assertTrue(all(p[:3] == ('/usr/bin/codesign', '--verify', '--strict') for p in probes[:-1]))
            with patch.object(Path, 'read_bytes', return_value=plistlib.dumps(dict(info, CFBundleIdentifier='unknown'))):
                with self.assertRaisesRegex(policy.Refused, 'unexpected PianoAdmin'):
                    db.ready()
            self.assertEqual(len(probes), 3)

    def test_denied_second_preflight_preserves_original(self):
        db = Fake()
        with patch.object(db, 'ready', side_effect=[None, policy.Refused('changed')]):
            with self.assertRaisesRegex(policy.Refused, 'changed'):
                policy.manage(db, INSTALL, 'enable')
        self.assertNotIn(INSTALL, db.changes)
        self.assertEqual(policy.manage(db, INSTALL, 'check'), 'original')

    def test_preflight_guards_backup_and_database(self):
        db = Fake()
        with patch.object(db, 'save', return_value=None):
            with self.assertRaises(policy.Refused):
                policy.manage(db, INSTALL, 'enable')
        self.assertEqual(db.changes, [])
        with self.assertRaises(policy.Refused):
            policy.Tablet().remove(INSTALL)
        with self.assertRaises(policy.Refused):
            policy.Tablet().write('system.login.console', FACTORY[PREFS])


if __name__ == '__main__':
    unittest.main()
