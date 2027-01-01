// SPDX-License-Identifier: BSD-2-Clause-Patent
#pragma once

#include "Governor.h"
#include "Envelope.h"
#include "KnobTable.h"

namespace pianothermal::knobs {

enum CpuKnob { hot, launchClamp, perfTickMs, schedutil, fullopp, lightMhz, sustainS, perfMax, cpuKnobCount };
constexpr uint32_t kPerfTickMinMs = 4, kPerfTickMaxMs = 1000;

// acStrong, acWeak, batteryHigh, batteryAuto, lowPower, batteryLow. Owner 2026-12-15: a knob with no measured cost is on in
// every state; one with an idle or battery cost only on AC and battery High Power (launch_clamp=0: +0.33 W), per the 12-15 daily
// windows (docs/drivers/thermal.md, knob table).
constexpr Spec kCpuKnobs[cpuKnobCount] = {
  {"hot",          perf::kMinJunctionC, perf::kMaxJunctionC, {{95, 95, 95, 95, 95, 95}}},   // stock 95 C die trip in every state
  {"launch_clamp", 0, 1,                                      {{0, 0, 0, 1, 1, 1}}},
  {"perf_tick_ms", kPerfTickMinMs, kPerfTickMaxMs,              {{5, 5, 5, 5, 5, 5}}},
  {"schedutil",    0, 1,                                      {{1, 1, 1, 1, 1, 1}}},
  {"fullopp",      0, 1,                                      {{1, 1, 1, 1, 1, 1}}},
  // The clock that a core with many short runs asks for (Schedutil.h interactiveFloor). On battery the stock tablet's light load is the
  // measure: it idles at 537.6 / 844.8 MHz; 960 is the level between, the Prime cluster then stays at its lowest.
  {"light_mhz",    384, 1689,                                 {{1689, 1689, 1689, 960, 960, 960}}},
  // Seconds of full load before SustainedLoad.h's kSustainKhz holds; 0: never. Stock has those caps at all times. Here only on battery in
  // Automatic: on a charger and in High Power the speed counts, and Low Power is under them already.
  {"sustain_s",    0, 600,                                    {{0, 0, 0, 10, 0, 0}}},
  {"perf_max",     0, PerfMaxLease::kMaxSeconds,               {{0, 0, 0, 0, 0, 0}}},
};

// Room for every row at its longest, with the state (tests/knob_table_host.cpp). Not more: a kernel function has 384 bytes of stack here.
constexpr unsigned kCpuTableText = 288;

}  // namespace pianothermal::knobs
