// SPDX-License-Identifier: BSD-2-Clause-Patent
#include "piano_gfpia.h"
#include "piano_ipc.h"
#include <array>
#include <cassert>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>

struct Round {
    uint32_t mask, operation, step, remaining, status, fid;
    uint64_t challenge = 0;
    uint8_t hat_version = 0;
    uint64_t auth_id = 0x353491342d4202c2ULL;
    uint32_t auth_type = 0;
};
struct Wait {
    unsigned count, level, flags;
    bool stale = false;
};
struct Fixture {
    GfEngine engine{};
    std::vector<unsigned> selectors, commands, events;
    std::vector<Round> rounds;
    std::vector<Wait> waits;
    uint64_t sequence = 0;
    unsigned generation = 7, count = 0, level = 0;
    unsigned round_index = 0, wait_index = 0, failed_command = 0;
    unsigned held_level = 0, timeout_count = 0;
    uint64_t clock = 0;
    bool asset_needed = true, controller = false, bad_chip = false, coating = false, wants_spoof = true, wants_palm = true;
    unsigned models = 0, short_model = 0, step = 0;
    std::vector<uint8_t> model;
    std::vector<bool> sent;
    bool cancel_on_progress = false, proceed = true, check_continued_payload = false;
    bool wait_not_ready = false;
    uint32_t fid = 42;
    std::array<uint32_t, 10> templates{};

    static uint32_t get(const uint8_t *p) {
        return uint32_t(p[0]) | (uint32_t(p[1]) << 8) | (uint32_t(p[2]) << 16) | (uint32_t(p[3]) << 24);
    }
    static uint64_t get64(const uint8_t *p) {
        return uint64_t(get(p)) | (uint64_t(get(p + 4)) << 32);
    }
    static void put(uint8_t *p, uint32_t v) {
        for (unsigned i = 0; i < 4; ++i) p[i] = uint8_t(v >> (8 * i));
    }
    static void put64(uint8_t *p, uint64_t v) {
        put(p, uint32_t(v));
        put(p + 4, uint32_t(v >> 32));
    }
    static bool read(void *ctx, const char *path, uint32_t maximum, uint8_t **data, uint32_t *bytes) {
        auto &f = *static_cast<Fixture *>(ctx);
        if (!std::strcmp(path, "firmware/gfpia.mdt")) {
            assert(maximum == PIANO_FP_IMAGE_MAX);
            *bytes = 64;
            *data = static_cast<uint8_t *>(std::calloc(1, 64));
            return *data;
        }
        const bool palm = !std::strcmp(path, "models/palm.bin");
        assert(palm || !std::strcmp(path, f.coating ? "models/cap-t.bin" : "models/cap-s.bin"));
        assert(maximum == (palm ? 298120u : 308544u));
        ++f.models;
        *bytes = maximum - f.short_model;
        *data = static_cast<uint8_t *>(std::malloc(*bytes));
        for (unsigned i = 0; i < *bytes; ++i) (*data)[i] = model_byte(palm, i);
        return true;
    }
    static uint8_t model_byte(bool palm, unsigned i) { return uint8_t(i * 7 + i / 251 + palm); }
    // The structure a model's three parts make up, as the stock library fills it.
    void model_part(const uint8_t *p, uint32_t bytes) {
        assert(bytes == 0x7d014 && get(p + 0x7d008) == model.size() / 0x7cf9c && get(p + 0x7d00c) == 0x124ff4 && get(p + 0x7d010) == 1111);
        const size_t take = std::min<size_t>(0x7cf9c, 0x124ff4 - model.size());
        model.insert(model.end(), p + 0x6c, p + 0x6c + take);
        for (size_t i = 0x6c + take; i < 0x7d008; ++i) assert(!p[i]);
        if (model.size() < 0x124ff4) return;
        const bool palm = get(&model[0x6c]);
        const unsigned size = palm ? 298120 : 308544;
        assert(get(&model[palm ? 0x124ff0 : 0x1248b8]) == (palm ? size / 4 : size));
        for (unsigned i = 0; i < size; ++i) assert(model[0x70 + i] == model_byte(palm, i));
        sent.push_back(palm);
        model.clear();
    }
    int32_t send(const PianoFpSendRequestData &req, PianoFpSendResponse &out) {
        assert(controller && req.localTimeMs == 84000);
        assert(req.payloadInAddress == req.payloadOutAddress);
        auto *p = reinterpret_cast<uint8_t *>(req.payloadOutAddress);
        if (req.command == 1000) step = 0;
        if (!engine.ready && step < 10 && req.command != 1017) assert(get(p + 0x44) == step++);
        commands.push_back(req.command);
        out = {{0, 0, 1, 3, 1, 0}, 0x40, req.payloadBytes, 0, 0, {}};
        if (req.command == failed_command) { out.commandStatus = 1234; return 0; }
        switch (req.command) {
            case 1000:
                assert(req.payloadBytes == 0x280 && p[0x278] == 4);
                p[0x70] = bad_chip ? 0x30 : 0x31;
                p[0x20d] = wants_spoof;
                p[0x212] = coating;
                p[0x1ec] = wants_palm;
                break;
            case 1001: assert(req.payloadBytes == 0x168); break;
            case 1113: model_part(p, req.payloadBytes); break;
            case 1005: assert(req.payloadBytes == 0x74); break;
            case 1014: assert(req.payloadBytes == 0x270 && !std::strcmp(reinterpret_cast<char *>(p + 0x70), "/data/vendor_de/0/fpdata")); break;
            case 1006: put(p + 0x70, 0x12345678); put(p + 0x74, 0xfedcba09); break;
            case 1007:
                assert(req.payloadBytes == 0xbc && get(p + 0x6c) == 0);
                assert(get(p + 0x77) == 0x12345678 && get(p + 0x7b) == 0xfedcba09);
                break;
            case 1010:
                assert(req.payloadBytes == 0x80 && get(p + 0x6c) == 0 && get(p + 0x78) == UINT32_MAX);
                sequence = get64(p + 0x70);
                break;
            case 1012:
                assert(req.payloadBytes == 0x78 && get(p + 0x70) == fid);
                templates[0] = fid;
                break;
            case 1013:
                assert(req.payloadBytes == 0xcc && get(p + 0x6c) == 0 && get(p + 0x70));
                for (auto &id : templates) if (id == get(p + 0x70)) id = 0;
                break;
            case 1015:
                assert(req.payloadBytes == 0xc0);
                for (unsigned i = 0; i < templates.size(); ++i) put(p + 0x98 + 4 * i, templates[i]);
                break;
            case 1016: {
                assert(req.payloadBytes == GF_IRQ_BYTES && round_index < rounds.size());
                auto round = rounds[round_index];
                assert(get(p + 0xa8) == 0x200);
                if (!round_index || (rounds[round_index - 1].step != 2 &&
                    rounds[round_index - 1].step != 4 && rounds[round_index - 1].step != 8)) {
                    assert(get(p + 0x98) == 1 && !p[0x79]);
                    for (unsigned i = 0; i < 0x45; ++i) assert(!p[0x2ac + i]);
                } else {
                    auto previous = rounds[round_index - 1].step;
                    assert(get(p + 0x98) == previous && p[0x79] == 0x5a);
                    if (previous == 8) {
                        for (unsigned n = 0; n < 0x5a20; ++n) assert(p[0x2f4 + n] == 0);
                    }
                    check_continued_payload = true;
                }
                ++round_index;
                put(p + 0x6c, round.mask);
                put(p + 0x70, round.operation);
                put(p + 0x98, round.step);
                put(p + 0x88, round.remaining);
                put(p + 0x84, round.fid);
                p[0x79] = 0x5a;
                p[0x2f4] = 0x55;
                if (round.challenge) {
                    p[0x2ac] = round.hat_version;
                    put64(p + 0x2ad, round.challenge == 1 ? sequence : round.challenge);
                    put64(p + 0x2bd, round.auth_id);
                    put(p + 0x2c5, round.auth_type);
                }
                out.commandStatus = round.status;
                break;
            }
        }
        return 0;
    }
    static int32_t call(void *ctx, uint32_t selector, const void *input, size_t in_size, void *out, size_t out_size) {
        auto &f = *static_cast<Fixture *>(ctx);
        f.selectors.push_back(selector);
        auto qtee = PianoFpQteeStatus{0, 0, 1, 3, 1, 0};
        switch (selector) {
            case PianoFpGetInfo: {
                assert(!in_size && out_size == sizeof(PianoFpInfo));
                auto &info = *static_cast<PianoFpInfo *>(out);
                info = {PIANO_FP_ABI_VERSION, 1, PianoFpPowered | PianoFpSensorReady | PianoFpQteeReady,
                        3, f.generation, f.count, f.level, 0, PIANO_FP_IMAGE_MAX,
                        PIANO_FP_PAYLOAD_MAX, 0, 0, 0, 0, 0, 0};
                if (f.controller) { info.controller = 7; info.state |= PianoFpControllerReady; }
                break;
            }
            case PianoFpConfigureStorage: {
                const auto &req = *static_cast<const PianoFpStorageConfig *>(input);
                assert(in_size == sizeof(req) && req.listenerMask == 3 && !req.reserved);
                assert(!std::strcmp(req.root, PIANO_FP_STORAGE_DEFAULT));
                [[fallthrough]];
            }
            case PianoFpQteeProbe:
            case PianoFpQteeInit: *static_cast<PianoFpQteeStatus *>(out) = qtee; break;
            case PianoFpLoadTa: {
                const auto &req = *static_cast<const PianoFpLoadRequest *>(input);
                assert(in_size == sizeof(req) && out_size == sizeof(PianoFpLoadResponse));
                if (f.asset_needed && !req.imageBytes) {
                    qtee.qteeResult = 0x17;
                    *static_cast<PianoFpLoadResponse *>(out) = {qtee, 0, 0};
                } else {
                    if (req.imageBytes) assert(req.imageBytes == 64 && req.imageAddress);
                    f.controller = true;
                    f.asset_needed = false;
                    *static_cast<PianoFpLoadResponse *>(out) = {qtee, 7, req.imageBytes != 0};
                }
                break;
            }
            case PianoFpReset: {
                const auto &req = *static_cast<const PianoFpResetRequest *>(input);
                assert(in_size == sizeof(req) && req.action == PianoFpResetPulse && !req.reserved);
                f.controller = false;
                ++f.generation;
                *static_cast<PianoFpIrqStatus *>(out) = {f.count, 0, 0, f.generation};
                break;
            }
            case PianoFpIrqRearm:
                *static_cast<PianoFpIrqStatus *>(out) = {f.count, f.held_level, PianoFpIrqArmed, f.generation};
                break;
            case PianoFpIrqWait: {
                if (f.wait_not_ready) {
                    f.wait_not_ready = false;
                    return (int32_t)0xe00002d8u; // kIOReturnNotReady (kext entered sleep)
                }
                const auto &req = *static_cast<const PianoFpIrqWaitRequest *>(input);
                assert(req.lastCount == f.count && req.timeoutMs <= PIANO_FP_IRQ_WAIT_MAX_MS);
                Wait item{f.count, f.held_level, PianoFpIrqTimedOut | PianoFpIrqArmed};
                if (f.wait_index < f.waits.size()) item = f.waits[f.wait_index++];
                if (item.flags & PianoFpIrqChanged) {
                    assert(!(item.flags & PianoFpIrqArmed)); // The driver disarms on each rising edge.
                    f.clock += 1;
                } else {
                    f.clock += req.timeoutMs;
                    ++f.timeout_count;
                }
                f.count = item.count;
                f.level = item.level;
                *static_cast<PianoFpIrqStatus *>(out) = {f.count, f.level, item.flags,
                                                        f.generation + unsigned(item.stale)};
                break;
            }
            case PianoFpSendRequest: return f.send(*static_cast<const PianoFpSendRequestData *>(input),
                                                    *static_cast<PianoFpSendResponse *>(out));
            default: assert(false);
        }
        return 0;
    }
    static bool go(void *ctx) { return static_cast<Fixture *>(ctx)->proceed; }
    static void progress(void *ctx, GfEvent event) {
        auto &f = *static_cast<Fixture *>(ctx);
        f.events.push_back(event.kind);
        if (f.cancel_on_progress && event.kind == GF_EVENT_PROGRESS) f.proceed = false;
    }
    Fixture() {
        engine.io = {this, call, read, [](void *ctx) { return static_cast<Fixture *>(ctx)->clock; },
                     [](void *) -> uint64_t { return 84000; }};
    }
    void init() { assert(gf_init(&engine, go, this) == GF_OK); }
    void edge() { waits.push_back({unsigned(waits.size()) + count + 1, 1, PianoFpIrqChanged}); }
};

static void init_and_recovery() {
    Fixture f;
    f.init();
    assert(f.engine.chip == 0x31 && f.engine.ready);
    assert((f.commands == std::vector<unsigned>{1000,1001,1113,1113,1113,1113,1113,1113,1005,1014,1017}));
    assert((std::vector<unsigned>(f.selectors.begin(), f.selectors.begin() + 7) ==
            std::vector<unsigned>{PianoFpGetInfo, PianoFpConfigureStorage, PianoFpQteeProbe, PianoFpQteeInit,
                                  PianoFpReset, PianoFpLoadTa, PianoFpLoadTa}));
    f.init();
    assert(f.models == 2 && (f.sent == std::vector<bool>{false, true}));
    f.controller = false;
    ++f.generation;
    f.init();
    assert(f.models == 4 && f.engine.generation == f.generation);
    assert(gf_screen(&f.engine, false) == GF_OK && f.commands.back() == 1018);
    Fixture wrong_chip;
    wrong_chip.bad_chip = true;
    assert(gf_init(&wrong_chip.engine, nullptr, nullptr) == GF_PROTOCOL && wrong_chip.commands.size() == 1);
    Fixture other;   // another coating, and no palm model
    other.coating = true;
    other.wants_palm = false;
    other.init();
    assert((other.commands == std::vector<unsigned>{1000,1001,1113,1113,1113,1005,1014,1017}) && other.sent == std::vector<bool>{false});
    Fixture corrupted;
    corrupted.short_model = 1;
    assert(gf_init(&corrupted.engine, nullptr, nullptr) == GF_PROTOCOL && corrupted.commands.size() == 2);
}

static void enroll_and_delete() {
    Fixture f;
    f.init();
    f.edge(); f.edge(); f.edge();
    f.rounds = {{2,0,2,0,0,0}, {0x80,0,7,25,0,f.fid},
                {0x80,0,7,25,1045,f.fid}, {0x80,0,7,0,0,f.fid}};
    GfFinger finger;
    assert(gf_enroll(&f.engine, 2000, Fixture::go, Fixture::progress, &f, &finger) == GF_OK);
    assert(finger.fid == f.fid && f.check_continued_payload);
    assert((f.events == std::vector<unsigned>{GF_EVENT_PROGRESS, GF_EVENT_RETRY, GF_EVENT_ENROLLED}));
    assert(f.commands[f.commands.size() - 2] == 1008 && f.commands.back() == 1012);
    f.templates[9] = f.fid + 1;
    GfFinger records[GF_MAX_FINGERS];
    size_t count;
    assert(gf_list(&f.engine, records, &count) == GF_OK && count == 2);
    assert(gf_delete(&f.engine, {0, 0}) == GF_PROTOCOL);
    assert(gf_delete(&f.engine, finger) == GF_OK && !f.templates[0]);
    assert(gf_delete_all(&f.engine) == GF_OK && !f.templates[9]);

    // The keybag is unlocked again by the end of POST_ENROLL. The epoch
    // changed while we waited, so the last callback must prevent SAVE.
    Fixture interrupted;
    interrupted.init();
    interrupted.edge();
    interrupted.rounds = {{0x80,0,7,0,0,interrupted.fid}};
    auto continuous = [](void *opaque) {
        auto &device = *static_cast<Fixture *>(opaque);
        unsigned epoch = device.commands.back() == 1008 ? 12 : 10;
        return fp_unlocked_session_valid(FP_ENROLL, 0, true, 10, epoch, 0);
    };
    assert(gf_enroll(&interrupted.engine, 2000, continuous, nullptr, &interrupted, &finger) == GF_CANCELLED);
    assert(interrupted.commands.back() == 1009 && !interrupted.templates[0]);
}

static void verify_and_cancel() {
    constexpr uint64_t kChallenge = 0x1c6abe0297d92d53ULL;
    Fixture f;
    f.init();
    f.edge();
    // Real-hardware macOS HAT: version==0, full 64-bit challenge, non-zero auth_id, auth_type==0, zero HMAC.
    f.rounds = {{2,2,8,0,0,0}, {0x80,2,7,0,0,f.fid,1,0,0x353491342d4202c2ULL,0}};
    GfFinger finger;
    assert(gf_verify(&f.engine, 2000, kChallenge, Fixture::go, Fixture::progress, &f, &finger) == GF_OK);
    assert((f.events == std::vector<unsigned>{GF_EVENT_DOWN, GF_EVENT_MATCH}));
    assert(finger.fid == f.fid && f.sequence == kChallenge && f.commands.back() == 1009);
    for (unsigned i = 0; i < 0x45; ++i) assert(!f.engine.irq_payload[0x2ac + i]);
    // KeyMint-populated HAT (auth_type == BE 2) is also accepted.
    Fixture km;
    km.init();
    km.edge();
    km.rounds = {{0x80,2,7,0,0,f.fid,1,0,0x353491342d4202c2ULL,0x02000000u}};
    assert(gf_verify(&km.engine, 2000, kChallenge, nullptr, nullptr, nullptr, &finger) == GF_OK);
    Fixture mismatch;
    mismatch.init();
    mismatch.edge();
    mismatch.rounds = {{0x80,2,7,0,1064,0}};
    assert(gf_verify(&mismatch.engine, 2000, 0, nullptr, nullptr, nullptr, &finger) == GF_NO_MATCH);
    // Mismatched upper 32 bits of 64-bit challenge must fail.
    Fixture replay;
    replay.init();
    replay.edge();
    replay.rounds = {{0x80,2,7,0,0,f.fid,kChallenge ^ (1ULL << 40)}};
    assert(gf_verify(&replay.engine, 2000, kChallenge, nullptr, nullptr, nullptr, &finger) == GF_PROTOCOL);
    // Non-zero HAT version, zero authenticator_id, and bogus authenticator_type must fail.
    Fixture bad_ver;
    bad_ver.init();
    bad_ver.edge();
    bad_ver.rounds = {{0x80,2,7,0,0,f.fid,1,1,0x353491342d4202c2ULL,0}};
    assert(gf_verify(&bad_ver.engine, 2000, kChallenge, nullptr, nullptr, nullptr, &finger) == GF_PROTOCOL);
    Fixture zero_auth;
    zero_auth.init();
    zero_auth.edge();
    zero_auth.rounds = {{0x80,2,7,0,0,f.fid,1,0,0,0}};
    assert(gf_verify(&zero_auth.engine, 2000, kChallenge, nullptr, nullptr, nullptr, &finger) == GF_PROTOCOL);
    Fixture bad_type;
    bad_type.init();
    bad_type.edge();
    bad_type.rounds = {{0x80,2,7,0,0,f.fid,1,0,0x353491342d4202c2ULL,0x01000000u}};
    assert(gf_verify(&bad_type.engine, 2000, kChallenge, nullptr, nullptr, nullptr, &finger) == GF_PROTOCOL);
    Fixture stop;
    stop.init();
    stop.edge();
    stop.rounds = {{0x80,0,7,25,0,f.fid}};
    stop.cancel_on_progress = true;
    assert(gf_enroll(&stop.engine, 2000, Fixture::go, Fixture::progress, &stop, &finger) == GF_CANCELLED);
    assert(stop.commands.back() == 1009 && !stop.templates[0]);
}

static void irq_bounds() {
    Fixture f;
    f.init();
    f.edge();
    f.held_level = 1;
    f.rounds.resize(4, {2,2,7,0,0,0});
    GfFinger finger;
    assert(gf_verify(&f.engine, 1500, 0, nullptr, nullptr, nullptr, &finger) == GF_TIMEOUT);
    assert(f.round_index == 4 && f.timeout_count > 1 && f.commands.back() == 1009);
    Fixture stale;
    stale.init();
    stale.waits = {{1,1,PianoFpIrqChanged,true}};
    assert(gf_verify(&stale.engine, 2000, 0, nullptr, nullptr, nullptr, &finger) == GF_STALE);
    assert(!stale.engine.ready && !stale.engine.active);
    Fixture probe;
    probe.init();
    probe.edge();
    PianoFpIrqStatus irq;
    assert(gf_probe_irq(&probe.engine, 1000, &irq) == GF_OK && (irq.flags & PianoFpIrqChanged));
    assert(probe.engine.irq.flags & PianoFpIrqArmed);

    // Sleep-wake handoff: arm AUTH before suspend without cancelling, then consume the wake edge via gf_verify_armed.
    Fixture wake;
    wake.init();
    assert(gf_arm_sleep_auth(&wake.engine, 0x1122334455667788ULL) == GF_OK);
    assert(wake.engine.active && wake.commands.back() == 1010);
    wake.edge();
    wake.rounds = {{0x80, 1, 7, 0, 0, 42, 0x1122334455667788ULL}};
    GfFinger matched{};
    assert(gf_verify_armed(&wake.engine, 2000, 0x1122334455667788ULL, nullptr, nullptr, nullptr, &matched) == GF_OK);
    assert(matched.gid == GF_GROUP && matched.fid == 42 && !wake.engine.active && wake.commands.back() == 1009);

    // Zero-cancel sleepable verify: kIOReturnNotReady during irq_wait preserves AUTH in hardware.
    Fixture sleepable;
    sleepable.init();
    sleepable.wait_not_ready = true;
    bool kept_armed = false;
    assert(gf_verify_sleepable(&sleepable.engine, 2000, 0x2233445566778899ULL,
                               nullptr, nullptr, nullptr, &matched, &kept_armed) == GF_IO);
    assert(kept_armed && sleepable.engine.ready && sleepable.engine.active && sleepable.commands.back() == 1010);
    sleepable.edge();
    sleepable.rounds = {{0x80, 1, 7, 0, 0, 42, 0x2233445566778899ULL}};
    assert(gf_verify_armed(&sleepable.engine, 2000, 0x2233445566778899ULL, nullptr, nullptr, nullptr, &matched) == GF_OK);
    assert(matched.gid == GF_GROUP && matched.fid == 42 && !sleepable.engine.active && sleepable.commands.back() == 1009);
}

int main() {
    init_and_recovery();
    enroll_and_delete();
    verify_and_cancel();
    irq_bounds();
    std::puts("PASS test_gfpia_protocol");
}
