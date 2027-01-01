// SPDX-License-Identifier: BSD-2-Clause-Patent
// Pure predicates shared by the macOS sudo module and host tests.
#ifndef PIANO_SUDO_POLICY_H
#define PIANO_SUDO_POLICY_H

#include "../piano_ipc.h"
#include <string.h>

typedef struct {
    uid_t uid, real_uid, effective_uid, audit_uid;
    uint32_t session;
    bool remote, graphical;
} FpSudoIdentity;

static inline bool fp_sudo_eligible(FpSudoIdentity id) {
    return id.uid >= 500 && id.uid != (uid_t)-1 && !id.effective_uid &&
           (!id.real_uid || id.real_uid == id.uid) && id.audit_uid == id.uid &&
           id.session && id.session != UINT32_MAX && !id.remote && id.graphical;
}

static inline bool fp_sudo_account(const char *service, const char *user,
                                   const char *invoker, const char *host, bool askpass) {
    return !askpass && service && (!strcmp(service, "sudo") || !strcmp(service, "sudo_local")) &&
           user && *user && invoker && !strcmp(invoker, user) && (!host || !*host);
}

// Limit the confirmation to direct interactive invocations. Unknown forms
// continue through the normal PAM stack. Never show command arguments, which
// can contain secrets, and never interpret a user-supplied password prompt.
static inline const char *fp_sudo_command(int argc, const char *const *argv) {
    if (!argv || argc < 2 || !argv[0] ||
        (strcmp(argv[0], "sudo") && strcmp(argv[0], "/usr/bin/sudo"))) return NULL;
    for (int i = 1; i < argc; ++i) {
        const char *arg = argv[i];
        if (!arg || !*arg) return NULL;
        if (!strcmp(arg, "--")) {
            if (++i >= argc || !argv[i]) return NULL;
            arg = argv[i];
        } else if (arg[0] == '-') {
            if (!strcmp(arg, "-k") || !strcmp(arg, "--reset-timestamp") ||
                !strcmp(arg, "-H") || !strcmp(arg, "--set-home")) continue;
            if ((!strcmp(arg, "-v") || !strcmp(arg, "--validate")) && i == argc - 1)
                return "sudo -v";
            // Includes -n, -S, -A, -b, clusters, custom prompts and
            // operations selecting a different account or shell.
            return NULL;
        }
        if (!*arg || *arg == '-' || strlen(arg) > 160 ||
            arg[strspn(arg, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/_+.-")])
            return NULL;
        return arg;
    }
    return NULL;
}

static inline bool fp_sudo_result(FpAction action, uid_t uid, const FpReply *reply) {
    if (!reply || (action != FP_SUDO_CHECK && action != FP_SUDO_VERIFY) ||
        uid < 500 || uid == (uid_t)-1) return false;
    FpReply expected;
    memset(&expected, 0, sizeof(expected));
    expected.version = FP_VERSION;
    expected.frame = FP_RESULT;
    expected.code = FP_SUCCESS;
    expected.value = uid;
    expected.flags = FP_SUDO_ENABLED;
    if (action == FP_SUDO_VERIFY) expected.flags |= FP_SUDO_VERIFIED;
    // The fixed-width, padding-free IPC reply must contain no diagnostic,
    // template ID or extra flag. A probe can never authorize a command.
    return !memcmp(reply, &expected, sizeof(expected));
}
#endif
