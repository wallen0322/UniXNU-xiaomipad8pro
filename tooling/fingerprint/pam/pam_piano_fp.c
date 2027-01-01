// SPDX-License-Identifier: BSD-2-Clause-Patent
// Local, interactive sudo only. No credential input, PAM_AUTHTOK access,
// password storage, synthesized keystrokes or modification of sudoers policy.
#define PAM_SM_AUTH
#include <security/pam_modules.h>
#include <security/pam_appl.h>
#include <CoreFoundation/CoreFoundation.h>
#include <bsm/audit.h>
#include <crt_externs.h>
#include <errno.h>
#include <libproc.h>
#include <mach/message.h>
#include <poll.h>
#include <pwd.h>
#include <signal.h>
#include <sys/event.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#include "sudo_policy.h"
#include "../consent_watch.h"

typedef struct {
    uid_t uid;
    uint32_t session;
    dev_t device;
    char tty[128];
    int interrupts;
} Invocation;

static bool foreground(const Invocation *call) {
    struct stat in, err;
    pid_t group = getpgrp();
    return group > 0 && group == getpid() &&
           tcgetpgrp(STDIN_FILENO) == group && tcgetpgrp(STDERR_FILENO) == group &&
           !fstat(STDIN_FILENO, &in) && !fstat(STDERR_FILENO, &err) &&
           S_ISCHR(in.st_mode) && S_ISCHR(err.st_mode) && in.st_uid == call->uid &&
           in.st_rdev == call->device && err.st_rdev == call->device;
}

static bool local_identity(Invocation *call) {
    auditinfo_addr_t info = {0};
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
    int error = getaudit_addr(&info, sizeof(info));
#pragma clang diagnostic pop
    if (error) return false;
    FpSudoIdentity id = {
        .uid = call->uid, .real_uid = getuid(), .effective_uid = geteuid(),
        .audit_uid = info.ai_auid, .session = (uint32_t)info.ai_asid,
        .remote = (info.ai_flags & AU_SESSION_FLAG_IS_REMOTE) != 0,
        .graphical = (info.ai_flags & AU_SESSION_FLAG_HAS_GRAPHIC_ACCESS) != 0
    };
    if (!fp_sudo_eligible(id) || (call->session && call->session != id.session)) return false;
    call->session = id.session;
    return foreground(call);
}

static bool identify(pam_handle_t *handle, Invocation *call) {
    const void *service = NULL, *user = NULL, *invoker = NULL, *host = NULL, *tty = NULL, *askpass = NULL;
    char program[PROC_PIDPATHINFO_MAXSIZE];
    if (geteuid() || proc_pidpath(getpid(), program, sizeof(program)) <= 0 || strcmp(program, "/usr/bin/sudo") ||
        pam_get_item(handle, PAM_SERVICE, &service) != PAM_SUCCESS ||
        pam_get_item(handle, PAM_USER, &user) != PAM_SUCCESS ||
        pam_get_item(handle, PAM_RUSER, &invoker) != PAM_SUCCESS ||
        pam_get_item(handle, PAM_RHOST, &host) != PAM_SUCCESS ||
        pam_get_item(handle, PAM_TTY, &tty) != PAM_SUCCESS || !tty ||
        !fp_sudo_account(service, user, invoker, host,
                         pam_get_data(handle, "askpass-enabled", &askpass) != PAM_NO_MODULE_DATA)) return false;

    struct passwd entry, *account = NULL;
    struct stat device;
    char buf[4096];
    if (getpwnam_r(user, &entry, buf, sizeof(buf), &account) || !account || strcmp(account->pw_name, user) ||
        ttyname_r(STDIN_FILENO, call->tty, sizeof(call->tty)) || strncmp(call->tty, "/dev/tty", 8) ||
        (strcmp(tty, call->tty) && strcmp(tty, call->tty + 5)) ||
        lstat(call->tty, &device) || !S_ISCHR(device.st_mode)) return false;
    call->uid = account->pw_uid;
    call->device = device.st_rdev;
    return local_identity(call);
}

static bool prefer_chinese(void) {
    CFArrayRef languages = CFLocaleCopyPreferredLanguages();
    if (!languages) return false;
    CFStringRef first = CFArrayGetCount(languages) ? CFArrayGetValueAtIndex(languages, 0) : NULL;
    bool result = first && CFStringHasPrefix(first, CFSTR("zh"));
    CFRelease(languages);
    return result;
}

// sudo may hold SIGINT blocked during authentication, or catch it with a
// handler that restarts calls. No wait here can count on EINTR. A kqueue sees
// the signal either way and leaves the mask, the handler and the delivery to
// sudo. Without one there is no fingerprint option.
static bool watch_interrupts(Invocation *call) {
    struct kevent change;
    sigset_t pending;
    EV_SET(&change, SIGINT, EVFILT_SIGNAL, EV_ADD, 0, 0, NULL);
    call->interrupts = kqueue();
    if (call->interrupts < 0) return false;
    // Ask for an earlier signal last, so that none falls in between.
    if (!kevent(call->interrupts, &change, 1, NULL, 0, NULL) && !sigpending(&pending) &&
        !sigismember(&pending, SIGINT)) return true;
    close(call->interrupts);
    return false;
}
// poll() does not consume the event: once interrupted, the attempt stays so.
static bool interrupted(const Invocation *call) {
    struct pollfd signals = {call->interrupts, POLLIN, 0};
    return poll(&signals, 1, 0) != 0;
}

static uint64_t now_ms(void) {
    return clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW) / 1000000;
}

// sudo can set PAM_SILENT even in an interactive terminal. Never solicit a
// password or consume input intended for a downstream password module.
// Default, dismissal, timeout, Ctrl-C, or no GUI all defer to that module.
static bool choose_fingerprint(const Invocation *call, const char *program) {
    bool zh = prefer_chinese();
    CFStringRef message = CFStringCreateWithFormat(NULL, NULL, zh ?
        CFSTR("终端 %s 请求运行 %s。请核对终端里的完整命令，仅在本人发起时选择指纹，然后轻触侧键。") :
        CFSTR("Terminal %s requested %s. Check the full command in your terminal. Only if you started it, choose fingerprint and touch the side sensor."),
        call->tty + 5, program);
    if (!message) return false;
    const void *keys[] = {kCFUserNotificationAlertHeaderKey, kCFUserNotificationAlertMessageKey,
                         kCFUserNotificationDefaultButtonTitleKey, kCFUserNotificationAlternateButtonTitleKey};
    const void *values[] = {zh ? CFSTR("sudo 需要验证") : CFSTR("sudo authentication"), message,
                           zh ? CFSTR("使用密码") : CFSTR("Use Password"),
                           zh ? CFSTR("使用指纹") : CFSTR("Use Fingerprint")};
    CFDictionaryRef options = CFDictionaryCreate(NULL, keys, values, 4,
        &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    CFRelease(message);
    if (!options) return false;
    SInt32 status = 0;
    const uint64_t end = now_ms() + 20000;
    CFUserNotificationRef notice = CFUserNotificationCreate(NULL, 20, kCFUserNotificationCautionAlertLevel, &status, options);
    CFRelease(options);
    if (!notice) return false;
    CFOptionFlags response = kCFUserNotificationCancelResponse;
    // CFUserNotificationDisplayAlert is this with a single long wait, which
    // no signal ends. The response can be asked for as often as needed.
    if (!status) do status = CFUserNotificationReceiveResponse(notice, 0.1, &response);
    while (status == MACH_RCV_TIMED_OUT && !interrupted(call) && now_ms() < end);
    if (status) CFUserNotificationCancel(notice);
    CFRelease(notice);
    return !status && response == kCFUserNotificationAlternateResponse && !interrupted(call);
}

static bool check_broker(Invocation *call, FpAction action) {
    if (!local_identity(call)) return false;
    const FpRequest req = {.version = FP_VERSION, .action = action, .uid = call->uid};
    const uint64_t end = now_ms() + (action == FP_SUDO_CHECK ? 1000 : 12000);
    // fp_connect authenticates the peer's audit token, root uid and executable.
    int fd = fp_connect();
    if (fd < 0) return false;
    bool valid = false;
    uint64_t start = now_ms();
    if (start < end && fp_write_packet(fd, &req, sizeof(req), (unsigned)(end - start))) {
        FpReply reply;
        size_t offset = 0;
        while (foreground(call)) {
            uint64_t now = now_ms();
            if (now >= end) break;
            struct pollfd event[] = {{fd, POLLIN, 0}, {call->interrupts, POLLIN, 0}};
            int rc = poll(event, 2, (int)(end - now < 100 ? end - now : 100));
            if (!rc || (rc < 0 && errno == EINTR)) continue;
            if (rc < 0 || event[1].revents || (event[0].revents & (POLLERR | POLLNVAL))) break;
            bool full = offset == sizeof(reply);
            char extra;
            ssize_t n = recv(fd, full ? &extra : (char *)&reply + offset,
                             full ? 1 : sizeof(reply) - offset, MSG_DONTWAIT);
            if (n < 0 && (errno == EINTR || errno == EAGAIN)) continue;
            if (!n) {
                valid = full && now_ms() < end && fp_sudo_result(action, call->uid, &reply);
                break;
            }
            if (n < 0 || full) break;
            offset += (size_t)n;
        }
    }
    close(fd);  // Closing a live request cancels its scan in the broker.
    return valid && !interrupted(call) && local_identity(call) && now_ms() < end;
}

PAM_EXTERN int pam_sm_authenticate(pam_handle_t *handle, int flags, int argc, const char **argv) {
    (void)flags;
    (void)argv;
    Invocation call = {0};
    if (!handle || argc || !identify(handle, &call)) return PAM_IGNORE;
    const char *command = fp_sudo_command(*_NSGetArgc(), (const char *const *)*_NSGetArgv());
    if (!command || !watch_interrupts(&call)) return PAM_IGNORE;
    int monitor = fp_watch_consent();
    bool consent = monitor >= 0 && check_broker(&call, FP_SUDO_CHECK) && choose_fingerprint(&call, command);
    bool verified = fp_finish_consent(monitor) && consent && check_broker(&call, FP_SUDO_VERIFY);
    close(call.interrupts);
    return verified ? PAM_SUCCESS : PAM_IGNORE;
}

PAM_EXTERN int pam_sm_setcred(pam_handle_t *handle, int flags, int argc, const char **argv) {
    (void)handle;
    (void)flags;
    (void)argc;
    (void)argv;
    return PAM_IGNORE;
}
