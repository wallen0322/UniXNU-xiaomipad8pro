// SPDX-License-Identifier: BSD-2-Clause-Patent
#pragma once
#include <notify.h>
#include <stdbool.h>

// The consent UI runs between two independent broker connections. A lock
// transition while the prompt is visible invalidates that choice, including
// a transient lock followed by a return to the same account.
static inline int fp_watch_consent(void) {
    int token, changed;
    if (notify_register_check("com.apple.mobile.keybagd.lock_status", &token) != NOTIFY_STATUS_OK) return -1;
    if (notify_check(token, &changed) == NOTIFY_STATUS_OK) return token;
    notify_cancel(token);
    return -1;
}
static inline bool fp_finish_consent(int token) {
    int changed = 1;
    if (token < 0) return false;
    bool ok = notify_check(token, &changed) == NOTIFY_STATUS_OK && !changed;
    notify_cancel(token);
    return ok;
}
