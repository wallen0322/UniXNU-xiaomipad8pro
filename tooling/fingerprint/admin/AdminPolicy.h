// SPDX-License-Identifier: BSD-2-Clause-Patent
#pragma once

#include "../piano_ipc.h"
#include <cstring>

namespace piano_admin {

enum class Right : uint32_t { None, Preferences, Install };
struct Request {
    uint32_t uid, session, pid, pidVersion;
    Right right;
};

// Do not approve another program presenting the same display name, another
// user's installer, or a new right merely sharing the system.preferences prefix.
inline Right scope(const char *right, const char *rule, const char *path) {
    if (!strcmp(right, "system.preferences") &&
        !strcmp(rule, "com.unixnu.piano.fingerprint.system.preferences") &&
        !strcmp(path, "/System/Applications/System Settings.app/Contents/MacOS/System Settings"))
        return Right::Preferences;
    if (!strcmp(right, "system.install.software") &&
        !strcmp(rule, "com.unixnu.piano.fingerprint.system.install.software") &&
        !strcmp(path, "/System/Library/CoreServices/Installer.app/Contents/MacOS/Installer"))
        return Right::Install;
    return Right::None;
}

inline bool eligible(const Request &r) {
    return r.uid >= 500 && r.uid != UINT32_MAX && r.session > 0 && r.session <= INT32_MAX &&
           r.pid > 1 && r.pid <= INT32_MAX && r.pidVersion &&
           (r.right == Right::Preferences || r.right == Right::Install);
}

enum class Step : uint32_t { Checked = 1, Consented = 2 };
struct Intent {
    uint64_t when;
    Request request;
    Step step;
};

// Volatile data travels only through this Authorization Services evaluation.
// It links the consent to the original requester. It is never a scan result.
inline bool current(const Intent &intent, const Request &now, Step step, uint64_t ms) {
    const Request &was = intent.request;
    return eligible(now) && was.uid == now.uid && was.session == now.session && was.pid == now.pid &&
           was.pidVersion == now.pidVersion && was.right == now.right && step == intent.step &&
           intent.when && ms >= intent.when && ms - intent.when < (step == Step::Checked ? 25000u : 14000u);
}

inline bool accepted(const Request &r, FpAction action, const FpReply &reply) {
    if (!eligible(r) || (action != FP_ADMIN_CHECK && action != FP_ADMIN_VERIFY)) return false;
    FpReply expected{};
    expected.version = FP_VERSION;
    expected.frame = FP_RESULT;
    expected.code = FP_SUCCESS;
    expected.value = r.uid;
    expected.flags = FP_ADMIN_ENABLED;
    if (action == FP_ADMIN_VERIFY) expected.flags |= FP_ADMIN_VERIFIED;
    return !std::memcmp(&reply, &expected, sizeof(expected));
}

} // namespace piano_admin
