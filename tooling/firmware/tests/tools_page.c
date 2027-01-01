// SPDX-License-Identifier: BSD-2-Clause-Patent
// Drives the boot menu's Tools pages (UniXNULib's Menu.c and PianoTools.c as setup-mu.sh stages them) with keys and taps on
// a clock of its own. test-tools-page.py builds and runs it; with a directory it also writes the pages as pictures.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#undef NULL // Base.h has its own
#include "Internal.h"
#include "PianoPicker/piano_tools_logic.h"
#include "PianoPicker/touch/confirm.h"
#include "PianoPicker/touch/controller.h"
#include "PianoPicker/pogo_uefi_platform.h"
#include "PianoPicker/uefi_picker_glue.h"
#include "PianoPicker/uefi_picker_record.h"

enum { WIDTH = 3200, HEIGHT = 2136, MAX_ROWS = 16 };
enum kind { KEY, SCAN, TAP, SHOT };
struct event { unsigned ms; enum kind kind; int value; const char *shot; };

static uint32_t screen[WIDTH * HEIGHT];
static const struct event *script;
static unsigned script_len, next;
static uint64_t us;
static const char *shots;
static unsigned failures;

// What the pages did.
static unsigned rows, first_rows, stalls_at_first_rows, steps, fastboots, writes;
static struct { UINTN x, y, w, h; } rect[MAX_ROWS];
static int tapped = -1;
static INT32 written;
static uint64_t stalls;
static UINT8 flag;

// What the start menu around them does (Main.c).
static enum picker_action taps[4];
static unsigned tap_count, tap_next, starts;
UINT64 selector_record[UEFI_PICKER_RECORD_FIELDS];
static BOOLEAN failed_starts, once, update, updates[4];
static const UNIXNU_ENTRY *started[4];
static UNIXNU_CONFIG config;
static UNIXNU_UI ui;
static EFI_STATUS EFIAPI no_watchdog(UINTN t, UINT64 c, UINTN n, CHAR16 *d) { (void)t; (void)c; (void)n; (void)d; return EFI_SUCCESS; }

#define CHECK(c) ((c) ? (void)0 : (void)(printf("FAIL line %d: %s\n", __LINE__, #c), ++failures))

// ------------------------------------------------------------------ libraries
VOID *AllocatePool(UINTN n) { return malloc(n); }
VOID *AllocateZeroPool(UINTN n) { return calloc(1, n); }
VOID FreePool(VOID *p) { free(p); }
VOID *ZeroMem(VOID *p, UINTN n) { return memset(p, 0, n); }
GUID *CopyGuid(GUID *to, CONST GUID *from) { *to = *from; return to; }
UINTN StrLen(CONST CHAR16 *s) { UINTN n = 0; while (s[n]) ++n; return n; }
INTN StrCmp(CONST CHAR16 *a, CONST CHAR16 *b) { while (*a && *a == *b) ++a, ++b; return *a - *b; }
INTN AsciiStrCmp(CONST CHAR8 *a, CONST CHAR8 *b) { return strcmp(a, b); }

static UINTN print(CHAR16 *out, UINTN room, const CHAR16 *f, VA_LIST args)
{
    UINTN n = 0;
#define PUT(c) do { if (n + 1 < room) out[n++] = (c); } while (0)
    for (; *f; ++f) {
        if (*f != '%') { PUT(*f); continue; }
        char spec[16] = "%", text[32];
        unsigned k = 1;
        BOOLEAN wide = FALSE;
        for (++f; (*f >= '0' && *f <= '9') || *f == 'l'; ++f) {
            if (*f == 'l') wide = TRUE; else spec[k++] = (char)*f;
        }
        const char *a = text;
        if (*f == 's') {
            for (const CHAR16 *s = VA_ARG(args, const CHAR16 *); *s; ++s) PUT(*s);
            continue;
        } else if (*f == 'a') {
            a = VA_ARG(args, const char *);
        } else if (*f == 'r') {
            a = VA_ARG(args, EFI_STATUS) == EFI_SUCCESS ? "Success" : "Device Error";
        } else {
            strcpy(spec + k, *f == 'x' ? "llx" : "llu");
            snprintf(text, sizeof text, spec, wide ? VA_ARG(args, UINT64) : (UINT64)VA_ARG(args, UINT32));
        }
        while (*a) PUT(*a++);
    }
    out[n] = 0;
    return n;
}
UINTN EFIAPI UnicodeSPrint(CHAR16 *out, UINTN bytes, CONST CHAR16 *f, ...)
{
    VA_LIST args;
    VA_START(args, f);
    UINTN n = print(out, bytes / 2, f, args);
    VA_END(args);
    return n;
}
UINTN EFIAPI AsciiSPrint(CHAR8 *out, UINTN bytes, CONST CHAR8 *f, ...) { (void)f; if (bytes) *out = 0; return 0; }
VOID EFIAPI UniXNULog(CONST CHAR8 *f, ...) { (void)f; }

UINT64 EFIAPI GetPerformanceCounter(VOID) { return 30000000 + us; }
UINT64 EFIAPI GetTimeInNanoSecond(UINT64 ticks) { return ticks * 1000; }
int64_t PianoGhWdtHostSmc(uint64_t f, uint64_t a, uint64_t b) { (void)f; (void)a; (void)b; return 0; }
uint32_t PianoGhWdtHostRead(uintptr_t a) { (void)a; return 0; }
void PianoGhWdtHostWrite(uintptr_t a, uint32_t v) { (void)a; (void)v; }

// --------------------------------------------------------- display and inputs
static EFI_STATUS EFIAPI blt(EFI_GRAPHICS_OUTPUT_PROTOCOL *gop, EFI_GRAPHICS_OUTPUT_BLT_PIXEL *buffer,
                             EFI_GRAPHICS_OUTPUT_BLT_OPERATION op, UINTN sx, UINTN sy, UINTN x, UINTN y,
                             UINTN w, UINTN h, UINTN delta)
{
    if (x + w > WIDTH || y + h > HEIGHT || (op != EfiBltVideoFill && op != EfiBltBufferToVideo)) {
        CHECK(!"Blt outside of the panel");
        return EFI_INVALID_PARAMETER;
    }
    for (UINTN r = 0; r < h; ++r) {
        for (UINTN c = 0; c < w; ++c) {
            UINTN line = delta ? delta / 4 : w;
            memcpy(&screen[(y + r) * WIDTH + x + c], op == EfiBltVideoFill ? buffer : &buffer[(sy + r) * line + sx + c], 4);
        }
    }
    return EFI_SUCCESS;
}
static EFI_GRAPHICS_OUTPUT_MODE_INFORMATION info = {0, WIDTH, HEIGHT, PixelBlueGreenRedReserved8BitPerColor, {0}, WIDTH};
static EFI_GRAPHICS_OUTPUT_PROTOCOL_MODE mode = {1, 0, &info, sizeof info, 0, sizeof screen};
static EFI_GRAPHICS_OUTPUT_PROTOCOL gop = {NULL, NULL, blt, &mode};

static void picture(const char *name)
{
    if (!shots) return;
    char path[1024];
    snprintf(path, sizeof path, "%s/%s.bgrx", shots, name);
    FILE *f = fopen(path, "wb");
    if (!f || fwrite(screen, sizeof screen, 1, f) != 1 || fclose(f)) CHECK(!"picture not written");
}
// The pixels of a colour in the lines FROM to TO.
static unsigned pixels(unsigned from, unsigned to, uint32_t colour)
{
    unsigned n = 0;
    for (unsigned i = from * WIDTH; i < to * WIDTH; ++i) n += (screen[i] & 0xffffff) == colour;
    return n;
}
static const struct event *due(BOOLEAN tap)
{
    while (next < script_len && us >= script[next].ms * 1000ULL) {
        const struct event *e = &script[next];
        if (e->kind != SHOT) return (e->kind == TAP) == tap ? (++next, e) : NULL;
        ++next;
        picture(e->shot);
    }
    return NULL;
}
// What is on the screen when a page looks for its first key, and the cover gets its first step.
static void first_poll(void)
{
    if (first_rows || !UniXNUToolsShown()) return;
    first_rows = rows, stalls_at_first_rows = stalls;
    for (unsigned i = 0; i < WIDTH * HEIGHT; ++i) {
        if (screen[i] == 0x55555555) { CHECK(!"the picker is still there"); return; }
    }
}
static EFI_STATUS EFIAPI read_key(EFI_SIMPLE_TEXT_INPUT_PROTOCOL *in, EFI_INPUT_KEY *key)
{
    (void)in;
    first_poll();
    const struct event *e = due(FALSE);
    if (!e) return EFI_NOT_READY;
    *key = e->kind == SCAN ? (EFI_INPUT_KEY){(UINT16)e->value, 0} : (EFI_INPUT_KEY){0, (CHAR16)e->value};
    return EFI_SUCCESS;
}
static EFI_SIMPLE_TEXT_INPUT_PROTOCOL con_in = {NULL, read_key, NULL};

void piano_rows_clear(const EFI_GRAPHICS_OUTPUT_PROTOCOL *g) { (void)g; rows = 0; tapped = -1; }
void piano_rows_add(UINTN x, UINTN y, UINTN w, UINTN h)
{
    CHECK(rows < MAX_ROWS && x + w <= WIDTH && y + h <= HEIGHT && h >= 90); // 90 pixels: 7 mm
    rect[rows].x = x, rect[rows].y = y, rect[rows].w = w, rect[rows].h = h;
    for (unsigned i = 0; i < rows; ++i) CHECK(rect[i].y + rect[i].h <= y);
    ++rows;
}
int piano_rows_tapped(void) { return tapped; }
void piano_rows_begin(void)
{
    tapped = -1;
}
bool piano_rows_poll(EFI_INPUT_KEY *key, bool keyed)
{
    const struct event *e = keyed ? NULL : due(TRUE);
    tapped = e ? e->value : -1;
    if (!e) return keyed;
    CHECK((unsigned)e->value < rows);
    *key = (EFI_INPUT_KEY){0, '\r'};
    return true;
}
void piano_rows_end(void) {}
void piano_confirm_begin(const EFI_GRAPHICS_OUTPUT_PROTOCOL *g, UINTN s) { (void)g; (void)s; }
void piano_confirm_end(void) {}
bool piano_confirm_active(void) { return false; }
bool piano_confirm_wait(EFI_INPUT_KEY *k, bool c, BOOLEAN (*p)(EFI_INPUT_KEY *, BOOLEAN *), BOOLEAN (*f)(void))
{ (void)k; (void)c; (void)p; (void)f; return false; }
UINTN piano_pointer_delay(UINTN n) { return n; }
struct panel_summary piano_panel_summary;

// --------------------------------------------- the cover, 1.6 s until it works
static BOOLEAN cover;
enum pogo_uefi_prep_status pogo_uefi_session_begin(struct pogo_uefi_session *s, EFI_HANDLE v)
{
    (void)v;
    if (!cover) { s->reason = "no-cover"; return POGO_UEFI_PREP_FALLBACK; }
    s->backend.state = POGO_SM8750_PREPARING;
    return POGO_UEFI_PREP_PENDING;
}
enum pogo_uefi_prep_status pogo_uefi_session_prepare(struct pogo_uefi_session *s, EFI_HANDLE v)
{
    (void)s; (void)v;
    us += 1600000;
    return POGO_UEFI_PREP_FALLBACK;
}
enum pogo_sm8750_state pogo_sm8750_step(struct pogo_sm8750_backend *b)
{
    first_poll();
    ++steps;
    if (us >= 1600000) b->state = POGO_SM8750_READY;
    return b->state;
}
unsigned pogo_sm8750_delay(struct pogo_sm8750_backend *b, unsigned n) { (void)b; return n; }
struct pogo_uefi_kb *pogo_sm8750_keyboard(struct pogo_sm8750_backend *b) { return &b->keyboard; }
void pogo_uefi_session_settle(struct pogo_uefi_session *s) { s->reason = "ready"; }
void pogo_uefi_session_shutdown(struct pogo_uefi_session *s) { (void)s; }
bool pogo_uefi_session_stop(struct pogo_uefi_session *s) { s->backend.state = POGO_SM8750_STOPPED; return true; }
void pogo_uefi_kb_poll(struct pogo_uefi_kb *kb, uint64_t ms) { kb->attached = true; (void)ms; }
EFI_STATUS pogo_uefi_kb_read_key(struct pogo_uefi_kb *kb, struct pogo_uefi_key *k) { (void)kb; (void)k; return EFI_NOT_READY; }

// --------------------------------------------------------------- the tablet
BOOLEAN PianoInstalled(unsigned id) { (void)id; return TRUE; }
BOOLEAN PianoLegacyGuard(VOID) { return FALSE; }
BOOLEAN PianoTemporary(VOID) { return FALSE; }
EFI_STATUS PianoClearAttempts(VOID) { return EFI_SUCCESS; }
VOID PianoGuardSummary(CHAR16 *out, UINTN bytes)
{
    UnicodeSPrint(out, bytes, L"Failed starts: macOS %u   Ubuntu %u   Previous stage %a", 0u, 0u, "xnu");
}
UINTN PianoIdleSeconds(VOID) { return UniXNUToolsShown() ? IDLE_SECONDS : 15; }
UINTN PianoIdleTarget(UNIXNU_CONFIG *c) { return tap_next < tap_count || once ? 0 : c->EntryCount; }
BOOLEAN PianoMacosFailed(VOID) { return failed_starts; }
VOID PianoRequestUpdate(BOOLEAN u) { update = u; }
UINTN PianoResumeSeconds(VOID) { return 0; }
INTN PianoSpmiFindPpid(UINT16 ppid, BOOLEAN *ee0) { (void)ppid; *ee0 = TRUE; return 1; }
INTN PianoSpmiRead8(INTN apid, UINT8 offset, UINT8 *v) { (void)apid; *v = offset == PIANO_BOOTFLAG_OFFSET ? flag : 0; return 0; }
EFI_STATUS PianoBootFlagRead(UINT8 *v) { *v = flag; return EFI_SUCCESS; }
EFI_STATUS PianoBootFlagAction(INT32 r) { (void)r; return EFI_DEVICE_ERROR; }
EFI_STATUS PianoBootFlagApplyNoReset(INT32 r, UINT8 *old, UINT8 *new)
{
    ++writes;
    written = r;
    *old = flag;
    *new = flag;
    return EFI_SUCCESS;
}
EFI_STATUS PianoBootGuardClear(BOOLEAN all, UINT8 *old, UINT8 *new) { (void)all; *old = *new = 0; return EFI_SUCCESS; }
EFI_STATUS PianoBootGuardEnterAblFastboot(VOID) { ++fastboots; return EFI_DEVICE_ERROR; }
BOOLEAN PianoBootGuardUsbVbusPresent(VOID) { return TRUE; }
BOOLEAN UniXNUFileExists(EFI_HANDLE v, CONST CHAR16 *p) { (void)v; (void)p; return TRUE; }
EFI_DEVICE_PATH_PROTOCOL *UniXNUResolveImagePath(EFI_HANDLE v, CONST CHAR16 *p) { (void)v; (void)p; return NULL; }
VOID UniXNUUiDrawEntry(UNIXNU_UI *u, UNIXNU_CONFIG *c, UINTN i, BOOLEAN s) { (void)u; (void)c; (void)i; (void)s; }
VOID UniXNUUiDrawFrame(UNIXNU_UI *u, UNIXNU_CONFIG *c) { (void)u; (void)c; }
VOID UniXNUUiDrawStatus(UNIXNU_UI *u, UINTN l, CONST CHAR16 *t) { (void)u; (void)l; (void)t; }
bool uefi_picker_has_file(EFI_HANDLE v, const CHAR16 *p) { (void)v; (void)p; return true; }
int uefi_picker_record_wants_maint(const void *f, size_t n, uint8_t l, int r) { (void)f; (void)n; (void)l; (void)r; return once; }
EFI_STATUS uefi_picker_run_with_sm8750(const EFI_GRAPHICS_OUTPUT_PROTOCOL *g, enum picker_item d, unsigned a, unsigned o,
                                       uint32_t t, enum picker_action *x, struct pogo_sm8750_backend *b)
{
    (void)g; (void)d; (void)a; (void)t; (void)b;
    CHECK(o & (1u << PICKER_TOOLS));
    if (tap_next == tap_count) return EFI_ABORTED;
    *x = taps[tap_next++];
    return EFI_SUCCESS;
}
void uefi_picker_set_idle(unsigned s) { (void)s; }
enum picker_item picker_default_item(enum picker_item p, unsigned a) { (void)a; return p; }

EFI_GUID gEfiDevicePathProtocolGuid, gEfiSimpleTextInProtocolGuid, gEfiBlockIoProtocolGuid, gUniXNUMenuPluginProtocolGuid;
CONST UINT8 gCaFontGlyphs[95][UNIXNU_GLYPH_HEIGHT];
static VOID *plugins[8];
static UINTN plugin_count;
static EFI_STATUS EFIAPI install(EFI_HANDLE *h, EFI_GUID *g, EFI_INTERFACE_TYPE t, VOID *i)
{
    (void)t;
    *h = i;
    if (g == &gUniXNUMenuPluginProtocolGuid) plugins[plugin_count++] = i;
    return EFI_SUCCESS;
}
static EFI_STATUS EFIAPI uninstall(EFI_HANDLE h, EFI_GUID *g, VOID *i) {
    (void)h; (void)i;
    if (g == &gUniXNUMenuPluginProtocolGuid) --plugin_count;
    return EFI_SUCCESS;
}
static EFI_STATUS EFIAPI handles(EFI_LOCATE_SEARCH_TYPE t, EFI_GUID *g, VOID *k, UINTN *n, EFI_HANDLE **out)
{
    (void)t; (void)k;
    if (g != &gUniXNUMenuPluginProtocolGuid) return EFI_NOT_FOUND;
    *n = plugin_count;
    *out = memcpy(malloc(sizeof plugins), plugins, sizeof plugins);
    return EFI_SUCCESS;
}
static EFI_STATUS EFIAPI handle(EFI_HANDLE h, EFI_GUID *g, VOID **out) { (void)g; *out = h; return EFI_SUCCESS; }
static EFI_STATUS EFIAPI locate(EFI_GUID *g, VOID *k, VOID **out) { (void)g; (void)k; (void)out; return EFI_NOT_FOUND; }
static EFI_STATUS EFIAPI path(EFI_GUID *g, EFI_DEVICE_PATH_PROTOCOL **p, EFI_HANDLE *h) { (void)g; (void)p; (void)h; return EFI_NOT_FOUND; }
static EFI_STATUS EFIAPI memmap(UINTN *n, EFI_MEMORY_DESCRIPTOR *d, UINTN *k, UINTN *s, UINT32 *v)
{
    (void)k; (void)v;
    *s = sizeof *d;
    if (*n < sizeof *d) { *n = sizeof *d; return EFI_BUFFER_TOO_SMALL; }
    *n = sizeof *d;
    *d = (EFI_MEMORY_DESCRIPTOR){.Type = EfiConventionalMemory, .NumberOfPages = 12ull << 18};
    return EFI_SUCCESS;
}
static EFI_STATUS EFIAPI stall(UINTN n) { ++stalls; us += n; return EFI_SUCCESS; }
static EFI_TPL EFIAPI raise(EFI_TPL t) { (void)t; return 4; }
static VOID EFIAPI restore(EFI_TPL t) { (void)t; }
static EFI_BOOT_SERVICES services = {.RaiseTPL = raise, .RestoreTPL = restore, .GetMemoryMap = memmap, .Stall = stall,
    .SetWatchdogTimer = no_watchdog, .InstallProtocolInterface = install, .UninstallProtocolInterface = uninstall, .LocateHandleBuffer = handles, .HandleProtocol = handle, .LocateProtocol = locate,
    .LocateDevicePath = path};
static EFI_SYSTEM_TABLE table = {.ConIn = &con_in};
EFI_BOOT_SERVICES *gBS = &services;
EFI_SYSTEM_TABLE *gST = &table;

static UNIXNU_ENTRY entries[] = {
    {.Id = "macos", .Title = L"macOS", .Type = UniXNUEntryXnu},
    {.Id = "macos-rollback", .Title = L"macOS Rollback", .Type = UniXNUEntryXnu},
    {.Id = "maint-linux", .Title = L"Install and update", .Type = UniXNUEntryLinux},
    {.Id = "tools", .Title = L"Tools", .Type = UniXNUEntryAction, .Action = UniXNUActionTools},
};
static UNIXNU_CONFIG config = {.Entries = entries, .EntryCount = 4, .Timeout = 3, .Volume = &config};
static UNIXNU_UI ui = {.Gop = &gop, .Mode = UniXNUUiGraphics, .Width = WIDTH, .Height = HEIGHT, .Scale = 3};

static UNIXNU_ENTRY *run(const struct event *e, unsigned n)
{
    script = e, script_len = n, next = 0;
    us = stalls = 0;
    first_rows = steps = fastboots = writes = 0;
    memset(screen, 0x55, sizeof screen);
    BOOLEAN opening = FALSE;
    UNIXNU_ENTRY *entry = UniXNUMenuRunTools(NULL, &ui, &config, &opening);
    CHECK(!opening);
    return entry;
}
#define RUN(...) ({ const struct event e[] = {__VA_ARGS__}; run(e, sizeof e / sizeof *e); })
#define S(ms, name) {ms, SHOT, 0, name}

// ------------------------------------------------ the start menu around them
VOID UniXNULogInit(VOID) {}
VOID UniXNUConnectAll(VOID) {}
VOID UniXNUConfigLoad(EFI_HANDLE h, UNIXNU_CONFIG *c) { (void)h; *c = config; }
VOID UniXNUPublishSlices(UNIXNU_CONFIG *c) { (void)c; }
VOID UniXNUInjectDrivers(EFI_HANDLE h, UNIXNU_CONFIG *c, UNIXNU_INJECT_STATS *s) { (void)h; (void)c; (void)s; }
VOID UniXNUInjectAcpi(UNIXNU_CONFIG *c, UNIXNU_INJECT_STATS *s) { (void)c; (void)s; }
VOID UniXNUUiInit(UNIXNU_CONFIG *c, UNIXNU_UI *u) { (void)c; *u = ui; }
EFI_STATUS PianoMenuBegin(UNIXNU_CONFIG *c, UNIXNU_UI *u) { (void)c; (void)u; return EFI_SUCCESS; }
EFI_STATUS PianoTerminal(BOOLEAN fastboot) { CHECK(!fastboot); return EFI_ABORTED; }
// Nothing starts here: every entry comes back with an error, and the menu stays without its countdown.
EFI_STATUS PianoStart(EFI_HANDLE h, UNIXNU_CONFIG *c, UNIXNU_ENTRY *e, UINTN i)
{
    (void)h;
    CHECK(starts < 4 && !StrCmp(e->Title, c->Entries[i].Title) && !rows);
    if (starts == 4) return EFI_DEVICE_ERROR;
    started[starts] = &c->Entries[i];
    updates[starts++] = update;
    update = FALSE;
    c->Timeout = -1;
    // One line in the middle of a black screen, whatever was there before.
    if (!once) {
        CHECK(pixels(0, HEIGHT, 0xf2f4f8) > 1000 && !pixels(0, 1000, 0xf2f4f8) && !pixels(1140, HEIGHT, 0xf2f4f8));
        CHECK(pixels(0, 1000, 0) == 1000 * WIDTH && pixels(1140, HEIGHT, 0) == (HEIGHT - 1140) * WIDTH);
        picture("installer-opening");
    }
    once = FALSE;
    return EFI_DEVICE_ERROR;
}
static void menu(unsigned n, enum picker_action tap, const struct event *e, unsigned count)
{
    script = e, script_len = count, next = 0;
    us = stalls = 0;
    starts = first_rows = tap_next = 0;
    tap_count = n, taps[0] = tap;
    memset(updates, 0, sizeof updates);
    memset(screen, 0x55, sizeof screen);
    CHECK(UniXNURun(NULL, UniXNUHostFirmware) == EFI_ABORTED);
    CHECK(next == script_len);
}
#define MENU(tap, ...) ({ const struct event e[] = {__VA_ARGS__}; menu(1, tap, e, sizeof e / sizeof *e); })
// The line that says why the list is there.
static BOOLEAN said(void) { return pixels(HEIGHT - 3 * 73, HEIGHT - 2 * 73, 0xf5b971) > 500; }

int main(int argc, char **argv)
{
    shots = argc > 1 ? argv[1] : NULL;
    CHECK(PianoToolsRegister() == EFI_SUCCESS && plugin_count == 6);

    // The list is there before the first wait and the first step of the cover. Nobody there: 300 s, then back.
    cover = TRUE;
    CHECK(!RUN(S(1, "tools-1-list")));
    CHECK(first_rows == 7 && !stalls_at_first_rows && steps > 100);
    CHECK(us / 1000000 == IDLE_SECONDS);

    // Anything that is used keeps it open, each time for the whole time.
    CHECK(!RUN({290000, SCAN, SCAN_DOWN}, {580000, TAP, 3}, {870000, TAP, 0}, {1160000, KEY, 27}) && us / 1000000 == 1160);

    // Power held from the picker, then bounced: still the list. A fresh press opens what is selected.
    CHECK(!RUN({0, KEY, 13}, {100, KEY, 13}, {500, KEY, 13}, {1000, KEY, 13}, {1700, SCAN, SCAN_DOWN}, {1750, KEY, 13},
               S(1900, "tools-2-default"), {2000, KEY, 13}, {2700, KEY, 27}, {2800, KEY, 27}));
    CHECK(us / 10000 == 280);

    // Keys alone, as before: default system, HyperOS, confirm.
    CHECK(!RUN({700, KEY, '2'}, {1400, SCAN, SCAN_UP}, {1410, SCAN, SCAN_UP}, {1420, SCAN, SCAN_UP}, {1430, SCAN, SCAN_UP},
               {1440, SCAN, SCAN_UP}, {1450, KEY, 13}, {2500, SCAN, SCAN_DOWN}, {3200, KEY, 13}, {3900, KEY, 27}, {4000, KEY, 27}));
    CHECK(writes == 1 && written == PIANO_REQ_DEFAULT_ANDROID);

    // The same by touch. The question starts on Cancel and ignores a tap that comes at once.
    CHECK(!RUN({700, TAP, 1}, {1400, TAP, 1}, {1500, TAP, 1}, S(1900, "tools-3-question"), {2400, TAP, 0},
               {3000, TAP, 1}, {4000, TAP, 1}, S(4100, "tools-4-changed"), {4200, TAP, 6}, {4900, TAP, 0}));
    CHECK(writes == 1 && written == PIANO_REQ_DEFAULT_ANDROID && us / 10000 == 490);

    // Where a row acts without a question, the first tap selects and the second one starts it.
    CHECK(!RUN({700, TAP, 4}, {1400, TAP, 1}, S(1500, "tools-7-maintenance"), {2100, TAP, 2}, {2800, TAP, 2}, {3500, TAP, 0}));
    CHECK(!fastboots && us / 10000 == 350);
    CHECK(!RUN({700, TAP, 4}, {1400, TAP, 1}, {2100, TAP, 1}, {5000, KEY, 27}, {6000, KEY, 27}));
    CHECK(fastboots == 1);
    CHECK(RUN({700, TAP, 4}, {1400, TAP, 0}) == &entries[2]);

    // The USB page has no row for what is not there, and its tap goes to the row it hits.
    CHECK(!RUN({700, TAP, 5}, S(1000, "tools-8-usb"), {1400, TAP, 2}, {2100, TAP, 0}, {2800, TAP, 0}, {3500, TAP, 0}));
    CHECK(!fastboots && us / 10000 == 350);
    CHECK(!RUN({700, TAP, 5}, {1400, TAP, 2}, {2100, TAP, 2}, {5000, KEY, 27}, {6000, KEY, 27}));
    CHECK(fastboots == 1);

    // The other pages, and the same list in English.
    CHECK(!RUN({700, TAP, 2}, S(1000, "tools-5-guard"), {1400, TAP, 4}, {1600, TAP, 3}, S(2000, "tools-6-health"), {2100, TAP, 0},
               {2200, TAP, 6}, S(2500, "tools-9-shell"), {2800, TAP, 0}, {3500, KEY, 'l'}, S(3600, "tools-en-list"),
               {3700, TAP, 3}, S(4000, "tools-en-health"), {4100, KEY, 27}, {4300, KEY, 'l'}, {4400, TAP, 0}));
    CHECK(us / 10000 == 440);

    // No cover: the keys and the taps alone.
    cover = FALSE;
    CHECK(!RUN({700, TAP, 0}) && !steps && us / 10000 == 70);
    CHECK(!said());

    // The picker's button. A tap starts the installer at once, as an ordinary start; it came back: the pages, and why.
    CHECK(PianoToolsUnregister() == EFI_SUCCESS && !plugin_count);
    MENU(PICKER_TOOLS, S(100, "tools-10-not-opened"), {700, TAP, 1}, {1400, TAP, 6}, {2100, TAP, 0});
    CHECK(starts == 1 && started[0] == &entries[2] && !updates[0] && first_rows == 7 && !said());
    MENU(PICKER_TOOLS, {700, TAP, 0});
    CHECK(starts == 1 && said());
    // Out of the pages that stand there instead, it does not open by itself again. Their row still starts it.
    MENU(PICKER_TOOLS, {700, TAP, 4}, {1400, TAP, 0});
    CHECK(starts == 2 && started[1] == &entries[2] && !updates[1]);

    // No files of an installer, or failed starts of macOS: the pages, with a line, and the row in them.
    UNIXNU_ENTRY without[] = {entries[0], entries[1], entries[3]};
    config.Entries = without, config.EntryCount = 3;
    MENU(PICKER_TOOLS, S(100, "tools-11-no-installer"), {700, TAP, 0});
    CHECK(!starts && first_rows == 7 && said());
    config.Entries = entries, config.EntryCount = 4;
    failed_starts = TRUE;
    MENU(PICKER_TOOLS, S(100, "tools-12-macos-failed"), {700, TAP, 0});
    CHECK(!starts && first_rows == 7 && said());
    MENU(PICKER_TOOLS, {700, TAP, 4}, {1400, TAP, 0});
    CHECK(starts == 1 && started[0] == &entries[2] && !updates[0]);
    failed_starts = FALSE;

    // Held, or T: the pages, which have nothing to explain.
    MENU(PICKER_TOOL_PAGES, {700, TAP, 0});
    CHECK(!starts && first_rows == 7 && !said());

    // The updater's restart starts it without the picker and is the only start that is told so. It came back: the full
    // menu, and no start by itself.
    once = TRUE;
    menu(0, 0, NULL, 0);
    CHECK(starts == 1 && started[0] == &entries[2] && updates[0] && !update && !first_rows);
    printf(failures ? "%u failures\n" : "Tools: the button, its installer, and the pages with their keys, taps, questions and idle time: ok\n", failures);
    return failures != 0;
}
