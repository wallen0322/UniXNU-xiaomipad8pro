#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
"""Bake the glyphs of the start menu's texts into firmware/bootmenu/guard/GuardFont.h.

  bake-guard-font.py FONT.otf     FONT is the Noto Sans CJK SC Regular that tooling/installer/ui/ui.lock.toml pins
  bake-guard-font.py --check      no font needed: every character of the texts has its glyph

The texts are the strings of GuardFont.h itself and of PianoToolsText.h. Needs Pillow with FreeType."""
import hashlib
import re
import sys
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
GUARD = REPO / 'firmware/bootmenu/guard'
HEADER = GUARD / 'GuardFont.h'
TEXTS = (HEADER, GUARD / 'PianoToolsText.h')
LOCK = REPO / 'tooling/installer/ui/ui.lock.toml'
SIZE = 44


def wanted():
    """The code points of the texts: printable ASCII, and what the L"" strings have beyond it."""
    points = set(range(0x20, 0x7f))
    for path in TEXTS:
        for string in re.findall(r'L"((?:[^"\\]|\\.)*)"', path.read_text(encoding='utf-8')):
            points |= {int(code, 16) for code in re.findall(r'\\x([0-9A-F]{4})', string)}
            points |= {ord(char) for char in string if ord(char) > 0x7e}
    return sorted(points)


def baked(header):
    return [int(code, 16) for code in re.findall(r'^ *\{(0x[0-9A-F]{4}),|(?<=\}, )\{(0x[0-9A-F]{4}),', header, re.M)
            for code in code if code]


def glyph(font, point):
    """(advance, width, height, x, y) of a glyph and its runs: two bits of coverage, and up to 64 pixels in the other six."""
    from PIL import Image, ImageDraw
    char = chr(point)
    left, top, right, bottom = font.getbbox(char)
    width, height = right - left, bottom - top
    image = Image.new('L', (4 * SIZE, 4 * SIZE))
    ImageDraw.Draw(image).text((SIZE, SIZE), char, font=font, fill=255)
    pixels = [(value + 42) // 85 for value in image.crop((SIZE + left, SIZE + top, SIZE + right, SIZE + bottom)).tobytes()]
    runs, start = bytearray(), 0
    for i in range(1, len(pixels) + 1):
        if i == len(pixels) or pixels[i] != pixels[start] or i - start == 64:
            runs.append((i - start - 1) << 2 | pixels[start])
            start = i
    if not any(pixels):
        width = height = left = top = 0
        runs.clear()
    return (round(font.getlength(char)), width, height, left, top), bytes(runs)


def rows(items, each):
    return ''.join('  ' + ' '.join(items[i:i + each]) + '\n' for i in range(0, len(items), each))


def bake(path):
    from PIL import ImageFont
    digest = hashlib.sha256(Path(path).read_bytes()).hexdigest()
    if f'sha256 = "{digest}"' not in LOCK.read_text():
        sys.exit(f'{path}: not the font {LOCK.name} pins (sha256 {digest})')
    font, table, runs, points = ImageFont.truetype(str(path), SIZE), [], b'', wanted()
    for point in points:
        metrics, data = glyph(font, point)
        table.append(f'{{0x{point:04X},' + ','.join(map(str, metrics)) + f',{len(runs)}}},')
        runs += data
    text = HEADER.read_text(encoding='utf-8')
    for pattern, value in (
            (r'SHA-256 [0-9a-f]{64}\), \d+ px, \d+ glyphs', f'SHA-256 {digest}), {SIZE} px, {len(points)} glyphs'),
            (r'(?<=#define PICKER_GLYPH_COUNT )\d+', str(len(points))),
            (r'gPickerGlyphs\[\d+\] = \{\n.*?^\}', f'gPickerGlyphs[{len(points)}] = {{\n{rows(table, 2)}}}'),
            (r'gPickerGlyphRle\[\d+\] = \{\n.*?^\}', f'gPickerGlyphRle[{len(runs)}] = {{\n{rows([f"0x{b:02X}," for b in runs], 24)}}}')):
        text, count = re.subn(pattern, lambda _: value, text, flags=re.M | re.S)
        assert count == 1, pattern
    HEADER.write_text(text, encoding='utf-8')
    print(f'{HEADER.relative_to(REPO)}: {len(points)} glyphs, {len(runs)} bytes')


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    if sys.argv[1] != '--check':
        bake(sys.argv[1])
    points, have = wanted(), baked(HEADER.read_text(encoding='utf-8'))
    missing = ''.join(chr(point) for point in points if point not in have)
    if missing or have != sorted(have):
        sys.exit(f'{HEADER.name}: no glyph for {missing}: bake it again' if missing else f'{HEADER.name}: glyphs out of order')
    print(f'PASS: {len(have)} glyphs cover the texts')


if __name__ == '__main__':
    main()
