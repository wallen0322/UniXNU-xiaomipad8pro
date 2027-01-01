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

static const struct event *due(BOOLEAN tap)
{
    while (next < script_len && us >= script[next].ms * 1000ULL) {
        const struct event *e = &script[next];
        if (e->kind != SHOT) return (e->kind == TAP) == tap ? (++next, e) : NULL;
        ++next;
        if (!shots) continue;
        char path[1024];
        snprintf(path, sizeof path, "%s/%s.bgrx", shots, e->shot);
        FILE *f = fopen(path, "wb");
        if (!f || fwrite(screen, sizeof screen, 1, f) != 1 || fclose(f)) CHECK(!"picture not written");
    }
    return NULL;
}
// What is on the screen when the first key is looked for, and the cover gets its first step.
static void first_poll(void)
{
    if (first_rows) return;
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
UINTN PianoIdleTarget(UNIXNU_CONFIG *c) { (void)c; return 0; }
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
int uefi_picker_record_wants_maint(const void *f, size_t n, uint8_t l, int r) { (void)f; (void)n; (void)l; (void)r; return false; }
EFI_STATUS uefi_picker_run_with_sm8750(const EFI_GRAPHICS_OUTPUT_PROTOCOL *g, enum picker_item d, unsigned a, unsigned o,
                                       uint32_t t, enum picker_action *x, struct pogo_sm8750_backend *b)
{ (void)g; (void)d; (void)a; (void)o; (void)t; (void)x; (void)b; return EFI_ABORTED; }
void uefi_picker_set_idle(unsigned s) { (void)s; }
enum picker_item picker_default_item(enum picker_item p, unsigned a) { (void)a; return p; }

EFI_GUID gEfiDevicePathProtocolGuid, gEfiSimpleTextInProtocolGuid, gEfiBlockIoProtocolGuid, gUniXNUMenuPluginProtocolGuid;
CONST UINT8 gCaFontGlyphs[95][UNIXNU_GLYPH_HEIGHT];
static VOID *plugins[8];
static UINTN plugin_count;
static EFI_STATUS EFIAPI install(EFI_HANDLE *h, EFI_GUID *g, EFI_INTERFACE_TYPE t, VOID *i)
{
    (void)g; (void)t;
    *h = plugins[plugin_count++] = i;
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
    .InstallProtocolInterface = install, .LocateHandleBuffer = handles, .HandleProtocol = handle, .LocateProtocol = locate,
    .LocateDevicePath = path};
static EFI_SYSTEM_TABLE table = {.ConIn = &con_in};
EFI_BOOT_SERVICES *gBS = &services;
EFI_SYSTEM_TABLE *gST = &table;

static UNIXNU_ENTRY entries[] = {
    {.Id = "macos", .Type = UniXNUEntryXnu}, {.Id = "macos-rollback", .Type = UniXNUEntryXnu},
    {.Id = "maint-linux", .Type = UniXNUEntryLinux},
};
static UNIXNU_CONFIG config = {.Entries = entries, .EntryCount = 3, .Volume = &config};
static UNIXNU_UI ui = {.Gop = &gop, .Mode = UniXNUUiGraphics, .Width = WIDTH, .Height = HEIGHT, .Scale = 3};

static UNIXNU_ENTRY *run(const struct event *e, unsigned n)
{
    script = e, script_len = n, next = 0;
    us = stalls = 0;
    first_rows = steps = fastboots = writes = 0;
    memset(screen, 0x55, sizeof screen);
    return UniXNUMenuRunTools(NULL, &ui, &config);
}
#define RUN(...) ({ const struct event e[] = {__VA_ARGS__}; run(e, sizeof e / sizeof *e); })
#define S(ms, name) {ms, SHOT, 0, name}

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
    printf(failures ? "%u failures\n" : "Tools pages: shown at once, held and early keys, taps, questions, idle time: ok\n", failures);
    return failures != 0;
}
