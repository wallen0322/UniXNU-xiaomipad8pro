// SPDX-License-Identifier: BSD-2-Clause-Patent
#include "piano_fp_db.h"
#include "../../../tooling/fingerprint/pam/sudo_policy.h"
#include "../../../tooling/fingerprint/admin/AdminPolicy.h"
#include "../../../tooling/native/piano-unlock/PianoFingerprint.h"
#include <cassert>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <initializer_list>
#include <unistd.h>

static constexpr uid_t owner = 501;
static constexpr uid_t other = 502;
static constexpr uid_t root = 0;

struct Scope {
    FpOrigin origin;
    FpAction toggle, check, verify;
    uint32_t enabled, verified;
};
static constexpr Scope scopes[] = {
    {FP_PEER_LOCK, FP_LOCK_SET, FP_LOCK_CHECK, FP_LOCK_VERIFY, FP_LOCK_REQUESTED, FP_LOCK_READY},
    {FP_PEER_SUDO, FP_SUDO_SET, FP_SUDO_CHECK, FP_SUDO_VERIFY, FP_SUDO_ENABLED, FP_SUDO_VERIFIED},
    {FP_PEER_ADMIN, FP_ADMIN_SET, FP_ADMIN_CHECK, FP_ADMIN_VERIFY, FP_ADMIN_ENABLED, FP_ADMIN_VERIFIED},
};

static void permissions() {
    for (const auto &scope : scopes) {
        FpRequest req{};
        req.version = FP_VERSION;
        req.action = scope.toggle;
        assert(fp_option(scope.toggle) == scope.enabled && fp_origin(scope.toggle) == FP_PEER_CLI);
        for (unsigned value : {0u, 1u, 2u}) {
            req.value = value;
            assert(fp_authorize(&req, root, owner) == (value < 2 ? FP_SUCCESS : FP_INVALID));
            assert(fp_authorize(&req, owner, owner) != FP_SUCCESS);
        }
        for (auto action : {scope.check, scope.verify}) {
            assert(fp_option(action) == scope.enabled && fp_origin(action) == scope.origin);
            req = {};
            req.version = FP_VERSION;
            req.action = action;
            req.uid = owner;
            bool admin = scope.origin == FP_PEER_ADMIN;
            req.value = admin ? 1203 : 0;  // only Authorization Services conveys the source ASID
            assert(fp_authorize(&req, root, owner) == FP_SUCCESS);
            assert(fp_authorize(&req, owner, owner) == FP_DENIED);
            assert(fp_authorize(&req, other, owner) == FP_DENIED);
            assert(fp_authorize(&req, root, other) == FP_DENIED);
            assert(fp_authorize(&req, root, 0) == FP_DENIED);
            auto bad = req;
            bad.uid = 0;
            assert(fp_authorize(&bad, root, owner) == FP_DENIED);
            bad = req;
            bad.version = 2;
            assert(fp_authorize(&bad, root, owner) == FP_INVALID);
            bad = req;
            bad.fid = 1;
            assert(fp_authorize(&bad, root, owner) == FP_INVALID);
            bad = req;
            bad.name[0] = 'A';
            assert(fp_authorize(&bad, root, owner) == FP_INVALID);
            bad = req;
            bad.value = admin ? 0 : 1;
            assert(fp_authorize(&bad, root, owner) == FP_INVALID);
            bad.value = UINT32_MAX;
            assert(fp_authorize(&bad, root, owner) == FP_INVALID);
        }
    }
    FpRequest req{};
    req.version = FP_VERSION;
    for (unsigned op : {FP_PING, FP_STATUS, FP_INIT, FP_PROBE_IRQ, FP_ENROLL, FP_VERIFY, FP_LIST,
                        FP_DELETE, FP_DELETE_ALL, FP_RENAME, FP_CANCEL, FP_ADMIN_PROBE}) {
        req.action = op;
        req.fid = (op == FP_DELETE || op == FP_RENAME);
        req.name[0] = op == FP_RENAME ? 'A' : 0;
        bool manage = op == FP_ENROLL || op == FP_DELETE || op == FP_DELETE_ALL || op == FP_RENAME || op == FP_ADMIN_PROBE;
        assert(fp_authorize(&req, other, owner) == FP_DENIED);
        assert(fp_authorize(&req, owner, owner) == (manage ? FP_DENIED : FP_SUCCESS));
        assert(fp_authorize(&req, root, owner) == FP_SUCCESS);
    }
    req = {};
    req.version = FP_VERSION;
    req.action = FP_ADMIN_PROBE;
    req.uid = owner;
    assert(fp_authorize(&req, root, owner) == FP_INVALID); // CLI probe cannot select another account
    req.uid = 0;
    req.value = 1;
    assert(fp_authorize(&req, root, owner) == FP_INVALID);
    req.value = 0;
    for (unsigned op : {FP_LOCK_EVENT, FP_SCREEN_OFF_SET}) {
        req.action = op;
        assert(fp_authorize(&req, root, owner) == FP_INVALID);
        assert(fp_authorize(&req, owner, owner) == FP_INVALID);
    }
    assert(fp_cancel_allowed(root, root, true));
    assert(!fp_cancel_allowed(owner, root, true));
    assert(!fp_cancel_allowed(owner, owner, false));
}
static void peer_policy() {
    for (auto peer : {FP_PEER_CLI, FP_PEER_LOCK, FP_PEER_SUDO, FP_PEER_ADMIN}) {
        for (bool gui : {false, true}) {
            for (bool locked : {false, true}) {
                for (const auto &scope : scopes) {
                    bool source = peer == scope.origin;
                    bool lock = scope.origin == FP_PEER_LOCK;
                    assert(fp_peer_policy_allows(scope.check, gui, peer, locked) ==
                           (source && (lock || (gui && !locked))));
                    assert(fp_peer_policy_allows(scope.verify, gui, peer, locked) ==
                           (source && (lock ? locked : gui && !locked)));
                }
                for (auto op : {FP_VERIFY, FP_ENROLL, FP_DELETE, FP_RENAME, FP_DELETE_ALL, FP_LOCK_SET,
                                FP_SUDO_SET, FP_ADMIN_SET, FP_ADMIN_PROBE}) {
                    assert(fp_peer_policy_allows(op, gui, peer, locked) == (peer == FP_PEER_CLI && gui && !locked));
                }
            }
        }
    }
}
static void session_continuity() {
    for (auto op : {FP_ENROLL, FP_DELETE, FP_DELETE_ALL, FP_RENAME, FP_VERIFY, FP_LIST, FP_INIT, FP_PROBE_IRQ,
                    FP_LOCK_SET, FP_SUDO_SET, FP_ADMIN_SET, FP_SUDO_CHECK, FP_SUDO_VERIFY,
                    FP_ADMIN_PROBE, FP_ADMIN_CHECK, FP_ADMIN_VERIFY}) {
        const uint32_t value = op == FP_LOCK_SET || op == FP_SUDO_SET || op == FP_ADMIN_SET ||
                               op == FP_ADMIN_CHECK || op == FP_ADMIN_VERIFY;
        assert(fp_unlocked_session_valid(op, value, true, 10, 10, 0));
        assert(!fp_unlocked_session_valid(op, value, false, 10, 10, 0));
        assert(!fp_unlocked_session_valid(op, value, true, 10, 10, 1));
        assert(!fp_unlocked_session_valid(op, value, true, 10, 10, -1));
        // Lock and unlock (or switch users twice) while waiting for the next IRQ.
        assert(!fp_unlocked_session_valid(op, value, true, 10, 12, 0));
    }
    for (auto op : {FP_PING, FP_STATUS, FP_CANCEL, FP_LOCK_SET, FP_SUDO_SET, FP_ADMIN_SET}) {
        assert(fp_unlocked_session_valid(op, 0, false, 10, 10, 0));
        assert(!fp_unlocked_session_valid(op, 0, true, 10, 11, 0));
        assert(!fp_unlocked_session_valid(op, 0, true, 10, 10, 1));
    }
    assert(!fp_unlocked_session_valid(FP_LOCK_VERIFY, 0, true, 10, 10, 0));
}
static void framing() {
    FpRequest req{};
    req.version = FP_VERSION;
    req.action = FP_ENROLL;
    std::strcpy(req.name, "拇指");
    assert(fp_authorize(&req, root, owner) == FP_SUCCESS);
    req.uid = owner;
    assert(fp_authorize(&req, owner, owner) == FP_INVALID);
    req.uid = 0;
    req.action = FP_DELETE;
    assert(fp_authorize(&req, owner, owner) == FP_INVALID);
    std::memset(req.name, 'a', sizeof(req.name));
    assert(!fp_name_valid(req.name));
    std::memset(req.name, 0, sizeof(req.name));
    req.name[1] = 'a';
    assert(!fp_name_valid(req.name));
    for (const char *bad : {"\xc0\x80", "\xe2\x80", "\xed\xa0\x80", "\xf4\x90\x80\x80", "\n", "\xe2\x80\xae"}) {
        std::memset(req.name, 0, sizeof(req.name));
        std::strcpy(req.name, bad);
        assert(!fp_name_valid(req.name));
    }
    req = {};
    req.action = FP_STATUS;
    assert(fp_authorize(&req, owner, owner) == FP_INVALID);
    req.version = FP_VERSION;
    req.action = 0xffffffff;
    assert(fp_authorize(&req, owner, owner) == FP_INVALID);
    req.action = FP_LOCK_EVENT;
    req.value = 2;
    assert(fp_authorize(&req, owner, owner) == FP_INVALID);
}
static void metadata() {
    FpDb db{};
    db.version = 1;
    db.owner = owner;
    db.flags = FP_LOCK_REQUESTED;
    db.count = 2;
    db.records[0] = FpRecord{owner, {0, 37}, "Index"};
    db.records[1] = FpRecord{owner, {0, 42}, "Thumb"};
    assert(fp_db_valid(&db, owner));
    assert(!fp_db_valid(&db, other));
    assert(!fp_db_find(&db, {0, 109}));
    assert(fp_db_find(&db, {0, 42}) == &db.records[1]);
    const GfFinger actual[] = {{0, 109}, {0, 42}};
    assert(fp_db_reconcile(&db, actual, 2));
    assert(db.count == 1 && db.records[0].id.fid == 42 && !db.records[1].id.fid);
    assert(!fp_db_reconcile(&db, actual, 2));
    assert(db.flags == FP_LOCK_REQUESTED);
    fp_db_remove(&db, 0);
    assert(db.count == 0 && db.flags == 0 && fp_db_valid(&db, owner));
    db.records[1].id.fid = 3;
    assert(!fp_db_valid(&db, owner));
    db = {};
    db.version = 1;
    db.owner = owner;
    db.flags = FP_LOCK_REQUESTED | FP_SCREEN_OFF_UNLOCK;
    assert(!fp_db_valid(&db, owner));
    db.flags = FP_LOCK_READY;
    assert(!fp_db_valid(&db, owner));
}
static void authentication() {
    FpDb db{};
    db.version = 1;
    db.owner = owner;
    db.count = 1;
    db.records[0] = FpRecord{owner, {0, 41}, "Private name"};
    const auto id = db.records[0].id;
    using piano_fingerprint::validReply;
    FpRequest lock{};
    lock.version = FP_VERSION;
    lock.uid = owner;
    lock.action = FP_LOCK_VERIFY;

    // Every combination, including opt-out after a verification started.
    constexpr uint32_t all = FP_LOCK_REQUESTED | FP_SUDO_ENABLED | FP_ADMIN_ENABLED;
    for (unsigned mask = 0; mask < 8; ++mask) {
        db.flags = 0;
        for (unsigned i = 0; i < 3; ++i) if (mask & (1u << i)) db.flags |= scopes[i].enabled;
        assert(fp_db_valid(&db, owner));
        for (const auto &scope : scopes) {
            const bool enabled = db.flags & scope.enabled;
            auto check = fp_auth_result(&db, owner, scope.check, {});
            auto verify = fp_auth_result(&db, owner, scope.verify, id);
            assert(check.code == (enabled ? FP_SUCCESS : FP_DENIED));
            assert(verify.code == (enabled ? FP_SUCCESS : FP_DENIED));
            assert(!fp_sudo_result(FP_SUDO_VERIFY, owner, &check));
            assert(!fp_sudo_result(FP_SUDO_CHECK, owner, &verify));
            assert(fp_sudo_result(FP_SUDO_CHECK, owner, &check) == (enabled && scope.origin == FP_PEER_SUDO));
            assert(fp_sudo_result(FP_SUDO_VERIFY, owner, &verify) == (enabled && scope.origin == FP_PEER_SUDO));
            const piano_admin::Request admin{owner, 12, 300, 42, piano_admin::Right::Preferences};
            assert(!piano_admin::accepted(admin, FP_ADMIN_VERIFY, check));
            assert(!piano_admin::accepted(admin, FP_ADMIN_CHECK, verify));
            assert(piano_admin::accepted(admin, FP_ADMIN_CHECK, check) == (enabled && scope.origin == FP_PEER_ADMIN));
            assert(piano_admin::accepted(admin, FP_ADMIN_VERIFY, verify) == (enabled && scope.origin == FP_PEER_ADMIN));
            assert(!validReply(lock, check));
            assert(validReply(lock, verify) == (enabled && scope.origin == FP_PEER_LOCK));
            if (!enabled) continue;

            // Only the requested scope is returned. Sudo and admin have
            // distinct proof flags and no raw finger IDs, names or messages.
            FpReply expected{};
            expected.version = FP_VERSION;
            expected.frame = FP_RESULT;
            expected.code = FP_SUCCESS;
            expected.value = owner;
            expected.flags = scope.enabled;
            if (scope.origin == FP_PEER_LOCK) expected.flags |= FP_LOCK_READY;
            assert(!std::memcmp(&check, &expected, sizeof(check)));
            if (scope.origin == FP_PEER_LOCK) expected.fid = id.fid;
            else expected.flags |= scope.verified;
            assert(!std::memcmp(&verify, &expected, sizeof(verify)));
            assert(fp_auth_result(&db, owner, scope.check, id).code == FP_DENIED);
            assert(fp_auth_result(&db, other, scope.verify, id).code == FP_DENIED);
            assert(fp_auth_result(&db, owner, scope.verify, {}).code == FP_NO_MATCH);
            assert(fp_auth_result(&db, owner, scope.verify, {1, id.fid}).code == FP_NO_MATCH);
            assert(fp_auth_result(&db, owner, scope.verify, {0, id.fid + 1}).code == FP_NO_MATCH);
        }
    }
    db.flags = all;
    lock.action = FP_LOCK_CHECK;
    assert(validReply(lock, fp_auth_result(&db, owner, FP_LOCK_CHECK, {})));
    for (auto op : {FP_ADMIN_PROBE, FP_VERIFY, FP_SUDO_SET, FP_ADMIN_SET, FP_LOCK_SET})
        assert(fp_auth_result(&db, owner, op, id).code == FP_DENIED);
    db.records[0].uid = other;
    for (const auto &scope : scopes)
        assert(fp_auth_result(&db, owner, scope.verify, id).code == FP_DENIED);
    db.records[0].uid = owner;
    // Old upstream opt-in and ephemeral proof bits must never persist.
    const uint32_t invalid[] = {1, 8, FP_SCREEN_OFF_UNLOCK, FP_LOCK_READY, FP_SUDO_VERIFIED, FP_ADMIN_VERIFIED};
    for (auto bit : invalid) {
        db.flags = all | bit;
        assert(!fp_db_valid(&db, owner));
        assert(fp_auth_result(&db, owner, FP_SUDO_VERIFY, id).code == FP_DENIED);
    }
    db.flags = all;
    fp_db_remove(&db, 0);
    assert(!db.flags && !db.count);
    for (const auto &scope : scopes) {
        assert(fp_auth_result(&db, owner, scope.check, {}).code == FP_DENIED);
        assert(fp_auth_result(&db, owner, scope.verify, id).code == FP_DENIED);
    }
}
static void files() {
    char temp[] = "/tmp/piano-fp-test.XXXXXX";
    assert(mkdtemp(temp));
    char path[256], link[256];
    std::snprintf(path, sizeof(path), "%s/db", temp);
    std::snprintf(link, sizeof(link), "%s/link", temp);
    FpDb db{}, copy{};
    assert(fp_db_read(path, owner, &db));
    db.count = 1;
    db.records[0] = FpRecord{owner, {0, 5}, "Index"};
    assert(fp_db_write(path, &db));
    if (geteuid() == 0) {
        assert(fp_db_read(path, owner, &copy));
        assert(!std::memcmp(&copy, &db, sizeof(db)));
    } else {
        assert(!fp_db_read(path, owner, &copy)); // Root ownership is mandatory.
    }
    assert(!symlink(path, link));
    assert(!fp_db_read(link, owner, &copy));
    assert(!unlink(link));
    assert(!unlink(path));
    assert(!rmdir(temp));
}
int main() {
    permissions();
    peer_policy();
    session_continuity();
    framing();
    metadata();
    authentication();
    files();
    std::puts("PASS test_ipc_policy");
}
