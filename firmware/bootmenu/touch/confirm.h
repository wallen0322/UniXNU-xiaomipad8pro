// SPDX-License-Identifier: BSD-2-Clause-Patent
// Origin: yzddmr6/onepluspad-2pro-macos firmware/boot-manager/PickerLogic.h
// and unixnu-boot-manager.patch. See NOTICE-full-picker-1227.md.
#pragma once
#include <Uefi.h>
#include <Protocol/GraphicsOutput.h>
#include <stdbool.h>

void piano_confirm_begin(const EFI_GRAPHICS_OUTPUT_PROTOCOL *gop, UINTN fallback_sec);
bool piano_confirm_active(void);
bool piano_confirm_wait(EFI_INPUT_KEY *key, bool choices,
                        BOOLEAN (*poll)(EFI_INPUT_KEY *, BOOLEAN *), BOOLEAN (*failed)(void));
void piano_confirm_end(void);

/* The rows of the Tools page on the screen, in the order they are drawn. A new
 * page clears them, NULL leaves none. While a PianoWaitKey runs, a tap on a row
 * answers it like Enter, and piano_rows_tapped names the row: -1 after a key. */
void piano_rows_clear(const EFI_GRAPHICS_OUTPUT_PROTOCOL *gop);
void piano_rows_add(UINTN x, UINTN y, UINTN width, UINTN height);
int piano_rows_tapped(void);
void piano_rows_begin(void);
bool piano_rows_poll(EFI_INPUT_KEY *key, bool keyed);
void piano_rows_end(void);

/* Left and right cycle choices, or cancel a yes/no prompt. */
static inline int piano_confirm_zone(int x, int width)
{
    if (width < 3 || x < 0 || x >= width)
        return -1;
    return x < width / 3 ? 0 : x < (width * 2) / 3 ? 1 : 2;
}
