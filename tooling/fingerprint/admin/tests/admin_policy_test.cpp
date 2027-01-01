// SPDX-License-Identifier: BSD-2-Clause-Patent
#include "../AdminPolicy.h"
#include <cassert>
#include <cstdio>

using namespace piano_admin;
int main() {
    const char *settings = "/System/Applications/System Settings.app/Contents/MacOS/System Settings";
    const char *installer = "/System/Library/CoreServices/Installer.app/Contents/MacOS/Installer";
    const char *pref = "com.unixnu.piano.fingerprint.system.preferences";
    const char *install = "com.unixnu.piano.fingerprint.system.install.software";
    assert(scope("system.preferences", pref, settings) == Right::Preferences);
    assert(scope("system.install.software", install, installer) == Right::Install);
    assert(scope("system.preferences", pref, installer) == Right::None);
    assert(scope("system.install.software", pref, installer) == Right::None);
    assert(scope("system.preferences", pref, "/tmp/System Settings") == Right::None);
    assert(scope("system.privilege.admin", pref, settings) == Right::None);
    assert(scope("system.preferences.accounts", pref, settings) == Right::None);
    Request r{501, 120, 200, 2, Right::Preferences};
    Intent intent{1000, r, Step::Consented};
    assert(current(intent, r, Step::Consented, 1001));
    assert(!current(intent, r, Step::Consented, 999));
    assert(!current(intent, r, Step::Consented, 15000));
    assert(!current(intent, r, Step::Checked, 1001));
    for (int i = 0; i < 5; ++i) {
        Request changed = r;
        if (i == 0) ++changed.uid;
        if (i == 1) ++changed.session;
        if (i == 2) ++changed.pid;
        if (i == 3) ++changed.pidVersion;
        if (i == 4) changed.right = Right::Install;
        assert(!current(intent, changed, Step::Consented, 1001));
    }
    FpReply reply{};
    reply.version = FP_VERSION;
    reply.frame = FP_RESULT;
    reply.code = FP_SUCCESS;
    reply.flags = FP_ADMIN_ENABLED;
    reply.value = r.uid;
    assert(accepted(r, FP_ADMIN_CHECK, reply));
    assert(!accepted(r, FP_ADMIN_VERIFY, reply));
    reply.flags |= FP_ADMIN_VERIFIED;
    assert(!accepted(r, FP_ADMIN_CHECK, reply));
    assert(accepted(r, FP_ADMIN_VERIFY, reply));
    auto other = r;
    other.uid = 0;
    assert(!accepted(other, FP_ADMIN_VERIFY, reply));
    for (size_t i = 0; i < sizeof(reply); ++i) {
        FpReply bad = reply;
        reinterpret_cast<unsigned char *>(&bad)[i] ^= 1;
        assert(!accepted(r, FP_ADMIN_VERIFY, bad));
    }
    reply.flags = FP_SUDO_ENABLED | FP_SUDO_VERIFIED;
    assert(!accepted(r, FP_ADMIN_VERIFY, reply));
    reply.flags = FP_LOCK_READY | FP_LOCK_REQUESTED;
    assert(!accepted(r, FP_ADMIN_VERIFY, reply));
    std::puts("PASS: scope, account, audit session, creator, consent lifetime and admin reply");
}
