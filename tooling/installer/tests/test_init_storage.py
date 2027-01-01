#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
"""init gives the storage no more commands at a time than it queues."""
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

INIT = (Path(__file__).resolve().parents[1] / 'init').read_text()


class Queues(unittest.TestCase):
    def limited(self, depth, units):
        """The units' queue depths after init, for a device whose descriptor says DEPTH."""
        with tempfile.TemporaryDirectory() as folder:
            host = Path(folder) / 'devices/platform/soc@0/1d84000.ufs'
            places = []
            for lun, queue in enumerate(units):
                places.append(host / f'host0/target0:0:0/0:0:0:{lun}/queue_depth')
                places[-1].parent.mkdir(parents=True)
                places[-1].write_text(f'{queue}\n')
            if depth is not None:
                (host / 'device_descriptor').mkdir()
                (host / 'device_descriptor/queue_depth').write_text(f'{depth}\n')
            driver = Path(folder) / 'bus/platform/drivers/ufshcd-qcom'
            driver.mkdir(parents=True)
            (driver / host.name).symlink_to(host)
            function = re.search(r'^limit_queues\(\) \{\n.*?^\}\n', INIT, re.M | re.S)[0]
            done = subprocess.run(['sh', '-c', function + 'limit_queues "$1"', 'sh', folder], capture_output=True, text=True, check=True)
            self.assertEqual(done.stderr, '')
            return [int(place.read_text()) for place in places]

    def test_a_unit_gets_the_devices_depth_less_the_drivers_own_command(self):
        # UFS 3.1: 32 commands; the well-known units (1) keep theirs.
        self.assertEqual(self.limited('0x20', [63, 63, 1]), [31, 31, 1])

    def test_a_device_that_takes_what_the_controller_has_is_left_alone(self):
        self.assertEqual(self.limited('0x40', [63, 63, 1]), [63, 63, 1])

    def test_a_queue_for_each_unit_or_no_answer_changes_nothing(self):
        for depth in ('0x00', '0x01', None):
            self.assertEqual(self.limited(depth, [63, 8]), [63, 8])

    def test_the_limit_is_set_before_the_partitions_are_used(self):
        self.assertLess(INIT.index('\nlimit_queues /sys\n'), INIT.index('stage-firmware >'))

    def test_a_failed_way_back_to_slot_a_is_never_passed_over(self):
        part = re.search(r'^if ! python3 \S+/boot_slot\.py home .*?^fi\n', INIT, re.M | re.S)[0]
        self.assertLess(INIT.index('blockdev --setro "$DISK"'), INIT.index(part))
        self.assertLess(INIT.index(part), INIT.index('stage-firmware >'))
        for program, left in (('exit 0', None), ('echo broken; exit 1', 'broken\n'), ('echo why >"$RUN/piano/home-failed"; exit 1', 'why\n'),
                              ('kill -9 $$', '')):
            with tempfile.TemporaryDirectory() as folder:
                (Path(folder) / 'piano').mkdir()
                (Path(folder) / 'python3').write_text(f'#!/bin/sh\nRUN={folder}\n{program}\n')
                (Path(folder) / 'python3').chmod(0o755)
                script = part.replace('/run/', folder + '/').replace('python3', folder + '/python3', 1)
                subprocess.run(['sh', '-c', script], capture_output=True, check=False)
                failed = Path(folder) / 'piano/home-failed'
                self.assertEqual(failed.read_text() if failed.exists() else None, left, program)


if __name__ == '__main__':
    unittest.main()
