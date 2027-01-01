// SPDX-License-Identifier: BSD-2-Clause-Patent
#ifndef PIANO_FP_IPC_H
#define PIANO_FP_IPC_H
#include <stdbool.h>
#include <stdint.h>
#include <sys/types.h>

#ifdef __cplusplus
extern "C" {
#endif

#define FP_SOCKET "/var/run/org.unixnu.piano-fingerprint.sock"
#define FP_VERSION 3
#define FP_NAME_BYTES 64
#define FP_MESSAGE_BYTES 192

typedef enum {
    FP_PING = 1, FP_STATUS, FP_INIT, FP_PROBE_IRQ, FP_ENROLL, FP_VERIFY, FP_LIST,
    FP_DELETE, FP_DELETE_ALL, FP_RENAME, FP_CANCEL, FP_SUDO_SET, FP_SUDO_CHECK, FP_SUDO_VERIFY,
    FP_LOCK_SET, FP_LOCK_EVENT, FP_LOCK_VERIFY, FP_SCREEN_OFF_SET, FP_LOCK_CHECK,
    FP_ADMIN_SET, FP_ADMIN_CHECK, FP_ADMIN_VERIFY, FP_ADMIN_PROBE
} FpAction;
typedef enum {
    FP_SUCCESS = 0, FP_INVALID, FP_DENIED, FP_BUSY, FP_UNAVAILABLE, FP_TIMEOUT,
    FP_CANCELLED, FP_NO_MATCH, FP_NOT_FOUND, FP_FULL, FP_FAILED
} FpCode;
typedef enum { FP_RESULT = 1, FP_FINGER, FP_PROGRESS, FP_PROMPT } FpFrame;
// Bit 0 was used by a different upstream adapter. Never inherit that opt-in.
enum { FP_LOCK_REQUESTED = 2, FP_LOCK_READY = 4, FP_SCREEN_OFF_UNLOCK = 16,
       FP_SUDO_VERIFIED = 32, FP_SUDO_ENABLED = 64, FP_ADMIN_ENABLED = 128, FP_ADMIN_VERIFIED = 256 };
typedef enum { FP_PEER_CLI, FP_PEER_LOCK, FP_PEER_SUDO, FP_PEER_ADMIN } FpOrigin;

typedef struct {
    uint32_t version, action, uid, fid, value;
    char name[FP_NAME_BYTES];
} FpRequest;
typedef struct {
    uint32_t version, frame, code, gid, fid, value, flags;
    char name[FP_NAME_BYTES];
    char message[FP_MESSAGE_BYTES];
} FpReply;
typedef void (*FpObserver)(const FpReply *, void *);
bool fp_name_valid(const char [FP_NAME_BYTES]);
FpCode fp_authorize(const FpRequest *, uid_t peer, uid_t owner);
FpOrigin fp_origin(FpAction);
uint32_t fp_option(FpAction);
bool fp_peer_policy_allows(FpAction, bool local_gui, FpOrigin, bool screen_locked);
bool fp_unlocked_session_valid(FpAction, uint32_t value, bool monitored, unsigned initial, unsigned current, int keybag);
bool fp_privileged_peer(int fd, const char *expected_path);
bool fp_cancel_allowed(uid_t peer, uid_t actor, bool active);

int fp_connect(void);
bool fp_read_packet(int, void *, size_t, unsigned);
bool fp_write_packet(int, const void *, size_t, unsigned);
bool fp_disconnected(int);
FpCode fp_exchange(const FpRequest *, FpObserver, void *, FpReply *);

#ifdef __cplusplus
}
#endif
#endif
