// SPDX-License-Identifier: BSD-2-Clause-Patent
#pragma once

#include "PianoFingerprintWire.h"
#include "../include/PianoRam.h"

namespace pianofp {

// Only VM-owned, prepared buffers. The sensor's payload address must fit
// in 32 bits, including the last byte. Other QTEE mappings carry a 64-bit PA.
// Never assign a fixed physical slot: PIL pages can belong to XNU on this
// board, and CDSP owns both its firmware and device-tree carve-outs.
enum class Usage { Shared, TaImage, Payload };
constexpr uint32_t kPageBytes = 4096;
constexpr uint32_t kPayloadBytes = wire::sharedBytes(wire::goodixSpan(PIANO_FP_PAYLOAD_MAX));
constexpr uint32_t kTaBytes = 12u * 1024u * 1024u;

constexpr uint64_t physicalMask(Usage usage) {
    return usage == Usage::Payload ? 0xfffff000ull : 0xfffffffff000ull;
}

constexpr bool validSegment(Usage usage, uint64_t pa, uint64_t length, uint32_t bytes) {
    const uint64_t limit = physicalMask(usage) + kPageBytes;
    return pa && !(pa & (kPageBytes - 1)) && bytes && !(bytes & (kPageBytes - 1)) &&
           bytes <= (usage == Usage::Payload ? kPayloadBytes : PIANO_FP_IMAGE_MAX) &&
           bytes <= length && pa < limit && bytes <= limit - pa;
}

// The VM's live page list also covers adopted memory outside the original
// boot window. Neither a low address nor an EFI row proves ownership.
template<class Managed>
inline bool ownedSegment(Usage usage, uint64_t pa, uint64_t length, uint32_t bytes, Managed managed) {
    return validSegment(usage, pa, length, bytes) && pianoram::rangeManaged(pa, bytes, managed);
}

} // namespace pianofp
