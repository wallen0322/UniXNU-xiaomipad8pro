// SPDX-License-Identifier: BSD-2-Clause-Patent
// The actual IPC structs. No driver, service, login window or credentials.
#include <cstdio>
#ifdef _MSC_VER
using uid_t = unsigned int;
#endif
#include "../PianoFingerprint.h"

using piano_fingerprint::validReply;
#define CHECK(test) do { if (!(test)) { std::fprintf(stderr, "FAIL line %d: %s\n", __LINE__, #test); return 1; } } while (0)

int main() {
    FpRequest request{};
    request.version = FP_VERSION;
    request.action = FP_LOCK_CHECK;
    request.uid = 501;
    FpReply result{};
    result.version = FP_VERSION;
    result.frame = FP_RESULT;
    result.code = FP_SUCCESS;
    result.flags = FP_LOCK_REQUESTED | FP_LOCK_READY;
    result.value = request.uid;
    CHECK(validReply(request, result));
    request.action = FP_LOCK_VERIFY;
    CHECK(!validReply(request, result));   // a check cannot be a match
    result.fid = 7;
    CHECK(validReply(request, result));
    using piano_fingerprint::FingerScan;
    using piano_fingerprint::scanResult;
    CHECK(scanResult(request, result) == FingerScan::Match);
    piano_fingerprint::ScanPolicy policy;
    CHECK(!policy.takeWake(true, true, true));
    policy.pendingWake = true;
    CHECK(!policy.takeWake(false, true, true));
    CHECK(!policy.takeWake(true, false, true));
    CHECK(!policy.takeWake(true, true, false));
    CHECK(policy.takeWake(true, true, true));
    CHECK(!policy.takeWake(true, true, true));
    FpReply failure{};
    failure.frame = FP_RESULT;
    failure.version = FP_VERSION;
    for (unsigned i = 0; i < 10; ++i) {
        failure.code = FP_TIMEOUT;
        CHECK(scanResult(request, failure) == FingerScan::Idle);
        CHECK(!policy.shouldPause(scanResult(request, failure), 5));
        failure.code = FP_BUSY;
        CHECK(scanResult(request, failure) == FingerScan::Unavailable);
        CHECK(!policy.shouldPause(scanResult(request, failure), 5));
    }
    CHECK(!policy.failures);
    failure.code = FP_NO_MATCH;
    CHECK(scanResult(request, failure) == FingerScan::Wrong);
    for (int attempt = 1; attempt <= 5; ++attempt) CHECK(policy.shouldPause(scanResult(request, failure), 5) == (attempt == 5));
    for (unsigned action = FP_PING; action <= FP_LOCK_CHECK; ++action) {
        FpRequest other = request;
        other.action = action;
        CHECK(validReply(other, result) == (action == FP_LOCK_VERIFY));
    }
    for (unsigned code = FP_INVALID; code <= FP_FAILED + 1; ++code) {
        auto other = result; other.code = code;
        CHECK(!validReply(request, other));
    }
    for (unsigned flags = 0; flags < 32; ++flags) {
        auto other = result; other.flags = flags;
        CHECK(validReply(request, other) == (flags == result.flags));
    }
    auto other = result; other.frame = FP_PROGRESS; CHECK(!validReply(request, other));
    other = result; other.value = 502; CHECK(!validReply(request, other));
    other = result; --other.version; CHECK(!validReply(request, other));
    other = result; other.gid = 1; CHECK(!validReply(request, other));
    other = result; other.name[0] = 'x'; CHECK(!validReply(request, other));
    other = result; other.message[FP_MESSAGE_BYTES - 1] = 'x'; CHECK(!validReply(request, other));
    auto bad = request; bad.value = 1; CHECK(!validReply(bad, result));
    bad = request; bad.fid = result.fid; CHECK(!validReply(bad, result));
    bad = request; bad.name[1] = 'x'; CHECK(!validReply(bad, result));
    bad = request; --bad.version; CHECK(!validReply(bad, result));
    other = result; bad = request; bad.uid = other.value = 0; CHECK(!validReply(bad, other));
    bad.uid = other.value = UINT32_MAX; CHECK(!validReply(bad, other));
    std::puts("PASS: lock-screen fingerprint IPC results, one scan per wake, idle and failure budgets");
}
