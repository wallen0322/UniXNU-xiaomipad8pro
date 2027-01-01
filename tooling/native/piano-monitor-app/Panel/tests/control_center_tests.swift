// SPDX-License-Identifier: BSD-2-Clause-Patent
// Host unit tests for the panel's core: 60/90/120/144 Hz mode matching and the Touch/OSK/Unlock state bridges.

import CoreGraphics
import Darwin
import AppKit

@main
struct ControlCenterTests {
  static func main() throws {
    testProMotionModeSelection()
    testTouchOskAndUnlockModels()
    print("PASS refresh presets, Touch/OSK/Unlock core")
  }

  static func testProMotionModeSelection() {
    precondition(PianoProMotionCore.nearestPreset(forRefreshHz: 60.0) == .power60)
    precondition(PianoProMotionCore.nearestPreset(forRefreshHz: 90.02) == .smooth90)
    precondition(PianoProMotionCore.nearestPreset(forRefreshHz: 119.98) == .balanced120)
    precondition(PianoProMotionCore.nearestPreset(forRefreshHz: 144.0) == .max144)
    for invalid in [0.0, -1, Double.nan, Double.infinity, 999] {
      let reading = PianoRefreshReading(configuredHz: invalid, measuredMilliHz: invalid * 1000)
      precondition(reading == PianoRefreshReading() && reading.preset == nil)
    }
    let setting = PianoRefreshReading(configuredHz: 120)
    precondition(setting.preset == .balanced120 && setting.measuredHz == nil && !setting.measurement.contains("120"))
    let still = PianoRefreshReading(configuredHz: 120, measuredMilliHz: 30_000)
    precondition(still.preset == .balanced120 && still.measuredHz == 30 && still.summary.contains("30 Hz"))
    let measured = PianoRefreshReading(measuredMilliHz: 119_980)
    precondition(measured.measurement.contains("120 Hz") && measured.preset == nil)
    precondition(PianoProMotionCore.nearestPreset(forRefreshHz: 30) == nil)
    precondition(PianoProMotionCore.nearestPreset(forRefreshHz: 100) == nil)
    let lit = "state=lit display=on armed=1 hz=120 selected_hz=120 adaptive=1"
    precondition(PianoPanelScan(lit).active == false)
    precondition(PianoPanelScan(lit + " still_armed=1").active == true)
    let manual = PianoPanelScan("state=lit display=on armed=0 hz=144 selected_hz=144 adaptive=0 still_armed=0")
    precondition(manual.active == false && manual.selectedHz == 144 && manual.hz == 144)
    var idle = PianoRefreshReading(configuredHz: 120, measuredMilliHz: 119_980)
    idle.scan = PianoPanelScan("state=still hz=30 target=120 selected_hz=120 adaptive=1 still_armed=1 display=on armed=1")
    precondition(idle.preset == .balanced120 && idle.scan.active == true && idle.current?.contains("30 Hz") == true)
    precondition(idle.measurement.contains("120 Hz") && idle.setting == "120 Hz")
    for state in ["state=off why=no worker", "state=lit display=off armed=1 hz=30", "state=lit display=on armed=0 hz=120",
                  "state=broken display=on armed=1 hz=120", "state=lit display=on armed=1 selected_hz=120 hz=nan"] {
      precondition(PianoPanelScan(state).hz == nil)
    }
    // Why a panel runs at less than the rate chosen: the pen, the size (2307 rows at 144 Hz, 2403 at "More Space"), or neither
    func why(_ hz: Double, _ chosen: Int?, _ rows: Int = 2136, _ most: Double? = 2307, pen: Bool = false) -> PianoRateReason? {
      let l = PianoProMotionCore.lowered(measuredHz: hz, chosenHz: chosen, rows: rows, mostRows: most, penInUse: pen)
      precondition(l == nil || l?.chosen.rawValue == chosen)
      return l?.reason
    }
    precondition(why(119.98, 144, pen: true) == .pen && why(119.98, 144, 2136, nil, pen: true) == .pen)
    for (inUse, hz, chosen) in [(false, 119.98, 144), (true, 119.98, 120), (true, 119.98, nil), (true, 143.9, 144), (true, 60.0, 144), (true, 119.98, 75)] as [(Bool, Double, Int?)] {
      precondition(why(hz, chosen, pen: inUse) == nil)
    }
    precondition(why(119.98, 144, 2403) == .size && why(119.98, 144, 2403, pen: true) == .size && why(90, 120, 2403, 2300) == .size)
    precondition(why(119.98, 144, 2307) == nil && why(119.98, 144, 2308) == .size)
    precondition(why(143.9, 144, 2403) == nil && why(119.98, 120, 2403) == nil && why(119.98, nil, 2403) == nil && why(119.98, 144, 2403, nil) == nil)

    let modes: [PianoDisplayModeCandidate] = [
      // 1600x1068 HiDPI (2.0x of 3200x2136)
      .init(width: 1600, height: 1068, pixelWidth: 3200, pixelHeight: 2136, refreshRate: 144.0),
      .init(width: 1600, height: 1068, pixelWidth: 3200, pixelHeight: 2136, refreshRate: 120.0),
      .init(width: 1600, height: 1068, pixelWidth: 3200, pixelHeight: 2136, refreshRate: 60.0),
      // Non-HiDPI 1600x1068 duplicate (must NOT be chosen when HiDPI 3200x2136 exists!)
      .init(width: 1600, height: 1068, pixelWidth: 1600, pixelHeight: 1068, refreshRate: 60.0),
      // Different logical scale 1280x854
      .init(width: 1280, height: 854, pixelWidth: 2560, pixelHeight: 1708, refreshRate: 120.0),
    ]
    precondition(PianoProMotionCore.selectModeIndex(
      candidates: modes,
      currentWidth: 1600, currentHeight: 1068,
      currentPixelWidth: 3200, currentPixelHeight: 2136,
      targetHz: 60
    ) == 2)
    precondition(PianoProMotionCore.selectModeIndex(
      candidates: modes,
      currentWidth: 1600, currentHeight: 1068,
      currentPixelWidth: 3200, currentPixelHeight: 2136,
      targetHz: 120
    ) == 1)
    precondition(PianoProMotionCore.selectModeIndex(
      candidates: modes,
      currentWidth: 1600, currentHeight: 1068,
      currentPixelWidth: 3200, currentPixelHeight: 2136,
      targetHz: 144
    ) == 0)
    // One button for each rate at the current size, and none for a rate only another size has.
    func presets(_ m: [PianoDisplayModeCandidate], _ w: Int, _ h: Int) -> [PianoRefreshPreset] {
      PianoProMotionCore.presets(candidates: m, currentWidth: w, currentHeight: h, currentPixelWidth: 2 * w, currentPixelHeight: 2 * h)
    }
    precondition(presets(modes, 1600, 1068) == [.power60, .balanced120, .max144])
    precondition(presets(modes, 1280, 854) == [.balanced120])
    let ninety = PianoDisplayModeCandidate(width: 1600, height: 1068, pixelWidth: 3200, pixelHeight: 2136, refreshRate: 90.0)
    precondition(presets(modes + [ninety], 1600, 1068) == [.power60, .smooth90, .balanced120, .max144])
    precondition(presets([], 1600, 1068).isEmpty)
  }

  static func testTouchOskAndUnlockModels() {
    // Touch mode: machdep.piano_touch_mode (0 = direct touch, 1 = full-screen virtual trackpad)
    precondition(PianoTouchModeBridge.sysctlName == "machdep.piano_touch_mode")
    precondition(PianoTouchMode.direct.rawValue == 0)
    precondition(PianoTouchMode.trackpad.rawValue == 1)
    precondition(PianoTouchMode.fromSysctlInt(0) == .direct)
    precondition(PianoTouchMode.fromSysctlInt(1) == .trackpad)
    precondition(PianoTouchMode.fromText("direct") == .direct)
    precondition(PianoTouchMode.fromText("trackpad") == .trackpad)
    precondition(PianoTouchMode.fromText("4") == .trackpad)
    precondition(PianoTouchMode.direct.toggled == .trackpad)
    precondition(PianoTouchMode.trackpad.toggled == .direct)

    // OSK layout mode + distributed notification userInfo contract (string "mode" + "modeName" + numeric index)
    for (mode, expectedStr, expectedIdx) in [
      (PianoOskLayoutMode.docked, "docked", 0),
      (PianoOskLayoutMode.split, "split", 1),
      (PianoOskLayoutMode.floating, "floating", 2),
    ] {
      precondition(PianoOskLayoutMode.fromText(expectedStr) == mode)
      let info = PianoOskModeBridge.notificationUserInfo(for: mode)
      precondition((info["mode"] as? String) == expectedStr)
      precondition((info["modeName"] as? String) == expectedStr)
      precondition((info["index"] as? Int) == expectedIdx)
      precondition((info["modeIndex"] as? Int) == expectedIdx)
      precondition(PianoOskLayoutMode.fromUserInfo(info) == mode)
    }
    // String "mode"/"modeName" takes precedence over numeric index so enum order ambiguity is impossible
    precondition(PianoOskLayoutMode.fromUserInfo(["mode": "floating", "index": 0]) == .floating)
    precondition(PianoOskLayoutMode.fromUserInfo(["modeName": "split", "modeIndex": 2]) == .split)
    precondition(PianoOskLayoutMode.fromNotifyState(0x100 | 0) == .docked)
    precondition(PianoOskLayoutMode.fromNotifyState(0x100 | 1) == .split)
    precondition(PianoOskLayoutMode.fromNotifyState(0x100 | 2) == .floating)

    // PianoUnlock socket probe order: /var/run/piano-unlock.sock first, fallback to /var/run/com.unixnu.piano-unlock.sock
    precondition(PianoUnlockBridge.socketPaths == [
      "/var/run/piano-unlock.sock",
      "/var/run/com.unixnu.piano-unlock.sock",
    ])
    testUnlockPrimaryAndFallbackSocketProbe()

    // Touch unlock snapshot JSON & dictionary parsing
    PianoL10n.overrideIsChinese = true
    defer { PianoL10n.overrideIsChinese = nil }
    let json = Data("{\"authdbEnabled\":true,\"pinEnabled\":true,\"patternEnabled\":false,\"defaultMode\":\"pin\"}".utf8)
    let snap = PianoUnlockSnapshot.parseJSON(json)!
    precondition(snap.isActive && snap.pinEnabled && !snap.patternEnabled)
    precondition(snap.subtitle.contains("PIN"))

    let both = PianoUnlockSnapshot.parseDictionary([
      "enabled": true,
      "hasPin": 1,
      "hasPattern": 1,
    ])
    precondition(both.isActive && both.pinEnabled && both.patternEnabled)
    precondition(both.subtitle.contains("手势"))
  }

  static func testUnlockPrimaryAndFallbackSocketProbe() {
    let dir = "/tmp/pu-\(getpid())"
    mkdir(dir, 0o700)
    defer {
      unlink("\(dir)/primary.sock")
      unlink("\(dir)/fallback.sock")
      rmdir(dir)
    }
    let primaryPath = "\(dir)/primary.sock"
    let fallbackPath = "\(dir)/fallback.sock"

    func serveOnce(at sockPath: String, reply: String) -> Thread {
      unlink(sockPath)
      let sfd = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
      precondition(sfd >= 0)
      var addr = sockaddr_un()
      addr.sun_family = sa_family_t(AF_UNIX)
      let bytes = Array(sockPath.utf8CString)
      withUnsafeMutableBytes(of: &addr.sun_path) { raw in
        for (i, c) in bytes.enumerated() { raw[i] = UInt8(bitPattern: c) }
      }
      let len = socklen_t(MemoryLayout<sockaddr_un>.size)
      let bound = withUnsafePointer(to: &addr) { ptr in
        ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { Darwin.bind(sfd, $0, len) }
      }
      precondition(bound == 0)
      precondition(Darwin.listen(sfd, 2) == 0)
      let t = Thread {
        let cfd = Darwin.accept(sfd, nil, nil)
        if cfd >= 0 {
          var req = [UInt8](repeating: 0, count: 128)
          _ = Darwin.recv(cfd, &req, req.count, 0)
          _ = reply.withCString { Darwin.send(cfd, $0, strlen($0), 0) }
          Darwin.close(cfd)
        }
        Darwin.close(sfd)
      }
      t.start()
      return t
    }

    // Case A: primary socket absent -> cleanly falls back to secondary socket
    _ = serveOnce(
      at: fallbackPath,
      reply: "{\"enabled\":true,\"pinEnabled\":false,\"patternEnabled\":true,\"defaultMode\":\"pattern\"}\n"
    )
    let fallbackSnap = PianoUnlockBridge.probe(
      socketPaths: [primaryPath, fallbackPath],
      statusFiles: [],
      plistPaths: [],
      includeHomePlist: false
    )
    precondition(fallbackSnap.isActive && !fallbackSnap.pinEnabled && fallbackSnap.patternEnabled)

    // Case B: both primary and fallback present -> probes primary first
    _ = serveOnce(
      at: primaryPath,
      reply: "{\"enabled\":true,\"pinEnabled\":true,\"patternEnabled\":false,\"defaultMode\":\"pin\"}\n"
    )
    let primarySnap = PianoUnlockBridge.probe(
      socketPaths: [primaryPath, fallbackPath],
      statusFiles: [],
      plistPaths: [],
      includeHomePlist: false
    )
    precondition(primarySnap.isActive && primarySnap.pinEnabled && !primarySnap.patternEnabled)
  }
}
