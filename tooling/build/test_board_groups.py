#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-or-later
"""Every driver the kernel collection links is in one group of modules.toml, and each group can be built: its script,
sources and descriptors exist. (`uses` is for the content hash; upstream's names three files the public tree does not have.)

The release check (support/prebuilt.py) refuses an archive that forgets a driver, but only after the kernel and every kext were built."""
import collections
import unittest

import board


class Groups(unittest.TestCase):
    def test_every_linked_driver_has_one_group(self):
        times = collections.Counter(name for group in board.GROUPS.values() for name in group['modules'])
        self.assertEqual(set(board.MODULES) - set(board.STACK) - set(times), set(), 'linked, but in no group')
        self.assertEqual(set(times) - set(board.MODULES), set(), 'in a group, but not linked')
        self.assertEqual([name for name, count in times.items() if count > 1], [])

    def test_the_files_of_a_group_exist(self):
        for name, group in board.GROUPS.items():
            with self.subTest(group=name):
                self.assertTrue((board.REPO / group['builder']).is_file(), group['builder'])
                for path in board.sources(name):
                    self.assertTrue(path.exists(), path)
                for module in group['modules']:
                    self.assertTrue(board.descriptor(module).is_file(), module)


if __name__ == '__main__':
    unittest.main()
