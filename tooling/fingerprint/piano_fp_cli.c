// SPDX-License-Identifier: BSD-2-Clause-Patent
#include "piano_ipc.h"
#include <dlfcn.h>
#include <security/pam_appl.h>
#include <sys/acl.h>
#include <sys/stat.h>
#include <unistd.h>
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static const struct { const char *name; FpAction action; int operands; uint32_t value; } commands[] = {
    {"daemon-ping", FP_PING, 0, 0}, {"status", FP_STATUS, 0, 0}, {"init", FP_INIT, 0, 0},
    {"probe-irq", FP_PROBE_IRQ, 0, 0}, {"enroll", FP_ENROLL, -1, 0}, {"verify", FP_VERIFY, 0, 0},
    {"list", FP_LIST, 0, 0}, {"delete", FP_DELETE, 1, 0}, {"delete-all", FP_DELETE_ALL, 0, 0},
    {"rename", FP_RENAME, 2, 0}, {"cancel", FP_CANCEL, 0, 0},
    {"lock-on", FP_LOCK_SET, 0, 1}, {"lock-off", FP_LOCK_SET, 0, 0},
    {"sudo-on", FP_SUDO_SET, 0, 1}, {"sudo-off", FP_SUDO_SET, 0, 0},
    {"admin-on", FP_ADMIN_SET, 0, 1}, {"admin-off", FP_ADMIN_SET, 0, 0},
    {"admin-check", FP_ADMIN_PROBE, 0, 0}
};
// No authentication conversation or authorization request during deployment.
static int refuse_prompt(int count, const struct pam_message **messages, struct pam_response **out, void *ctx) {
    (void)count; (void)messages; (void)ctx;
    *out = NULL;
    return PAM_CONV_ERR;
}
static bool protected_path(const char *path, bool file) {
    struct stat st;
    if (lstat(path, &st) || st.st_uid || st.st_gid || (st.st_mode & 0022) ||
        !(file ? S_ISREG(st.st_mode) && st.st_nlink == 1 : S_ISDIR(st.st_mode))) return false;
    acl_t acl = acl_get_file(path, ACL_TYPE_EXTENDED);
    if (!acl) return errno == ENOENT;
    acl_entry_t first;
    int result = acl_get_entry(acl, ACL_FIRST_ENTRY, &first);
    int error = errno;
    acl_free(acl);
    return result == -1 && (error == ENOENT || error == EINVAL);
}
static int pam_preflight(void) {
    const char *module = "/usr/local/lib/pam_piano_fp.so";
    if (getuid() || geteuid() || !protected_path("/usr", false) || !protected_path("/usr/local", false) ||
        !protected_path("/usr/local/lib", false) || !protected_path(module, true)) return 1;
    void *library = dlopen(module, RTLD_NOW | RTLD_LOCAL | RTLD_FIRST);
    if (!library) return 1;
    bool ok = dlsym(library, "pam_sm_authenticate") && dlsym(library, "pam_sm_setcred");
    dlclose(library);
    struct pam_conv conv = {refuse_prompt, NULL};
    pam_handle_t *handle = NULL;
    if (!ok || pam_start("sudo", NULL, &conv, &handle) != PAM_SUCCESS || !handle) return 1;
    return pam_end(handle, PAM_SUCCESS) == PAM_SUCCESS ? 0 : 1;
}
static void event(const FpReply *reply, void *unused) {
    (void)unused;
    if (reply->frame == FP_FINGER) printf("%u\t%u\t%s\n", reply->gid, reply->fid, reply->name);
    else if (reply->message[0]) fprintf(stderr, "%s\n", reply->message);
    fflush(stdout);
}
static bool parse_id(const char *s, uint32_t *id) {
    if (*s < '0' || *s > '9') return false;
    char *end;
    errno = 0;
    unsigned long value = strtoul(s, &end, 0);
    if (errno || *end || !value || value > UINT32_MAX) return false;
    *id = (uint32_t)value;
    return true;
}
int main(int argc, char **argv) {
    if (argc == 2 && !strcmp(argv[1], "pam-preflight")) return pam_preflight();
    FpRequest req = {.version = FP_VERSION};
    for (size_t i = 0; argc > 1 && i < sizeof(commands) / sizeof(*commands); ++i) {
        if (strcmp(argv[1], commands[i].name)) continue;
        int args = argc - 2, expected = commands[i].operands;
        if (expected == -1 ? args <= 1 : args == expected) {
            req.action = commands[i].action;
            req.value = commands[i].value;
        }
        break;
    }
    if (!req.action) {
        fprintf(stderr, "usage: piano-fp-cli {daemon-ping|status|init|probe-irq|enroll [name]|verify|list|delete fid|delete-all|rename fid name|cancel|lock-on|lock-off|sudo-on|sudo-off|admin-on|admin-off|admin-check|pam-preflight}\n");
        return 2;
    }
    if ((req.action == FP_DELETE || req.action == FP_RENAME) && !parse_id(argv[2], &req.fid)) {
        fprintf(stderr, "Invalid fingerprint ID.\n");
        return 2;
    }
    if ((req.action == FP_ENROLL && argc == 3) || req.action == FP_RENAME) {
        if (strlcpy(req.name, argv[argc - 1], sizeof(req.name)) >= sizeof(req.name) || !fp_name_valid(req.name)) {
            fprintf(stderr, "Fingerprint name must fit in 63 UTF-8 bytes.\n");
            return 2;
        }
    }
    FpReply reply;
    FpCode code = fp_exchange(&req, event, NULL, &reply);
    if (code != FP_SUCCESS) {
        static const char *const messages[] = {
            "", "Invalid request.", "Access denied or authentication disabled.", "Fingerprint sensor is busy.",
            "Fingerprint service unavailable.", "Fingerprint scan timed out.", "Operation cancelled.",
            "No matching fingerprint.", "Fingerprint or active operation could not be found.",
            "Fingerprint storage is full.", "Fingerprint operation failed."
        };
        fprintf(stderr, "%s\n", reply.message[0] ? reply.message : messages[code]);
        return code;
    }
    if (reply.message[0]) puts(reply.message);
    else if (req.action == FP_VERIFY || req.action == FP_ENROLL)
        printf("%s %u:%u %s\n", req.action == FP_VERIFY ? "Matched" : "Enrolled", reply.gid, reply.fid, reply.name);
    else if (req.action == FP_LIST && reply.value)
        fprintf(stderr, "%u on-sensor template(s) do not belong to the configured account.\n", reply.value);
    else if (req.action == FP_LOCK_SET || req.action == FP_SUDO_SET || req.action == FP_ADMIN_SET)
        printf("Policy updated (flags=0x%x).\n", reply.flags);
    return 0;
}
