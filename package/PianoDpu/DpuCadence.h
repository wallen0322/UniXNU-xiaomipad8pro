// SPDX-License-Identifier: GPL-2.0-or-later
// B1b's presentation cadence (docs/drivers/dpu.md §4.1 "cadence"): portable, no kernel headers.
//   - Hist: a fixed histogram of microsecond intervals (0.25 ms buckets to 50 ms, one overflow bucket), its percentiles and the
//     coarse bands the 120 Hz analysis grades by (<=9.5 ms one 120 Hz period, 9.5-12.5, 12.5-18 two periods, 18-26, 26-35, >35 ms).
//     No allocation, no floating point in the kernel path; the report reads it once per summary period.
// DpuFlip.h (the flipper) uses it; tests/dpu_flip_host.cpp tests it.
#pragma once
#include <stdint.h>

namespace pianodpu {

struct Hist {
  static constexpr uint32_t kBucketUs = 250, kBuckets = 200;   // 0..50 ms, then the overflow bucket kBuckets
  uint32_t b[kBuckets + 1] = {};  // bucket 0 includes zero; other buckets include their upper edge
  uint64_t n = 0, sumUs = 0, maxUs = 0;
  void add(uint64_t us)
  {
    const uint64_t i = us ? (us - 1) / kBucketUs : 0;
    uint32_t &count = b[i < kBuckets ? i : kBuckets];
    if (count == UINT32_MAX) return;  // keep the aggregate count in sync with the buckets
    ++count;
    ++n;
    sumUs += us > UINT64_MAX - sumUs ? UINT64_MAX - sumUs : us;
    if (us > maxUs) maxUs = us;
  }
  void clear() { *this = Hist{}; }
  // The p-th percentile (p in per mille, 500 = median) as its bucket's upper edge in us (the maximum for the overflow bucket); 0 if
  // empty. The rank is ceil(n * p / 1000), at least 1: p999 of 10 samples is the largest.
  uint64_t pct(uint32_t perMille) const
  {
    if (!n) return 0;
    uint64_t rank = (n * (perMille < 1000 ? perMille : 1000) + 999) / 1000;
    if (!rank) rank = 1;
    uint64_t seen = 0;
    for (uint32_t i = 0; i <= kBuckets; ++i) {
      seen += b[i];
      if (seen >= rank) return i < kBuckets ? uint64_t(i + 1) * kBucketUs : maxUs;
    }
    return maxUs;
  }
  // Count through the bucket holding us. Positive edges up to 50 ms give exact counts. The overflow bucket
  // is counted once the cutoff reaches the maximum sample.
  uint64_t atMost(uint64_t us) const
  {
    if (us >= maxUs) return n;
    uint64_t c = 0;
    const uint64_t last = us ? (us - 1) / kBucketUs : 0;
    for (uint32_t i = 0; i < kBuckets && i <= last; ++i) c += b[i];
    return c;
  }
  // The six bands: <=9.5, 9.5-12.5, 12.5-18, 18-26, 26-35, >35 ms.
  void bands(uint64_t out[6]) const
  {
    static constexpr uint64_t edges[5] = {9500, 12500, 18000, 26000, 35000};
    uint64_t prev = 0;
    for (int i = 0; i < 5; ++i) {
      const uint64_t c = atMost(edges[i]);
      out[i] = c - prev;
      prev = c;
    }
    out[5] = n - prev;
  }
};

namespace idle {

// Only count GOP content swaps. Input resets the history, and duplicate
// scanouts of the same picture must never be fed back as new samples.
struct Cadence {
  static constexpr uint64_t kExpireUs = 250000;

  void reset()
  {
    next_ = count_ = rate_ = 0;
    for (auto &bits : misses_) bits = 0;
  }
  void expire(uint64_t nowUs)
  {
    if (count_ && (nowUs < last_ || nowUs - last_ >= kExpireUs)) reset();
  }
  unsigned hz() const { return 2 * rate_; }

  void shown(uint64_t nowUs)
  {
    expire(nowUs);
    if (count_ && nowUs == last_) reset();
    unsigned match = 0;
    for (unsigned i = 0; i < kRates && count_; ++i) {
      const unsigned fps = kFps[i];
      // At 120 Hz, 25 fps alternates four and five ticks. Over five
      // frames it always takes 24 ticks. Also accept even spacing
      // once the panel follows the source. Check both scales so bursts
      // with the right mean cannot be mistaken for a movie.
      const unsigned stride = fps == 25 ? 5 : 1;
      const uint32_t dt = ago(nowUs, 1);
      const bool bad = dt + kJitterUs < (120 / fps) * 1000000 / 120 ||
                       dt > ((120 + fps - 1) / fps) * 1000000 / 120 + kJitterUs ||
                       (count_ >= stride && !near(ago(nowUs, stride), stride * 1000000 / fps, kJitterUs));
      auto &bits = misses_[i];
      bits = (bits << 1) | unsigned(bad);
      if (count_ < fps || !near(ago(nowUs, fps), 1000000, 12000)) continue;

      // One second, including fractional broadcast rates. A late frame
      // can spoil its own interval, the catch-up and one later stride.
      // Allow three displaced frames, never a sustained run of misses.
      uint64_t faults = bits & ((uint64_t(1) << fps) - 1);
      if ((faults & 15) == 15) continue;
      const unsigned budget = stride == 1 ? 6 : 9;
      for (unsigned n = 0; faults && n < budget; ++n) faults &= faults - 1;
      if (!faults) match = fps;
    }
    rate_ = match;
    last_ = nowUs;
    times_[next_] = uint32_t(nowUs);
    next_ = (next_ + 1) % kHistory;
    if (count_ < kHistory) ++count_;
  }

 private:
  // Scanned twice each. A flip in a stretched frame proves itself over two
  // scans (Flipper::edgeProof), which is one picture here. 48, 50 and 60 fps
  // would be scanned once and miss every second flip: they stay at 120 Hz.
  static constexpr unsigned kFps[] = {24, 25, 30};
  static constexpr unsigned kRates = sizeof(kFps) / sizeof(kFps[0]);
  static constexpr unsigned kHistory = 30, kJitterUs = 2500;
  uint64_t last_ = 0, misses_[kRates] = {};
  uint32_t times_[kHistory] = {};
  unsigned next_ = 0, count_ = 0, rate_ = 0;

  // The oldest possible sample is < 30 * 250 ms behind us. Unsigned
  // differences therefore work even across a 32-bit microsecond wrap.
  uint32_t ago(uint64_t nowUs, unsigned frames) const
  {
    return uint32_t(nowUs) - times_[(next_ + kHistory - frames) % kHistory];
  }
  static bool near(uint32_t a, uint32_t b, uint32_t tolerance)
  {
    return a + tolerance >= b && a <= b + tolerance;
  }
};

}  // namespace idle
}  // namespace pianodpu
