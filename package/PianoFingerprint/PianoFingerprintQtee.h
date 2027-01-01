// SPDX-License-Identifier: BSD-2-Clause-Patent
#pragma once

#include <IOKit/IOBufferMemoryDescriptor.h>
#include "PianoFingerprintMemory.h"
#include "../PianoPower/Sm8750Scm.h"
#include "PianoFingerprintStorage.h"

namespace pianofp {

class Qtee {
public:
    void setVerbose(bool enabled) { verbose_ = enabled; }
    bool prepareBuffers();
    void releaseBuffers();
    IOReturn configure(const PianoFpStorageConfig &);
    void probe();
    void init();
    IOReturn load(const PianoFpLoadRequest &, PianoFpLoadResponse &);
    IOReturn send(const PianoFpSendRequestData &, PianoFpSendResponse &);
    void invalidateController() { controllerReady_ = false; }
    void shutdown();
    PianoFpQteeStatus status() const;
    uint32_t controller() const { return controllerReady_ && !faulted_ ? controller_ : 0; }
    bool faulted() const { return faulted_; }
    uint32_t storageError() const { return storageError_; }

private:
    struct Buffer {
        IOBufferMemoryDescriptor *memory;
        uint8_t *va;
        uint64_t pa;
        uint32_t size;
        bool busy;
    };
    struct Region {
        Buffer *buffer;
        uint8_t *va;
        uint64_t pa, bridge;
        uint32_t size, object, mapping, mapRefs, objectRefs;
        bool bridged, retired, pinned;
        bool inUse() const { return buffer != nullptr; }
    };
    struct Listener {
        uint32_t flag, id, callback, size;
        Region *region;
        bool registered;
    };

    Region in_ = {}, out_ = {}, regions_[16] = {};
    Sm8750Scm scm_ = {};
    Buffer taImage_ = {}, invoke_ = {}, gpfs_ = {}, payload_[2] = {};
    Buffer shared_[4] = {};  // callback, FS, time and one spare
    bool stopped_ = false;
    Listener listeners_[3] = {
        {PianoFpListenerFs, wire::kFsId, wire::kFsCbo, wire::kFsBytes, nullptr, false},
        {PianoFpListenerGpfs, wire::kGpfsId, wire::kGpfsCbo, wire::kGpfsBytes, nullptr, false},
        {PianoFpListenerTime, wire::kTimeId, wire::kTimeCbo, wire::kTimeBytes, nullptr, false}
    };
    Storage storage_;
    char storageRoot_[PIANO_FP_PATH_BYTES] = PIANO_FP_STORAGE_DEFAULT;
    uint32_t requestedListeners_ = PianoFpListenerFs | PianoFpListenerGpfs;
    uint32_t registeredListeners_ = 0, storageError_ = 0, fsError_ = 0;
    uint32_t env_ = 0, loader_ = 0, registration_ = 0, controller_ = 0;
    uint32_t objectSerial_ = 0, mapSerial_ = 0, sequence_ = 1, callbacks_ = 0;
    int32_t lastScm_ = 0, lastResult_ = 0;
    bool available_ = false, faulted_ = false, controllerReady_ = false, verbose_ = false;

    bool allocate(Region &, uint32_t size, Usage usage = Usage::Shared);
    static bool reserve(Buffer &, uint32_t bytes, Usage);
    static void release(Buffer &);
    wire::SmcResult smc(const wire::SmcArgs &);
    Region *makeObject(uint32_t size, Usage usage = Usage::Shared);
    Region *findObject(uint32_t object, bool mapping);
    void releaseLocal(uint32_t object);
    void releaseRemote(uint32_t object);
    void reap();
    void destroy(Region &);
    bool run(const wire::Call &);
    int32_t dispatch(const wire::Message &);
    bool handleListener(Listener &);
    bool registerListener(Listener &);
    bool ready() const;
};

} // namespace pianofp
