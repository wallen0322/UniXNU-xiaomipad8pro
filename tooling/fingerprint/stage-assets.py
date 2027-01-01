#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
"""Check one tablet's local Goodix inputs and prepare a private, data-only directory.

For a copy of that same tablet's existing installation use --from-installed.
No device is contacted. Never publish the result or mix devices. The digest list
detects transfer damage; only the tablet's firmware can authenticate a TA.
"""
import argparse
import hashlib
import os
from pathlib import Path
import stat
import struct
import tempfile


# Order, sizes and fields are the ABI checked by piano_gfpia.c:init_payload.
PAYLOADS = (
    ('1000', 0x280), ('1001', 0x168),
    *((f'1113-{model}-{part}', 0x7d014) for model in ('asp', 'palm') for part in range(3)),
    ('1005', 0x74), ('1014', 0x270),
)
IMAGE = 'firmware/gfpia.mdt'
SEEDS = (
    *(f'data/vendor_de/0/fpdata/{name}.so' for name in
      ('gf_calibration', 'gf_fdt_base', 'gf_module_info_0', 'gf_otp_info')),
    'persist/data/fingerprint_version',
)
FILES = (IMAGE, *(f'init/payload-{name}.bin' for name, _ in PAYLOADS), *SEEDS)


def read_asset(root, name, maximum):
    """Only descend along a named path. Do not enumerate a live QTEE directory."""
    path = root
    *folders, leaf = name.split('/')
    for part in folders:
        path /= part
        if not stat.S_ISDIR(path.lstat().st_mode):
            raise ValueError(f'{name}: expected a real directory at {part}')
    path /= leaf
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or not 0 < info.st_size <= maximum:
        raise ValueError(f'{name}: expected one nonempty regular file of at most {maximum} bytes')
    with path.open('rb') as source:
        if not os.path.samestat(info, os.fstat(source.fileno())):
            raise ValueError(f'{name}: file changed while opening')
        data = source.read(maximum + 1)
    if len(data) != info.st_size:
        raise ValueError(f'{name}: size changed while reading')
    return data


def check_image(data):
    """PianoFingerprintWire.h:validTaImage, and require the loadable bytes, not a split header."""
    if len(data) < 64 or data[:7] != b'\x7fELF\x02\x01\x01' or struct.unpack_from('<HHI', data, 16) != (3, 183, 1):
        raise ValueError(f'{IMAGE}: expected the complete 64-bit ARM GFPIA ELF')
    offset, = struct.unpack_from('<Q', data, 32)
    header, size, count = struct.unpack_from('<HHH', data, 52)
    if (header, size) != (64, 56) or not count or offset < header or offset + count * size > len(data):
        raise ValueError(f'{IMAGE}: invalid program headers')
    loaded = False
    for i in range(count):
        kind, _, start, _, _, length, _, _ = struct.unpack_from('<II6Q', data, offset + i * size)
        if kind == 1 and length:
            if start + length > len(data):
                raise ValueError(f'{IMAGE}: missing segment {i}; a split .mdt header alone is insufficient')
            loaded = True
    if not loaded:
        raise ValueError(f'{IMAGE}: no loadable segments')


def check_payload(index, data):
    name, size = PAYLOADS[index]
    if len(data) != size or struct.unpack_from('<I', data, 0x44)[0] != index:
        raise ValueError(f'payload-{name}.bin: wrong byte count or sequence')
    if name == '1000' and data[0x278] != 4:
        raise ValueError('payload-1000.bin: invalid detection data')
    if name.startswith('1113-') and struct.unpack_from('<III', data, 0x7d008) != (int(name[-1]), 0x124ff4, 1111):
        raise ValueError(f'payload-{name}.bin: invalid model chunk')
    if name == '1014' and not data.startswith(b'\0\0\0\0/data/vendor_de/0/fpdata\0', 0x6c):
        raise ValueError('payload-1014.bin: unexpected group or storage path')


def stage(root, output, from_installed=False):
    root, output = Path(root), Path(output)
    if not stat.S_ISDIR(root.lstat().st_mode):
        raise ValueError('the source must be a real directory')
    if output.is_symlink() or output.exists():
        raise ValueError('choose a new output directory; existing files are never replaced')
    if root.resolve() in output.resolve().parents:
        raise ValueError('choose an output directory outside the source')
    assets = {IMAGE: read_asset(root, IMAGE, 0x04000000)}
    check_image(assets[IMAGE])
    for index, (_, size) in enumerate(PAYLOADS):
        name = FILES[index + 1]
        data = read_asset(root, name, size)
        check_payload(index, data)
        assets[name] = data
    for name in SEEDS:
        source = 'qtee-storage/' + name if from_installed else name
        assets[name] = read_asset(root, source, 16 << 20)

    # Build privately on the destination filesystem. Publish only the complete set.
    with tempfile.TemporaryDirectory(dir=output.parent, prefix='.piano-fp-') as temporary:
        package = Path(temporary) / 'assets'
        package.mkdir(mode=0o700)
        sums = []
        for name in FILES:
            path = package / name
            directory = package
            for component in Path(name).parent.parts:
                directory /= component
                directory.mkdir(mode=0o700, exist_ok=True)
            with open(path, 'xb', opener=private_file) as stream:
                stream.write(assets[name])
            sums.append(f'{hashlib.sha256(assets[name]).hexdigest()}  {name}\n')
        with open(package / 'SHA256SUMS', 'xb', opener=private_file) as stream:
            stream.write(''.join(sums).encode('ascii'))
        package.rename(output)


def private_file(path, flags):
    return os.open(path, flags, 0o600)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('directory', type=Path, metavar='ASSET_DIRECTORY')
    parser.add_argument('--output', type=Path, required=True, metavar='PRIVATE_DIR')
    parser.add_argument('--from-installed', action='store_true', help='source uses the installed qtee-storage layout')
    args = parser.parse_args()
    try:
        stage(args.directory, args.output, args.from_installed)
    except (ValueError, OSError) as exc:
        parser.exit(1, f'Cannot stage fingerprint assets: {exc}\n')
    print(f'Checked {len(FILES)} device-specific files. Keep the directory private and use only on the source tablet.')


if __name__ == '__main__':
    main()
