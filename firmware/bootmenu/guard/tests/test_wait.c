/* SPDX-License-Identifier: BSD-2-Clause-Patent */
#include <stdint.h>
#include <assert.h>
#include <stdio.h>
typedef unsigned EFI_STATUS, BOOLEAN, UINTN;
typedef uint64_t UINT64;
typedef unsigned EFI_INPUT_KEY;
enum {FALSE, TRUE, EFI_SUCCESS = 0};
static UINT64 now;
static unsigned pings, stalls, held, press, tap = ~0u, panel, tapped;
static int UniXNUPogoFailed(void) { return 0; }
static UINT64 GetPerformanceCounter(void) { return now; }
static UINT64 GetTimeInNanoSecond(UINT64 t) { return t; }
static void PianoGhWdtPing(void) { ++pings; }
static EFI_STATUS stall(UINTN us)
{
    assert(++stalls == pings && us == 10000);
    now += (UINT64)us * 1000;
    return 0;
}
static struct services { EFI_STATUS (*Stall)(UINTN); } bs = {stall}, *gBS = &bs;
static BOOLEAN UniXNUToolsPollKey(EFI_INPUT_KEY *k, BOOLEAN *p)
{
    (void)p;
    *k = 13;
    return held || stalls == press;
}
/* The panel is ours only inside of a wait. */
static void piano_rows_begin(void) { assert(!panel++); tapped = 0; }
static void piano_rows_end(void) { assert(panel--); }
static BOOLEAN piano_rows_poll(EFI_INPUT_KEY *k, BOOLEAN keyed)
{
    assert(panel);
    if (keyed || stalls != tap) return keyed;
    tapped = 1;
    *k = 13;
    return TRUE;
}
static UINTN UniXNUToolsDelay(UINTN us) { return us; }
#include "../PianoWait.h"
int main(void)
{
    unsigned k;
    press = 99999;
    assert(!PianoWaitKey(&k, NULL, 15, 0) && pings == 1500);
    held = 1;
    assert(!PianoWaitKey(&k, NULL, 15, 1) && pings == 3000);
    held = 0;
    press = 3060;
    assert(PianoWaitKey(&k, NULL, 15, 1) && pings == 3060);
    assert(!panel && !tapped);
    /* A tap answers like a key. One within 600 ms of a question does not. */
    press = 99999;
    tap = 3070;
    assert(PianoWaitKey(&k, NULL, 15, 0) && tapped && pings == 3070 && !panel);
    tap = 3070 + 59;
    assert(!PianoWaitKey(&k, NULL, 15, 1) && pings == 4570 && !panel);
    tap = 4570 + 60;
    assert(PianoWaitKey(&k, NULL, 15, 1) && tapped && pings == 4630 && !panel);
    /* The Tools pages wait for longer (PianoIdleSeconds), and then close too. */
    tap = ~0u;
    assert(!PianoWaitKey(&k, NULL, 300, 0) && pings == 4630 + 30000 && !panel);
    puts("absent, repeating and fresh confirmation, taps: ok");
}
