import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

struct AudioBackgroundArtwork: View {
    let path: String
    @Environment(AppModel.self) private var app
    @State private var image: UIImage?

    var body: some View {
        GeometryReader { proxy in
            ZStack {
                Color(red: 0.086, green: 0.13, blue: 0.19)
                if let image {
                    Image(uiImage: image)
                        .resizable()
                        .scaledToFill()
                        .frame(width: proxy.size.width, height: proxy.size.height)
                        .clipped()
                }
            }
        }
        .task(id: path) {
            image = nil
            guard !path.isEmpty, let data = try? await app.client.backgroundImage(path),
                  !Task.isCancelled else { return }
            image = UIImage(data: data)
        }
    }
}

struct AudioTransportControls: View {
    let player: PlayerController
    let onBackgrounds: () -> Void

    @State private var position = 0.0
    @State private var dragging = false
    @State private var rate = 1.0

    var body: some View {
        VStack(spacing: 2) {
            Slider(value: Binding(get: {
                dragging ? position : Double(player.currentMs)
            }, set: {
                position = $0
                if !dragging { player.seek(to: Int($0), play: player.isPlaying) }
            }), in: 0...Double(max(1, player.durationMs)), onEditingChanged: { editing in
                if editing { position = Double(player.currentMs) }
                if !editing { player.seek(to: Int(position), play: player.isPlaying) }
                dragging = editing
            })
            .disabled(player.durationMs <= 0)
            .accessibilityLabel("播放位置")
            HStack {
                Button {
                    player.isPlaying ? player.pause() : player.resume()
                } label: {
                    Image(systemName: player.isPlaying ? "pause.fill" : "play.fill")
                        .frame(minWidth: 44, minHeight: 32)
                }
                .accessibilityLabel(player.isPlaying ? "暫停" : "播放")
                Text(TimeFormat.clock(player.currentMs))
                    .monospacedDigit()
                    .font(.footnote)
                Spacer()
                Menu {
                    ForEach([0.75, 1, 1.25, 1.5, 2], id: \.self) { value in
                        Button("\(value.formatted())×") {
                            rate = value
                            player.setRate(value)
                        }
                    }
                } label: {
                    Text("\(rate.formatted())×")
                }
                .accessibilityLabel("播放速度")
                Button(action: onBackgrounds) {
                    Label("背景圖", systemImage: "photo")
                }
                .accessibilityIdentifier("audio-background-picker")
            }
        }
        .padding(.horizontal)
        .padding(.vertical, 4)
    }
}

struct AudioBackgroundPicker: View {
    let videoID: String
    let current: AudioBackground
    let onApply: (AudioBackground) -> Void

    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var items: [AudioBackground] = []
    @State private var selection: AudioBackground?
    @State private var category = "landscape"
    @State private var defaultID = ""
    @State private var reset = false
    @State private var busy = false
    @State private var error: String?
    @State private var pickedPhoto: PhotosPickerItem?
    @State private var pickingFile = false
    private let categories = [("landscape", "風景"), ("technology", "科技"),
                              ("space", "太空"), ("fantasy", "奇幻"), ("personal", "個人圖庫")]

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    if let selection {
                        AudioBackgroundArtwork(path: selection.imageUrl)
                            .aspectRatio(16 / 9, contentMode: .fit)
                            .clipShape(.rect(cornerRadius: 12))
                        if !selection.name.isEmpty { Text(selection.name).font(.headline) }
                    }
                    ScrollView(.horizontal) {
                        HStack {
                            ForEach(categories, id: \.0) { item in
                                Button(item.1) { category = item.0 }
                                    .buttonStyle(.bordered)
                                    .tint(category == item.0 ? .accentColor : .secondary)
                                    .accessibilityAddTraits(category == item.0 ? .isSelected : [])
                            }
                        }
                    }
                    .scrollIndicators(.hidden)
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 128), spacing: 10)], spacing: 10) {
                        ForEach(items.filter { $0.category == category }) { image in
                            Button {
                                selection = image
                                reset = false
                            } label: {
                                VStack(alignment: .leading, spacing: 4) {
                                    AudioBackgroundArtwork(path: image.thumbnailUrl)
                                        .aspectRatio(16 / 9, contentMode: .fit)
                                        .clipShape(.rect(cornerRadius: 7))
                                    Text(image.name).font(.caption).foregroundStyle(.primary)
                                }
                                .padding(4)
                                .background(selection?.id == image.id ? Color.accentColor.opacity(0.18) : .clear,
                                            in: .rect(cornerRadius: 10))
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(selection?.id == image.id ? .isSelected : [])
                        }
                    }
                    if category == "personal", !items.contains(where: { $0.category == "personal" }), !busy {
                        Text("上傳的圖片會保存在這裡。").foregroundStyle(.secondary)
                    }
                    HStack {
                        PhotosPicker(selection: $pickedPhoto, matching: .images) {
                            Label("照片", systemImage: "photo")
                        }
                        Button { pickingFile = true } label: { Label("檔案", systemImage: "folder") }
                        Spacer()
                        Button("還原預設") {
                            if let item = items.first(where: { $0.id == defaultID }) {
                                selection = item
                                category = item.category
                                reset = true
                            }
                        }
                        .disabled(defaultID.isEmpty)
                    }
                    .buttonStyle(.bordered)
                    .disabled(busy)
                    if busy { ProgressView() }
                    if let error { Text(error).foregroundStyle(.red) }
                }
                .padding()
            }
            .navigationTitle("背景圖")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("關閉") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("套用") { Task { await apply() } }
                        .disabled(busy || selection == nil)
                }
            }
            .fileImporter(isPresented: $pickingFile, allowedContentTypes: [.jpeg, .png, .webP]) { result in
                switch result {
                case .success(let file):
                    Task { await importFile(file) }
                case .failure(let error):
                    self.error = app.message(for: error)
                }
            }
            .onChange(of: pickedPhoto) { _, photo in
                if let photo { Task { await importPhoto(photo) } }
            }
            .task { await load() }
        }
    }

    private func load() async {
        selection = current
        category = current.category
        busy = true
        defer { busy = false }
        do {
            let result = try await app.client.audioBackgrounds()
            items = result.presets + result.personal
            defaultID = result.defaultId
            selection = items.first(where: { $0.id == current.id }) ?? current
        } catch {
            self.error = app.message(for: error)
        }
    }

    private func importFile(_ file: URL) async {
        let access = file.startAccessingSecurityScopedResource()
        defer { if access { file.stopAccessingSecurityScopedResource() } }
        await upload(filename: file.lastPathComponent) {
            let size = try file.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0
            guard (1...8 * 1024 * 1024).contains(size) else { throw CocoaError(.fileReadTooLarge) }
            return try Data(contentsOf: file)
        }
    }

    private func importPhoto(_ photo: PhotosPickerItem) async {
        defer { pickedPhoto = nil }
        await upload(filename: "照片.jpg") {
            guard let data = try await photo.loadTransferable(type: Data.self), let image = UIImage(data: data) else {
                throw CocoaError(.fileReadCorruptFile)
            }
            let scale = min(1, 1600 / max(image.size.width, image.size.height))
            let size = CGSize(width: image.size.width * scale, height: image.size.height * scale)
            let format = UIGraphicsImageRendererFormat()
            format.scale = 1
            let rendered = UIGraphicsImageRenderer(size: size, format: format).image { _ in
                image.draw(in: CGRect(origin: .zero, size: size))
            }
            guard let jpeg = rendered.jpegData(compressionQuality: 0.9) else { throw CocoaError(.fileWriteUnknown) }
            return jpeg
        }
    }

    private func upload(filename: String, data: () async throws -> Data) async {
        guard !busy else { return }
        busy = true
        error = nil
        defer { busy = false }
        do {
            let image = try await app.client.uploadBackground(data(), filename: filename)
            items.insert(image, at: 0)
            selection = image
            reset = false
            category = "personal"
        } catch {
            self.error = app.message(for: error)
        }
    }

    private func apply() async {
        guard !busy, let selection else { return }
        busy = true
        error = nil
        defer { busy = false }
        do {
            let applied = try await app.client.applyAudioBackground(reset ? "" : selection.id, videoID: videoID)
            onApply(applied.category == "personal" ? selection : applied)
            dismiss()
        } catch {
            self.error = app.message(for: error)
        }
    }
}
