// SPDX-License-Identifier: BSD-2-Clause-Patent
#include "PianoFingerprintQtee.h"

#include <IOKit/IOLib.h>
#include <kern/clock.h>
#include <sys/errno.h>
#include <sys/systm.h>

#define PIANO_SCM_LOCK_KERNEL 1
#include <PianoScmLock.h>
#include <PianoScmBridge.h>

namespace pianofp {
namespace {

constexpr uint32_t kFingerprintTag = 0x46505254u;  // "FPRT"
PIANO_SCM_KERNEL_LOCK(gScmLock, kFingerprintTag, "PianoFingerprint");

uint64_t nowUs(void *) {
    uint64_t ns;
    absolutetime_to_nanoseconds(mach_absolute_time(), &ns);
    return ns / 1000;
}
uint64_t nowMs() { return nowUs(nullptr) / 1000; }
void sleepUs(void *, uint32_t us) {
    if (us >= 1000) IOSleep(us / 1000);
    else IODelay(us);
}
void scmLock(void *) { piano_scm_kernel_take(&gScmLock); }
void scmUnlock(void *) { piano_scm_kernel_give(&gScmLock); }
void scmAlive(void *) { piano_scm_lock_beat(&gScmLock.lock); }

const Sm8750ScmOps kScmOps = {nullptr, Sm8750ScmSmcInstruction, nowUs, sleepUs, scmLock, scmUnlock,
                              nullptr, nullptr, nullptr, scmAlive};

bool uncertain(Sm8750ScmStatus status) {
    return status == Sm8750ScmTimeout || status == Sm8750ScmWaitqError || status == Sm8750ScmIoError;
}

void sync(const void *data, uint32_t size) {
    uint64_t ctr;
    asm volatile("mrs %0, ctr_el0" : "=r"(ctr));
    const uintptr_t stride = uintptr_t(4) << ((ctr >> 16) & 15);
    const uintptr_t start = reinterpret_cast<uintptr_t>(data);
    for (uintptr_t p = start & ~(stride - 1); p < start + size; p += stride)
        asm volatile("dc civac, %0" :: "r"(p) : "memory");
    asm volatile("dsb sy" ::: "memory");
}

bool secureObject(uint32_t id) { return id > wire::kRoot && !(id & wire::kPrimordial); }

} // namespace

// Use the board's shared SCM implementation, including its interrupted and
// WAITQ handling. Do not hold its lock across VFS callbacks or sleeps.
wire::SmcResult Qtee::smc(const wire::SmcArgs &request) {
    if (faulted_) return {-EIO, 0, 0};
    const uint64_t args[] = {request.a, request.b, request.c, request.d};
    Sm8750SmcResult r = {};
    const auto status = request.fn & 0x80000000u
        ? Sm8750ScmFastCall(&scm_, uint32_t(request.fn), uint32_t(request.info), args, &r)
        : Sm8750ScmCall(&scm_, uint32_t(request.fn), uint32_t(request.info), args, &r);
    if (uncertain(status)) {
        faulted_ = true;
        return {status == Sm8750ScmTimeout ? -ETIMEDOUT : -EIO, 0, 0};
    }
    if (status != Sm8750ScmOk && !r.x0) return {-EIO, 0, 0};
    return {int32_t(r.x0), r.x1, r.x2};
}

IOReturn Qtee::configure(const PianoFpStorageConfig &config) {
    constexpr uint32_t required = PianoFpListenerFs | PianoFpListenerGpfs;
    char root[PIANO_FP_PATH_BYTES];
    if (config.reserved || (config.listenerMask & required) != required ||
        (config.listenerMask & ~(required | PianoFpListenerTime)) ||
        !listener::storageRoot(config.root, root)) return kIOReturnBadArgument;
    if (config.listenerMask == requestedListeners_ && !strcmp(root, storageRoot_)) return kIOReturnSuccess;
    if (registration_ || faulted_) return kIOReturnBusy;
    storage_.clear();
    memcpy(storageRoot_, root, sizeof(root));
    requestedListeners_ = config.listenerMask;
    return kIOReturnSuccess;
}

bool Qtee::ready() const {
    return !faulted_ && loader_ && registeredListeners_ == requestedListeners_;
}

PianoFpQteeStatus Qtee::status() const {
    return {lastScm_, lastResult_, available_, registeredListeners_, ready(), callbacks_};
}

void Qtee::probe() {
    lastScm_ = lastResult_ = 0;
    if (faulted_) {
        lastResult_ = -EIO;
        return;
    }
    if (available_) return;
    wire::SmcResult result;
    {
        constexpr uint32_t fn = wire::kInvokeFn & 0x3fffffffu;
        result = smc({0x42000601, 1, fn, 0, 0, 0});
        if (result.status < 0 && result.status != -12) result = smc({0xc2000601, 1, fn, 0, 0, 0});
    }
    lastScm_ = int32_t(result.status);
    available_ = !result.status && result.type != 0;
    if (!available_) lastResult_ = -ENOTSUP;
}

bool Qtee::reserve(Buffer &buffer, uint32_t bytes, Usage usage) {
    if (buffer.busy || !bytes || bytes > PIANO_FP_IMAGE_MAX) return false;
    const uint32_t size = wire::sharedBytes(bytes);
    if (buffer.memory && buffer.size >= size) return true;
    release(buffer);
    // PIANOMEM-CONTIG: each QTEE mapping is a single physical segment, with a 32-bit PA for Goodix payloads.
    auto *m = IOBufferMemoryDescriptor::inTaskWithPhysicalMask(
        kernel_task, IOOptionBits(kIODirectionInOut) | IOOptionBits(kIOMemoryPhysicallyContiguous),
        size, physicalMask(usage));
    if (!m) return false;
    if (m->prepare() != kIOReturnSuccess) {
        m->release();
        return false;
    }
    IOByteCount length = 0;
    const uint64_t pa = m->getPhysicalSegment(0, &length, kIOMemoryMapperNone);
    auto *va = static_cast<uint8_t *>(m->getBytesNoCopy());
    if (!va || !ownedSegment(usage, pa, length, size, pianoram::managedPageNumber)) {
        m->complete();
        m->release();
        return false;
    }
    buffer = {m, va, pa, size, false};
    return true;
}

void Qtee::release(Buffer &buffer) {
    if (!buffer.memory || buffer.busy) return;
    buffer.memory->complete();
    buffer.memory->release();
    buffer = {};
}

bool Qtee::prepareBuffers() {
    Sm8750ScmInit(&scm_, &kScmOps);
    Sm8750ScmSetLimit(&scm_, 5000000u, nullptr);
    // Obtain both low-address slots from the VM before fragmentation.
    // A second slot can still be in use when the first is needed again.
    for (auto &slot : payload_) {
        if (!reserve(slot, kPayloadBytes, Usage::Payload)) {
            IOLog("PianoFingerprint: no contiguous low-address VM buffer, leaving sensor off\n");
            releaseBuffers();
            return false;
        }
    }
    // A preloaded app needs no staging. Otherwise retry with the actual
    // image size if this early request fails, never borrow another arena.
    (void)reserve(taImage_, kTaBytes, Usage::TaImage);
    (void)reserve(invoke_, wire::kInvokeBytes, Usage::Shared);
    (void)reserve(gpfs_, wire::kGpfsBytes, Usage::Shared);
    return true;
}

bool Qtee::allocate(Region &region, uint32_t bytes, Usage usage) {
    if (faulted_ || !bytes || bytes > PIANO_FP_IMAGE_MAX) return false;
    const uint32_t size = wire::sharedBytes(bytes);
    if (region.inUse()) return region.bridged && !region.pinned && region.size == size;

    Buffer *buffer = nullptr;
    if (usage == Usage::Payload) {
        if (size > kPayloadBytes) return false;
        for (auto &slot : payload_) if (!slot.busy) { buffer = &slot; break; }
    } else if (usage == Usage::TaImage) buffer = &taImage_;
    else if (size == wire::kInvokeBytes) buffer = &invoke_;
    else if (size == wire::sharedBytes(wire::kGpfsBytes)) buffer = &gpfs_;
    else for (auto &slot : shared_) if (!slot.busy) { buffer = &slot; break; }

    if (!buffer || !reserve(*buffer, size, usage)) {
        lastResult_ = -ENOMEM;
        return false;
    }
    memset(buffer->va, 0, size);
    sync(buffer->va, size);
    buffer->busy = true;
    region = {buffer, buffer->va, buffer->pa, 0, size, 0, 0, 0, 0, false, false, false};
    Sm8750SmcResult r = {};
    const int failed = piano_scm_bridge_create(&scm_, region.pa, size, &region.bridge, &r);
    lastScm_ = int32_t(r.x0);
    lastResult_ = lastScm_ ? 0 : int32_t(r.x1);
    if (!failed && region.bridge) {
        region.bridged = true;
        return true;
    }
    if (uncertain(Sm8750ScmStatus(r.status)) || !failed) {
        // A missing handle or a lost completion cannot establish that the
        // secure side has stopped using these pages. Never recycle them.
        region.pinned = faulted_ = true;
        lastResult_ = -EIO;
    } else destroy(region);
    return false;
}

void Qtee::destroy(Region &region) {
    if (!region.inUse() || region.pinned || region.mapRefs || region.objectRefs || faulted_) return;
    if (region.bridged && piano_scm_bridge_end(&scm_, region.bridge)) {
        region.pinned = faulted_ = true;
        lastResult_ = -EIO;
        IOLog("PianoFingerprint: shared buffer release not confirmed, retaining pages\n");
        return;
    }
    wire::wipe(region.va, region.size);
    sync(region.va, region.size);
    region.buffer->busy = false;
    region = {};
}

Qtee::Region *Qtee::makeObject(uint32_t size, Usage usage) {
    reap();
    if (!faulted_) {
        for (auto &region : regions_) {
            if (region.inUse()) continue;
            const bool ok = allocate(region, size, usage);
            if (!ok) return nullptr;
            uint32_t id;
            do { id = 0x81000000u | (++objectSerial_ & 0xffffffu); } while (findObject(id, false));
            region.object = id;
            return &region;
        }
    }
    lastResult_ = faulted_ ? -EIO : -ENOSPC;
    return nullptr;
}

Qtee::Region *Qtee::findObject(uint32_t id, bool mapping) {
    if (!id) return nullptr;
    for (auto &region : regions_)
        if (region.inUse() && (mapping ? region.mapping : region.object) == id) return &region;
    return nullptr;
}

void Qtee::releaseLocal(uint32_t id) {
    if (auto *r = findObject(id, true)) {
        if (r->mapRefs && --r->mapRefs == 0) r->mapping = 0;
    } else if (auto *region = findObject(id, false)) {
        if (region->objectRefs) --region->objectRefs;
    }
}

void Qtee::releaseRemote(uint32_t id) {
    if (secureObject(id) && !faulted_) run({id, wire::kRelease, {0, 0, 0, 0}});
}

void Qtee::reap() {
    if (faulted_) return;
    for (auto &r : regions_) if (r.retired) destroy(r);
}

bool Qtee::handleListener(Listener &listener) {
    auto &r = *listener.region;
    sync(r.va, r.size);
    bool ok;
    if (listener.id == wire::kFsId) {
        ok = listener::dispatchFs(r.va, r.size, storage_, fsError_);
        storageError_ = fsError_;
    } else if (listener.id == wire::kGpfsId) {
        ok = listener::dispatchGpfs(r.va, r.size, storage_, storageError_);
    } else {
        clock_sec_t seconds = 0;
        clock_nsec_t nanos = 0;
        clock_get_calendar_nanotime(&seconds, &nanos);
        ok = listener::dispatchTime(r.va, r.size, seconds, nanos);
    }
    sync(r.va, r.size);
    return ok;
}

int32_t Qtee::dispatch(const wire::Message &m) {
    const uint32_t op = m.op & 0xffff;
    const uint32_t counts = m.counts.word();
    if (op == wire::kRelease || op == wire::kRetain) {
        if (counts) return wire::kInvalid;
        if (op == wire::kRelease) {
            releaseLocal(m.object);
        } else {
            auto *r = findObject(m.object, true);
            if (r && r->mapRefs != UINT32_MAX) {
                ++r->mapRefs;
            } else if ((r = findObject(m.object, false)) && r->objectRefs != UINT32_MAX) {
                ++r->objectRefs;
            } else if (m.object != wire::kPrimordial) {
                for (const auto &listener : listeners_)
                    if (m.object == listener.callback && listener.region) return 0;
                return wire::kUnavailable;
            }
        }
        return 0;
    }

    if (m.object == wire::kPrimordial) {
        if (op == 1 && counts == 0) return 0;
        if (op == 2 && counts == 1 && m.size(0) >= 4) {
            const uint32_t ms = wire::get32(m.buffer(0));
            if (ms) IOSleep(ms > 1000 ? 1000 : ms);
            return 0;
        }
        if (op != 0 || counts != 0x1110 || m.size(0) < 20) return wire::kInvalid;
        auto *r = findObject(m.inObject(0), false);
        if (!r || r->pinned || (r->retired && !r->objectRefs && !r->mapRefs) || r->mapRefs == UINT32_MAX)
            return wire::kInvalid;
        if (!r->mapping) {
            uint32_t id;
            do { id = 0x80000000u | (0x1000u + (++mapSerial_ & 0xfffffu)); } while (findObject(id, true));
            r->mapping = id;
        }
        ++r->mapRefs;
        wire::mappingInfo(m.buffer(0), r->pa, r->size);
        m.setSize(0, 20);
        m.setOutObject(0, r->mapping);
        return 0;
    }

    for (auto &listener : listeners_) {
        if (listener.callback != m.object || !listener.region) continue;
        if (op == 1) return 0;
        if (op == 0 && wire::listenerReply(m) && handleListener(listener)) return 0;
        return wire::kInvalid;
    }
    return wire::kUnavailable;
}

bool Qtee::run(const wire::Call &call) {
    lastScm_ = lastResult_ = 0;
    if (!in_.bridged || !out_.bridged || faulted_) {
        lastResult_ = -EIO;
        return false;
    }
    const uint32_t used = wire::pack(in_.va, in_.size, call);
    if (!used) {
        lastResult_ = -EINVAL;
        return false;
    }

    bool malformed = false, finished = false, pending = false;
    {
        memset(out_.va, 0, out_.size);
        sync(in_.va, used);
        sync(out_.va, out_.size);
        auto result = smc(wire::invoke(in_.pa, out_.pa));
        const uint64_t start = nowMs();
        uint8_t lastCallbackHeader[16] = {};
        for (unsigned n = 0;; ++n) {
            sync(out_.va, out_.size);
            lastScm_ = int32_t(result.status);
            if (result.status) break;
            if (result.type != wire::kCallbackPending) {
                lastResult_ = int32_t(result.result);
                // Secure world may leave the callback response in place on
                // return. Consume new release records even on a TA error.
                if (!pending || memcmp(out_.va, lastCallbackHeader, sizeof(lastCallbackHeader)))
                    malformed |= !wire::asyncReleases(out_.va, out_.size, 0, [&](uint32_t id) { releaseLocal(id); });
                pending = false;
                finished = true;
                break;
            }
            pending = true;
            if (n >= 512 || nowMs() - start > 15000) break;
            ++callbacks_;
            wire::Message message;
            const bool parsed = wire::parse(out_.va, out_.size, true, message);
            malformed |= !parsed;
            int32_t answer = wire::kInvalid;
            if (parsed) {
                malformed |= !wire::asyncReleases(out_.va, out_.size, message.end, [&](uint32_t id) { releaseLocal(id); });
                if (!malformed) answer = dispatch(message);
                memset(out_.va + message.end, 0, out_.size - message.end);
            }
            wire::put32(out_.va, uint32_t(answer));
            memcpy(lastCallbackHeader, out_.va, sizeof(lastCallbackHeader));
            sync(out_.va, out_.size);
            result = smc(wire::response(out_.pa));
        }
        if (finished && !lastResult_ && !malformed) {
            sync(in_.va, used);
            malformed = !wire::unpack(in_.va, used, call);
        }
    }
    available_ |= finished;
    // A pending or malformed transaction leaves secure references uncertain;
    // stop using the session and retain its wired pages.
    if (pending || malformed || (!finished && lastScm_ != -12 && lastScm_ != -1)) {
        faulted_ = true;
        if (!lastScm_) lastResult_ = malformed ? -EPROTO : -ETIMEDOUT;
    }
    reap();
    if (verbose_)
        IOLog("PianoFingerprint: QTEE op=%#x counts=%#x scm=%d result=%d callbacks=%u\n",
              call.op, call.counts.word(), lastScm_, lastResult_, callbacks_);
    return finished && !lastScm_ && !lastResult_ && !faulted_;
}

bool Qtee::registerListener(Listener &listener) {
    if (listener.registered) return true;
    if (!listener.region) listener.region = makeObject(listener.size);
    if (!listener.region) return false;
    const uint32_t objects[] = {listener.callback, listener.region->object};
    wire::Buffer buf;
    listener.registered = run(wire::registerListener(registration_, listener.id, buf, objects));
    if (listener.registered) registeredListeners_ |= listener.flag;
    return listener.registered;
}

void Qtee::init() {
    lastScm_ = lastResult_ = 0;
    if (ready()) return;
    if (faulted_) {
        lastResult_ = -EIO;
        return;
    }
    storageError_ = uint32_t(storage_.bind(storageRoot_));
    if (storageError_) {
        lastResult_ = -int32_t(storageError_);
        return;
    }
    // Bridge enable and publication are one transaction across all kexts.
    // A refused or unknown state must not be followed by a buffer address.
    Sm8750SmcResult r = {};
    piano_scm_kernel_take(&gScmLock);
    const int enabled = piano_scm_bridge_enable(&scm_, &sm8750_scm_bridged, &r);
    piano_scm_kernel_give(&gScmLock);
    if (enabled != PianoScmBridgeOn) {
        lastScm_ = int32_t(r.x0);
        lastResult_ = enabled < 0 ? -EIO : -ENOTSUP;
        faulted_ = enabled < 0;
        return;
    }
    if (!allocate(in_, wire::kInvokeBytes) || !allocate(out_, wire::kCallbackBytes)) return;

    wire::Buffer buf;
    uint32_t object = 0;
    if (!env_) {
        if (!run(wire::clientEnv(object))) return;
        if (!secureObject(object)) { lastResult_ = -EPROTO; return; }
        env_ = object;
    }
    if (!loader_) {
        if (!run(wire::open(env_, wire::kLoaderUid, buf, object))) return;
        if (!secureObject(object)) { lastResult_ = -EPROTO; return; }
        loader_ = object;
    }
    if (!registration_) {
        if (!run(wire::open(env_, wire::kListenerUid, buf, object))) return;
        if (!secureObject(object)) { lastResult_ = -EPROTO; return; }
        registration_ = object;
    }
    for (auto &listener : listeners_) {
        if ((requestedListeners_ & listener.flag) && !registerListener(listener)) return;
    }
}

IOReturn Qtee::load(const PianoFpLoadRequest &req, PianoFpLoadResponse &out) {
    if (!ready()) return kIOReturnNotReady;
    if (req.reserved || req.imageBytes > PIANO_FP_IMAGE_MAX ||
        (req.imageBytes && (req.imageBytes < 64 || !req.imageAddress)) ||
        (!req.imageBytes && req.imageAddress)) return kIOReturnBadArgument;

    wire::Buffer buf;
    uint32_t object = 0;
    IOReturn ret = kIOReturnSuccess;
    if (!controller()) {
        if (controller_) {
            const uint32_t stale = controller_;
            controller_ = 0;
            releaseRemote(stale);
            if (!faulted_) lastScm_ = lastResult_ = 0;
        }
        bool ok = !faulted_ && run(wire::ta(loader_, buf, nullptr, object));
        if (!ok && !lastScm_ && !faulted_ && (lastResult_ == 0x17 || lastResult_ == 2) && req.imageBytes) {
            auto *region = makeObject(req.imageBytes, Usage::TaImage);
            if (region) {
                if (copyin(req.imageAddress, region->va, req.imageBytes)) {
                    ret = kIOReturnVMError;
                } else if (!wire::validTaImage(region->va, req.imageBytes)) {
                    ret = kIOReturnBadArgument;
                } else {
                    sync(region->va, region->size);
                    ok = run(wire::ta(loader_, buf, &region->object, object));
                    out.newlyLoaded = ok && secureObject(object);
                }
                region->retired = true;
                reap();
            }
        }
        if (ok && secureObject(object)) {
            if (!faulted_) lastScm_ = lastResult_ = 0;
            controller_ = object;
            controllerReady_ = true;
        } else if (ok) {
            lastResult_ = -EPROTO;
        }
    } else {
        lastScm_ = lastResult_ = 0;
    }
    out.controller = controller();
    out.qtee = status();
    return ret;
}

IOReturn Qtee::send(const PianoFpSendRequestData &req, PianoFpSendResponse &out) {
    if (!controller()) return kIOReturnNotReady;
    if (!req.payloadInAddress || !req.payloadOutAddress || req.localTimeMs >= 86400000 ||
        !req.payloadBytes || req.payloadBytes != wire::goodixPayloadSize(req.command)) return kIOReturnBadArgument;

    lastScm_ = lastResult_ = 0;
    auto *bounce = static_cast<uint8_t *>(IOMallocData(req.payloadBytes));
    if (!bounce) {
        lastResult_ = -ENOMEM;
        out.qtee = status();
        return kIOReturnNoMemory;
    }
    IOReturn ret = kIOReturnSuccess;
    if (copyin(req.payloadInAddress, bounce, req.payloadBytes)) {
        ret = kIOReturnVMError;
    } else if (!wire::validGoodixPayload(req.command, bounce, req.payloadBytes)) {
        ret = kIOReturnBadArgument;
    } else if (auto *region = makeObject(wire::goodixSpan(req.payloadBytes), Usage::Payload)) {
        memcpy(region->va, bounce, req.payloadBytes);
        wire::GoodixCall call(sequence_++, req.localTimeMs, req.command, req.payloadBytes, region->object);
        sync(region->va, region->size);
        if (run(call.send(controller_))) {
            if (call.lengths[1] != wire::kGoodixResponseBytes) {
                lastResult_ = -EPROTO;
            } else {
                out.responseBytes = call.lengths[1];
                out.commandStatus = wire::get32(call.response);
                out.refusalStatus = int32_t(wire::get32(call.response + 4));
                memcpy(out.remaining, call.response + 8, sizeof(out.remaining));
                if (verbose_)
                    IOLog("PianoFingerprint: command status=%u refusal=%d\n", out.commandStatus, out.refusalStatus);
                if (!out.refusalStatus) {
                    sync(region->va, region->size);
                    memcpy(bounce, region->va, req.payloadBytes);
                    if (copyout(bounce, req.payloadOutAddress, req.payloadBytes)) ret = kIOReturnVMError;
                    else out.payloadBytes = req.payloadBytes;
                }
            }
        }
        region->retired = true;
        reap();
    }
    wire::wipe(bounce, req.payloadBytes);
    IOFreeData(bounce, req.payloadBytes);
    out.qtee = status();
    return ret;
}

void Qtee::shutdown() {
    if (stopped_) return;
    stopped_ = true;
    releaseRemote(controller_);
    // Only withdraw services this instance successfully registered. Keep
    // allocations pinned if withdrawal or mapping release cannot be confirmed.
    for (auto &listener : listeners_) {
        if (!listener.region || !listener.registered || faulted_) continue;
        const auto result = smc({0x72000202, 1, listener.id, 0, 0, 0});
        if (!result.status && !result.type) listener.registered = false;
        else listener.region->pinned = true;
    }
    releaseRemote(registration_);
    releaseRemote(loader_);
    releaseRemote(env_);
    storage_.clear();
    if (!faulted_) {
        for (auto &r : regions_) destroy(r);
        destroy(out_);
        destroy(in_);
    }
}

void Qtee::releaseBuffers() {
    // Busy includes all regions whose references or bridge are unresolved.
    release(taImage_);
    release(invoke_);
    release(gpfs_);
    for (auto &slot : payload_) release(slot);
    for (auto &slot : shared_) release(slot);
}

} // namespace pianofp
