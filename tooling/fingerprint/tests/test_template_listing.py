#!/usr/bin/env python3
# SPDX-License-Identifier: BSD-2-Clause-Patent
"""Run the broker's request path against a fake trusted app, metadata file and session."""
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SOURCE = Path(__file__).resolve().parents[1]
FAKES = r'''
#include "piano_fp_client.h"
#include "piano_fp_db.h"
#include <IOKit/pwr_mgt/IOPMLib.h>
#include <SystemConfiguration/SystemConfiguration.h>
#include <membership.h>
#include <uuid/uuid.h>
#include <assert.h>
#include <stdio.h>
#include <string.h>

// The metadata file and everything that describes the live session.
static FpDb disk;
static unsigned writes;
static bool fake_read(const char *path, uid_t uid, FpDb *db) {
    (void)path;
    *db = disk;
    return fp_db_valid(db, uid);
}
static bool fake_write(const char *path, const FpDb *db) {
    (void)path;
    assert(fp_db_valid(db, db->owner));
    disk = *db;
    ++writes;
    return true;
}
static CFTypeRef fake_property(CFStringRef key) {
    return CFEqual(key, CFSTR("piano-display-power")) ? CFRetain(kCFBooleanTrue) : NULL;
}
#define fp_db_read fake_read
#define fp_db_write fake_write
#define mbr_uid_to_uuid(uid, out) (uuid_clear(out), 0)
#define SCDynamicStoreCopyConsoleUser(store, uid, gid) (*(uid) = owner, CFSTR("owner"))
#define IOServiceGetMatchingServices(port, match, out) (*(out) = 1, KERN_SUCCESS)
#define IOIteratorNext(iterator) ((io_service_t)(iterator))
#define IORegistryEntryCreateCFProperty(entry, key, allocator, options) fake_property(key)
#define IOObjectRelease(object) ((void)(object))
#define main broker_main
#include "piano_fpd.c"
#undef main

// The trusted app: its templates, and whether a listing shows them.
static GfFinger templates[GF_MAX_FINGERS];
static size_t stored;
static bool hidden, refuse_unknown, stuck, broken;
static unsigned scans, frames;
GfResult gf_list(GfEngine *e, GfFinger out[GF_MAX_FINGERS], size_t *count) {
    (void)e;
    *count = hidden || broken ? 0 : stored;
    memcpy(out, templates, *count * sizeof(*out));
    return broken ? GF_IO : GF_OK;
}
GfResult gf_delete(GfEngine *e, GfFinger id) {
    (void)e;
    if (stuck) return GF_DEVICE;
    for (size_t i = 0; !hidden && i < stored; ++i) if (templates[i].fid == id.fid) {
        templates[i] = templates[--stored];
        return GF_OK;
    }
    return refuse_unknown ? GF_DEVICE : GF_OK;
}
GfResult gf_verify(GfEngine *e, unsigned ms, uint64_t challenge, GfContinue go, GfProgress p, void *ctx, GfFinger *id) {
    (void)e; (void)ms; (void)go; (void)p; (void)ctx;
    assert(challenge);
    ++scans;
    *id = (GfFinger){GF_GROUP, 42};
    return GF_OK;
}
GfResult gf_enroll(GfEngine *e, unsigned ms, GfContinue go, GfProgress p, void *ctx, GfFinger *id) {
    (void)e; (void)ms; (void)go; (void)p; (void)ctx;
    ++scans;
    *id = templates[stored++] = (GfFinger){GF_GROUP, 77};
    return GF_OK;
}
GfResult gf_init(GfEngine *e, GfContinue go, void *ctx) { (void)e; (void)go; (void)ctx; return GF_OK; }
GfResult gf_info(GfEngine *e, PianoFpInfo *info) { (void)e; *info = (PianoFpInfo){.bootMode = 1}; return GF_OK; }
GfResult gf_screen(GfEngine *e, bool on) { (void)e; (void)on; return GF_OK; }
GfResult gf_probe_irq(GfEngine *e, uint32_t ms, PianoFpIrqStatus *irq) { (void)e; (void)ms; (void)irq; return GF_TIMEOUT; }
kern_return_t piano_fp_open(PianoFpClient *c) { (void)c; return KERN_SUCCESS; }
GfTransport piano_fp_transport(PianoFpClient *c) { (void)c; return (GfTransport){0}; }
bool fp_disconnected(int fd) { (void)fd; return false; }
bool fp_privileged_peer(int fd, const char *path) { (void)fd; (void)path; return true; }
bool fp_read_packet(int fd, void *data, size_t size, unsigned ms) { (void)fd; (void)data; (void)size; (void)ms; return false; }
bool fp_write_packet(int fd, const void *data, size_t size, unsigned ms) {
    (void)fd; (void)size; (void)ms;
    frames += ((const FpReply *)data)->frame == FP_FINGER;
    return true;
}

static int keybag;
static int fake_keybag(CFDictionaryRef options) { (void)options; return keybag; }
static const uint32_t all = FP_LOCK_REQUESTED | FP_SUDO_ENABLED | FP_ADMIN_ENABLED;
static FpReply reply;
static FpCode ask(FpAction action, uint32_t fid) {
    const bool set = action == FP_LOCK_SET || action == FP_SUDO_SET;
    FpRequest req = {.version = FP_VERSION, .action = action, .fid = fid, .value = set};
    if (action == FP_RENAME) strlcpy(req.name, "Renamed", sizeof(req.name));
    Task task = {.fd = -1, .action = action, .value = req.value, .origin = fp_origin(action), .deadline = UINT64_MAX};
    task.unlock = task.origin == FP_PEER_LOCK;
    keybag = task.unlock;
    writes = scans = frames = 0;
    reply = (FpReply){.frame = FP_RESULT};
    return perform(&task, &req, &reply);
}
static void reset(void) {
    disk = (FpDb){.version = 1, .owner = owner, .flags = all, .count = 2, .records = {
        {owner, {GF_GROUP, 37}, "Index"}, {owner, {GF_GROUP, 42}, "Thumb"}}};
    stored = 2;
    templates[0] = disk.records[0].id;
    templates[1] = disk.records[1].id;
    hidden = refuse_unknown = stuck = broken = false;
}

static void empty_listing_keeps_everything(void) {
    static const FpAction actions[] = {FP_SUDO_VERIFY, FP_ADMIN_VERIFY, FP_LOCK_VERIFY, FP_VERIFY, FP_LIST,
                                       FP_ENROLL, FP_RENAME, FP_LOCK_SET, FP_SUDO_SET};
    for (size_t i = 0; i < sizeof(actions) / sizeof(*actions); ++i) {
        reset();
        const FpDb before = disk;
        hidden = true;
        FpCode code = ask(actions[i], actions[i] == FP_RENAME ? 42 : 0);
        assert(!memcmp(&disk, &before, sizeof(disk)) && !writes);
        assert(code == FP_UNAVAILABLE && !scans && !frames);
        assert(!reply.flags && !reply.fid && !reply.value && reply.message[0]);
        // The same records serve again once the templates are back.
        hidden = false;
        assert(ask(FP_SUDO_VERIFY, 0) == FP_SUCCESS && (reply.flags & FP_SUDO_VERIFIED));
        assert(ask(FP_LIST, 0) == FP_SUCCESS && frames == 2 && !writes);
    }
}
static void explicit_deletion(void) {
    for (int refuse = 0; refuse < 2; ++refuse) {
        reset();
        hidden = true;
        refuse_unknown = refuse;
        assert(ask(FP_DELETE, 9) == FP_NOT_FOUND && disk.count == 2);
        assert(ask(FP_DELETE, 37) == FP_SUCCESS);
        assert(disk.count == 1 && disk.records[0].id.fid == 42 && disk.flags == all);
        assert(ask(FP_DELETE_ALL, 0) == FP_SUCCESS && !disk.count && !disk.flags);
        assert(ask(FP_SUDO_VERIFY, 0) == FP_DENIED);
    }
    // A refused deletion of a listed template still keeps its record.
    reset();
    stuck = true;
    assert(ask(FP_DELETE, 42) == FP_UNAVAILABLE && disk.count == 2 && !writes);
    reset();
    broken = true;
    assert(ask(FP_DELETE_ALL, 0) == FP_UNAVAILABLE && disk.count == 2 && disk.flags == all);
}
static void unchanged_paths(void) {
    reset();
    templates[0] = templates[--stored];
    assert(ask(FP_LIST, 0) == FP_SUCCESS && writes == 1 && frames == 1);
    assert(disk.count == 1 && disk.records[0].id.fid == 42 && disk.flags == all);
    reset();
    assert(ask(FP_DELETE_ALL, 0) == FP_SUCCESS && !disk.count && !stored);
    assert(ask(FP_LIST, 0) == FP_SUCCESS && !frames && !writes);  // nothing recorded, nothing listed
    assert(ask(FP_ENROLL, 0) == FP_SUCCESS && disk.count == 1 && disk.records[0].id.fid == 77 && !disk.flags);
}
int main(void) {
    owner = 501;
    keybag_state = fake_keybag;
    monitors_ready = true;
    empty_listing_keeps_everything();
    explicit_deletion();
    unchanged_paths();
    return 0;
}
'''


@unittest.skipUnless(sys.platform == 'darwin', 'macOS headers and frameworks')
class TemplateListing(unittest.TestCase):
    def test_empty_listing_never_erases_the_records(self):
        with tempfile.TemporaryDirectory() as folder:
            source, binary = Path(folder, 'listing.c'), Path(folder, 'listing')
            source.write_text(FAKES)
            built = subprocess.run(
                ['xcrun', 'clang', '-std=gnu17', '-Wall', '-Wextra', '-Werror', '-g', '-fblocks',
                 '-fsanitize=address,undefined', '-fno-sanitize-recover=all',
                 '-I', str(SOURCE), '-I', str(SOURCE.parents[1] / 'package/PianoFingerprint'), str(source),
                 str(SOURCE / 'piano_fp_db.c'), str(SOURCE / 'piano_ipc_policy.c'), '-lbsm',
                 *(word for name in ('IOKit', 'CoreFoundation', 'OpenDirectory', 'SystemConfiguration', 'Security')
                   for word in ('-framework', name)), '-o', str(binary)], capture_output=True, text=True)
            self.assertEqual(built.returncode, 0, built.stderr)
            run = subprocess.run([str(binary)], capture_output=True, text=True, timeout=30)
            self.assertEqual(run.returncode, 0, run.stderr)


if __name__ == '__main__':
    unittest.main()
