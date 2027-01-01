/* SPDX-License-Identifier: BSD-2-Clause-Patent */
#ifndef PIANO_WAIT_H
#define PIANO_WAIT_H
#include <stdint.h>

/* Match UniXNULib TICK_MS, the existing picker polling cadence and
 * CONFIRM_QUIET_NS (UsbKbDxe starts repeating after 500 ms). */
#define PIANO_MENU_POLL_US 10000u
#define PIANO_CONFIRM_QUIET_NS 600000000ULL
#define PIANO_SECOND_NS 1000000000ULL

#include "PianoTick.h"

/* ConIn and Pogo are polled, including when the console has no WaitForKey,
 * and the rows of a Tools page (touch/confirm.h).
 * Ignore repeats until a quiet interval. Noise never renews this deadline. */
static inline BOOLEAN PianoWaitKey(EFI_INPUT_KEY *key, BOOLEAN *pogo, UINTN seconds, BOOLEAN quiet)
{
    UINT64 start = GetPerformanceCounter(), last = 0;
    BOOLEAN answered = FALSE;
    piano_rows_begin();
    while (!UniXNUPogoFailed()) {
        UINT64 elapsed = GetTimeInNanoSecond(GetPerformanceCounter() - start);
        if (elapsed / PIANO_SECOND_NS >= seconds) break;
        if (piano_rows_poll(key, UniXNUToolsPollKey(key, pogo))) {
            answered = !quiet || elapsed - last >= PIANO_CONFIRM_QUIET_NS;
            if (answered) break;
            last = elapsed;
        }
        if (PianoMenuWait(UniXNUToolsDelay(PIANO_MENU_POLL_US)) != EFI_SUCCESS) break;
    }
    piano_rows_end();
    return answered;
}
#endif
