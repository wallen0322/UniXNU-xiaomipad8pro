// SPDX-License-Identifier: BSD-2-Clause-Patent
#include "piano_ipc.h"
#include <string.h>

_Static_assert(sizeof(FpRequest) == 84 && sizeof(FpReply) == 284, "IPC layout");

// Canonical zero padding and well-formed UTF-8, disallowing control characters.
bool fp_name_valid(const char name[FP_NAME_BYTES]) {
    const uint8_t *p = (const uint8_t *)name;
    for (size_t i = 0; i < FP_NAME_BYTES;) {
        uint32_t scalar = p[i++];
        if (!scalar) {
            for (; i < FP_NAME_BYTES; ++i) if (p[i]) return false;
            return true;
        }
        if (scalar >= 0x80) {
            unsigned extra;
            uint32_t minimum;
            if (scalar >= 0xc2 && scalar <= 0xdf) {
                extra = 1; minimum = 0x80; scalar &= 0x1f;
            } else if (scalar >= 0xe0 && scalar <= 0xef) {
                extra = 2; minimum = 0x800; scalar &= 0x0f;
            } else if (scalar >= 0xf0 && scalar <= 0xf4) {
                extra = 3; minimum = 0x10000; scalar &= 7;
            } else return false;
            if (i + extra >= FP_NAME_BYTES) return false;
            while (extra--) {
                if ((p[i] & 0xc0) != 0x80) return false;
                scalar = (scalar << 6) | (p[i++] & 0x3f);
            }
            if (scalar < minimum) return false;
        }
        if (scalar < 0x20 || (scalar >= 0x7f && scalar <= 0x9f) ||
            (scalar >= 0xd800 && scalar <= 0xdfff) || scalar > 0x10ffff ||
            (scalar >= 0x2028 && scalar <= 0x202e) || (scalar >= 0x2066 && scalar <= 0x2069))
            return false;
    }
    return false;
}

FpOrigin fp_origin(FpAction action) {
    switch (action) {
        case FP_LOCK_CHECK: case FP_LOCK_VERIFY: return FP_PEER_LOCK;
        case FP_SUDO_CHECK: case FP_SUDO_VERIFY: return FP_PEER_SUDO;
        case FP_ADMIN_CHECK: case FP_ADMIN_VERIFY: return FP_PEER_ADMIN;
        default: return FP_PEER_CLI;
    }
}
uint32_t fp_option(FpAction action) {
    switch (action) {
        case FP_LOCK_SET: case FP_LOCK_CHECK: case FP_LOCK_VERIFY: return FP_LOCK_REQUESTED;
        case FP_SUDO_SET: case FP_SUDO_CHECK: case FP_SUDO_VERIFY: return FP_SUDO_ENABLED;
        case FP_ADMIN_SET: case FP_ADMIN_CHECK: case FP_ADMIN_VERIFY: case FP_ADMIN_PROBE: return FP_ADMIN_ENABLED;
        default: return 0;
    }
}

// A caller can request a scan but cannot supply a finger ID or a previous match.
FpCode fp_authorize(const FpRequest *req, uid_t peer, uid_t owner) {
    if (req->version != FP_VERSION || req->action < FP_PING || req->action > FP_ADMIN_PROBE ||
        !fp_name_valid(req->name)) return FP_INVALID;
    FpAction action = (FpAction)req->action;
    FpOrigin origin = fp_origin(action);
    bool toggle = action == FP_LOCK_SET || action == FP_SUDO_SET || action == FP_ADMIN_SET;
    bool uses_id = action == FP_DELETE || action == FP_RENAME;
    bool uses_name = action == FP_ENROLL || action == FP_RENAME;
    // The privileged Authorization Services host conveys the originating
    // user's audit session ID. sudo and CLI use the peer's kernel token.
    if ((origin == FP_PEER_CLI && req->uid) || uses_id != (req->fid != 0) || (!uses_name && req->name[0]) ||
        (action == FP_RENAME && !req->name[0])) return FP_INVALID;
    if (origin == FP_PEER_ADMIN) {
        if (!req->value || req->value > INT32_MAX) return FP_INVALID;
    } else if (req->value > (toggle ? 1u : 0u)) return FP_INVALID;
    if (owner < 500 || owner == (uid_t)-1) return FP_DENIED;
    if (origin != FP_PEER_CLI) return peer == 0 && req->uid == owner ? FP_SUCCESS : FP_DENIED;
    switch (action) {
        case FP_ENROLL: case FP_RENAME: case FP_DELETE: case FP_DELETE_ALL: case FP_LOCK_SET:
        case FP_SUDO_SET: case FP_ADMIN_SET: case FP_ADMIN_PROBE:
            return peer == 0 ? FP_SUCCESS : FP_DENIED;
        case FP_PING: case FP_STATUS: case FP_INIT: case FP_PROBE_IRQ:
        case FP_VERIFY: case FP_LIST: case FP_CANCEL:
            return peer == owner || peer == 0 ? FP_SUCCESS : FP_DENIED;
        default: return FP_INVALID;
    }
}

bool fp_peer_policy_allows(FpAction action, bool local_gui, FpOrigin origin, bool screen_locked) {
    if (fp_origin(action) != origin) return false;
    switch (action) {
        case FP_LOCK_CHECK: return true;
        case FP_LOCK_VERIFY: return screen_locked;
        case FP_SUDO_SET: case FP_SUDO_CHECK: case FP_SUDO_VERIFY:
        case FP_ADMIN_SET: case FP_ADMIN_CHECK: case FP_ADMIN_VERIFY: case FP_ADMIN_PROBE:
        case FP_ENROLL: case FP_RENAME: case FP_DELETE: case FP_DELETE_ALL: case FP_LOCK_SET:
        case FP_PING: case FP_STATUS: case FP_INIT: case FP_PROBE_IRQ:
        case FP_VERIFY: case FP_LIST: case FP_CANCEL:
            return local_gui && !screen_locked;
        default: return false;
    }
}

// Recheck throughout an unlocked operation. A lock/unlock or switch back
// to the same user must invalidate even a scan that was between samples.
bool fp_unlocked_session_valid(FpAction action, uint32_t value, bool monitored, unsigned initial, unsigned current, int keybag) {
    if (keybag != 0 || initial != current) return false;
    switch (action) {
        case FP_PING: case FP_STATUS: case FP_CANCEL:
            return true;
        case FP_LOCK_SET: case FP_SUDO_SET: case FP_ADMIN_SET:
            return !value || monitored; // Keep opt-out available if observation failed.
        case FP_ENROLL: case FP_DELETE: case FP_DELETE_ALL: case FP_RENAME:
        case FP_VERIFY: case FP_LIST: case FP_INIT: case FP_PROBE_IRQ:
        case FP_SUDO_CHECK: case FP_SUDO_VERIFY: case FP_ADMIN_PROBE: case FP_ADMIN_CHECK: case FP_ADMIN_VERIFY:
            return monitored;
        default:
            return false;
    }
}

bool fp_cancel_allowed(uid_t peer, uid_t actor, bool active) {
    return active && peer == actor;
}
