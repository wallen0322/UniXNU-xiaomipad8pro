/* SPDX-License-Identifier: BSD-2-Clause-Patent */
/* What the Tools pages of PianoTools.c draw their texts with. Menu.c includes
 * it behind PianoFullMenu.inc, whose glyphs and language it uses. */
#include "PianoToolsText.h"

/* A line of the pages is 57 pixels high, the firmware font's size at scale 3.
 * The line of the glyphs is higher and starts above it. */
#define TOOLS_LINE_TOP  6

STATIC CONST CHAR16 *ToolsLine (CONST CHAR16 *Text)
{
  STATIC CHAR16  Line[256];

  if (mLang == 0)
    return Text;
  PianoToolsTr (Text, Line, ARRAY_SIZE (Line));
  return Line;
}

VOID
UniXNUToolsDrawText (
  IN EFI_GRAPHICS_OUTPUT_PROTOCOL   *Gop,
  IN UINTN                          X,
  IN UINTN                          Y,
  IN UINTN                          MaxX,
  IN CONST CHAR16                   *Text,
  IN EFI_GRAPHICS_OUTPUT_BLT_PIXEL  Fg,
  IN EFI_GRAPHICS_OUTPUT_BLT_PIXEL  Bg
  )
{
  mLay.w = Gop->Mode->Info->HorizontalResolution;
  mLay.h = Gop->Mode->Info->VerticalResolution;
  if (Y >= TOOLS_LINE_TOP)
    DrawText (Gop, X, Y - TOOLS_LINE_TOP, MaxX, ToolsLine (Text), Fg, Bg);
}

VOID
UniXNUToolsLanguage (
  VOID
  )
{
  mLang ^= 1;
}

STATIC CONST EFI_GRAPHICS_OUTPUT_BLT_PIXEL  mToolsBg = PIX (0, 0, 0); /* as in the picker */

STATIC VOID ToolsBlank (UNIXNU_UI *Ui)
{
  mLay.w = Ui->Width; /* FillRect's bounds */
  mLay.h = Ui->Height;
  FillRect (Ui->Gop, 0, 0, Ui->Width, Ui->Height, mToolsBg);
}

/* The two lines at the foot of a page: what a tool has to say, then the keys. */
STATIC VOID EFIAPI ToolsDrawStatus (
  IN CONST UNIXNU_MENU_PLUGIN_PROTOCOL *This, IN UINTN Line, IN CONST CHAR16 *Text)
{
  (VOID)This;
  if (mToolsUi == NULL || Line > 1)
    return;
  mLay.w = mToolsUi->Width;
  mLay.h = mToolsUi->Height;
  DrawBand (mToolsUi->Gop, mLay.h - (3 - Line) * (PICKER_FONT_HEIGHT + 8), ToolsLine (Text),
            mPal[Line == 0 ? C_AMBER : C_MUTED], mToolsBg);
}
