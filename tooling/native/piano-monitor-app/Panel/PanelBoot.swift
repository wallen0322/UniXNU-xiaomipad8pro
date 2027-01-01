// SPDX-License-Identifier: GPL-2.0-or-later
import Foundation

// The probe and daemon are the same ones used by Startup Disk and Piano Monitor.
// Never infer installed systems from the persisted default or a pending byte.
struct PanelBoot {
  static let minUpgradeBatteryPercent = 30
  static let byMenu = "重启平板，在开机菜单里点“选项 › 工具”，也能打开安装页面。"   // the way that needs no start flag
  static let maintConfigPaths = [
    "/Volumes/ESP/EFI/UniXNU/unixnu.toml",
    "/Volumes/EFI/EFI/UniXNU/unixnu.toml",
  ]

  let probe: any BootTargetProbing
  let request: (String, String?) -> BootFlagReply
  let maintEntryPresent: () -> Bool?
  let restartAE: () -> OSStatus

  init(probe: any BootTargetProbing,
       request: @escaping (String, String?) -> BootFlagReply,
       maintEntryPresent: @escaping () -> Bool? = PanelBoot.detectMaintEntry,
       restartAE: @escaping () -> OSStatus = { PianoRequestAERestart() }) {
    self.probe = probe
    self.request = request
    self.maintEntryPresent = maintEntryPresent
    self.restartAE = restartAE
  }

  // Returns nil when the ESP is unmounted (normal macOS state), true/false when mounted and readable.
  static func detectMaintEntry() -> Bool? {
    for path in maintConfigPaths {
      guard FileManager.default.isReadableFile(atPath: path),
            let text = try? String(contentsOfFile: path, encoding: .utf8) else { continue }
      return text.contains("maint-linux")
    }
    return nil
  }

  func snapshot() -> PianoBootState {
    let state = PianoBootState()
    state.installed = []
    let reply = request("bootflag", nil)
    state.daemon = reply.ok
    state.rawBootflag = Int32(reply.bootflag)
    guard reply.ok else { state.status = reply.error; return state }
    let flag = BootFlag.decode(reply.bootflag)
    state.pending = flag.once
    guard flag.ours else {
      state.status = BootFlag.errorText(reply.bootflag < 0 ? 6 : 4)
      return state
    }
    do {
      state.installed = Set(try probe.availableSystems().map(\.rawValue))
      state.status = "默认 · " + flag.def
    } catch {
      state.status = "启动磁盘不可用"
    }
    return state
  }

  // What would stop an update, before the question is asked.
  func checkMaintUpgradeReady(batteryPercent: Int?, hasBattery: Bool, onAC: Bool) -> String? {
    if hasBattery && !onAC, let pct = batteryPercent, pct < Self.minUpgradeBatteryPercent {
      return "电量只有 \(pct)%。先插上充电器，或者充到 30% 再更新。"
    }
    let reply = request("bootflag", nil)
    guard reply.ok || reply.bfstatus != 0 else { return "后台服务没有运行（piano-power-settings）。\(Self.byMenu)" }
    if let refused = Self.refused(reply.bfstatus) { return refused }
    if reply.bootflag < 0 { return Self.refused(Int(PS_BF_READ_FAILED.rawValue)) }
    if !BootFlag.decode(reply.bootflag).ours { return Self.refused(Int(PS_BF_FOREIGN.rawValue)) }
    if maintEntryPresent() == false { return "平板里没有安装工具（maint-linux），要插线用电脑装一次。" }
    return nil
  }

  private static func refused(_ status: Int) -> String? {
    switch status {
    case 0: return nil
    case Int(PS_BF_BAD_REQUEST.rawValue): return "后台服务太旧，还不认识这个请求（PS_BF_BAD_REQUEST）。\(byMenu)"
    case Int(PS_BF_WRITE_REFUSED.rawValue): return "系统不让改启动方式（PS_BF_WRITE_REFUSED）。\(byMenu)"
    case Int(PS_BF_FOREIGN.rawValue): return "启动方式被别的程序改过（PS_BF_FOREIGN）。\(byMenu)"
    case Int(PS_BF_READ_FAILED.rawValue): return "读不到启动方式（PS_BF_READ_FAILED）。\(byMenu)"
    default: return "\(BootFlag.errorText(status))\(byMenu)"
    }
  }

  // Asks the boot menu for the installer, once (request 11), and restarts. The installer looks for a new version and puts it on by itself.
  func performMaintUpgrade() -> String? {
    let reply = request("bootflag-set", String(BootFlag.reqOnceMaint))
    if let refused = Self.refused(reply.bfstatus) { return refused }
    guard reply.ok else { return "\(reply.error.isEmpty ? "启动方式没有改成" : reply.error)。\(Self.byMenu)" }
    let flag = BootFlag.decode(reply.bootflag)
    guard flag.ours, flag.once == BootFlag.maint else { return "启动方式写进去后核对不上，没有重启。\(Self.byMenu)" }
    let status = restartAE()
    guard status == noErr else { return "已经准备好了，但没能自动重启（\(status)）。请手动重启平板。" }
    return nil
  }

  // Return an error to the confirm dialog's caller. A cancel never restarts.
  func perform(_ id: String, persistent: Bool) -> String? {
    if id == "maint" { return performMaintUpgrade() }
    let target: StartupSystem
    let code: ps_bootflag_req
    let expected: String
    switch id {
    case "fastboot":
      // ABL's restart reason is independent of the three OS slots in bootflag.h.
      return failure(request("restart-fastboot", nil))
    case "none":
      let clear = request("bootflag-set", String(PS_BF_REQ_ONCE_CLEAR.rawValue))
      if let error = failure(clear) { return error }
      let flag = BootFlag.decode(clear.bootflag)
      return flag.ours && flag.once == nil ? nil : "取消失败 / Pending request was not cleared"
    case "android":
      target = .android
      code = persistent ? PS_BF_REQ_DEFAULT_ANDROID : PS_BF_REQ_ONCE_ANDROID
      expected = BootFlag.android
    case "macos":
      target = .macOS
      code = persistent ? PS_BF_REQ_DEFAULT_MACOS : PS_BF_REQ_ONCE_MACOS
      expected = BootFlag.macos
    case "ubuntu":
      target = .ubuntu
      code = persistent ? PS_BF_REQ_DEFAULT_UBUNTU : PS_BF_REQ_ONCE_UBUNTU
      expected = BootFlag.ubuntu
    default: return BootFlag.errorText(2)
    }
    // The confirmation may have stayed open across an ESP change.
    guard let systems = try? probe.availableSystems(), systems.contains(target) else {
      return "未检测到系统 / No longer installed · " + expected
    }
    let reply = request("bootflag-set", String(code.rawValue))
    if let error = failure(reply) { return error }
    let flag = BootFlag.decode(reply.bootflag)
    guard flag.ours, (persistent ? flag.def : flag.once) == expected else {
      return "启动请求未确认 / Boot request was not verified"
    }
    if persistent, let once = flag.once, once != expected {
      return "默认系统已保存，下次仍为 / Default saved. Still pending · " + once
    }
    if let error = failure(request("restart", nil)) {
      return "启动磁盘已保存 / Startup disk saved. " + error
    }
    return nil
  }

  private func failure(_ reply: BootFlagReply) -> String? {
    if reply.bfstatus != 0 { return BootFlag.errorText(reply.bfstatus) }
    if reply.ok { return nil }
    return reply.error.isEmpty ? "请求失败 / Request failed" : reply.error
  }
}
