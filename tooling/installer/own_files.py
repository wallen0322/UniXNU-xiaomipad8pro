# SPDX-License-Identifier: BSD-2-Clause-Patent
"""What only this tablet's own Android has and no release may carry, made into the files macOS's drivers and programs read: the keys a
Xiaomi charger is authenticated with, the loudspeakers' protection, and the side fingerprint sensor's firmware and models. Every layout
keeps the partitions they come from, and /data is not one of them. macOS runs without each part: one that cannot be made is noted and
left out, and the next installation or update tries again."""
import hashlib
import importlib.util
import io
import os
from pathlib import Path
import plistlib
import struct
import subprocess
import sys
import tarfile
import tempfile

from board import REPO
from layout import note

CALIBRATION = 'fsalgo_rdc.bin'   # in persist: the resistance of each of this tablet's loudspeakers, as the factory measured it
SPEAKERS = REPO / 'tooling/audio/spk-prot-extract.py'
# The drivers' files: path below the ESP's EFI/UniXNU/firmware, and the property of /chosen with the size and SHA-256 the driver goes by
# (package/PianoPower/PianoPower.cpp unitPin, package/PianoAudio/AudioBoard.cpp audioUnitPin).
PINS = {'PianoPower/mipps-keys.bin': 'piano-mipps-pin', 'PianoAudio/spk-prot.bin': 'piano-spk-prot-pin',
        'PianoAudio/spk-re25.bin': 'piano-spk-re25-pin'}
FINGERPRINT = 'private/var/piano/fingerprint'   # on the Data volume (tooling/fingerprint/piano_fpd.c)
FINGERPRINT_ARGUMENT = 'piano-fingerprint=1'
FINGERPRINT_ARCHIVE = 'EFI/UniXNU/Update/fingerprint.tar'   # on the ESP, for a Data volume that stays: tooling/update/piano-update.sh
USERS = 'private/var/db/dslocal/nodes/Default/users'


def _module(name, path):
    spec = importlib.util.spec_from_file_location(name, REPO / path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def _android(reader, partition, path):
    return (reader.root(partition) / path).read_bytes()


def charger(reader):
    keys = _module('mipps_keys', 'tooling/charging/mipps_keys.py')
    return {'PianoPower/mipps-keys.bin': keys.key_file(_android(reader, 'vendor_a', 'bin/batterysecret'))}


def speakers(reader):
    tuning = reader.root('odm_a') / 'etc/acdbdata/Mi/Mi_acdb_cal.acdb'
    measured = sorted(path for path in reader.root('persist').rglob(CALIBRATION) if path.is_file() and not path.is_symlink())
    if len(measured) != 1:
        raise ValueError(f'persist has {len(measured)} files {CALIBRATION}')
    found = {}
    with tempfile.TemporaryDirectory(prefix='speakers-') as folder:
        for job, source, name in (('params', tuning, 'spk-prot.bin'), ('re25', measured[0], 'spk-re25.bin')):
            made = Path(folder) / name
            result = subprocess.run([sys.executable, '-I', SPEAKERS, job, source, made], stdout=subprocess.PIPE,
                                    stderr=subprocess.STDOUT, text=True)
            if result.returncode:
                raise ValueError(f'{job}: {result.stdout.strip()[-200:]}')
            found['PianoAudio/' + name] = made.read_bytes()
    return found   # the driver takes both or neither


def _tried(part, make, reader):
    try:
        return make(reader)
    except Exception as error:   # whatever it is: nothing here is needed to install or to start
        note('own-file', without=part, error=f'{type(error).__name__}: ' + ' '.join(str(error).split())[:200])
        return {}


def for_drivers(reader):
    """{path below the ESP's firmware folder: bytes}."""
    return {**_tried('charger', charger, reader), **_tried('loudspeaker-protection', speakers, reader)}


def pins(files):
    """{property of /chosen: value} for FILES of for_drivers()."""
    return {PINS[path]: struct.pack('<I', len(data)) + hashlib.sha256(data).digest() for path, data in files.items()}


def _fingerprint(reader):
    goodix, folder = _module('goodix_files', 'tooling/fingerprint/goodix_files.py'), reader.root('modem_a') / 'image'
    return goodix.files(_android(reader, 'odm_a', 'lib64/libgf_hal.so'), lambda name: (folder / name).read_bytes())


def fingerprint(reader):
    """{path below FINGERPRINT: bytes}; empty when this Android has not got them all."""
    return _tried('fingerprint', _fingerprint, reader)


def fingerprint_archive(files):
    """FILES of fingerprint() as tooling/fingerprint/install.sh takes them, with the list of their SHA-256, in one tar. Only macOS writes
    the Data volume an update keeps, so it gets them this way."""
    sums = ''.join(f'{hashlib.sha256(data).hexdigest()}  {name}\n' for name, data in sorted(files.items())).encode()
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode='w') as tar:
        for name, data in {**files, 'SHA256SUMS': sums}.items():
            entry = tarfile.TarInfo(name)
            entry.mode, entry.size = 0o600, len(data)
            tar.addfile(entry, io.BytesIO(data))
    return out.getvalue()


def owner(overlay, user):
    """The record that binds the sensor's fingers to USER, from that account in the tar OVERLAY: its UID and directory UUID."""
    with tarfile.open(overlay) as tar:
        record = plistlib.loads(tar.extractfile(f'{USERS}/{user}.plist').read())
    return f'{record["uid"][0]} {record["generateduid"][0]}\n'.encode()


def add_fingerprint(overlay, files, user=None):
    """Append FILES of fingerprint() to the tar OVERLAY of a new Data volume, for the account USER it makes. Without one the folder has no
    owner, and the service stays off until tooling/fingerprint/install.sh names one: at a start of macOS when there is one account, or by
    hand. Enrolling, and what a finger may unlock, stay the user's own steps."""
    record = owner(overlay, user) if user else None
    with tarfile.open(overlay, 'a') as tar:
        def put(name, mode, data=None):
            entry = tarfile.TarInfo(name)
            entry.mode, entry.type, entry.size = mode, tarfile.DIRTYPE if data is None else tarfile.REGTYPE, len(data or b'')
            tar.addfile(entry, io.BytesIO(data) if data is not None else None)
        put(os.path.dirname(FINGERPRINT), 0o755)
        for folder in ('', '/firmware', '/models', '/qtee-storage', '/qtee-storage/data', '/qtee-storage/data/vendor_de',
                       '/qtee-storage/data/vendor_de/0', '/qtee-storage/data/vendor_de/0/fpdata', '/qtee-storage/persist',
                       '/qtee-storage/persist/data'):
            put(FINGERPRINT + folder, 0o700)
        for name, data in files.items():
            put(f'{FINGERPRINT}/{name}', 0o600, data)
        if record:
            put(f'{FINGERPRINT}/owner', 0o600, record)
