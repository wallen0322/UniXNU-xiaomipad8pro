// SPDX-License-Identifier: BSD-2-Clause-Patent
#include "piano_ipc.h"
#include <bsm/libbsm.h>
#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <libproc.h>
#include <sys/stat.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <time.h>
#include <unistd.h>

static int64_t now_ms(void) {
    struct timespec now;
    clock_gettime(CLOCK_MONOTONIC, &now);
    return (int64_t)now.tv_sec * 1000 + now.tv_nsec / 1000000;
}
static bool wait_fd(int fd, short events, int64_t deadline) {
    int64_t remaining;
    while ((remaining = deadline - now_ms()) > 0) {
        struct pollfd p = {fd, events, 0};
        int rc = poll(&p, 1, (int)remaining);
        if (rc < 0 && errno == EINTR) continue;
        return rc > 0 && (p.revents & events);
    }
    return false;
}
bool fp_read_packet(int fd, void *data, size_t size, unsigned ms) {
    uint8_t *p = data;
    int64_t end = now_ms() + ms;
    while (size && wait_fd(fd, POLLIN, end)) {
        ssize_t n = recv(fd, p, size, MSG_DONTWAIT);
        if (n < 0 && (errno == EINTR || errno == EAGAIN)) continue;
        if (n <= 0) break;
        p += n;
        size -= (size_t)n;
    }
    return !size;
}
bool fp_write_packet(int fd, const void *data, size_t size, unsigned ms) {
    const uint8_t *p = data;
    int64_t end = now_ms() + ms;
    while (size && wait_fd(fd, POLLOUT, end)) {
#ifdef MSG_NOSIGNAL
        ssize_t n = send(fd, p, size, MSG_DONTWAIT | MSG_NOSIGNAL);
#else
        ssize_t n = send(fd, p, size, MSG_DONTWAIT);
#endif
        if (n < 0 && (errno == EINTR || errno == EAGAIN)) continue;
        if (n <= 0) break;
        p += n;
        size -= (size_t)n;
    }
    return !size;
}
bool fp_disconnected(int fd) {
    uint8_t byte;
    ssize_t n = recv(fd, &byte, 1, MSG_PEEK | MSG_DONTWAIT);
    // A second request on the same connection is a protocol violation.
    return n >= 0 || (errno != EINTR && errno != EAGAIN);
}
// Do not trust the socket pathname or a UID supplied in a packet.
// Compare executable identities too (the Data firmlink can change the spelling).
bool fp_privileged_peer(int fd, const char *expected_path) {
    uid_t uid;
    gid_t gid;
    pid_t pid = -1;
    socklen_t n = sizeof(pid);
    audit_token_t token;
    socklen_t token_len = sizeof(token);
    char path[PROC_PIDPATHINFO_MAXSIZE];
    struct stat expected, live;
    return !getpeereid(fd, &uid, &gid) && !uid &&
           !getsockopt(fd, SOL_LOCAL, LOCAL_PEERPID, &pid, &n) && n == sizeof(pid) && pid > 0 &&
           !getsockopt(fd, SOL_LOCAL, LOCAL_PEERTOKEN, &token, &token_len) && token_len == sizeof(token) &&
           audit_token_to_pid(token) == pid && audit_token_to_euid(token) == uid &&
           proc_pidpath_audittoken(&token, path, sizeof(path)) > 0 && !lstat(expected_path, &expected) &&
           S_ISREG(expected.st_mode) && !expected.st_uid && !(expected.st_mode & 0022) &&
           !stat(path, &live) && live.st_dev == expected.st_dev && live.st_ino == expected.st_ino;
}

int fp_connect(void) {
    int fd = socket(AF_UNIX, SOCK_STREAM, 0);
    if (fd < 0) return -1;
    int on = 1;
    if (fcntl(fd, F_SETFD, FD_CLOEXEC) || fcntl(fd, F_SETFL, O_NONBLOCK) ||
        setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &on, sizeof(on))) goto fail;
    struct sockaddr_un addr = {0};
    addr.sun_family = AF_UNIX;
    addr.sun_len = sizeof(addr);
    memcpy(addr.sun_path, FP_SOCKET, sizeof(FP_SOCKET));
    if (connect(fd, (struct sockaddr *)&addr, sizeof(addr))) {
        if (errno != EINPROGRESS && errno != EAGAIN) goto fail;
        int error = 0;
        socklen_t length = sizeof(error);
        if (!wait_fd(fd, POLLOUT, now_ms() + 1000) ||
            getsockopt(fd, SOL_SOCKET, SO_ERROR, &error, &length) || error) goto fail;
    }
    if (!fp_privileged_peer(fd, "/usr/local/libexec/piano-fpd")) goto fail;
    return fd;
fail:
    close(fd);
    return -1;
}

FpCode fp_exchange(const FpRequest *req, FpObserver observer, void *ctx, FpReply *reply) {
    memset(reply, 0, sizeof(*reply));
    int fd = fp_connect();
    if (fd < 0) return FP_UNAVAILABLE;
    FpCode result = FP_UNAVAILABLE;
    if (!fp_write_packet(fd, req, sizeof(*req), 1000)) goto done;
    unsigned budget = req->action == FP_ENROLL ? 205000 : req->action == FP_VERIFY ? 40000 : 12000;
    int64_t end = now_ms() + budget;
    const unsigned frames = req->action == FP_ENROLL || req->action == FP_VERIFY ? 2048 : 16;
    for (unsigned i = 0; i < frames; ++i) {
        FpReply frame;
        int64_t remaining = end - now_ms();
        if (remaining <= 0 || !fp_read_packet(fd, &frame, sizeof(frame), (unsigned)remaining)) break;
        if (frame.version != FP_VERSION || frame.frame < FP_RESULT || frame.frame > FP_PROMPT ||
            frame.code > FP_FAILED || !fp_name_valid(frame.name) ||
            !memchr(frame.message, 0, sizeof(frame.message))) break;
        if (frame.frame == FP_RESULT) {
            *reply = frame;
            result = (FpCode)frame.code;
            break;
        }
        if (observer) observer(&frame, ctx);
    }
done:
    close(fd);
    return result;
}
