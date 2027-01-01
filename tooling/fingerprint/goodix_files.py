#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
"""The side fingerprint sensor's files out of the tablet's own Android: the secure application, which its firmware authenticates, and the
three models the stock library sends it (piano_gfpia.c). Nothing of the user's is among them: enrolled fingers stay in /data, which an
installation erases, and the sensor's calibration is in the sensor, from which the application takes it at its first start.

The installer does this by itself (tooling/installer/own_files.py). By hand, for an account made later (install.sh):

  goodix_files.py LIBGF_HAL_SO IMAGE_FOLDER OUT     odm's lib64/libgf_hal.so, the modem partition's image folder; OUT must not exist"""
import hashlib
import os
from pathlib import Path
import struct
import sys

IMAGE = 'firmware/gfpia.mdt'
# The library's symbol of each model and its size, which the secure application expects (piano_gfpia.c). Which of the first two a sensor
# takes depends on its coating; the sensor says so.
MODELS = {'models/cap-s.bin': ('__asp_CAP_S_2_bin', 308544), 'models/cap-t.bin': ('__asp_CAP_T_2_bin', 308544),
          'models/palm.bin': ('DLWeightLightDubaiU4_12_10_14MisTouch', 298120)}
FILES = (IMAGE, *MODELS)
LARGEST = 64 << 20
ELF64 = b'\x7fELF\x02\x01\x01'


def _table(data, at, entry, count, smallest):
    if entry < smallest or not count or at + entry * count > len(data):
        raise ValueError('not a complete 64-bit ELF file')
    return range(at, at + entry * count, entry)


def segments(data):
    """[(type, file offset, address, bytes in the file)] of the ELF64 DATA's program headers."""
    if len(data) < 64 or data[:7] != ELF64:
        raise ValueError('not a 64-bit ELF file')
    at, = struct.unpack_from('<Q', data, 32)
    entry, count = struct.unpack_from('<HH', data, 54)
    found = []
    for place in _table(data, at, entry, count, 56):
        kind, _, offset, address, _, size = struct.unpack_from('<II4Q', data, place)
        found.append((kind, offset, address, size))
    return found


def models(library):
    """{path: bytes} of MODELS out of LIBRARY, the bytes of libgf_hal.so."""
    loaded = [row for row in segments(library) if row[0] == 1]
    at, = struct.unpack_from('<Q', library, 40)
    entry, count = struct.unpack_from('<HH', library, 58)
    sections = [struct.unpack_from('<IIQQQQIIQQ', library, place) for place in _table(library, at, entry, count, 64)]
    names = {symbol: (path, size) for path, (symbol, size) in MODELS.items()}
    found = {}
    for _, kind, _, _, place, size, link, _, _, step in sections:
        if kind != 11 or step != 24 or place + size > len(library) or link >= len(sections):   # SHT_DYNSYM
            continue
        strings = library[sections[link][4]:sections[link][4] + sections[link][5]]
        for symbol in range(place, place + size // step * step, step):
            name, _, _, _, address, length = struct.unpack_from('<IBBHQQ', library, symbol)
            wanted = names.get(strings[name:strings.find(b'\0', name)].decode('ascii', 'replace'))
            if not wanted or length != wanted[1]:
                continue
            for _, offset, first, held in loaded:
                if first <= address and address + length <= first + held and offset + held <= len(library):
                    found[wanted[0]] = library[offset + address - first:][:length]
    if missing := sorted(set(MODELS) - set(found)):
        raise ValueError(f'libgf_hal.so has not {", ".join(missing)}')
    return found


def image(read):
    """The secure application as one file. Android has it as gfpia.mdt and a file per segment, which READ(name) gives."""
    header = read('gfpia.mdt')
    rows = segments(header)
    whole = bytearray(max(offset + size for _, offset, _, size in rows))
    if len(whole) > LARGEST:
        raise ValueError('gfpia.mdt: a segment beyond the largest image')
    for index, (_, offset, _, size) in enumerate(rows):
        if size:
            part = read(f'gfpia.b{index:02}')
            if len(part) != size:
                raise ValueError(f'gfpia.b{index:02}: {len(part)} bytes, its header says {size}')
            whole[offset:offset + size] = part
    machine = struct.unpack_from('<HHI', whole, 16)
    if segments(whole) != rows or machine != (3, 183, 1) or not any(kind == 1 and size for kind, _, _, size in rows):
        raise ValueError('gfpia: the parts do not make one ARM64 image')
    return bytes(whole)


def files(library, read):
    """{path below the fingerprint folder: bytes}."""
    return {IMAGE: image(read), **models(library)}


def main():
    if len(sys.argv) != 4:
        raise SystemExit(__doc__)
    library, folder, out = map(Path, sys.argv[1:])
    found = files(library.read_bytes(), lambda name: (folder / name).read_bytes())
    os.umask(0o077)
    out.mkdir()
    for name, data in found.items():
        (out / name).parent.mkdir(exist_ok=True)
        (out / name).write_bytes(data)
    (out / 'SHA256SUMS').write_text(''.join(f'{hashlib.sha256(found[name]).hexdigest()}  {name}\n' for name in FILES))
    print(f'{len(found)} files of this tablet in {out}: keep them private')


if __name__ == '__main__':
    main()
