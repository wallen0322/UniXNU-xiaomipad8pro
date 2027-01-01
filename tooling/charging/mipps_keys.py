#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
# Copyright (c) 2026 mccding and the Snapdragon8Elite-Hackintosh contributors
# Origin: https://github.com/mccding/Snapdragon8Elite-Hackintosh v1.0.1-rc, tooling/charging/extract-mipps-keys.py (in its installer).
# Changed: a module for this repository's installer; the ADB transfer and the replacement of an existing file are not here.
"""The keys with which a Xiaomi charger is authenticated, out of the tablet's own /vendor/bin/batterysecret, in the PMIPKEY1 form
PianoPower reads (package/PianoPower/ChargeMipps.h). No key and no offset of a build is in this file: the program's instructions that
index its seed table (16 bytes an entry) and its key table (32) say where the tables are. Nothing here prints a key.

  mipps_keys.py BATTERYSECRET OUT     OUT must not exist; it is private to its owner"""
from __future__ import annotations

import hashlib
import os
import struct
import sys
from typing import Dict, List, Optional, Tuple

MAGIC = b"PMIPKEY1"
ENTRY_SIZE = 48  # 16-byte seed + 32-byte key
MAX_KEYS = 16
SHT_NOBITS = 8
SHN_LORESERVE = 0xFF00
SHN_XINDEX = 0xFFFF


def sign_extend(val: int, bits: int) -> int:
    sign = 1 << (bits - 1)
    return (val & (sign - 1)) - (val & sign)


def decode_logical_imm32(immr: int, imms: int) -> Optional[int]:
    """Decode an AArch64 32-bit (N=0) logical immediate bitmask."""
    not_imms = (~imms) & 0x3F
    if not_imms == 0:
        return None
    highest = not_imms.bit_length() - 1
    if highest < 1:
        return None
    esize = 1 << highest
    levels = esize - 1
    s = imms & levels
    r = immr & levels
    if s == levels:
        return None
    welem = (1 << (s + 1)) - 1
    if r:
        welem = ((welem >> r) | (welem << (esize - r))) & ((1 << esize) - 1)
    val = 0
    for shift in range(0, 32, esize):
        val |= welem << shift
    return val & 0xFFFFFFFF


def parse_elf64_aarch64(data: bytes) -> Dict[str, Tuple[int, int, int]]:
    """Return {section_name: (vma, file_offset, size)} for an ELF64 LE AArch64 binary."""
    if len(data) < 64 or data[:4] != b"\x7fELF":
        raise ValueError("Input is not an ELF binary")
    ei_class, ei_data = data[4], data[5]
    if ei_class != 2 or ei_data != 1:
        raise ValueError("Expected 64-bit little-endian ELF")
    e_machine = struct.unpack_from("<H", data, 18)[0]
    if e_machine != 183:  # EM_AARCH64
        raise ValueError(f"Expected AArch64 ELF (e_machine=183), got {e_machine}")
    e_shoff = struct.unpack_from("<Q", data, 40)[0]
    e_shentsize, e_shnum, e_shstrndx = struct.unpack_from("<HHH", data, 58)
    if e_shnum >= SHN_LORESERVE or e_shstrndx == SHN_XINDEX:
        raise ValueError("Extended ELF section numbering (SHN_XINDEX/SHN_LORESERVE) is unsupported")
    if not e_shoff or e_shentsize < 64 or e_shnum == 0 or e_shstrndx >= e_shnum:
        raise ValueError("ELF has no valid section header table")
    if e_shoff > len(data) or e_shnum * e_shentsize > len(data) - e_shoff:
        raise ValueError("Truncated ELF section header table")

    str_sh = e_shoff + e_shstrndx * e_shentsize
    _str_name, str_type, _str_flags, _str_addr, str_off, str_sz = struct.unpack_from("<IIQQQQ", data, str_sh)
    if str_type == SHT_NOBITS or str_off > len(data) or str_sz > len(data) - str_off:
        raise ValueError("Truncated or invalid ELF section header string table")
    shstr = data[str_off : str_off + str_sz]

    sections: Dict[str, Tuple[int, int, int]] = {}
    for i in range(e_shnum):
        off = e_shoff + i * e_shentsize
        sh_name, sh_type, _sh_flags, sh_addr, sh_offset, sh_size = struct.unpack_from("<IIQQQQ", data, off)
        if sh_type == SHT_NOBITS:
            continue
        if sh_offset > len(data) or sh_size > len(data) - sh_offset:
            raise ValueError(f"Truncated ELF section data (section {i})")
        end = shstr.find(b"\x00", sh_name) if sh_name < len(shstr) else -1
        name = shstr[sh_name:end].decode("ascii", errors="ignore") if end != -1 else ""
        if name:
            sections[name] = (sh_addr, sh_offset, sh_size)
    return sections


def vma_to_file_offset(sections: Dict[str, Tuple[int, int, int]], vma: int, size: int) -> Optional[int]:
    for name in (".data", ".rodata", ".data.rel.ro"):
        if name not in sections:
            continue
        svma, soff, ssz = sections[name]
        if svma <= vma and (vma - svma) + size <= ssz:
            return soff + (vma - svma)
    return None


def _is_control_flow_boundary(w: int) -> bool:
    """Return True on function returns or unconditional branches (incl. ARMv9 PAC-RET/BR*)."""
    if (w & 0xFFFF0000) == 0xD65F0000:  # RET / RETAA / RETAB
        return True
    if (w & 0xFC000000) == 0x14000000:  # B
        return True
    if (w & 0xFEFF0000) == 0xD61F0000:  # BR / BRAAZ / BRABZ / BRAA / BRAB
        return True
    return False


def _insn_writes_reg(w: int, reg: int) -> bool:
    """Return True if AArch64 instruction `w` overwrites general-purpose register `reg` (0..30)."""
    if reg == 31:
        return False
    # Control-flow instructions that do not write a GPR.
    if (w & 0xFF000010) == 0x54000000:  # B.cond
        return False
    if (w & 0x7E000000) == 0x34000000:  # CBZ/CBNZ
        return False
    if (w & 0x7E000000) == 0x36000000:  # TBZ/TBNZ
        return False
    if (w & 0xFC000000) == 0x14000000:  # B
        return False
    # BL / BLR / BLRAAZ / BLRABZ / BLRAA / BLRAB clobber AAPCS64 caller-saved x0..x18 and x30.
    if (w & 0xFC000000) == 0x94000000 or (w & 0xFEFF0000) == 0xD63F0000:
        return reg <= 18 or reg == 30
    # SIMD/FP load/store instructions (incl. pair STP/STNP/LDP/LDNP, V=1) do not write GPR Rt/Rt2.
    if (w & 0x3E000000) == 0x2C000000:  # SIMD/FP STP / STNP / LDP / LDNP
        if (w & 0x00800000) != 0:  # pre/post index updates Rn
            return ((w >> 5) & 0x1F) == reg
        return False
    if (w & 0x3E000000) == 0x3C000000:
        if (w & 0x3B200400) == 0x38000400:  # pre/post index writeback
            return ((w >> 5) & 0x1F) == reg
        return False
    # Integer stores (unsigned imm, unscaled/pre/post/reg-offset): Rt [4:0] is read, not written.
    if (w & 0x3BC00000) == 0x39000000:  # STR/STRB/STRH unsigned imm
        return False
    if (w & 0x3BC00000) == 0x38000000:  # STUR/STR pre/post/reg-offset
        if (w & 0x00200000) == 0 and (w & 0x00000400) != 0:  # pre/post writeback updates Rn
            return ((w >> 5) & 0x1F) == reg
        return False
    # Load/Store Pair (non-SIMD): STP/STNP do not write Rt/Rt2; LDP/LDNP write both Rt and Rt2.
    if (w & 0x3E400000) == 0x28000000:  # STP / STNP
        if (w & 0x00800000) != 0:  # pre/post index updates Rn
            return ((w >> 5) & 0x1F) == reg
        return False
    if (w & 0x3E400000) == 0x28400000:  # LDP / LDNP
        rt = w & 0x1F
        rt2 = (w >> 10) & 0x1F
        if rt == reg or rt2 == reg:
            return True
        if (w & 0x00800000) != 0:  # pre/post index updates Rn
            return ((w >> 5) & 0x1F) == reg
        return False
    # Integer loads with pre/post writeback update both Rt and Rn.
    if (w & 0x3B200400) == 0x38000400 and (w & 0x00C00000) != 0:
        if ((w >> 5) & 0x1F) == reg:
            return True
    # Default: GPR-writing instructions place destination in Rd [4:0] (31 is XZR/SP).
    return (w & 0x1F) == reg


def decode_adr_or_adrp_add(insns: List[int], text_vma: int, idx: int, reg: int, lookback: int = 32) -> Optional[int]:
    """Walk backwards from insns[idx] to resolve an ADR or ADRP+ADD setting register `reg`.

    Handles CSE'd ADRP+ADD where ADD reads a different base register (`rn != reg`) and
    rejects bare ADRP without a matching `:lo12:` ADD offset.
    """
    if reg == 31:
        return None
    add_imm: Optional[int] = None
    start = max(0, idx - lookback)
    for j in range(idx - 1, start - 1, -1):
        w = insns[j]
        pc = text_vma + j * 4
        # Stop backward walk at function return or unconditional branch (incl. RETAA/RETAB/BR*).
        if _is_control_flow_boundary(w):
            break
        rd = w & 0x1F
        # ADR Xd, label: op=0, bits[28:24]=10000 -> (w & 0x9F000000) == 0x10000000
        if rd == reg and (w & 0x9F000000) == 0x10000000 and add_imm is None:
            immlo = (w >> 29) & 0x3
            immhi = (w >> 5) & 0x7FFFF
            imm = sign_extend((immhi << 2) | immlo, 21)
            return pc + imm
        # ADD Xd, Xn, #imm12 (sh=0 or 1): (w & 0xFF800000) == 0x91000000
        if rd == reg and (w & 0xFF800000) == 0x91000000:
            rn = (w >> 5) & 0x1F
            if rn == 31:
                return None  # stack-relative address
            imm12 = (w >> 10) & 0xFFF
            sh = (w >> 22) & 1
            imm = imm12 << (12 if sh else 0)
            add_imm = imm if add_imm is None else add_imm + imm
            reg = rn
            continue
        # ADRP Xd, label: op=1, bits[28:24]=10000 -> (w & 0x9F000000) == 0x90000000
        if rd == reg and (w & 0x9F000000) == 0x90000000:
            if add_imm is None:
                return None  # reject bare ADRP without matched :lo12: ADD
            immlo = (w >> 29) & 0x3
            immhi = (w >> 5) & 0x7FFFF
            imm = sign_extend((immhi << 2) | immlo, 21) << 12
            base = (pc & ~0xFFF) + imm
            return base + add_imm
        if _insn_writes_reg(w, reg):
            break
    return None


def find_nearby_mod_count(insns: List[int], idx: int, idx_reg: int, window: int = 24) -> Optional[int]:
    """Locate `mov w?, #count` + `msub` or power-of-2 `and w?/x?, w?/x?, #(count-1)` writing `idx_reg`."""
    if idx_reg == 31:
        return None
    tracked = idx_reg
    start = max(0, idx - window)
    for j in range(idx - 1, start - 1, -1):
        w = insns[j]
        if _is_control_flow_boundary(w):
            break
        wd = w & 0x1F
        if wd == tracked and wd != 31:
            # MSUB Wd, Wn, Wm, Wa: (w & 0xFFE08000) == 0x1B008000
            if (w & 0xFFE08000) == 0x1B008000:
                rm = (w >> 16) & 0x1F
                rn = (w >> 5) & 0x1F
                for k in range(j - 1, max(0, j - 10) - 1, -1):
                    kw = insns[k]
                    if _is_control_flow_boundary(kw):
                        break
                    # MOVZ Wd, #imm16 (hw=0): (kw & 0xFFE00000) == 0x52800000
                    if (kw & 0xFFE00000) == 0x52800000:
                        krd = kw & 0x1F
                        imm16 = (kw >> 5) & 0xFFFF
                        if krd in (rm, rn) and 1 <= imm16 <= MAX_KEYS:
                            return imm16
                return None
            # AND Wd, Wn, #bitmask (N=0, 32-bit logical immediate): (w & 0xFFC00000) == 0x12000000
            if (w & 0xFFC00000) == 0x12000000:
                immr = (w >> 16) & 0x3F
                imms = (w >> 10) & 0x3F
                mask = decode_logical_imm32(immr, imms)
                if mask is not None:
                    count = mask + 1
                    if 2 <= count <= MAX_KEYS and (count & (count - 1)) == 0:
                        return count
                return None
            # AND Xd, Xn, #bitmask (N=1, 64-bit logical immediate): (w & 0xFFC00000) == 0x92400000
            if (w & 0xFFC00000) == 0x92400000:
                immr = (w >> 16) & 0x3F
                imms = (w >> 10) & 0x3F
                if immr == 0 and 0 <= imms <= 3:
                    return 1 << (imms + 1)
                return None
            # Follow simple register moves / 32->64 extensions (MOV Xd/Wd, UXTW, SXTW).
            if (w & 0xFFE0FFE0) in (0xAA0003E0, 0x2A0003E0):
                rm = (w >> 16) & 0x1F
                if rm == 31:
                    return None
                tracked = rm
                continue
            if (w & 0xFFFFFC00) in (0xD3407C00, 0x93407C00):
                rn = (w >> 5) & 0x1F
                if rn == 31:
                    return None
                tracked = rn
                continue
        if _insn_writes_reg(w, tracked):
            break
    return None


def find_stride_table_candidates(insns: List[int], text_vma: int, sections: Dict[str, Tuple[int, int, int]],
                                 shift: int, min_bytes: int) -> List[Tuple[int, int, Optional[int]]]:
    """Find (insn_idx, target_vma, nearby_count) for `add xD, xBase, xIdx, lsl #shift`."""
    out: List[Tuple[int, int, Optional[int]]] = []
    for i, w in enumerate(insns):
        # ADD (shifted register, 64-bit, LSL): sf=1 op=0 S=0 01011 shift=00 0 Rm imm6 Rn Rd
        if (w & 0xFFE0FC00) == (0x8B000000 | (shift << 10)):
            rn = (w >> 5) & 0x1F
            idx_reg = (w >> 16) & 0x1F
            if rn == 31:
                continue
            target = decode_adr_or_adrp_add(insns, text_vma, i, rn)
            if target is not None and vma_to_file_offset(sections, target, min_bytes) is not None:
                out.append((i, target, find_nearby_mod_count(insns, i, idx_reg)))
    return out


def _looks_like_ascii_string(buf: bytes) -> bool:
    if not buf:
        return False
    printable = sum(1 for b in buf if 0x20 <= b <= 0x7E or b == 0)
    return printable == len(buf)


def _looks_like_pointer_array(buf: bytes) -> bool:
    if len(buf) < 8 or len(buf) % 8 != 0:
        return False
    zero_top = 0
    for off in range(0, len(buf), 8):
        if buf[off + 5 : off + 8] == b"\x00\x00\x00":
            zero_top += 1
    return zero_top == len(buf) // 8


def entries_look_populated(data: bytes, seed_off: int, key_off: int, count: int) -> bool:
    seen_seeds = set()
    seen_keys = set()
    ascii_seeds = 0
    ascii_keys = 0
    for i in range(count):
        seed = data[seed_off + i * 16 : seed_off + (i + 1) * 16]
        key = data[key_off + i * 32 : key_off + (i + 1) * 32]
        if len(seed) != 16 or len(key) != 32:
            return False
        if not any(seed) or not any(key):
            return False
        # Reject low-diversity padding, repeated rows, and 64-bit pointer arrays.
        if len(set(seed)) < 4 or len(set(key)) < 8:
            return False
        if _looks_like_pointer_array(seed) or _looks_like_pointer_array(key):
            return False
        if _looks_like_ascii_string(seed):
            ascii_seeds += 1
        if _looks_like_ascii_string(key):
            ascii_keys += 1
        if seed in seen_seeds or key in seen_keys:
            return False
        seen_seeds.add(seed)
        seen_keys.add(key)
    if ascii_seeds == count or ascii_keys == count:
        return False
    return True


def _ranges_overlap(a_start: int, a_len: int, b_start: int, b_len: int) -> bool:
    return not (a_start + a_len <= b_start or b_start + b_len <= a_start)


def extract_keys_from_elf(data: bytes) -> List[Tuple[bytes, bytes]]:
    sections = parse_elf64_aarch64(data)
    if ".text" not in sections:
        raise ValueError("ELF has no .text section")
    text_vma, text_off, text_sz = sections[".text"]
    if text_off + text_sz > len(data) or text_sz < 16:
        raise ValueError("Invalid .text section bounds")
    n_insns = text_sz // 4
    insns = list(struct.unpack_from(f"<{n_insns}I", data, text_off))

    seed_cands = find_stride_table_candidates(insns, text_vma, sections, shift=4, min_bytes=16)
    key_cands = find_stride_table_candidates(insns, text_vma, sections, shift=5, min_bytes=32)

    # Rank all candidate (seed, key) pairs globally across two phases so an earlier
    # unrelated `lsl #4` lookup cannot consume a distant `lsl #5` key table ahead of
    # a genuine nearby (`abs(kidx - sidx) <= 64`) pair.
    ranked: List[Tuple[int, bool, int, int, int, int, int]] = []
    seen_pairs = set()
    for sidx, seed_vma, mod_count in seed_cands:
        count = mod_count or 10
        if not (1 <= count <= MAX_KEYS):
            continue
        seed_off = vma_to_file_offset(sections, seed_vma, count * 16)
        if seed_off is None:
            continue
        adjacent_vma = seed_vma + count * 16
        for kidx, key_vma, _kmod in key_cands:
            if _ranges_overlap(seed_vma, count * 16, key_vma, count * 32):
                continue
            key_off = vma_to_file_offset(sections, key_vma, count * 32)
            if key_off is None:
                continue
            dist = abs(kidx - sidx)
            if dist <= 64:
                tier = 0 if key_vma == adjacent_vma else 1
            else:
                tier = 2
            sig = (seed_off, key_off, count)
            if sig in seen_pairs:
                continue
            seen_pairs.add(sig)
            ranked.append((tier, mod_count is None, dist, sidx, seed_off, key_off, count))

    ranked.sort()
    for _tier, _no_mod, _dist, _sidx, seed_off, key_off, count in ranked:
        if entries_look_populated(data, seed_off, key_off, count):
            pairs: List[Tuple[bytes, bytes]] = []
            for i in range(count):
                seed = data[seed_off + i * 16 : seed_off + (i + 1) * 16]
                key = data[key_off + i * 32 : key_off + (i + 1) * 32]
                pairs.append((seed, key))
            return pairs

    raise ValueError("Could not locate MiPPS seed/key tables in the supplied batterysecret ELF")


def pack_pmipkey1(pairs: List[Tuple[bytes, bytes]]) -> bytes:
    if not (1 <= len(pairs) <= MAX_KEYS):
        raise ValueError(f"Invalid key count {len(pairs)} (expected 1..{MAX_KEYS})")
    payload = bytearray()
    payload += MAGIC
    payload += struct.pack("<II", len(pairs), ENTRY_SIZE)
    for seed, key in pairs:
        if len(seed) != 16 or len(key) != 32:
            raise ValueError("Each entry must be 16-byte seed + 32-byte key")
        payload += seed + key
    digest = hashlib.sha256(payload).digest()
    return bytes(payload) + digest


def verify_pmipkey1(blob: bytes) -> int:
    if len(blob) < 16 + ENTRY_SIZE + 32 or blob[:8] != MAGIC:
        raise ValueError("Bad PMIPKEY1 header or length")
    count, entry = struct.unpack_from("<II", blob, 8)
    if not (1 <= count <= MAX_KEYS) or entry != ENTRY_SIZE:
        raise ValueError(f"Unsupported PMIPKEY1 header count={count} entry={entry}")
    expected_len = 16 + ENTRY_SIZE * count + 32
    if len(blob) != expected_len:
        raise ValueError(f"Unexpected length {len(blob)} (expected {expected_len})")
    want = blob[-32:]
    got = hashlib.sha256(blob[:-32]).digest()
    if got != want:
        raise ValueError("PMIPKEY1 SHA-256 checksum mismatch")
    return count


def key_file(program: bytes) -> bytes:
    """The file of the keys in PROGRAM, the bytes of batterysecret."""
    blob = pack_pmipkey1(extract_keys_from_elf(program))
    verify_pmipkey1(blob)
    return blob


if __name__ == '__main__':
    if len(sys.argv) != 3:
        raise SystemExit(__doc__)
    with open(sys.argv[1], 'rb') as source:
        made = key_file(source.read())
    with open(os.open(sys.argv[2], os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'wb') as target:
        target.write(made)
    print(f'{verify_pmipkey1(made)} keys')
