import SwiftUI

enum ImportResolution: String, CaseIterable, Encodable, Sendable {
    case highest
    case p2160 = "2160p"
    case p1440 = "1440p"
    case p1080 = "1080p"
    case p720 = "720p"
    case p480 = "480p"
    case p360 = "360p"

    var label: String {
        self == .highest ? "最高解析度" : "最高 \(rawValue)"
    }
}

struct ImportResolutionCountdown {
    static let seconds = 300
    private let deadline: ContinuousClock.Instant

    init(start: ContinuousClock.Instant = .now) {
        deadline = start.advanced(by: .seconds(Self.seconds))
    }

    func remaining(at time: ContinuousClock.Instant = .now) -> Int {
        guard time < deadline else { return 0 }
        let duration = time.duration(to: deadline).components
        return Int(duration.seconds) + (duration.attoseconds > 0 ? 1 : 0)
    }
}

struct ImportResolutionPicker: View {
    // The share extension hosts this view in UIKit, outside a SwiftUI scene.
    var waitsForActiveScene = true
    let onChoose: (ImportResolution) -> Void

    @Environment(\.scenePhase) private var scenePhase
    @State private var countdown = ImportResolutionCountdown()
    @State private var remaining = ImportResolutionCountdown.seconds
    @State private var settled = false

    var body: some View {
        List {
            Section {
                ForEach(ImportResolution.allCases, id: \.self) { resolution in
                    Button {
                        choose(resolution)
                    } label: {
                        Text(resolution.label)
                            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                            .contentShape(Rectangle())
                    }
                }
            } header: {
                Text("剩餘 \(remaining) 秒")
                    .monospacedDigit()
            } footer: {
                Text("選擇後立即開始匯入。倒數結束時會自動以最高解析度開始匯入。")
            }
        }
        .navigationTitle("選擇下載解析度")
        .navigationBarTitleDisplayMode(.inline)
        .task {
            while !Task.isCancelled && !settled {
                tick()
                guard !settled else { return }
                do {
                    try await Task.sleep(for: .seconds(1))
                } catch {
                    return
                }
            }
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { tick() }
        }
    }

    private func tick() {
        remaining = countdown.remaining()
        if remaining == 0 && (!waitsForActiveScene || scenePhase == .active) { choose(.highest) }
    }

    private func choose(_ resolution: ImportResolution) {
        guard !settled else { return }
        settled = true
        onChoose(countdown.remaining() == 0 ? .highest : resolution)
    }
}
