// SPDX-License-Identifier: BSD-2-Clause-Patent
#include "piano_fp_client.h"
#include "piano_fp_db.h"
#include "../native/piano-sleepd/SleepPolicy.h"
#include <IOKit/IOKitKeys.h>
#include <IOKit/IOMessage.h>
#include <IOKit/pwr_mgt/IOPMLib.h>
#include <SystemConfiguration/SystemConfiguration.h>
#include <OpenDirectory/OpenDirectory.h>
#include <Security/Security.h>
#include <bsm/audit.h>
#include <bsm/libbsm.h>
#include <dispatch/dispatch.h>
#include <errno.h>
#include <fcntl.h>
#include <dlfcn.h>
#include <libproc.h>
#include <mach/mach_time.h>
#include <membership.h>
#include <notify.h>
#include <grp.h>
#include <poll.h>
#include <pthread.h>
#include <pwd.h>
#include <signal.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <syslog.h>
#include <time.h>
#include <unistd.h>
#include <uuid/uuid.h>

#define DB_PATH PIANO_FP_STORAGE_BASE "metadata.v1"
#define OWNER_PATH PIANO_FP_STORAGE_BASE "owner"

// Only PianoUnlock may request a lock verification. Nothing here injects
// keystrokes, handles passwords, modifies PAM or stores a reusable result.
enum { MAX_CLIENTS = 8 };
static PianoFpClient client;
static GfEngine engine;
static uid_t owner;
static uuid_t owner_uuid;
static pthread_mutex_t hardware = PTHREAD_MUTEX_INITIALIZER;
static pthread_mutex_t operation = PTHREAD_MUTEX_INITIALIZER;

static atomic_bool sleeping;
static atomic_uint power_epoch, clients;
static atomic_uint session_epoch;
static bool monitors_ready;
static unsigned wrong_fingers;
static io_connect_t power_port;
static unsigned seen_epoch;
static int (*keybag_state)(CFDictionaryRef);

typedef struct {
    int fd;
    uid_t peer;
    unsigned epoch;
    unsigned session;
    FpOrigin origin;
    FpAction action;
    uint32_t value;
    bool unlock;
    uint64_t deadline;
    atomic_bool cancelled;
} Task;
static Task *active;

static uint64_t now_ms(void) {
    return clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW) / 1000000;
}
static bool same_owner(void) {
    uuid_t current;
    return !mbr_uid_to_uuid(owner, current) && !uuid_compare(owner_uuid, current);
}
static bool dir_safe(const char *path) {
    struct stat st;
    return !lstat(path, &st) && S_ISDIR(st.st_mode) && !st.st_uid && !(st.st_mode & 0022);
}
static bool storage_tree_safe(void) {
    return dir_safe("/private/var/piano") &&
           dir_safe("/private/var/piano/fingerprint") &&
           dir_safe(PIANO_FP_STORAGE_BASE "models") &&
           dir_safe(PIANO_FP_STORAGE_BASE "firmware") && dir_safe(PIANO_FP_STORAGE_DEFAULT);
}

static bool read_owner(void) {
    int fd = open(OWNER_PATH, O_RDONLY | O_NOFOLLOW | O_CLOEXEC | O_NONBLOCK);
    if (fd < 0) return false;
    char text[80] = {0}, uuid_text[37] = {0}, extra;
    struct stat st;
    bool ok = !fstat(fd, &st) && S_ISREG(st.st_mode) && !st.st_uid &&
              st.st_nlink == 1 && (st.st_mode & 0777) == 0600 &&
              st.st_size > 0 && st.st_size < (off_t)sizeof(text) &&
              read(fd, text, (size_t)st.st_size) == st.st_size;
    close(fd);
    unsigned configured;
    if (!ok || sscanf(text, "%u %36s %c", &configured, uuid_text, &extra) != 2 ||
        configured < 500 || configured == UINT32_MAX || uuid_parse(uuid_text, owner_uuid)) return false;
    owner = configured;
    return same_owner();
}
static bool console_owner(void) {
    uid_t uid = (uid_t)-1;
    CFStringRef name = SCDynamicStoreCopyConsoleUser(NULL, &uid, NULL);
    if (!name) return false;
    CFRelease(name);
    return uid == owner;
}

static bool local_audit_session(au_asid_t asid) {
    auditinfo_addr_t aia;
    memset(&aia, 0, sizeof(aia));
    aia.ai_asid = asid;
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
    int audit_rc = auditon(A_GETSINFO_ADDR, &aia, (int)sizeof(aia));
#pragma clang diagnostic pop
    if (audit_rc == 0 && aia.ai_asid == asid && aia.ai_auid == owner &&
        !(aia.ai_flags & AU_SESSION_FLAG_IS_REMOTE) &&
        (aia.ai_flags & AU_SESSION_FLAG_HAS_GRAPHIC_ACCESS)) {
        return true;
    }
    return false;
}

static bool local_session(int fd) {
    audit_token_t tok;
    socklen_t len = sizeof(tok);
    return !getsockopt(fd, SOL_LOCAL, LOCAL_PEERTOKEN, &tok, &len) && len == sizeof(tok) &&
           audit_token_to_auid(tok) == owner && local_audit_session(audit_token_to_asid(tok));
}

static bool owner_is_admin(void) {
    struct group entry, *admin = NULL;
    char buf[8192];
    uuid_t group;
    int member = 0;
    return !getgrnam_r("admin", &entry, buf, sizeof(buf), &admin) && admin &&
           !mbr_gid_to_uuid(admin->gr_gid, group) && !mbr_check_membership(owner_uuid, group, &member) && member == 1;
}

// Do not authenticate a disabled, locked-out or substituted local record.
// sudoers and the Authorization Services admin-group check still apply.
static bool account_allowed(void) {
    struct passwd pw, *found = NULL;
    char names[4096];
    if (getpwuid_r(owner, &pw, names, sizeof(names), &found) || !found) return false;
    CFStringRef name = CFStringCreateWithCString(NULL, pw.pw_name, kCFStringEncodingUTF8);
    if (!name) return false;
    ODNodeRef node = ODNodeCreateWithNodeType(NULL, kODSessionDefault, kODNodeTypeLocalNodes, NULL);
    const void *guid[] = {kODAttributeTypeGUID};
    CFArrayRef attrs = CFArrayCreate(NULL, guid, 1, &kCFTypeArrayCallBacks);
    ODRecordRef record = node && attrs ? ODNodeCopyRecord(node, kODRecordTypeUsers, name, attrs, NULL) : NULL;
    if (attrs) CFRelease(attrs);
    CFArrayRef values = record ? ODRecordCopyValues(record, kODAttributeTypeGUID, NULL) : NULL;
    CFTypeRef value = values && CFArrayGetCount(values) == 1 ? CFArrayGetValueAtIndex(values, 0) : NULL;
    char text[37];
    uuid_t actual;
    bool allowed = value && CFGetTypeID(value) == CFStringGetTypeID() &&
        CFStringGetCString((CFStringRef)value, text, sizeof(text), kCFStringEncodingASCII) &&
        !uuid_parse(text, actual) && !uuid_compare(owner_uuid, actual) && ODRecordAuthenticationAllowed(record, NULL);
    if (values) CFRelease(values);
    if (record) CFRelease(record);
    if (node) CFRelease(node);
    CFRelease(name);
    return allowed;
}

// Notifications invalidate a request even if the previous user or the
// unlocked keybag has already returned when the next sensor IRQ arrives.
static void console_changed(SCDynamicStoreRef store, CFArrayRef keys, void *context) {
    (void)store; (void)keys; (void)context;
    atomic_fetch_add(&session_epoch, 1);
}
static bool watch_session(dispatch_queue_t queue) {
    int token;
    if (notify_register_dispatch("com.apple.mobile.keybagd.lock_status", &token, queue, ^(int unused) {
        (void)unused;
        atomic_fetch_add(&session_epoch, 1);
    }) != NOTIFY_STATUS_OK) return false;
    SCDynamicStoreRef store = SCDynamicStoreCreate(NULL, CFSTR("com.unixnu.piano.fpd"), console_changed, NULL);
    if (!store) return false;
    CFStringRef key = SCDynamicStoreKeyCreateConsoleUser(NULL);
    const void *values[] = {key};
    CFArrayRef keys = key ? CFArrayCreate(NULL, values, 1, &kCFTypeArrayCallBacks) : NULL;
    bool ok = keys && SCDynamicStoreSetNotificationKeys(store, keys, NULL) && SCDynamicStoreSetDispatchQueue(store, queue);
    if (keys) CFRelease(keys);
    if (key) CFRelease(key);
    if (!ok) CFRelease(store); // On success retain the subscription for this process's lifetime.
    return ok;
}

static bool display_lit(void) {
    io_iterator_t displays = IO_OBJECT_NULL;
    if (IOServiceGetMatchingServices(kIOMainPortDefault, IOServiceMatching("NativeGopDisplay"),
                                     &displays) != KERN_SUCCESS) return false;
    io_service_t service;
    bool lit = false;
    while ((service = IOIteratorNext(displays))) {
        CFTypeRef role = IORegistryEntryCreateCFProperty(service, CFSTR("NativeGopDisplayRole"), kCFAllocatorDefault, 0);
        char name[64] = {0};
        if (role) {
            bool decoded = CFGetTypeID(role) == CFStringGetTypeID() &&
                           CFStringGetCString((CFStringRef)role, name, sizeof(name), kCFStringEncodingUTF8);
            CFRelease(role);
            if (!decoded || piano_sleep_is_external_gop_role(name)) {
                IOObjectRelease(service);
                continue;
            }
        }
        CFTypeRef power = IORegistryEntryCreateCFProperty(service, CFSTR("piano-display-power"),
                                                        kCFAllocatorDefault, 0);
        IOObjectRelease(service);
        if (power) {
            int val = 0;
            lit = CFEqual(power, kCFBooleanTrue) || (CFGetTypeID(power) == CFNumberGetTypeID() &&
                  CFNumberGetValue((CFNumberRef)power, kCFNumberIntType, &val) && val == 1);
            CFRelease(power);
            if (lit) break;
        }
    }
    IOObjectRelease(displays);
    return lit;
}

// Same MobileKeyBag states as PianoUnlock. Locking, disabled and unknown
// cannot grant a match. Configuration probes do not authorize a scan.
static bool session_valid(bool locked) {
    return keybag_state && keybag_state(NULL) == (locked ? 1 : 0) &&
           same_owner() && console_owner() && display_lit();
}
static bool elevated(const Task *task) {
    return task->origin == FP_PEER_SUDO || task->origin == FP_PEER_ADMIN;
}

// The privileged Authorization Services mechanism can run inside a
// dedicated XPC helper. Resolve only Apple's fixed bundle, never a path
// from the request, and check both its signature and the socket peer.
static bool authorization_host(int fd) {
    CFStringRef root = CFSTR("/System/Library/Frameworks/Security.framework/Versions/A/"
                             "MachServices/authorizationhost.bundle");
    CFStringRef helper = CFSTR("/System/Library/Frameworks/Security.framework/Versions/A/"
                               "MachServices/authorizationhost.bundle/Contents/XPCServices/authorizationhosthelper.arm64.xpc");
    const CFStringRef hosts[] = {helper, root};
    SecRequirementRef apple = NULL;
    if (SecRequirementCreateWithString(CFSTR("anchor apple"), kSecCSDefaultFlags, &apple) != errSecSuccess)
        return false;
    bool ok = false;
    for (size_t i = 0; !ok && i < sizeof(hosts) / sizeof(hosts[0]); ++i) {
        CFURLRef url = CFURLCreateWithFileSystemPath(NULL, hosts[i], kCFURLPOSIXPathStyle, true);
        CFBundleRef bundle = url ? CFBundleCreate(NULL, url) : NULL;
        CFURLRef exe = bundle ? CFBundleCopyExecutableURL(bundle) : NULL;
        UInt8 path[PROC_PIDPATHINFO_MAXSIZE];
        SecStaticCodeRef code = NULL;
        ok = exe && CFURLGetFileSystemRepresentation(exe, true, path, sizeof(path)) &&
             fp_privileged_peer(fd, (const char *)path) &&
             SecStaticCodeCreateWithPath(exe, kSecCSDefaultFlags, &code) == errSecSuccess &&
             SecStaticCodeCheckValidity(code, kSecCSDefaultFlags, apple) == errSecSuccess;
        if (code) CFRelease(code);
        if (exe) CFRelease(exe);
        if (bundle) CFRelease(bundle);
        if (url) CFRelease(url);
    }
    CFRelease(apple);
    return ok;
}

static bool trusted_caller(Task *task, const FpRequest *req) {
    bool gui = false;
    switch (task->origin) {
        case FP_PEER_LOCK:
            if (!fp_privileged_peer(task->fd, "/usr/local/libexec/piano-unlockd")) return false;
            break;
        case FP_PEER_ADMIN:
            if (!monitors_ready || !owner_is_admin() || !authorization_host(task->fd)) return false;
            gui = local_audit_session((au_asid_t)req->value);
            break;
        case FP_PEER_SUDO:
            if (!monitors_ready || !fp_privileged_peer(task->fd, "/usr/bin/sudo")) return false;
            gui = local_session(task->fd);
            break;
        case FP_PEER_CLI:
            if (!task->peer && !fp_privileged_peer(task->fd, "/usr/local/bin/piano-fp-cli")) return false;
            gui = local_session(task->fd);
            break;
    }
    return fp_peer_policy_allows(task->action, gui, task->origin, keybag_state(NULL) == 1) &&
           (!elevated(task) || account_allowed()) &&
           (task->action == FP_LOCK_CHECK || session_valid(task->unlock));
}
static uint64_t new_challenge(void) {
    uint64_t challenge;
    do { arc4random_buf(&challenge, sizeof(challenge)); } while (!challenge);
    return challenge;
}

static bool emit(Task *task, FpReply reply) {
    reply.version = FP_VERSION;
    return fp_write_packet(task->fd, &reply, sizeof(reply), 750);
}

static bool keep_going(void *opaque) {
    Task *task = opaque;
    if (!task->unlock && !fp_unlocked_session_valid(task->action, task->value, monitors_ready, task->session,
                                                    atomic_load(&session_epoch), keybag_state(NULL))) return false;
    return now_ms() < task->deadline && !atomic_load(&sleeping) && task->epoch == atomic_load(&power_epoch) &&
           !atomic_load(&task->cancelled) && !fp_disconnected(task->fd);
}

static void progress(void *opaque, GfEvent event) {
    Task *task = opaque;
    if (event.kind != GF_EVENT_PROGRESS && event.kind != GF_EVENT_RETRY && event.kind != GF_EVENT_ENROLLED)
        return;
    FpReply reply = {.frame = FP_PROGRESS, .value = event.remaining};
    if (event.kind == GF_EVENT_RETRY)
        snprintf(reply.message, sizeof(reply.message), "Try a different area of your finger (Goodix %u).", event.error);
    else if (event.kind == GF_EVENT_ENROLLED)
        strlcpy(reply.message, "Saving fingerprint…", sizeof(reply.message));
    else
        snprintf(reply.message, sizeof(reply.message), "Lift your finger. %u samples remaining.", event.remaining);
    if (!emit(task, reply)) atomic_store(&task->cancelled, true);
}

static GfResult prepare_sensor(GfContinue go, void *context) {
    if (!go(context)) return GF_CANCELLED;
    unsigned epoch = atomic_load(&power_epoch);
    if (seen_epoch != epoch) {
        engine.ready = false;
        seen_epoch = epoch;
    }
    kern_return_t r = piano_fp_open(&client);
    if (r != KERN_SUCCESS) {
        engine.last_io = r;
        return GF_IO;
    }
    return gf_init(&engine, go, context);
}

static FpCode report_gf(GfResult r, FpReply *reply) {
    switch (r) {
        case GF_OK: return FP_SUCCESS;
        case GF_TIMEOUT: return FP_TIMEOUT;
        case GF_CANCELLED: return FP_CANCELLED;
        case GF_NO_MATCH: return FP_NO_MATCH;
        case GF_FULL: return FP_FULL;
        case GF_STALE:
        case GF_IO:
        case GF_PROTOCOL:
        case GF_DEVICE:
            snprintf(reply->message, sizeof(reply->message),
                     "Sensor error %u (command %u, IOKit 0x%08x, SCM %d, QTEE %d, refusal %d, Goodix %u).",
                     r, engine.last_command, (uint32_t)engine.last_io, engine.last_scm,
                     engine.last_qtee, engine.last_refusal, engine.last_goodix);
            return FP_UNAVAILABLE;
    }
    return FP_FAILED;
}
static FpCode metadata_error(FpReply *reply) {
    strlcpy(reply->message, "Could not read or commit fingerprint metadata.", sizeof(reply->message));
    return FP_FAILED;
}

static FpCode enumerate(Task *task, FpDb *db, FpReply *reply, size_t *count) {
    GfFinger ids[GF_MAX_FINGERS];
    GfResult r = gf_list(&engine, ids, count);
    if (r != GF_OK) return report_gf(r, reply);
    if (!keep_going(task) || !session_valid(task->unlock)) return FP_CANCELLED;
    if (fp_db_reconcile(db, ids, *count)) {
        if (!fp_db_write(DB_PATH, db)) return metadata_error(reply);
    }
    return FP_SUCCESS;
}

static FpCode enroll(Task *task, const FpRequest *req, FpDb *db, FpReply *reply) {
    if (db->count >= GF_MAX_FINGERS) return FP_FULL;
    if (!console_owner()) return FP_DENIED;
    if (!emit(task, (FpReply){.frame = FP_PROMPT, .message = "Touch and lift your finger repeatedly."}))
        return FP_CANCELLED;
    GfFinger id;
    GfResult r = gf_enroll(&engine, 180000, keep_going, progress, task, &id);
    if (r != GF_OK) return report_gf(r, reply);
    GfFinger stored[GF_MAX_FINGERS];
    size_t count = 0;
    r = gf_list(&engine, stored, &count);
    bool present = false;
    for (size_t i = 0; r == GF_OK && i < count; ++i)
        if (stored[i].gid == id.gid && stored[i].fid == id.fid) present = true;
    if (r != GF_OK || !present) {
        FpCode code = report_gf(r == GF_OK ? GF_PROTOCOL : r, reply);
        if (gf_delete(&engine, id) != GF_OK) syslog(LOG_WARNING, "Could not roll back unconfirmed enrollment");
        return code;
    }
    FpRecord *record = &db->records[db->count++];
    record->uid = owner;
    record->id = id;
    if (req->name[0]) memcpy(record->name, req->name, sizeof(record->name));
    else snprintf(record->name, sizeof(record->name), "Fingerprint %u", id.fid);
    bool authorized = session_valid(false) && keep_going(task);
    if (!authorized || !fp_db_write(DB_PATH, db)) {
        if (gf_delete(&engine, id) != GF_OK) syslog(LOG_WARNING, "Could not roll back unconfirmed enrollment");
        return authorized ? metadata_error(reply) : FP_CANCELLED;
    }
    reply->gid = id.gid;
    reply->fid = id.fid;
    memcpy(reply->name, record->name, sizeof(reply->name));
    return FP_SUCCESS;
}
static FpCode remove_owned(Task *task, FpDb *db, const FpRequest *req, bool listed, FpReply *reply) {
    if (!session_valid(false)) return FP_DENIED;
    for (size_t i = db->count; i > 0; --i) {
        GfFinger id = db->records[i - 1].id;
        if (req->action == FP_DELETE && id.fid != req->fid) continue;
        if (!keep_going(task)) return FP_CANCELLED;
        GfResult r = gf_delete(&engine, id);
        // With nothing listed the trusted app may refuse the unknown ID.
        // The listing below still has to confirm that it is gone.
        if (r != GF_OK && (listed || r != GF_DEVICE)) return report_gf(r, reply);
        GfFinger remaining[GF_MAX_FINGERS];
        size_t count;
        r = gf_list(&engine, remaining, &count);
        if (r != GF_OK) return report_gf(r, reply);
        for (size_t n = 0; n < count; ++n)
            if (remaining[n].gid == id.gid && remaining[n].fid == id.fid) return report_gf(GF_PROTOCOL, reply);
        fp_db_remove(db, i - 1);
        if (!fp_db_write(DB_PATH, db)) return metadata_error(reply);
        if (req->action == FP_DELETE) return FP_SUCCESS;
    }
    return req->action == FP_DELETE ? FP_NOT_FOUND : FP_SUCCESS;
}
static FpCode status(FpReply *reply) {
    PianoFpInfo info;
    kern_return_t open = piano_fp_open(&client);
    if (open != KERN_SUCCESS) {
        engine.last_io = open;
        return report_gf(GF_IO, reply);
    }
    GfResult r = gf_info(&engine, &info);
    if (r != GF_OK) return report_gf(r, reply);
    snprintf(reply->message, sizeof(reply->message),
             "ABI %u state 0x%x generation %u controller 0x%x chip 0x%02x GPIO85 level %u edges %u SCM %d QTEE %d fs %u wakes %u",
             info.abiVersion, info.state, info.generation, info.controller, engine.chip, info.irqLevel,
             info.irqCount, info.lastScm, info.lastQtee, info.lastStorageError, info.sleepWakeCount);
    return FP_SUCCESS;
}

// One synchronous capture per request, with a fresh non-zero challenge.
// GFPIA must match both the challenge and a template in the owner's DB.
static FpCode verify(Task *task, FpDb *db, FpReply *reply) {
    if (!db->count || !session_valid(task->unlock)) return FP_DENIED;
    if (task->origin == FP_PEER_CLI && !emit(task, (FpReply){.frame = FP_PROMPT, .message = "Touch the fingerprint sensor."}))
        return FP_CANCELLED;
    GfFinger matched = {0};
    GfResult r = gf_verify(&engine, task->unlock ? 6000 : elevated(task) ? 8500 : 25000, new_challenge(),
                           keep_going, NULL, task, &matched);
    if (r != GF_OK) return report_gf(r, reply);
    if (!keep_going(task) || !session_valid(task->unlock)) return FP_CANCELLED;
    if (task->origin != FP_PEER_CLI) {
        *reply = fp_auth_result(db, owner, task->action, matched);
        return (FpCode)reply->code;
    }
    FpRecord *finger = fp_db_find(db, matched);
    if (!finger || finger->uid != owner || !matched.fid) return FP_NO_MATCH;
    reply->fid = matched.fid;
    reply->gid = matched.gid;
    memcpy(reply->name, finger->name, sizeof(reply->name));
    return FP_SUCCESS;
}

static FpCode perform(Task *task, const FpRequest *req, FpReply *reply) {
    FpDb db;
    if (!fp_db_read(DB_PATH, owner, &db)) return metadata_error(reply);
    if (req->action == FP_PING) return FP_SUCCESS;
    if (req->action == FP_STATUS) return status(reply);
    const uint32_t option = fp_option(task->action);
    if (task->origin != FP_PEER_CLI || task->action == FP_ADMIN_PROBE) {
        if (!(db.flags & option) || !db.count) return FP_DENIED;
        if (elevated(task) && wrong_fingers >= 5) return FP_DENIED;
        if (task->action == FP_ADMIN_PROBE && (!monitors_ready || !owner_is_admin() || wrong_fingers >= 5)) return FP_DENIED;
        if (task->action == FP_LOCK_CHECK || task->action == FP_SUDO_CHECK ||
            task->action == FP_ADMIN_CHECK || task->action == FP_ADMIN_PROBE) {
            PianoFpInfo info;
            if (piano_fp_open(&client) != KERN_SUCCESS || gf_info(&engine, &info) != GF_OK ||
                !info.bootMode || (info.state & PianoFpTransportFaulted)) return FP_UNAVAILABLE;
            if (task->action == FP_ADMIN_PROBE) return FP_SUCCESS;
            *reply = fp_auth_result(&db, owner, task->action, (GfFinger){0});
            return (FpCode)reply->code;
        }
        if (!session_valid(task->unlock)) return FP_DENIED;
    }
    // Disabling must still work if the sensor fails or the TA is missing.
    if ((task->action == FP_LOCK_SET || task->action == FP_SUDO_SET || task->action == FP_ADMIN_SET) && !req->value) {
        db.flags &= ~option;
        reply->flags = db.flags;
        return fp_db_write(DB_PATH, &db) ? FP_SUCCESS : metadata_error(reply);
    }
    GfResult r = prepare_sensor(keep_going, task);
    if (r != GF_OK) return report_gf(r, reply);
    if (!keep_going(task) || !session_valid(task->unlock)) return FP_CANCELLED;
    if (req->action == FP_INIT) return status(reply);
    if (req->action == FP_PROBE_IRQ) {
        PianoFpIrqStatus irq;
        r = gf_probe_irq(&engine, 1000, &irq);
        if (r == GF_OK) snprintf(reply->message, sizeof(reply->message), "GPIO85 level %u count %u flags 0x%x generation %u",
                                 irq.level, irq.count, irq.flags, irq.generation);
        return report_gf(r, reply);
    }
    size_t actual;
    FpCode code = enumerate(task, &db, reply, &actual);
    if (code != FP_SUCCESS) return code;
    // Records without a single template: nothing to match or to add to until
    // a later listing shows templates. Only an explicit deletion goes on.
    if (!actual && db.count && req->action != FP_DELETE && req->action != FP_DELETE_ALL) {
        strlcpy(reply->message, "The sensor lists no fingerprints. Saved records are kept. Try again, or delete them to start over.",
                sizeof(reply->message));
        return FP_UNAVAILABLE;
    }

    reply->flags = db.flags;
    switch (req->action) {
        case FP_LOCK_SET: case FP_SUDO_SET: case FP_ADMIN_SET:
            if (!db.count || (req->action == FP_ADMIN_SET && !owner_is_admin())) return FP_DENIED;
            if (!keep_going(task)) return FP_CANCELLED;
            db.flags |= option;
            reply->flags = db.flags;
            if (!fp_db_write(DB_PATH, &db)) return metadata_error(reply);
            if (req->action != FP_LOCK_SET) wrong_fingers = 0;
            return FP_SUCCESS;
        case FP_LOCK_VERIFY: case FP_SUDO_VERIFY: case FP_ADMIN_VERIFY:
        case FP_VERIFY: return verify(task, &db, reply);
        case FP_LIST:
            for (size_t i = 0; i < db.count; ++i) {
                if (!keep_going(task)) return FP_CANCELLED;
                const FpRecord *record = &db.records[i];
                FpReply frame = {.frame = FP_FINGER, .gid = record->id.gid, .fid = record->id.fid};
                memcpy(frame.name, record->name, sizeof(frame.name));
                if (!emit(task, frame)) return FP_CANCELLED;
            }
            reply->value = (uint32_t)(actual - db.count);
            return FP_SUCCESS;

        case FP_ENROLL: return enroll(task, req, &db, reply);
        case FP_DELETE:
        case FP_DELETE_ALL: {
            FpCode result = remove_owned(task, &db, req, actual != 0, reply);
            reply->flags = db.flags;
            return result;
        }
        case FP_RENAME: {
            if (!keep_going(task) || !session_valid(false)) return FP_CANCELLED;
            FpRecord *record = fp_db_find(&db, (GfFinger){GF_GROUP, req->fid});
            if (!record) return FP_NOT_FOUND;
            memcpy(record->name, req->name, sizeof(record->name));
            return fp_db_write(DB_PATH, &db) ? FP_SUCCESS : metadata_error(reply);
        }
        default: return FP_INVALID;
    }
}

static FpCode request(Task *task, const FpRequest *req, FpReply *reply) {
    // Cancellation does not need the sensor lock. It cannot consume a
    // biometric result or interfere with a lock-screen transaction.
    if (req->action == FP_CANCEL) {
        pthread_mutex_lock(&operation);
        bool ok = active && active->origin == FP_PEER_CLI &&
                  fp_cancel_allowed(task->peer, active->peer, true) &&
                  fp_authorize(req, task->peer, owner) == FP_SUCCESS &&
                  local_session(task->fd) && session_valid(false);
        if (ok) atomic_store(&active->cancelled, true);
        pthread_mutex_unlock(&operation);
        return ok ? FP_SUCCESS : FP_DENIED;
    }
    // The lock screen can take a PIN while the old sensor request is
    // being cancelled. Allow one short IRQ interval for it to retire.
    int busy = pthread_mutex_trylock(&hardware);
    if (busy && req->action == FP_LOCK_CHECK && task->peer == 0 &&
        fp_privileged_peer(task->fd, "/usr/local/libexec/piano-unlockd")) {
        for (unsigned i = 0; busy && i < 14; ++i) {
            usleep(20000);
            busy = pthread_mutex_trylock(&hardware);
        }
    }
    if (busy) return FP_BUSY;
    FpCode result = FP_DENIED;
    if (!storage_tree_safe() || !read_owner() || !console_owner() ||
        fp_authorize(req, task->peer, owner) != FP_SUCCESS) goto done;
    task->action = (FpAction)req->action;
    task->value = req->value;
    task->origin = fp_origin(task->action);
    task->unlock = task->origin == FP_PEER_LOCK;
    if (!trusted_caller(task, req)) goto done;
    task->deadline = now_ms() + (task->unlock ? 7200 : elevated(task) ? 10500 : req->action == FP_ENROLL ? 200000 : 38000);
    if (!keep_going(task)) goto done;
    pthread_mutex_lock(&operation);
    active = task;
    pthread_mutex_unlock(&operation);
    result = perform(task, req, reply);
    pthread_mutex_lock(&operation);
    active = NULL;
    pthread_mutex_unlock(&operation);
    if (task->origin != FP_PEER_CLI) {
        if (elevated(task) && result == FP_NO_MATCH) ++wrong_fingers;
        if (!trusted_caller(task, req) || !same_owner() || !console_owner() || !keep_going(task)) result = FP_CANCELLED;
        if (elevated(task) && result == FP_SUCCESS &&
            (task->action == FP_SUDO_VERIFY || task->action == FP_ADMIN_VERIFY)) wrong_fingers = 0;
        // Exactly one reply. Never export a token, template, match cache or
        // diagnostic detail to the lock-screen client.
        if (result != FP_SUCCESS) *reply = (FpReply){.frame = FP_RESULT};
    }
done:
    pthread_mutex_unlock(&hardware);
    return result;
}

static void *serve(void *descriptor) {
    int fd = (int)(intptr_t)descriptor;
    Task task = {.fd = fd, .epoch = atomic_load(&power_epoch), .session = atomic_load(&session_epoch)};
    gid_t gid;
    FpRequest req;
    if (!getpeereid(fd, &task.peer, &gid) && fp_read_packet(fd, &req, sizeof(req), 1200)) {
        FpReply reply = {.frame = FP_RESULT};
        reply.code = request(&task, &req, &reply);
        (void)emit(&task, reply);
    }
    close(fd);
    atomic_fetch_sub(&clients, 1);
    return NULL;
}

static void power_changed(void *ref, io_service_t service, natural_t type, void *arg) {
    (void)ref;
    (void)service;
    switch (type) {
        case kIOMessageSystemWillSleep:
            atomic_store(&sleeping, true);
            atomic_fetch_add(&power_epoch, 1);
            if (!pthread_mutex_trylock(&hardware)) {
                if (engine.ready) (void)gf_screen(&engine, false);
                engine.ready = false;
                pthread_mutex_unlock(&hardware);
            }
            IOAllowPowerChange(power_port, (long)arg);
            break;
        case kIOMessageCanSystemSleep:
            IOAllowPowerChange(power_port, (long)arg);
            break;
        case kIOMessageSystemHasPoweredOn:
        case kIOMessageSystemWillNotSleep:
            atomic_fetch_add(&power_epoch, 1);
            atomic_store(&sleeping, false);
            break;
    }
}

static int listen_local(void) {
    struct sockaddr_un addr = {0};
    addr.sun_len = sizeof(addr);
    addr.sun_family = AF_UNIX;
    memcpy(addr.sun_path, FP_SOCKET, sizeof(FP_SOCKET));
    struct stat st;
    if (!lstat(addr.sun_path, &st)) {
        if (!S_ISSOCK(st.st_mode) || st.st_uid || unlink(addr.sun_path)) return -1;
    } else if (errno != ENOENT) return -1;
    int fd = socket(AF_UNIX, SOCK_STREAM, 0);
    if (fd < 0) return -1;
    if (fcntl(fd, F_SETFD, FD_CLOEXEC) || bind(fd, (struct sockaddr *)&addr, sizeof(addr)) ||
        chmod(addr.sun_path, 0666) || listen(fd, MAX_CLIENTS)) {
        close(fd);
        return -1;
    }
    return fd;
}

int main(void) {
    if (geteuid()) return 1;
    // Boot-gated kext publishes this service only with piano-fingerprint=1.
    // No resident process or socket on an ordinary boot.
    // launchd can run before registerService(). Bound the wait on boots
    // without the driver and do not keep a disabled service resident.
    io_service_t service = IO_OBJECT_NULL;
    for (unsigned attempt = 0; attempt <= 10; ++attempt) {
        if (attempt) usleep(200000);
        service = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching(PIANO_FP_SERVICE));
        if (service) break;
    }
    if (!service) return 0;
    IOObjectRelease(service);
    umask(0077);
    void *bag = dlopen("/System/Library/PrivateFrameworks/MobileKeyBag.framework/MobileKeyBag", RTLD_LAZY | RTLD_LOCAL);
    if (!bag || !(keybag_state = (int (*)(CFDictionaryRef))dlsym(bag, "MKBGetDeviceLockState"))) return 1;
    engine.io = piano_fp_transport(&client);
    IONotificationPortRef notify = NULL;
    io_object_t registration = IO_OBJECT_NULL;
    power_port = IORegisterForSystemPower(NULL, &notify, power_changed, &registration);
    if (!power_port || !notify) return 1;
    dispatch_queue_t queue = dispatch_queue_create("com.unixnu.piano-fpd.power", DISPATCH_QUEUE_SERIAL);
    IONotificationPortSetDispatchQueue(notify, queue);
    monitors_ready = watch_session(queue);
    if (!monitors_ready) syslog(LOG_WARNING, "Session observation unavailable. Fingerprint management and privileged checks disabled.");
    int listener = listen_local();
    if (listener < 0) return 1;
    for (;;) {
        int fd = accept(listener, NULL, NULL);
        if (fd < 0) {
            if (errno == EINTR || errno == ECONNABORTED) continue;
            return 1;
        }
        int on = 1;
        if (atomic_load(&clients) >= MAX_CLIENTS || fcntl(fd, F_SETFD, FD_CLOEXEC) ||
            setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &on, sizeof(on))) {
            close(fd);
            continue;
        }
        pthread_t thread;
        atomic_fetch_add(&clients, 1);
        if (!pthread_create(&thread, NULL, serve, (void *)(intptr_t)fd)) pthread_detach(thread);
        else { close(fd); atomic_fetch_sub(&clients, 1); }
    }
}
