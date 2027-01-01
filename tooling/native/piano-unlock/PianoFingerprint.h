// SPDX-License-Identifier: BSD-2-Clause-Patent
// The only two piano-fpd requests permitted on the login window's behalf.
#pragma once

#include "../../fingerprint/piano_ipc.h"

namespace piano_fingerprint {

constexpr uint64_t kVerifyMs = 8000;

enum class FingerScan { Match, Wrong, Idle, Unavailable };

struct ScanPolicy {
    bool pendingWake = false;
    uint32_t failures = 0;

    // The service records a wake only for an already locked account.
    // authd may replace its window and repeat readiness notifications.
    bool takeWake(bool supported, bool fresh, bool ready) {
        if (!pendingWake || !supported || !fresh || !ready) return false;
        pendingWake = false;
        return true;
    }
    bool shouldPause(FingerScan result, uint32_t limit) {
        return result == FingerScan::Wrong && ++failures >= limit;
    }
};

inline bool validReply(const FpRequest &request, const FpReply &reply) {
    if (request.version != FP_VERSION || request.uid < 500 || request.uid == UINT32_MAX || request.fid || request.value ||
        reply.version != FP_VERSION || reply.frame != FP_RESULT || reply.code != FP_SUCCESS ||
        reply.value != request.uid || reply.flags != (FP_LOCK_REQUESTED | FP_LOCK_READY) || reply.gid) return false;
    for (char c : request.name) if (c) return false;
    for (char c : reply.name) if (c) return false;
    for (char c : reply.message) if (c) return false;
    if (request.action == FP_LOCK_CHECK) return reply.fid == 0;
    return request.action == FP_LOCK_VERIFY && reply.fid != 0;
}

inline FingerScan scanResult(const FpRequest &request, const FpReply &reply) {
    if (request.action != FP_LOCK_VERIFY || request.version != FP_VERSION ||
        reply.version != FP_VERSION || reply.frame != FP_RESULT) return FingerScan::Unavailable;
    if (validReply(request, reply)) return FingerScan::Match;
    if (reply.code == FP_NO_MATCH) return FingerScan::Wrong;
    if (reply.code == FP_TIMEOUT) return FingerScan::Idle;
    return FingerScan::Unavailable;
}

} // namespace piano_fingerprint
