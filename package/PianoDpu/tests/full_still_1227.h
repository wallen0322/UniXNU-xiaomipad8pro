// SPDX-License-Identifier: BSD-2-Clause-Patent
// Copyright (c) 2026, Leo Zhang. All rights reserved.
// Origin: yzddmr6/onepluspad-2pro-macos 8ba1bacd308cd8c9f370867ffa0f331450a854c4
// drivers/soc/display/Sm8750Dpu/tests/{dpu_flip_host.cpp,dpu_refresh_host.cpp}.
// Integrated into dpu_flip_host.cpp with Piano's real Flipper and register models.
#pragma once
#include "DpuStill.h"

namespace fullstill {
using slices::intfReg;
using slices::dsiReg;
using slices::ctlReg;

unsigned checks;
#define VERIFY(c) do { ++checks; CHECK(c); } while (0)

void gate()
{
  // Pure VblankGate state machine.
  idle::VblankGate g;
  VERIFY(!g.wanted() && !g.enabled);
  VERIFY(g.beginFlip(0) && g.enabled && g.wanted());
  VERIFY(g.endFlip() && !g.enabled && !g.wanted());

  // With keep-alive frames: stays enabled after endFlip, turns off after N idle IRQs.
  VERIFY(g.beginFlip(3) && g.enabled && g.idleLeft == 3);
  VERIFY(!g.endFlip() && g.enabled && g.idleLeft == 3);
  VERIFY(!g.onVsyncIrq() && g.enabled && g.idleLeft == 2);
  VERIFY(!g.onVsyncIrq() && g.enabled && g.idleLeft == 1);
  VERIFY(g.onVsyncIrq() && !g.enabled && g.idleLeft == 0);
  VERIFY(!g.onVsyncIrq() && !g.enabled);

  // Activity extends idle window and re-arms if off.
  VERIFY(g.activity(2) && g.enabled && g.idleLeft == 2);
  VERIFY(!g.activity(1) && g.idleLeft == 2);
  VERIFY(g.beginFlip(4) == false && g.enabled && g.idleLeft == 4);  // already enabled: no re-arm needed
  VERIFY(!g.onVsyncIrq() && g.enabled && g.idleLeft == 4);         // flipBusy freezes idle countdown
  VERIFY(!g.endFlip() && g.enabled);
  VERIFY(g.disable() && !g.enabled && g.idleLeft == 0);
}

// The model samples both periods independently at the frame start. A write
// that clears AVR in the extended porch would end that scan immediately.
// Record it at the store, even if a later write hides the shortened frame.
struct Panel : Rig {
  static constexpr uint32_t pixelHz = 159667200;
  static constexpr uint32_t longClocks = pixelHz / 30;
  unsigned h = 576, base = 2310;
  uint32_t lines[2]{}, elapsed[2]{}, live[2]{};
  uint64_t edge = 0, refuse = 0;
  unsigned cuts = 0, enters = 0, leaves = 0, irqStarts = 0;
  bool delayed = false;

  explicit Panel(bool irq = true)
  {
    hw.irq = irq;
    VERIFY(readyCursor(*this));
    setMode(120);
    hw.beforeFrame = [&] {
      for (unsigned i = 1; i <= 2; ++i) {
        const unsigned l = i - 1;
        elapsed[l] = lines[l];
        dpu.regs[intfReg(i, kIntfLineCount)] = delayed ? base + 1 : 1;
        if ((dpu.pendingFlush & slices::kFlushIntf) && !dpu.latchNever &&
            (dpu.rd(ctlReg(0, kCtlIntfFlush)) & (1u << i)))
          live[l] = dpu.rd(intfReg(i, kIntfAvrVtotal));
      }
      edge = hw.nextFrame;
    };
    hw.delivered = [&](uint32_t bits) {
      if (bits & kVsyncIntf1) {
        ++irqStarts;
        f.still.frameStarted();
      }
    };
    hw.afterFrame = [&] {
      for (unsigned i = 1; i <= 2; ++i) {
        const unsigned l = i - 1;
        const unsigned clocks = dpu.rd(intfReg(i, kIntfAvrControl)) ? live[l] : dpu.rd(intfReg(i, kIntfVsyncPeriod));
        VERIFY(clocks && clocks % h == 0 && (clocks == h * base || clocks == longClocks ||
            (h == 576 && base == 2310 && (clocks == pixelHz / 48 || clocks == pixelHz / 50 || clocks == pixelHz / 60))));
        lines[l] = clocks / h;
      }
      VERIFY(lines[0] == lines[1]);
      hw.nextFrame = edge + (uint64_t(lines[0]) * h * 1000000 + pixelHz / 2) / pixelHz;
    };
    hw.observeWrite = [&](uint64_t pa, uint32_t value) {
      for (unsigned i = 1; i <= 2; ++i) {
        if (pa != intfReg(i, kIntfAvrControl)) continue;
        if (value) ++enters;
        else {
          ++leaves;
          if (hw.now != edge && hw.now - edge >= uint64_t(base) * h * 1000000 / pixelHz) ++cuts;
          if (dpu.rd(intfReg(i, kIntfLineCount)) > base) ++cuts;
        }
      }
    };
  }
  void setMode(unsigned hz)
  {
    base = modeVtotal(*modes::modeByHz(hz));
    h = pixelHz / hz / base;
    for (unsigned i = 1; i <= 2; ++i) {
      dpu.regs[intfReg(i, kIntfHsyncCtl)] = h << 16 | 16;
      dpu.regs[intfReg(i, kIntfVsyncPeriod)] = h * base;
      dpu.regs[intfReg(i, kIntfAvrMode)] = 7;
      dpu.regs[dsiReg(i - 1, kDsiVidCfg0)] = 0x41;
      lines[i - 1] = base;
    }
    hw.frameUs = (1000000u + hz / 2) / hz;
    edge = hw.now;
    hw.nextFrame = edge + hw.frameUs;
  }
  uint32_t rd(uint64_t pa) { return dpu.rd(pa); }
  bool wr(uint64_t pa, uint32_t value)
  {
    if (pa == refuse || !slices::storeAllowed(pa, value, true)) return false;
    hw.wr(pa, value);
    return true;
  }
  void delayUs(uint32_t us) { hw.delayUs(us); }
  void sleepMs(uint32_t ms) { hw.sleepMs(ms); }
  uint64_t nowUs() { return hw.now; }
  void start(unsigned hz)
  {
    setMode(hz);
    f.still.resume(hz, [&](unsigned ctl, unsigned rate) { return idle::prepareStill(*this, ctl, rate); });
  }
  void advance(unsigned frames) { while (frames--) hw.tick(); }
  void line(unsigned n)
  {
    hw.advance(edge + uint64_t(n) * h * 1000000 / pixelHz - hw.now);
    for (unsigned i = 1; i <= 2; ++i) dpu.regs[intfReg(i, kIntfLineCount)] = n;
  }
  bool longScan() { return rd(intfReg(1, kIntfAvrControl)) == 1 && rd(intfReg(2, kIntfAvrControl)) == 1; }
  bool normal() { return !rd(intfReg(1, kIntfAvrControl)) && !rd(intfReg(2, kIntfAvrControl)); }
  void input() { hw.withIntrLock([&] { f.still.interaction(); }); }
  bool adaptive(bool on)
  {
    return f.still.selectAdaptive(on, [&](unsigned ctl, unsigned hz) { return idle::prepareStill(*this, ctl, hz); });
  }
  void service()
  {
    f.still.service(hw.now, [&](unsigned ctl, unsigned hz, unsigned target) { return idle::prepareStill(*this, ctl, hz, target); });
  }
};

void modesAndInput()
{
  for (unsigned hz : {144u, 120u, 90u, 60u, 50u, 48u}) {
    Panel p;
    const unsigned before = p.dpu.flushWrites;
    p.start(hz);
    VERIFY(!p.dpu.pendingFlush && p.dpu.flushWrites == before + 1);
    for (unsigned l = 0; l < 2; ++l) {
      VERIFY(p.rd(dsiReg(l, kDsiVidCfg0)) == (0x41u | (1u << 29)));
      VERIFY(p.rd(intfReg(l + 1, kIntfAvrMode)) == 0 && p.live[l] == 5322240);
    }
    p.advance(11);
    VERIFY(p.normal() && (p.dpu.en & kVsyncIntf1));
    p.advance(1);
    VERIFY(p.longScan() && !(p.dpu.en & kVsyncIntf1) && p.elapsed[0] == p.base);
    const unsigned irqs = p.irqStarts;
    p.advance(3);
    VERIFY(p.irqStarts == irqs && p.enters == 2 && p.dpu.flushWrites == before + 1);
    const unsigned full = p.longClocks / p.h;
    VERIFY(p.lines[0] == full && p.elapsed[0] == full && p.elapsed[1] == full);
    p.line(p.base + (full - p.base) / 2);
    const auto end = p.hw.nextFrame;
    p.input();
    VERIFY(p.longScan() && !p.leaves && p.hw.nextFrame == end && p.f.bondedDirect());
    VERIFY(p.f.still.vblank.idleLeft == idle::kQuietFrames && (p.dpu.en & kVsyncIntf1));
    p.hw.advance(end - p.hw.now - 1);
    VERIFY(p.longScan());
    p.hw.advance(1);
    VERIFY(p.normal() && p.leaves == 2 && !p.cuts && p.elapsed[0] == full && p.elapsed[1] == full);
    VERIFY(p.lines[0] == p.base && p.lines[1] == p.base && p.rd(intfReg(1, kIntfVsyncPeriod)) == p.h * p.base);
    p.advance(1);
    VERIFY(p.elapsed[0] == p.base && p.elapsed[1] == p.base);
    std::printf("still %u Hz: %u clocks/line; lines %u -> %u -> %u; cuts %u\n", hz, p.h, p.base, full, p.elapsed[0], p.cuts);
  }
}

void flushAndCursor()
{
  Panel p;
  FakeSurface a(0x8d0000000ull, uint64_t(kSplashStride) * kPanelHeight);
  FakeSurface glyph(testram::kWindowStretch + 0x6000000, 65536);
  p.start(120);
  p.advance(12);
  p.line(4600);
  p.dpu.writes.clear();
  auto q = req(&a);
  VERIFY(p.f.request(q) == kPianoDpuFlipShown && !p.dpu.pendingFlush);
  size_t flushed = 0, ended = 0;
  for (size_t i = 0; i < p.dpu.writes.size(); ++i) {
    if (p.dpu.writes[i].first == DpuModel::kFlush) flushed = i;
    if (p.dpu.writes[i].first == intfReg(1, kIntfAvrControl)) ended = i;
  }
  VERIFY(flushed && flushed < ended && p.normal() && p.elapsed[0] == 9240 && !p.cuts);
  VERIFY(p.f.still.vblank.idleLeft == 12);
  p.advance(11);
  VERIFY(p.normal());
  p.advance(1);
  VERIFY(p.longScan());
  auto show = cursorReq(&glyph);
  VERIFY(p.f.requestCursor(show) == PianoDpuCursorResult::shown && p.normal());
  p.advance(12);
  VERIFY(p.longScan());
  p.line(9000);
  auto move = cursorReq(&glyph, 180, 185);
  const auto t = p.hw.now;
  VERIFY(p.f.requestCursor(move, true) == PianoDpuCursorResult::shown && move.moved && move.flushed);
  // The worker owns the move until the panel took it: the long scan ends first.
  VERIFY(p.hw.now > t && p.normal() && p.elapsed[0] == 9240 && !p.dpu.pendingFlush && !p.cuts);
  p.advance(12);
  VERIFY(p.longScan());
  p.line(3000);
  auto hide = cursorReq(nullptr);
  VERIFY(p.f.requestCursor(hide) == PianoDpuCursorResult::shown && p.normal() && !p.cuts);
}

void video()
{
  for (unsigned rate : {24u, 30u}) {
    Panel p;
    p.start(144);
    FakeSurface a(0x8d0000000ull, uint64_t(kSplashStride) * kPanelHeight);
    FakeSurface b(0x8e0000000ull, uint64_t(kSplashStride) * kPanelHeight);
    const auto begin = p.hw.now;
    for (unsigned n = 0; n < 2 * rate; ++n) {
      p.hw.advance(begin + n * 1000000ull / rate - p.hw.now);
      auto q = req(n % 2 ? &a : &b);
      VERIFY(p.f.request(q) == kPianoDpuFlipShown && !p.enters);
    }
    p.advance(11);
    VERIFY(p.normal() && !p.enters);
    p.advance(1);
    VERIFY(p.longScan() && p.enters == 2);
  }
}

void penAndResume()
{
  Panel p;
  p.hw.clientBits = kPianoDpuVsyncIntf0;
  p.f.writeEn(p.hw.clientBits);
  p.start(144);
  p.advance(12);
  p.line(8500);
  p.f.still.pen(true);
  VERIFY(p.longScan());
  p.advance(20);
  VERIFY(p.normal() && p.leaves == 2 && !p.cuts && p.dpu.en == kPianoDpuVsyncIntf0);
  p.f.still.pen(false);
  p.advance(11);
  VERIFY(p.normal());
  p.advance(1);
  VERIFY(p.longScan());
  p.line(7400);
  const auto end = p.hw.nextFrame;
  VERIFY(p.f.still.hold() && p.hw.now >= end && p.normal() && !p.cuts);
  p.f.still.pen(true);  // held through sleep
  p.input();
  VERIFY(p.dpu.en == kPianoDpuVsyncIntf0);
  p.live[0] = p.live[1] = 0;
  p.f.still.prepared = false;
  p.start(90);
  p.advance(15);
  VERIFY(p.normal() && p.live[0] == p.longClocks && p.live[1] == p.longClocks);
  p.f.still.pen(false);
  p.advance(12);
  VERIFY(p.longScan() && p.lines[0] == 6930);
  p.input();
  p.advance(1);
  VERIFY(p.normal() && p.elapsed[0] == 6930 && p.lines[0] == 2310 && !p.cuts);
}

// An edge between a flip's vsync enable and its flush ends the long frame, and does not begin another.
void flipLeaves()
{
  Panel p;
  p.start(120);
  p.advance(12);
  VERIFY(p.longScan());
  p.f.still.beginFlip();
  p.advance(1);
  VERIFY(p.normal() && !p.cuts);
  p.f.still.afterFlush();
  p.f.still.endFlip();
  p.advance(12);
  VERIFY(p.longScan() && !p.cuts);
}

void boundaries()
{
  Panel p;
  p.start(120);
  p.advance(12);
  p.input();
  p.f.still.still(true);  // quiet again before the pending exit
  p.advance(1);
  VERIFY(p.longScan() && !p.leaves);
  p.input();
  p.delayed = true;
  p.advance(1);
  VERIFY(p.longScan() && !p.cuts);
  p.delayed = false;
  p.advance(1);
  VERIFY(p.normal() && !p.cuts);
  p.f.vsyncOn();
  p.advance(15);
  VERIFY(p.normal() && p.f.still.vblank.idleLeft == 12);
  p.f.vsyncOff();
  p.advance(12);
  VERIFY(p.longScan());
  p.line(8000);
  p.hw.irqDead = true;
  VERIFY(p.f.still.hold() && !p.cuts && p.normal());
  p.advance(12);
  VERIFY(p.enters == 4);
}

// pad1, 12-27: at the interrupt a counter still reads the total of the long
// frame, on either link or both, for less than one line.
void lineBoundary()
{
  for (unsigned links = 1; links <= 3; ++links) {
    Panel p;
    p.start(120);
    p.advance(12);
    VERIFY(p.longScan());
    unsigned left[2] = {};
    p.hw.observeRead = [&](uint64_t pa, uint32_t v) {
      for (unsigned l = 0; l < 2; ++l)
        if (pa == intfReg(l + 1, kIntfLineCount) && left[l]) {
          --left[l];
          return p.longClocks / p.h;
        }
      return v;
    };
    p.line(5000);
    p.input();
    for (unsigned l = 0; l < 2; ++l) left[l] = links >> l & 1 ? 5 : 0;
    p.advance(1);
    VERIFY(p.normal() && p.leaves == 2 && !p.cuts);
    VERIFY(p.f.still.exits.boundary == 1 && !p.f.still.exits.late && p.f.still.exits.maxReads == 6);
    p.advance(12);
    VERIFY(p.longScan());
    for (unsigned l = 0; l < 2; ++l) left[l] = links >> l & 1 ? 5 : 0;
    VERIFY(p.f.still.hold() && p.normal() && !p.cuts);
  }
  Panel off;
  off.f.still.allowed = false;
  off.start(120);
  off.advance(40);
  VERIFY(off.normal() && !off.enters && !off.f.still.prepared);
  VERIFY(off.f.still.hold());
}

void missedEdge()
{
  for (unsigned fault = 0; fault < 3; ++fault) {
    Panel p;
    p.start(120);
    p.advance(12);
    p.line(5000);
    // The line still reports live, yet no interrupt arrives.
    p.hw.deliver = false;
    p.dpu.rightStalled = fault == 1;
    p.delayed = fault == 2;
    VERIFY(p.hw.irqLive() && p.longScan());
    VERIFY(p.f.still.hold() == (fault == 0));
    VERIFY(p.normal() == (fault == 0) && !p.cuts);
    if (fault) {
      p.dpu.rightStalled = p.delayed = false;
      VERIFY(p.f.still.hold() && p.normal() && !p.cuts);
    }
  }
}

void adaptiveSelection()
{
  Panel p;
  auto &s = p.f.still;
  p.start(120);
  VERIFY(!p.adaptive(true)); // legacy still enabled
  s.allowed = false;
  p.start(120);
  p.advance(120);
  VERIFY(p.normal() && !s.armed());
  VERIFY(p.adaptive(true) && s.adaptive && s.armed());
  for (unsigned i = 0; i < 4; ++i) {
    p.advance(idle::kAdaptiveQuietFrames - 1);
    VERIFY(p.normal());
    p.input();
  }
  p.advance(idle::kAdaptiveQuietFrames);
  VERIFY(p.longScan() && p.lines[0] == 9240);
  const unsigned idleIrqs = p.irqStarts;
  p.advance(29);
  VERIFY(idleIrqs == p.irqStarts);
  p.line(7000);
  p.input();
  VERIFY(p.longScan());
  p.advance(1);
  VERIFY(p.normal() && !p.cuts);
  VERIFY(s.sample.hz == 30 && s.sample.frames[0] == 30 && s.sample.frames[1] == 30 && s.sample.us == 30 * 33333);
  s.pen(true);
  p.advance(120);
  VERIFY(p.normal());
  s.pen(false);
  p.advance(90);
  VERIFY(p.longScan() && s.hold());
  s.resume(0, [](unsigned, unsigned) { return false; });
  VERIFY(s.adaptive && !s.armed() && p.normal());
  s.prepared = false;
  p.start(120);
  VERIFY(s.adaptive && s.armed() && p.normal());
  p.advance(90);
  VERIFY(p.longScan() && p.adaptive(false) && p.normal() && !s.adaptive);
  // A failed disable must leave the old policy able to run when both links recover.
  VERIFY(p.adaptive(true));
  p.advance(idle::kAdaptiveQuietFrames);
  p.line(5000);
  p.hw.deliver = false;
  p.dpu.rightStalled = true;
  VERIFY(!p.adaptive(false) && s.adaptive && p.longScan() && !p.cuts);
  p.dpu.rightStalled = false;
  p.hw.deliver = true;
  p.advance(1);
  VERIFY(p.normal() && s.armed() && !p.cuts);
  p.advance(idle::kAdaptiveQuietFrames);
  VERIFY(p.longScan() && p.adaptive(false) && p.normal() && !s.adaptive && !p.cuts);
  for (unsigned hz : {144u, 60u, 90u}) {
    VERIFY(p.adaptive(true));
    p.advance(90);
    VERIFY(p.longScan() && s.hold());
    p.start(hz);
    VERIFY(!s.adaptive && !s.armed() && !p.adaptive(true));
    p.advance(110);
    VERIFY(p.normal() && !p.cuts && p.lines[0] * p.h == p.pixelHz / hz);
    p.start(120);
    VERIFY(!s.adaptive && !s.armed());
  }
  for (unsigned fault = 0; fault < 3; ++fault) {
    Panel q(fault != 0);
    q.f.still.allowed = false;
    q.start(120);
    if (fault == 1) q.refuse = intfReg(2, kIntfAvrVtotal);
    if (fault == 2) q.dpu.latchNever = true;
    VERIFY(!q.adaptive(true) && !q.f.still.armed() && !q.f.still.adaptive && q.normal());
  }
  for (bool quiet : {false, true}) {
    Panel q;
    q.f.still.allowed = false;
    q.start(120);
    VERIFY(q.adaptive(true));
    if (quiet) q.advance(90);
    q.f.still.beginFlip();
    q.hw.irqDead = true;
    q.f.still.endFlip();
    VERIFY(!q.f.still.adaptive && !q.f.still.armed() && q.normal() && !q.cuts);
  }
}

void adaptiveMovies()
{
  for (unsigned fps : {24u, 25u, 30u}) {
    Panel p;
    auto &s = p.f.still;
    s.allowed = false;
    p.start(120);
    VERIFY(p.adaptive(true));
    const unsigned hz = 2 * fps;
    const unsigned before = p.dpu.flushWrites;
    // Quantize the first second to the real 120 Hz frame starts.
    for (unsigned n = 0; n <= fps; ++n) {
      if (n) p.advance(n * 120 / fps - (n - 1) * 120 / fps);
      s.shown(p.hw.now);
    }
    VERIFY(p.normal() && s.cadence.hz() == hz);
    p.service();
    p.advance(1);
    VERIFY(p.longScan() && p.live[0] == p.pixelHz / hz && p.live[1] == p.live[0]);
    VERIFY(p.lines[0] * p.h == p.pixelHz / hz && s.longClocks() == p.pixelHz / hz && p.f.bondedDirect());
    for (unsigned i = 0; i < fps; ++i) {
      p.advance(i ? 2 : 1);
      s.afterFlush();
      s.shown(p.hw.now);
      p.service();
      VERIFY(p.longScan() && s.cadence.hz() == hz);
    }
    VERIFY(p.dpu.flushWrites == before + 1);
    if (fps != 25) {
      p.line(p.base + 300);
      p.input();
      VERIFY(p.longScan());
      p.advance(1);
      VERIFY(p.normal() && !p.cuts);
    } else p.hw.advance(idle::Cadence::kExpireUs);
    p.service();
    VERIFY(p.normal() && !p.cuts && s.armed() && s.periodHz == 30);
    VERIFY(s.sample.hz == hz && s.sample.frames[0] == s.sample.frames[1] &&
           (s.sample.frames[0] * 1000000ull + s.sample.us / 2) / s.sample.us == hz);
    p.advance(idle::kAdaptiveQuietFrames);
    VERIFY(p.longScan() && p.lines[0] == 9240 && p.adaptive(false) && p.normal());
  }
  Panel p;
  VERIFY(!idle::prepareStill(p, 0, 144, 48) && !idle::prepareStill(p, 0, 120, 24));
  VERIFY(!slices::storeAllowed(intfReg(2, kIntfAvrVtotal), p.pixelHz / 48 + 1, true));
  for (bool fail : {false, true}) {
    Panel q;
    auto &s = q.f.still;
    s.allowed = false;
    q.start(120);
    VERIFY(q.adaptive(true));
    for (unsigned i = 0; i <= 24; ++i) {
      q.advance(5);
      s.shown(q.hw.now);
    }
    s.service(q.hw.now, [&](unsigned ctl, unsigned hz, unsigned target) {
      if (fail) q.refuse = intfReg(2, kIntfAvrVtotal);
      else q.input();  // touched between the cadence decision and the CTL latch
      return idle::prepareStill(q, ctl, hz, target);
    });
    q.advance(2);
    VERIFY(q.normal() && s.adaptive == !fail && s.armed() == !fail);
    q.service();
    q.advance(90);
    VERIFY(q.longScan() == !fail && !q.cuts);
  }
}

// A player with one flip in flight. Film rates are scanned twice a picture and lose none; each flip of a faster source
// has to return within its own picture, so those stay at 120 Hz.
void sourceFlips()
{
  for (unsigned fps : {24u, 25u, 30u, 48u, 50u, 60u}) {
    Panel p;
    auto &s = p.f.still;
    s.allowed = false;
    p.f.cfg.directScanout = true;
    directCrossbar(p);
    p.start(120);
    VERIFY(p.adaptive(true));
    constexpr uint64_t bytes = uint64_t(kSplashStride) * kPanelHeight;
    FakeSurface a[3] = {FakeSurface(0x8c0000000ull, bytes), FakeSurface(0x8d0000000ull, bytes), FakeSurface(0x8e0000000ull, bytes)};
    const uint64_t begin = p.hw.now;
    unsigned skipped = 0;
    uint64_t longest = 0;
    for (unsigned n = 0; n < 5 * fps; ++n) {
      const uint64_t due = begin + n * 1000000ull / fps;
      if (p.hw.now < due) p.hw.advance(due - p.hw.now);
      if (p.hw.now >= begin + (n + 1) * 1000000ull / fps) {   // the flip before took this picture's time too
        ++skipped;
        continue;
      }
      const uint64_t from = p.hw.now;
      p.hw.withIntrLock([&] { s.shown(from); });
      p.service();
      auto q = directRequest(p, &a[n % 3]);
      VERIFY(p.f.requestDirect(q) == kPianoDpuFlipShown);
      if (n > 2 * fps && p.hw.now - from > longest) longest = p.hw.now - from;
    }
    VERIFY(!skipped && longest <= (fps > 30 ? 8334 : 1000000 / fps));
    VERIFY(s.cadence.hz() == (fps > 30 ? 0 : 2 * fps) && s.longFrame() == (fps <= 30) && !p.cuts);
  }
}

void unavailable()
{
  for (unsigned problem = 0; problem < 5; ++problem) {
    Panel p(problem != 0);
    if (problem == 1) p.dpu.latchNever = true;
    if (problem == 2) p.refuse = dsiReg(1, kDsiVidCfg0);
    if (problem == 3) p.dpu.pendingFlush = 1, p.dpu.latchNever = true;
    const unsigned before = p.dpu.flushWrites;
    p.start(problem == 4 ? 30 : 120);
    p.advance(16);
    VERIFY(p.normal() && !p.enters && !p.f.still.prepared);
    VERIFY(p.dpu.flushWrites == before + (problem == 1));
  }
}

void run(const char *name, void (*fn)())
{
  const int errors = failures;
  const unsigned start = checks;
  fn();
  std::printf("still %s: %u checks, %d failures\n", name, checks - start, failures - errors);
}
#undef VERIFY
}  // namespace fullstill

static void testFullStill()
{
  using namespace fullstill;
  run("gate", gate);
  run("timings and input", modesAndInput);
  run("flip and cursor", flushAndCursor);
  run("video", video);
  run("pen and resume", penAndResume);
  run("flip leaves", flipLeaves);
  run("boundaries", boundaries);
  run("line boundary", lineBoundary);
  run("missed edge", missedEdge);
  run("adaptive selection", adaptiveSelection);
  run("adaptive movies", adaptiveMovies);
  run("source flips", sourceFlips);
  run("unavailable", unavailable);
}
