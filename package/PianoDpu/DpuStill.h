// SPDX-License-Identifier: BSD-2-Clause-Patent
// Copyright (c) 2026, Leo Zhang. All rights reserved.
// Origin: yzddmr6/onepluspad-2pro-macos 8ba1bacd308cd8c9f370867ffa0f331450a854c4
// drivers/soc/display/Sm8750Dpu/{DpuTiming.h,DpuFlip.h,DpuFlip.cpp,Sm8750DpuFlipClient.h}.
// Piano's bonded video path. See UPSTREAM.full-still-1227 and LICENSE.full-still-1227.
#pragma once
#include "DpuModes.h"
#include "DpuCadence.h"
#include "DpuStillRegs.h"
#include "DpuSlices.h"
#include "PianoDpuFlipClient.h"

namespace pianodpu::idle {

constexpr uint32_t kLatchUs = 84000;    // msm dpu_encoder_phys.h KICKOFF_TIMEOUT_MS
constexpr uint32_t kQuietFrames = 12;   // 100 ms at 120 Hz. Even at 144 Hz, a 24 fps film is not still.
constexpr uint32_t kAdaptiveQuietFrames = 90;  // 750 ms without a flip or input at 120 Hz

// The constant pixel clock gives the same 30 Hz AVR_VTOTAL in every mode,
// including the two different HFP timings. Only 120 enables movie periods.
constexpr bool compatible(unsigned hz)
{
  const Mode *m = modes::modeByHz(hz);
  if (!m || hz <= kStillHz) return false;
  const unsigned lines = modeVtotal(*m) * hz;
  return lines % kStillHz == 0 && modes::kPixelClockHz % lines == 0;
}

// Continuous AVR. The slice owner excludes every other CTL flush. The hosts
// must wait for the late frame and both engines must take the period before
// AVR_CONTROL can be set. A failed setup leaves the selected mode running.
template <class Io>
bool prepareStill(Io &io, unsigned ctl, unsigned hz, unsigned target = kStillHz)
{
  using namespace slices;
  if (!avrClocks(target) || (target != kStillHz && hz != modes::kInheritedModeHz)) return false;
  if (!compatible(hz) || waitFlush(io, ctl, ~0u, kLatchUs) < 0) return false;
  for (unsigned l = 0; l < 2; ++l) {
    const auto pa = dsiReg(l, kDsiVidCfg0);
    const uint32_t cfg = io.rd(pa);
    if (cfg == UINT32_MAX || !io.wr(pa, cfg | kDsiVidAvr)) return false;
  }
  for (unsigned i = 1; i <= 2; ++i)
    if (!io.wr(intfReg(i, kIntfAvrMode), 0) || !io.wr(intfReg(i, kIntfAvrVtotal), avrClocks(target))) return false;
  return io.wr(ctlReg(ctl, kCtlIntfFlush), kIntfFlushDsi) && io.wr(ctlReg(ctl, kCtlFlush), kFlushIntf) &&
         waitFlush(io, ctl, kFlushIntf, kLatchUs) >= 0;
}

// Whether anything is going on: the vsync interrupt stays on across active swaps and goes off after `idleLeft` consecutive ones with no
// flip in flight or new activity. Off, the panel's picture is still (Flipper::still).
struct VblankGate {
  bool flipBusy = false;
  uint32_t idleLeft = 0;
  bool enabled = false;

  bool wanted() const { return flipBusy || idleLeft > 0; }
  bool beginFlip(uint32_t keepFrames)
  {
    flipBusy = true;
    if (keepFrames > idleLeft) idleLeft = keepFrames;
    const bool turnOn = !enabled;
    enabled = true;
    return turnOn;
  }
  bool endFlip()
  {
    flipBusy = false;
    if (idleLeft > 0) return false;
    const bool turnOff = enabled;
    enabled = false;
    return turnOff;
  }
  bool activity(uint32_t frames)
  {
    if (frames > idleLeft) idleLeft = frames;
    const bool turnOn = !enabled && wanted();
    if (turnOn) enabled = true;
    return turnOn;
  }
  bool onVsyncIrq()
  {
    if (flipBusy) return false;
    if (idleLeft > 0 && --idleLeft > 0) return false;
    const bool turnOff = enabled;
    enabled = false;
    return turnOff;
  }
  bool disable()
  {
    flipBusy = false;
    idleLeft = 0;
    const bool turnOff = enabled;
    enabled = false;
    return turnOff;
  }
};

// The flip lock excludes other transactions. The IRQ gate serializes this
// state and TOP INTR_EN with the handler and the two independent GOP clients.
template <class Engine>
struct Still {
  constexpr explicit Still(Engine &engine) : e(engine) {}
  Engine &e;
  VblankGate vblank;
  unsigned mode = 0;      // verified rate, under the flip transaction lock
  bool prepared = false;  // replay after panel reset
  bool stretches = false, stretched = false, leaving = false, steady = false;

  bool allowed = true;    // legacy still-only policy, set from piano-dpu-still at startup
  bool adaptive = false;  // opt-in, separate from the legacy still-only switch
  unsigned periodHz = kStillHz;
  Cadence cadence;
  // Sample the two hardware frame counters at AVR entry and exit only.
  // This also measures a static screen while the vblank IRQ is masked.
  struct ScanSample {
    uint64_t us = 0;
    uint32_t frames[2] = {};
    unsigned hz = 0;
  } start, sample;
  // All cadence changes and live AVR decisions are made under the IRQ gate.
  // Only the flip transaction may prepare a new period or change the policy.
  uint32_t longClocks() const { return avrClocks(periodHz); }
  unsigned quietFrames() const { return adaptive ? kAdaptiveQuietFrames : kQuietFrames; }
  bool video() const { return adaptive && !steady && cadence.hz() == periodHz; }
  bool armed() const { return stretches && e.hw.irqLive(); }
  // Frame starts seen while a long frame had to end, for machdep.piano_dpu_idle_state (written under the IRQ gate).
  struct Exits {
    uint32_t starts = 0, late = 0, boundary = 0, maxReads = 0, line[2] = {};   // line: the last first reading that was not in the new frame
  } exits;

  bool longFrame() const { return __atomic_load_n(&stretched, __ATOMIC_ACQUIRE); }

  void storeVsync(bool on)
  {
    constexpr uint32_t bit = kPianoDpuVsyncIntf1;
    if (on && !(e.intrEn & bit)) e.hw.wr(kMdp + slices::kTopIntrClear, bit);
    e.writeEn(on ? e.intrEn | bit : (e.intrEn & ~bit) | e.hw.clientVsync());
  }

  void stretch(bool on)
  {
    for (unsigned i = 1; i <= 2; ++i) e.hw.wr(slices::intfReg(i, kIntfAvrControl), on);
    e.hw.barrier();
    leaving = false;
    __atomic_store_n(&stretched, on, __ATOMIC_RELEASE);
    if (adaptive) {
      const uint64_t now = e.hw.nowUs();
      const uint32_t a = e.frames(), b = e.intf(2, kIntfFrameCount);
      if (on) start = {now, {a, b}, periodHz};
      else if (start.hz == periodHz && now >= start.us + 500000)
        sample = {now - start.us, {a - start.frames[0], b - start.frames[1]}, periodHz};
    }
  }
  void still(bool on)
  {
    if (on && stretches && !steady && e.hw.irqLive()) {
      if (!longFrame()) stretch(true);
      else leaving = false;
    } else leaving = longFrame();
  }

  void activity()
  {
    if (!armed()) return;
    if (vblank.activity(quietFrames())) storeVsync(true);
    if (!video()) still(false);
  }
  void interaction()
  {
    cadence.reset();
    activity();
  }
  // A content swap is distinct from a request for a vblank or a cursor move.
  // Ask the worker for a single latch on rate changes and a timeout on stalls.
  bool shown(uint64_t nowUs)
  {
    if (adaptive && armed() && !steady) cadence.shown(nowUs);
    activity();
    return adaptive && armed() && (cadence.hz() || periodHz != kStillHz);
  }
  template <class Prepare>
  void resume(unsigned hz, Prepare prepare)
  {
    mode = hz;
    const bool keep = adaptive && (!hz || hz == modes::kInheritedModeHz);
    const bool live = (allowed || keep) && compatible(hz) && e.hw.irqLive() && !e.quarantined();
    if (periodHz != kStillHz) prepared = false;
    if (live && !prepared) prepared = prepare(unsigned(e.path.ctl), hz);
    e.hw.withIntrLock([&] {
      cadence.reset();
      periodHz = kStillHz;
      stretches = live && prepared && e.hw.irqLive();
      // A dark hold (0) preserves the selection. A successful manual switch
      // or a failed re-arm must never advertise working adaptive refresh.
      adaptive = keep && (!hz || stretches);
      activity();
    });
  }
  template <class Prepare>
  bool selectAdaptive(bool on, Prepare prepare)
  {
    if (on && (allowed || mode != modes::kInheritedModeHz || !e.hw.irqLive() || e.quarantined())) return false;
    if (adaptive == on) return !on || armed();
    if (!hold()) {
      // A refused disable has not changed the timing. Keep the pending
      // boundary exit and let the old policy run once both links recover.
      e.hw.withIntrLock([&] {
        if (!adaptive || !prepared || !e.hw.irqLive() || e.quarantined()) return;
        stretches = true;
        interaction();
      });
      return false;
    }
    e.hw.withIntrLock([&] { adaptive = on; });
    resume(mode, prepare);
    return !on || adaptive;
  }

  // Called only by the slices worker under the flip transaction lock. There
  // is no CTL programming in an IRQ and no per-frame flush for a steady film.
  template <class Prepare>
  void service(uint64_t nowUs, Prepare prepare)
  {
    unsigned target = 0;
    e.hw.withIntrLock([&] {
      if (!adaptive || !armed()) return;
      cadence.expire(nowUs);
      target = cadence.hz() ? cadence.hz() : kStillHz;
      if (target == periodHz) target = 0;
    });
    if (!target) return;
    if (!hold()) {
      e.hw.withIntrLock([&] { adaptive = false; });
      return;
    }
    prepared = !e.quarantined() && e.hw.irqLive() && prepare(unsigned(e.path.ctl), mode, target);
    e.hw.withIntrLock([&] {
      stretches = prepared && e.hw.irqLive();
      if (!stretches) adaptive = false;
      periodHz = target;
      // Input during the latch has already revoked the movie decision. In
      // that case stay at 120 until the worker prepares the idle period.
      activity();
    });
  }
  void pen(bool on)
  {
    e.hw.withIntrLock([&] {
      steady = on;
      interaction();
    });
  }

  void beginFlip()
  {
    e.hw.withIntrLock([&] {
      e.hw.vsyncArm();
      if (vblank.beginFlip(stretches ? quietFrames() : 0)) storeVsync(true);
      // With the interrupt: the edge before afterFlush() would otherwise begin one more 30 Hz frame.
      if (stretches && !video()) still(false);
    });
  }
  void endFlip()
  {
    if (!e.hw.irqLive() && longFrame()) {
      if (hold()) e.hw.withIntrLock([&] { adaptive = false; });
      return;
    }
    e.hw.withIntrLock([&] {
      if (!e.hw.irqLive()) {
        stretches = false;
        adaptive = false;
        vblank.idleLeft = 0;
      }
      if (vblank.endFlip()) {
        storeVsync(false);
        // A polled latch can leave raw TOP status set. Retire it after
        // masking the last owner, never under a still-armed GOP client.
        if (!(e.intrEn & kPianoDpuVsyncIntf1)) {
          e.hw.wr(kMdp + slices::kTopIntrClear, kPianoDpuVsyncIntf1);
          e.hw.barrier();
        }
      }
    });
  }
  void afterFlush()
  {
    e.hw.withIntrLock([&] { activity(); });
  }

  // AVR_CONTROL=0 starts a frame immediately in the extended porch. The
  // touch scan there must finish. Even a delayed interrupt must arrive in
  // the new frame before its porch, on both halves.
  // At the frame boundary itself a counter still reads the total of the
  // frame that ended (Flipper::bondedDirect), and the interrupt can be read
  // within that line. Read on for a few lines, or the long frames never end.
  static constexpr unsigned kBoundaryReads = 64;
  bool beforePorch()
  {
    for (unsigned n = 1; n <= kBoundaryReads; ++n) {
      const uint32_t a = e.intf(1, kIntfLineCount), b = e.intf(2, kIntfLineCount);
      if (n == 1) ++exits.starts;
      if (a < slices::kVActiveEnd && b < slices::kVActiveEnd) {
        if (n > exits.maxReads) exits.maxReads = n;
        return true;
      }
      if (n == 1) {
        ++exits.boundary;
        exits.line[0] = a;
        exits.line[1] = b;
      }
    }
    ++exits.late;
    return false;
  }
  void frameStarted()
  {
    if (leaving) {
      if (!beforePorch()) return;
      stretch(false);
    }
    if (video() && stretches && !longFrame()) still(true);
    if (!vblank.onVsyncIrq()) return;
    still(periodHz == kStillHz);
    storeVsync(false);
  }

  // Called under the transaction lock before counting lines or stopping
  // scanout. Disable the countdown until resume(), including nested slice
  // edge waits. Never sleep with the interrupt gate held.
  bool hold()
  {
    e.hw.withIntrLock([&] {
      stretches = false;
      if (longFrame()) {
        if (vblank.activity(kQuietFrames)) storeVsync(true);
        still(false);
      } else if (vblank.disable()) storeVsync(false);
    });
    // SPI 83 can miss an edge even before its miss guard retires it. Require
    // both counters to advance and both links to be before the porch.
    uint32_t left = longFrame() ? e.frames() : 0;
    uint32_t right = longFrame() ? e.intf(2, kIntfFrameCount) : 0;
    const uint64_t limit = e.latchLimitUs();
    for (uint64_t us = 0; longFrame() && us < limit; us += 1000) {
      e.hw.sleepMs(1);
      e.hw.withIntrLock([&] {
        if (!leaving) return;
        const uint32_t a = e.frames(), b = e.intf(2, kIntfFrameCount);
        if (a == UINT32_MAX || b == UINT32_MAX || a == left || b == right) return;
        left = a;
        right = b;
        if (beforePorch()) stretch(false);
      });
    }
    if (longFrame()) return false;
    e.hw.withIntrLock([&] { if (vblank.disable()) storeVsync(false); });
    return true;
  }
};

}  // namespace pianodpu::idle
