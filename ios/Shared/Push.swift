import Foundation

/// Which APNs host issued this build's device token. TestFlight and App Store
/// builds are Release builds signed for production.
enum PushEnvironment {
    static var current: String {
        #if DEBUG
        return "development"
        #else
        return "production"
        #endif
    }
}

/// Where a tapped notification leads: the video whose transcription finished.
struct PushRoute: Sendable, Equatable, Hashable {
    let videoID: String
    let jobID: String?

    init(videoID: String, jobID: String?) {
        self.videoID = videoID
        self.jobID = jobID
    }

    init?(userInfo: [AnyHashable: Any]) {
        guard let videoID = userInfo["video_id"] as? String, !videoID.isEmpty else { return nil }
        self.videoID = videoID
        let jobID = userInfo["job_id"] as? String
        self.jobID = (jobID?.isEmpty ?? true) ? nil : jobID
    }
}

extension Data {
    /// APNs device tokens travel as lower-case hex.
    var hexString: String { map { String(format: "%02x", $0) }.joined() }
}
