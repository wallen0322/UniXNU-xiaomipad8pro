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

/* On the screen from the tap until the installer's own first picture. */
STATIC VOID ToolsOpening (UNIXNU_UI *Ui)
{
  ToolsBlank (Ui);
  DrawBand (Ui->Gop, (Ui->Height - PICKER_FONT_HEIGHT) / 2, ToolsLine (L"Opening the installer..."), mPal[C_FG], mToolsBg);
}

/* The entry that the picker's Tools button starts at once, or NULL for the
 * pages: they were asked for (a hold, T, the full menu), or Why says what keeps
 * the installer from opening. Opening is still TRUE when it came back. */
STATIC UNIXNU_ENTRY *ToolsInstaller (
  UNIXNU_UI *Ui, UNIXNU_CONFIG *Config, BOOLEAN *Opening, CONST CHAR16 **Why)
{
  BOOLEAN  Tapped = mToolsTapped;
  BOOLEAN  Back   = *Opening;

  mToolsTapped = *Opening = FALSE;
  *Why = Back ? L"The installer did not open" : NULL;
  if (Back || !Tapped)
    return NULL;
  *Why = L"macOS did not start last time; see Recovery & Bootloop Guard";
  if (PianoMacosFailed ())
    return NULL;
  for (UINTN i = 0; i < Config->EntryCount; ++i) {
    if (PianoMaintenance (&Config->Entries[i])) { /* PianoDiscover keeps it only with its files */
      ToolsOpening (Ui);
      *Opening = TRUE;
      return &Config->Entries[i];
    }
  }
  *Why = L"The installer is not on this tablet";
  return NULL;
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
