// SPDX-License-Identifier: BSD-2-Clause-Patent AND MIT
// Copyright (c) 2026, UniXNU contributors. All rights reserved.
// Copyright (c) 2026 erhai-face contributors (MIT: the pill's size, place and motion; see NOTICE)
//
// The service offers only the checks that are enabled for this lock. The PIN pad stays usable during either check.

import AppKit
import SwiftUI

@MainActor final class PianoFaceHudModel: ObservableObject {
    enum State: Int32 {
        case off, ready, looking, matched, fingerReady, bothReady, fingerReading, fingerRetry, bothRetry
        var face: Bool { self == .ready || self == .bothReady || self == .bothRetry }
        var finger: Bool { self == .fingerReady || self == .bothReady || self == .fingerRetry || self == .bothRetry }
        var retry: Bool { self == .fingerRetry || self == .bothRetry }
    }
    @Published var state = State.off
}

struct PianoFaceHud: View {
    @ObservedObject var model: PianoFaceHudModel
    let look: () -> Void
    let scan: () -> Void
    @State private var bright = false

    private var chinese: Bool { Locale.preferredLanguages.first?.hasPrefix("zh") ?? true }   // the PIN pad is Chinese

    var body: some View {
        ZStack {
            switch model.state {
            case .off:
                EmptyView()
            case .ready, .fingerReady, .bothReady, .fingerRetry, .bothRetry:
                HStack(spacing: 8) {
                    if model.state.face {
                        Button(action: look) {
                            Image(systemName: "face.dashed").frame(width: 44, height: 40).contentShape(Capsule())
                        }
                        .background(Capsule().fill(.black.opacity(0.28)))
                        .accessibilityLabel(chinese ? "用面容解锁" : "Unlock with your face")
                    }
                    if model.state.finger {
                        Button(action: scan) {
                            HStack(spacing: 5) {
                                Image(systemName: "touchid")
                                if model.state.retry {
                                    Text(chinese ? "重试" : "Retry").font(.system(size: 14, weight: .medium))
                                }
                            }
                            .frame(width: model.state.retry ? 92 : 44, height: 40)
                            .contentShape(Capsule())
                        }
                        .background(Capsule().fill(.black.opacity(0.28)))
                        .accessibilityLabel(chinese ? "用指纹解锁" : "Unlock with your fingerprint")
                    }
                }
                .font(.system(size: 19, weight: .medium))
                .foregroundStyle(.white.opacity(0.9))
                .buttonStyle(.plain)
                .focusEffectDisabled()
            case .looking, .fingerReading, .matched:
                HStack(spacing: 8) {
                    Image(systemName: model.state == .matched ? "checkmark" : model.state == .fingerReading ? "touchid" : "face.dashed")
                        .font(.system(size: 17, weight: .semibold))
                        .opacity(model.state == .matched || bright ? 1 : 0.35)
                        .animation(.easeInOut(duration: 0.55).repeatForever(), value: bright)
                    Text(model.state == .matched ? (chinese ? "验证中" : "Signing in") :
                         model.state == .fingerReading ? (chinese ? "轻触指纹键" : "Touch sensor") : (chinese ? "请看屏幕" : "Look here"))
                        .font(.system(size: 15, weight: .medium))
                }
                .foregroundStyle(.white)
                .frame(width: 156, height: 40)
                .background(Capsule().fill(.black.opacity(0.82)))
                .transition(.scale(scale: 0.3, anchor: .top).combined(with: .opacity))
                .onAppear { bright = true }
                .onDisappear { bright = false }
                .accessibilityElement(children: .combine)
            }
        }
        .frame(width: PianoFaceHudView.size.width, height: PianoFaceHudView.size.height, alignment: .top)
        .animation(.spring(response: 0.45, dampingFraction: 0.75), value: model.state)
    }
}

// Only as large as the pill, so it takes no touch from the keys below it.
@objc(PianoFaceHudView) public final class PianoFaceHudView: NSView {
    static let size = NSSize(width: 160, height: 44)
    private let model = PianoFaceHudModel()

    init(look: @escaping () -> Void, scan: @escaping () -> Void) {
        super.init(frame: NSRect(origin: .zero, size: Self.size))
        let hosting = PianoFirstTouchHostingView(rootView: PianoFaceHud(model: model, look: look, scan: scan))
        hosting.sizingOptions = []
        hosting.frame = bounds
        hosting.autoresizingMask = [.width, .height]
        hosting.appearance = NSAppearance(named: .darkAqua)
        addSubview(hosting)
    }
    required init?(coder: NSCoder) { nil }

    public override func hitTest(_ point: NSPoint) -> NSView? { model.state.face || model.state.finger ? super.hitTest(point) : nil }
    func set(_ state: Int32) { model.state = .init(rawValue: state) ?? .off }
}

@_cdecl("PianoCreateFaceHud")
@MainActor public func PianoCreateFaceHud(_ look: @escaping @convention(block) () -> Void,
                                         _ scan: @escaping @convention(block) () -> Void) -> Unmanaged<NSView> {
    Unmanaged.passRetained(PianoFaceHudView(look: look, scan: scan))
}

@_cdecl("PianoSetFaceHud")
@MainActor public func PianoSetFaceHud(_ view: NSView, _ state: Int32) {
    (view as? PianoFaceHudView)?.set(state)
}
