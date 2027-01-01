// SPDX-License-Identifier: BSD-2-Clause-Patent
// No PAM installation or privileged process is needed for these tests.
#include <assert.h>
#include <stdint.h>
#include <stdio.h>
#ifdef _WIN32
typedef uint32_t uid_t;
#endif
#include "../sudo_policy.h"

static void accounts(void) {
    assert(fp_sudo_account("sudo", "owner", "owner", NULL, false));
    assert(fp_sudo_account("sudo_local", "owner", "owner", "", false));
    assert(!fp_sudo_account("sudo", "owner", "owner", NULL, true));
    assert(!fp_sudo_account("screensaver", "owner", "owner", NULL, false));
    assert(!fp_sudo_account("sudo", "owner", "owner", "localhost", false));
    assert(!fp_sudo_account("sudo", "owner", "other", NULL, false));
    assert(!fp_sudo_account("sudo", "owner", NULL, NULL, false));
    assert(!fp_sudo_account("sudo", "", "", NULL, false));
    assert(!fp_sudo_account(NULL, "owner", "owner", NULL, false));
    FpSudoIdentity id = {.uid = 501, .real_uid = 501, .effective_uid = 0, .audit_uid = 501,
                         .session = 222, .graphical = true};
    assert(fp_sudo_eligible(id));
    id.real_uid = 0;  // some versions of sudo set all three UIDs
    assert(fp_sudo_eligible(id));
    id.real_uid = 502;
    assert(!fp_sudo_eligible(id));
    id.real_uid = 501;
    id.effective_uid = 501;
    assert(!fp_sudo_eligible(id));
    id.effective_uid = 0;
    id.remote = true;
    assert(!fp_sudo_eligible(id));
    id.remote = false;
    id.graphical = false;
    assert(!fp_sudo_eligible(id));
    id.graphical = true;
    id.audit_uid = 502;
    assert(!fp_sudo_eligible(id));
    id.audit_uid = 501;
    id.session = 0;
    assert(!fp_sudo_eligible(id));
    id.session = UINT32_MAX;
    assert(!fp_sudo_eligible(id));
    id.session = 222;
    id.uid = id.real_uid = id.audit_uid = 0;
    assert(!fp_sudo_eligible(id));
    id.uid = id.real_uid = id.audit_uid = (uid_t)-1;
    assert(!fp_sudo_eligible(id));
}

static void invocations(void) {
    const char *simple[] = {"/usr/bin/sudo", "-k", "/usr/bin/id", "-n"};
    assert(!strcmp(fp_sudo_command(4, simple), "/usr/bin/id"));
    const char *validated[] = {"sudo", "-v"};
    assert(!strcmp(fp_sudo_command(2, validated), "sudo -v"));
    const char *delimited[] = {"sudo", "-H", "--", "id"};
    assert(!strcmp(fp_sudo_command(4, delimited), "id"));
    const char *not_sudo[] = {"sudoedit", "id"};
    assert(!fp_sudo_command(2, not_sudo));
    assert(!fp_sudo_command(0, NULL));
    assert(!fp_sudo_command(1, simple));
    const char *reject[] = {"-n", "--non-interactive", "-nS", "-kn", "-S", "--stdin",
                            "-A", "--askpass", "-b", "--background", "-v", "-p", "-u",
                            "-s", "VAR=abc", "\ncommand", "a\tb", "", NULL};
    for (size_t i = 0; i < sizeof(reject) / sizeof(reject[0]); ++i) {
        const char *arg[] = {"sudo", "-k", reject[i], "id"};
        assert(!fp_sudo_command(4, arg));
    }
    const char *missing[] = {"sudo", "--"};
    assert(!fp_sudo_command(2, missing));
}

static void replies(void) {
    FpReply reply = {.version = FP_VERSION, .frame = FP_RESULT, .code = FP_SUCCESS,
                     .value = 501, .flags = FP_SUDO_ENABLED};
    assert(fp_sudo_result(FP_SUDO_CHECK, 501, &reply));
    assert(!fp_sudo_result(FP_SUDO_VERIFY, 501, &reply));
    reply.flags |= FP_SUDO_VERIFIED;
    assert(fp_sudo_result(FP_SUDO_VERIFY, 501, &reply));
    assert(!fp_sudo_result(FP_SUDO_CHECK, 501, &reply));
    assert(!fp_sudo_result(FP_SUDO_VERIFY, 502, &reply));
    assert(!fp_sudo_result(FP_LOCK_VERIFY, 501, &reply));
    assert(!fp_sudo_result(FP_VERIFY, 501, &reply));
    // Every byte is significant, including padding inside name/message.
    for (size_t i = 0; i < sizeof(reply); ++i) {
        FpReply altered = reply;
        ((uint8_t *)&altered)[i] ^= 1;
        assert(!fp_sudo_result(FP_SUDO_VERIFY, 501, &altered));
    }
    reply.flags = FP_LOCK_READY | FP_LOCK_REQUESTED;
    assert(!fp_sudo_result(FP_SUDO_VERIFY, 501, &reply));
    reply.flags = FP_ADMIN_ENABLED | FP_ADMIN_VERIFIED;
    assert(!fp_sudo_result(FP_SUDO_VERIFY, 501, &reply));
    assert(!fp_sudo_result(FP_ADMIN_VERIFY, 501, &reply));
    reply.flags = FP_SUDO_ENABLED | FP_SUDO_VERIFIED;
    reply.code = FP_NO_MATCH;
    assert(!fp_sudo_result(FP_SUDO_VERIFY, 501, &reply));
}

int main(void) {
    accounts();
    invocations();
    replies();
    puts("PASS: sudo caller, invocation and isolated fingerprint replies");
    return 0;
}
