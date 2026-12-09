import Foundation
import Testing
@testable import Vidora

struct FolderDecodingTests {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try APIClient.decoder.decode(T.self, from: Data(json.utf8))
    }

    @Test func decodesActiveAndArchivedFolders() throws {
        let list = try decode(FolderList.self, """
        {"folders":[
          {"id":"f1","name":"課程","archived":false,"video_count":3,"total_duration_ms":1000},
          {"id":"f2","name":"舊資料","archived":true,"video_count":2},
          {"id":"f3","name":"","archived":0,"video_count":"4"},
          {"id":"f4","name":"整數封存","archived":1}
        ]}
        """)
        #expect(list.folders.map(\.id) == ["f1", "f2", "f3", "f4"])
        #expect(list.folders.activeFolders.map(\.id) == ["f1", "f3"])
        #expect(list.folders.archivedFolders.map(\.id) == ["f2", "f4"])
        #expect(list.folders.activeVideoTotal == 7)
        #expect(list.folders[2].displayName == "未命名資料夾")
        #expect(list.folders[3].videoCount == nil)
    }

    @Test func decodesACreatedOrUpdatedFolder() throws {
        let response = try decode(FolderResponse.self, #"{"folder":{"id":"f9","name":"新資料夾","archived":false,"video_count":0}}"#)
        #expect(response.folder.id == "f9")
        #expect(response.folder.name == "新資料夾")
        #expect(!response.folder.archived)
        #expect(response.folder.videoCount == 0)
    }

    @Test func decodesVideosWithTheirFolder() throws {
        let page = try decode(VideoPage.self, """
        {"videos":[{"id":"v1","title":"第一集","has_media":true,"folder_id":"f1","folder_name":"課程"},
                   {"id":"v2","title":"第二集","folder_id":null}],"total":2}
        """)
        #expect(page.videos.first?.folderId == "f1")
        #expect(page.videos.first?.folderName == "課程")
        #expect(page.videos.last?.folderId == nil)
        let detail = try decode(VideoDetailResponse.self, #"{"video":{"id":"v1","title":"t","folder_id":"f1"}}"#)
        #expect(detail.video.folderId == "f1")
    }

    @Test func decodesTheFolderOrderSnapshot() throws {
        let order = try decode(FolderOrder.self, """
        {"revision":7,"videos":[{"id":"b","title":"B"},{"id":"a","title":"A"}]}
        """)
        #expect(order.revision == 7)
        #expect(order.videos.map(\.id) == ["b", "a"])
        let reordered = try decode(VideoList.self, #"{"videos":[{"id":"a","title":"A"}]}"#)
        #expect(reordered.videos.map(\.id) == ["a"])
    }

    @Test func decodesAMoveAndItsUndo() throws {
        let moved = try decode(MoveResult.self, """
        {"videos":[{"id":"v1","title":"t","folder_id":"f2"}],
         "undo":{"id":"u-1","created_at":"2026-11-20T01:00:00Z","expires_at":"2026-11-21T01:00:00Z","video_count":1}}
        """)
        #expect(moved.videos.first?.folderId == "f2")
        #expect(moved.undo?.id == "u-1")
        #expect(moved.undo?.videoCount == 1)
        let nothingMoved = try decode(MoveResult.self, #"{"videos":[{"id":"v1","title":"t"}],"undo":null}"#)
        #expect(nothingMoved.undo == nil)
    }
}

struct FolderRequestTests {
    private func json<T: Encodable>(_ value: T) throws -> [String: Any] {
        let data = try APIClient.encoder.encode(value)
        return try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
    }

    @Test func moveRequestUsesTheServerKeys() throws {
        let body = try json(MoveVideosRequest(videoIds: ["v1", "v2"], folderId: "f1"))
        #expect(Set(body.keys) == ["video_ids", "folder_id"])
        #expect(body["video_ids"] as? [String] == ["v1", "v2"])
        #expect(body["folder_id"] as? String == "f1")
    }

    @Test func reorderRequestCarriesTheRevision() throws {
        let body = try json(ReorderFolderRequest(videoIds: ["b", "a"], expectedRevision: 7))
        #expect(Set(body.keys) == ["video_ids", "expected_revision"])
        #expect(body["video_ids"] as? [String] == ["b", "a"])
        #expect(body["expected_revision"] as? Int == 7)
    }
}

struct FolderNameTests {
    @Test func trimsSurroundingWhitespace() {
        #expect(FolderName.clean("  課程  \n") == "課程")
        #expect(FolderName.clean("   ").isEmpty)
    }

    @Test func limitsTheNameTo120Characters() {
        let long = String(repeating: "字", count: 130)
        #expect(FolderName.clean(long).count == 120)
        #expect(FolderName.clean(String(repeating: "a", count: 120)).count == 120)
    }
}


@MainActor
struct FolderFeedbackTests {
    @Test func appliesTheSavedOrderBeforeAnotherListRequest() {
        let model = VideoListModel(scope: VideoScope(folderID: "f1", title: "課程"))
        let ordered = (0..<44).reversed().map {
            VideoSummary(id: "v\($0)", title: "影片 \($0)", folderId: "f1")
        }
        model.applySavedOrder(ordered)
        #expect(model.loaded)
        #expect(model.total == 44)
        #expect(model.videos == Array(ordered.prefix(40)))

        model.applyMoved([VideoSummary(id: "v43", title: "影片 43", folderId: "f2")])
        #expect(model.videos.first?.id == "v42")
        #expect(model.total == 43)
    }
}
