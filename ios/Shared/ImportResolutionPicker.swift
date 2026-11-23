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

enum ImportResolutionChoice: Hashable, Sendable {
    case preset(ImportResolution)
    case shortEdge(Int)

    var preset: ImportResolution? {
        if case .preset(let value) = self { return value }
        return nil
    }

    var shortEdge: Int? {
        if case .shortEdge(let value) = self { return value }
        return nil
    }

    static func options(shortEdges: [Int]?) -> [Self] {
        guard let shortEdges else { return ImportResolution.allCases.map(Self.preset) }
        return shortEdges.isEmpty ? [.preset(.highest)] : shortEdges.map(Self.shortEdge)
    }

    func label(usesSourceResolutions: Bool) -> String {
        switch self {
        case .shortEdge(let pixels): "\(pixels)p"
        case .preset(.highest) where usesSourceResolutions: "自動選擇解析度"
        case .preset(let resolution): resolution.label
        }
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
    var shortEdges: [Int]? = nil
    let onChoose: (ImportResolutionChoice) -> Void

    @Environment(\.scenePhase) private var scenePhase
    @State private var countdown = ImportResolutionCountdown()
    @State private var remaining = ImportResolutionCountdown.seconds
    @State private var settled = false

    private var options: [ImportResolutionChoice] { ImportResolutionChoice.options(shortEdges: shortEdges) }

    var body: some View {
        List {
            Section {
                ForEach(options, id: \.self) { resolution in
                    Button {
                        choose(resolution)
                    } label: {
                        Text(resolution.label(usesSourceResolutions: shortEdges != nil))
                            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                            .contentShape(Rectangle())
                    }
                }
            } header: {
                Text("剩餘 \(remaining) 秒")
                    .monospacedDigit()
            } footer: {
                Text(shortEdges?.isEmpty == true
                    ? "來源未提供可確認的解析度。倒數結束時會自動開始匯入。"
                    : "倒數結束時會自動以最高解析度開始匯入。")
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
        if remaining == 0 && (!waitsForActiveScene || scenePhase == .active), let highest = options.first {
            choose(highest)
        }
    }

    private func choose(_ resolution: ImportResolutionChoice) {
        guard !settled else { return }
        settled = true
        onChoose(countdown.remaining() == 0 ? (options.first ?? resolution) : resolution)
    }
}
