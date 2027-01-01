// SPDX-License-Identifier: BSD-2-Clause-Patent
// Copyright (c) 2026, Leo Zhang. All rights reserved.
// Origin: yzddmr6/onepluspad-2pro-macos 8ba1bacd308cd8c9f370867ffa0f331450a854c4
// drivers/soc/display/Sm8750Dpu/DpuHw.h. See LICENSE.full-still-1227.
#pragma once
#include "DpuModes.h"

namespace pianodpu {
namespace idle {
constexpr unsigned kStillHz = 30;   // the bottom of Piano's stock DFPS group
constexpr uint32_t kStillClocks = modes::kPixelClockHz / kStillHz;
// Stock 120 Hz VFP group only. Both links must scan a whole number of lines.
constexpr uint32_t avrClocks(unsigned hz)
{
  return hz == kStillHz || hz == 48 || hz == 50 || hz == 60 ? uint32_t(modes::kPixelClockHz / hz) : 0;
}
constexpr bool avrPeriod(uint32_t clocks)
{
  return clocks == kStillClocks || clocks == avrClocks(48) || clocks == avrClocks(50) || clocks == avrClocks(60);
}
static_assert(avrClocks(48) == 576 * 5775 && avrClocks(50) == 576 * 5544 && avrClocks(60) == 576 * 4620);
}
constexpr uint32_t kIntfAvrMode = 0x274, kIntfAvrVtotal = 0x27c;
// INTF_CONFIG2 (sde_hw_intf_setup_timing_engine for DPU 12): the peripherals latch with the flush, and at INTF_PROG_DR_START's line.
constexpr uint32_t kIntfDynamicRefresh = 1u << 24 | 1u << 28, kIntfProgDrStart = 0x420;
constexpr uint32_t kDsiVidAvr = 1u << 29;   // VID_CFG0, Qualcomm dsi_ctrl_hw_cmn_setup_avr(): wait for a late frame
}
