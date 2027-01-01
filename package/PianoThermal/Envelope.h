// SPDX-License-Identifier: GPL-2.0-or-later
// PianoThermal: the hardware safety envelope (owner 2026-11-29 13:3x: macOS draws more power than Android, so performance may be
// released beyond Android's comfort limits as long as the hardware temperatures stay safe). Portable; host-tested by
// tests/envelope_host.cpp. Three limits, each one only ever lowering a ceiling:
//
//   1. the SoC junction: step down at the configured passive trip (95 C by default, Cluster.h). High Power may recover sooner
//      with cool skin and battery.
//   2. the skin's touch safety (machdep.piano_cpufreq_skin_policy, root 0/1; boot default piano-cpufreq-skin-policy, 1): 1 = the curve
//      below as the limiting skin curve in every Energy Mode, instead of the stock comfort scenes (Perf.h SceneCaps: normal steps
//      from 37 C, nolimits at 51 C); 0 = those scenes exactly as before;
//   3. the battery (machdep.piano_cpufreq_battery_guard, root 0/1; boot default piano-cpufreq-battery-guard, 1): BatteryGuard below.
//      It lowers the CPU and the GPU only; the charge current follows the stock battery rows (charging-policy.md, section 33).
//
// The skin curve uses the enclosure-side quiet thermistor plus 2 C (Perf.h envelopeSkin). Since 2027-01-02 its steps are the CPU rows of
// the stock game scene (thermal-tgame.conf of OS4.0.6.0, read from the official package), in place of the steps of our own from 42 C:
// a tablet that runs macOS stands on a desk, and the owner wants no limit for the hand (2027-01-02). The chip (1.) and the battery (3.)
// keep theirs. The charge current gives way first: stock's wired levels start at 35 C (ChargePolicy.h piano_skin_level).
//   below 48 C: no skin cap;
//   48 C (left under 46 C): 1152 / 1017.6 MHz; bursts and boosts end here (latched at 48 C, cleared under 45 C, stock's boost limit);
//   51 C, the emergency rung (left under 49 C): 384 / 1017.6 MHz, the slowest levels. Ours: stock takes cores offline from 50 C.
// A skin fault takes 748.8 / 1017.6 MHz, as before, or the emergency rung when that holds.
#ifndef PIANO_THERMAL_ENVELOPE_H
#define PIANO_THERMAL_ENVELOPE_H
#include <sys/errno.h>
#include "Cluster.h"
#include "Perf.h"

namespace pianothermal::perf {

enum class SkinPolicy : uint8_t { comfort = 0, envelope = 1 };
inline const char *skinPolicyName(uint32_t p) { return p == 1 ? "safety envelope" : "stock comfort scenes"; }

constexpr int32_t kCoolRecoverySkinMilli = 40500;
constexpr int32_t kEnvelopeCeilingMilli = 48000;
constexpr int32_t kEnvelopeBoostLimitMilli = 48000, kEnvelopeBoostClearMilli = 45000;
constexpr Step kEnvelope0[] = {{48000, 46000, 1152000}, {51000, 49000, 384000}};
constexpr Step kEnvelope1[] = {{48000, 46000, 1017600}, {51000, 49000, 1017600}};
constexpr uint32_t kEnvelopeFaultKhz[2] = {748800, 1017600};
constexpr unsigned kEnvelopeSteps = sizeof kEnvelope0 / sizeof kEnvelope0[0];
constexpr unsigned kEnvelopeCeiling = 0;                // kEnvelope0/1[0]: the 48 C rung
static_assert(sizeof kEnvelope1 / sizeof kEnvelope1[0] == kEnvelopeSteps, "both clusters share the rungs");
static_assert(kEnvelope0[kEnvelopeCeiling].trigMilli == kEnvelopeCeilingMilli, "the ceiling rung");
inline const Step *envelopeTable(unsigned cluster) { return cluster ? kEnvelope1 : kEnvelope0; }

// One cluster's rung: -1 below the first trigger (no cap), else the rung in force; up as far as the triggers allow, down only under the
// clear point of the rung in force (Perf.h SkinCap's rule). A fault (no valid skin) takes kEnvelopeFaultKhz, or the emergency rung when
// that holds, and keeps the hysteresis.
class EnvelopeCap {
 public:
  uint32_t update(unsigned cluster, bool valid, int32_t milliC)
  {
    const Step *t = envelopeTable(cluster);
    fault_ = !valid;
    if (!valid) return khz_ = step_ > int(kEnvelopeCeiling) ? t[step_].khz : kEnvelopeFaultKhz[cluster ? 1 : 0];
    while (step_ + 1 < int(kEnvelopeSteps) && milliC >= t[step_ + 1].trigMilli) ++step_;
    while (step_ >= 0 && milliC < t[step_].clrMilli) --step_;
    return khz_ = step_ < 0 ? 0 : t[step_].khz;
  }
  uint32_t khz() const { return khz_; }
  int step() const { return step_; }
  bool fault() const { return fault_; }
  // the ceiling or the emergency rung (or a fault) holds: nothing (a pin, a burst, a floor) may lift the cluster above khz()
  bool atCeiling() const { return fault_ || step_ >= int(kEnvelopeCeiling); }

 private:
  int step_ = -1;
  uint32_t khz_ = 0;
  bool fault_ = false;
};

// ------------------------------------------------------------------------------------------------- the battery guard
// The battery's temperature: the warmest fresh reading of PianoThermal's own ADC battery thermistor (the virtual skin's battery input)
// and PianoPower's PianoCharge BatteryTempDeciC (the warmest of the two packs' gauges, that thermistor and the charger firmware's
// 0x202a: the reading the charging policy takes its battery row by), each in -40..125 C. Li-ion practice (JEITA: the standard charging range ends
// at 45 C; the stock MCA buck table lowers the float to 4060 mV and the current from 48 C and stops charging at 55 C). The guard
// reads the battery and never writes to the charger, and the charging policy never reads a CPU or GPU limit: no loop between them.
//   - warm 45 C (left under 43 C): no performance release (ac-strong -> ac-weak, battery-high -> battery-auto: no frequency floor,
//     the GPU floor with it); the launch pin keeps the skin curve's own rules;
//   - hot 48 C (left under 45 C): the Low Power cap (machdep.piano_cpufreq_lpm_cap, else the Power Saver caps) in every mode, no
//     bursts or boosts;
//   - critical 55 C (left under 50 C): the slowest levels 384 / 1017.6 MHz, no bursts or boosts (the charger stops at 55 C).
// No reading at all is never cool: the guard holds at least warm (no release) and keeps a higher level.
enum class BatteryHeat : uint8_t { normal = 0, warm = 1, hot = 2, critical = 3 };
inline bool coolJunctionRecovery(bool highPower, const Skin &skin, BatteryHeat battery)
{
  return highPower && skin.valid && skin.milliC < kCoolRecoverySkinMilli && battery == BatteryHeat::normal;
}

// Additional SETs share the cool recovery envelope. The selected profile
// alone cannot establish external power, battery health or valid sensors.
inline bool allowTopRetry(PerfMaxOptions options, bool lease, PowerSource measured, PowerState state, bool dark,
                          bool coolRecovery, bool batteryGuard, const ThermalInput &thermal)
{
  return (options.bits & PerfMaxOptions::kRetryTop) && lease && measured == PowerSource::external &&
      state == PowerState::acStrong && !dark && coolRecovery && batteryGuard &&
      thermal.valid && !thermal.cut && thermal.hotExcessDeci < 0;
}

// kMaxJunctionC is the stock CPU die trip: the stock DT binds each cluster's cpufreq cooling device to its cpu-*-* zones at 95 C with
// 8 C hysteresis (step_wise, 4 ms passive polling; android-ref root/rootcap/05-live.dtb, smooth-1220 round 7). Die limits are stock
// and never relaxed (owner): no power state, boot argument or sysctl may set the CPU ceiling above it. The 105 C of the mainline board
// table (Tsens.h) is the stock thermal-HAL node, which has no kernel cooling binding.
constexpr int kMinJunctionC = 85, kMaxJunctionC = 95;

inline int cpuHotWriteError(bool root, int hotC)
{
  if (!root) return EPERM;
  return hotC < kMinJunctionC || hotC > kMaxJunctionC ? EINVAL : 0;
}

inline ClusterTrips junctionEnvelope(ClusterTrips trips, bool highPowerEnvelope, const Skin &skin, BatteryHeat battery)
{
  trips.coolRecovery = coolJunctionRecovery(highPowerEnvelope, skin, battery);
  return trips;
}

inline const char *batteryHeatName(BatteryHeat h)
{
  return h == BatteryHeat::critical ? "critical" : h == BatteryHeat::hot ? "hot" : h == BatteryHeat::warm ? "warm" : "normal";
}
constexpr int32_t kBatteryTrigMilli[4] = {0, 45000, 48000, 55000}, kBatteryClearMilli[4] = {0, 43000, 45000, 50000};
constexpr uint32_t kBatteryCriticalMhz[2] = {384, 1017};

// The warmest fresh pack reading in milli-C. Return its source: 1 ADC, 2 PianoPower, 3 tied, 0 missing.
inline unsigned batteryTemp(bool adcValid, int32_t adcMilli, bool chargeValid, int32_t chargeMilli, int32_t &out)
{
  const bool a = adcValid && adcMilli >= -40000 && adcMilli <= 125000, c = chargeValid && chargeMilli >= -40000 && chargeMilli <= 125000;
  if (!a && !c) return false;
  out = a && c ? (adcMilli > chargeMilli ? adcMilli : chargeMilli) : a ? adcMilli : chargeMilli;
  return unsigned(a && adcMilli == out) | (unsigned(c && chargeMilli == out) << 1);
}

class BatteryGuard {
 public:
  BatteryHeat update(bool valid, int32_t milliC)
  {
    unknown_ = !valid;
    unsigned l = unsigned(level_);
    if (!valid) {
      if (l < unsigned(BatteryHeat::warm)) l = unsigned(BatteryHeat::warm);
    } else {
      while (l < 3 && milliC >= kBatteryTrigMilli[l + 1]) ++l;
      while (l > 0 && milliC < kBatteryClearMilli[l]) --l;
    }
    return level_ = BatteryHeat(l);
  }
  BatteryHeat level() const { return level_; }
  bool unknown() const { return unknown_; }

 private:
  BatteryHeat level_ = BatteryHeat::normal;
  bool unknown_ = false;
};

// warm and above: no performance release
inline PowerState batteryDemoted(PowerState s, BatteryHeat h)
{
  if (h == BatteryHeat::normal) return s;
  if (s == PowerState::acStrong) return PowerState::acWeak;
  if (s == PowerState::batteryHigh) return PowerState::batteryAuto;
  return s;
}
inline bool batteryHoldsBoosts(BatteryHeat h) { return h >= BatteryHeat::hot; }
// At warm and above both performance floors go away. The pack GPU ladder has a separate ceiling.
inline GpuPowerState gpuPowerStateGuarded(PowerState s, BatteryHeat h, bool highPower = false)
{
  return gpuPowerState(batteryDemoted(s, h), highPower && h == BatteryHeat::normal);
}
// The guard's cap for one cluster in MHz (0 none; the caller's capKhz admits the whole MHz): hot = the Low Power cap (lpmP / lpmE;
// with the switch 0 the Power Saver caps saverP / saverE), critical = the slowest levels.
inline uint32_t batteryCapMhz(unsigned cluster, BatteryHeat h, uint32_t lpmP, uint32_t lpmE, uint32_t saverP, uint32_t saverE)
{
  if (h == BatteryHeat::critical) return kBatteryCriticalMhz[cluster ? 1 : 0];
  if (h == BatteryHeat::hot) return lpmP ? (cluster ? lpmP : lpmE) : (cluster ? saverP : saverE);
  return 0;
}

// The skin limits of one decision under the selected policy: the step cap (0 none), the boost latch's points.
struct SkinLimits {
  uint32_t stepKhz;
  int32_t boostLimitMilli, boostClearMilli;
};
inline SkinLimits skinLimits(bool envelope, const EnvelopeCap &env, const SceneCaps &scene, Scene s)
{
  if (envelope) return SkinLimits{env.khz(), kEnvelopeBoostLimitMilli, kEnvelopeBoostClearMilli};
  const SceneTable t = sceneTable(s);
  return SkinLimits{scene.khz(s), t.boostLimitMilli, t.boostClearMilli};
}

}  // namespace pianothermal::perf

#endif
