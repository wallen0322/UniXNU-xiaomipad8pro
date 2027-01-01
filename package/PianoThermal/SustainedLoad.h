// SPDX-License-Identifier: GPL-2.0-or-later
// PianoThermal: the sustained limit (2027-01-02). Its own file, because PianoA830 compiles Perf.h too. Host-tested by tests/thermal_host.cpp.
#pragma once
#include <stdint.h>

namespace pianothermal::perf {

// The knob row sustain_s (CpuKnobs.h): after that many seconds with at least kSustainCores busy cores both clusters are held at the
// caps that the stock system has from its first step on (thermal-tgame.conf and thermal-normal.conf of OS4.0.6.0). Shorter work and one
// or two heavy threads never meet them. Measured 2027-01-02 on battery without it: six busy threads settle at 95 C with 3028 / 3502 MHz
// on average and 10.3 W, so the last tenth of the speed costs the most power there.
constexpr uint32_t kSustainKhz[2] = {2745600, 3072000};
constexpr int32_t kSustainBusy = 800;             // per mille of a core
constexpr unsigned kSustainCores = 4;
class SustainedLoad {
 public:
  // One sample: full = enough cores are busy. Gaps of up to 2 s belong to the load, a longer one ends it and the limit.
  bool tick(uint64_t nowNs, uint32_t afterS, bool full)
  {
    if (!afterS) {
      *this = {};
      return false;
    }
    if (since_ && nowNs - last_ > kGapNs) *this = {};
    if (full) {
      if (!since_) since_ = nowNs;
      last_ = nowNs;
      if (nowNs - since_ >= uint64_t(afterS) * 1000000000ull) on_ = true;
    }
    return on_;
  }
  bool on() const { return on_; }

 private:
  static constexpr uint64_t kGapNs = 2000000000ull;
  uint64_t since_ = 0, last_ = 0;
  bool on_ = false;
};

}  // namespace pianothermal::perf
