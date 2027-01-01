#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
"""Ctrl-C during the sudo alert and scan. Fake alert, broker and sudo identity: no PAM stack, no window."""
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SOURCE = Path(__file__).resolve().parents[1]
FAKES = r'''
#define PAM_SM_AUTH
#include <security/pam_modules.h>
#include <security/pam_appl.h>
#include <CoreFoundation/CoreFoundation.h>
#include <bsm/audit.h>
#include <crt_externs.h>
#include <fcntl.h>
#include <libproc.h>
#include <mach/message.h>
#include <notify.h>
#include <pwd.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>
#include "piano_ipc.h"

static uint64_t clock_ms(void) { return clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW) / 1000000; }

// A terminal, an account and a sudo that the module accepts.
static int fake_stat(struct stat *st) {
    *st = (struct stat){.st_mode = S_IFCHR, .st_uid = 501, .st_rdev = 7};
    return 0;
}
static int fake_item(int item, const void **value) {
    *value = item == PAM_SERVICE ? "sudo" : item == PAM_TTY ? "ttys001" : item == PAM_RHOST ? NULL : "owner";
    return PAM_SUCCESS;
}
static int fake_account(struct passwd *entry, struct passwd **out) {
    static char name[] = "owner";
    *entry = (struct passwd){.pw_name = name, .pw_uid = 501};
    *out = entry;
    return 0;
}
static int fake_audit(auditinfo_addr_t *info) {
    *info = (auditinfo_addr_t){.ai_auid = 501, .ai_asid = 222, .ai_flags = AU_SESSION_FLAG_HAS_GRAPHIC_ACCESS};
    return 0;
}
#define getuid() 501
#define geteuid() 0
#define getpgrp() getpid()
#define tcgetpgrp(fd) getpid()
#define fstat(fd, st) fake_stat(st)
#define lstat(path, st) fake_stat(st)
#define ttyname_r(fd, out, size) (strlcpy(out, "/dev/ttys001", size) >= (size))
#define proc_pidpath(pid, out, size) ((int)strlcpy(out, "/usr/bin/sudo", size))
#define getaudit_addr(info, size) fake_audit(info)
#define getpwnam_r(name, entry, buf, size, out) ((void)(name), (void)(buf), fake_account(entry, out))
#define pam_get_item(handle, item, value) ((void)(handle), fake_item(item, value))
#define pam_get_data(handle, name, value) ((void)(value), PAM_NO_MODULE_DATA)
#define notify_register_check(name, token) (*(token) = 1, NOTIFY_STATUS_OK)
#define notify_check(token, changed) (*(changed) = 0, NOTIFY_STATUS_OK)
#define notify_cancel(token) ((void)(token))

// An alert answered after a while, or never. Like the real one it waits in
// mach_msg and restarts after a signal.
static uint64_t alert_end;
static int answer_ms = -1;
static unsigned shown, cancelled;
__attribute__((unused)) static CFUserNotificationRef fake_create(CFTimeInterval timeout, CFDictionaryRef options) {
    if (timeout != 20 || CFDictionaryGetCount(options) != 4) abort();
    ++shown;
    alert_end = answer_ms < 0 ? UINT64_MAX : clock_ms() + (uint64_t)answer_ms;
    return (CFUserNotificationRef)CFRetain(CFSTR("alert"));
}
static SInt32 fake_receive(CFTimeInterval timeout, CFOptionFlags *response) {
    const uint64_t end = clock_ms() + (uint64_t)(timeout * 1000);
    while (clock_ms() < end) {
        if (clock_ms() >= alert_end) {
            *response = kCFUserNotificationAlternateResponse;
            return 0;
        }
        usleep(5000);
    }
    *response = kCFUserNotificationCancelResponse;
    return MACH_RCV_TIMED_OUT;
}
// Whatever the module calls, never open a window on the host.
__attribute__((unused)) static SInt32 fake_display(CFTimeInterval timeout, CFOptionFlags *response) {
    ++shown;
    alert_end = answer_ms < 0 ? UINT64_MAX : clock_ms() + (uint64_t)answer_ms;
    return fake_receive(timeout, response);
}
#define CFUserNotificationCreate(allocator, timeout, flags, error, options) fake_create(timeout, options)
#define CFUserNotificationReceiveResponse(notice, timeout, response) fake_receive(timeout, response)
#define CFUserNotificationCancel(notice) (++cancelled, 0)
#define CFUserNotificationDisplayAlert(timeout, flags, icon, sound, strings, header, message, ok, other, third, response) \
    fake_display(timeout, response)
#include "pam/pam_piano_fp.c"

// The broker answers the readiness check, and the scan only when told to.
static bool finger;
static unsigned scans;
static int broker = -1;
int fp_connect(void) {
    int pair[2];
    if (socketpair(AF_UNIX, SOCK_STREAM, 0, pair)) abort();
    broker = pair[1];
    return pair[0];
}
bool fp_write_packet(int fd, const void *data, size_t size, unsigned ms) {
    (void)fd; (void)size; (void)ms;
    const FpRequest *req = data;
    FpReply reply = {.version = FP_VERSION, .frame = FP_RESULT, .value = req->uid, .flags = FP_SUDO_ENABLED};
    if (req->action == FP_SUDO_VERIFY) {
        ++scans;
        reply.flags |= FP_SUDO_VERIFIED;
        if (!finger) return true;
    }
    if (write(broker, &reply, sizeof(reply)) != sizeof(reply)) abort();
    close(broker);
    broker = -1;
    return true;
}

static volatile sig_atomic_t caught;
static void on_signal(int number) { caught += number == SIGINT; }
#define CHECK(x) do { if (!(x)) { fprintf(stderr, "%s: %s (%llu ms)\n", argv[1], #x, clock_ms() - start); return 1; } } while (0)

int main(int argc, char **argv) {
    if (argc != 3) return 2;
    const bool alert = !strcmp(argv[1], "alert"), scan = !strcmp(argv[1], "scan"), before = !strcmp(argv[1], "before");
    const bool granted = !strcmp(argv[1], "granted"), blocked = !strcmp(argv[2], "blocked");
    if (!alert) answer_ms = 250;
    finger = granted;
    static char *command[] = {"sudo", "id", NULL};
    *_NSGetArgc() = 2;
    *_NSGetArgv() = command;

    struct sigaction action = {.sa_handler = on_signal, .sa_flags = SA_RESTART}, after;
    sigset_t mask, now, pending;
    sigfillset(&action.sa_mask);
    sigemptyset(&mask);
    sigaddset(&mask, SIGINT);
    if (sigaction(SIGINT, &action, NULL) || sigaction(SIGWINCH, &action, NULL) ||
        sigprocmask(blocked ? SIG_BLOCK : SIG_UNBLOCK, &mask, NULL) || sigprocmask(SIG_BLOCK, NULL, &mask) ||
        sigaction(SIGINT, NULL, &action)) return 2;
    const int lowest = dup(0);
    close(lowest);

    uint64_t start = clock_ms();
    pid_t parent = getpid(), child = 0;
    if (before) kill(parent, SIGINT);
    else if (!(child = fork())) {
        usleep(granted ? 100000 : 400000);
        kill(parent, granted ? SIGWINCH : SIGINT);  // a resized window is no Ctrl-C
        _exit(0);
    }
    int result = pam_sm_authenticate((pam_handle_t *)&parent, 0, 0, NULL);
    const uint64_t elapsed = clock_ms() - start;
    if (child) waitpid(child, NULL, 0);
    if (granted) {
        CHECK(result == PAM_SUCCESS && shown == 1 && scans == 1 && !cancelled && !caught);
    } else {
        CHECK(result == PAM_IGNORE);
        CHECK(elapsed < 3000);
        CHECK(shown == !before && scans == scan && cancelled == alert);
        char byte;
        CHECK(!scan || !recv(broker, &byte, 1, MSG_DONTWAIT));  // the broker sees its client leave
        if (scan) close(broker);
        // sudo still gets the signal, once, through its own handler and mask.
        CHECK(!sigpending(&pending) && sigismember(&pending, SIGINT) == blocked && caught == !blocked);
    }
    CHECK(!sigaction(SIGINT, NULL, &after) && after.sa_handler == action.sa_handler &&
          after.sa_flags == action.sa_flags && !memcmp(&after.sa_mask, &action.sa_mask, sizeof(after.sa_mask)));
    CHECK(!sigprocmask(SIG_BLOCK, NULL, &now) && !memcmp(&now, &mask, sizeof(now)));
    const int reused = dup(0);
    CHECK(reused == lowest);
    sigemptyset(&mask);
    CHECK(!sigprocmask(SIG_SETMASK, &mask, NULL) && caught == !granted);
    return 0;
}
'''


@unittest.skipUnless(sys.platform == 'darwin', 'macOS headers and frameworks')
class SudoInterrupt(unittest.TestCase):
    def test_interrupt_falls_through_to_the_password(self):
        with tempfile.TemporaryDirectory() as folder:
            source, binary = Path(folder, 'interrupt.c'), Path(folder, 'interrupt')
            source.write_text(FAKES)
            built = subprocess.run(
                ['xcrun', 'clang', '-std=gnu17', '-Wall', '-Wextra', '-Werror', '-g', '-fsanitize=address,undefined',
                 '-fno-sanitize-recover=all', '-I', str(SOURCE), str(source), '-framework', 'CoreFoundation',
                 '-o', str(binary)], capture_output=True, text=True)
            self.assertEqual(built.returncode, 0, built.stderr)
            # Together: without the early end each case lasts for the whole alert or scan.
            cases = [(phase, mode) for mode in ('blocked', 'caught') for phase in ('granted', 'alert', 'scan')]
            cases.append(('before', 'blocked'))
            runs = [(case, subprocess.Popen([str(binary), *case], stdin=subprocess.DEVNULL, stderr=subprocess.PIPE,
                                            text=True)) for case in cases]
            for case, run in runs:
                with self.subTest(case=case):
                    _, errors = run.communicate(timeout=60)
                    self.assertEqual(run.returncode, 0, errors)


if __name__ == '__main__':
    unittest.main()
