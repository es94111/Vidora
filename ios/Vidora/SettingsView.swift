import SwiftUI
import UIKit

struct SettingsView: View {
    @Environment(AppModel.self) private var app
    @State private var showServer = false
    @State private var confirmSignOutEverywhere = false
    @State private var working = false

    private var push: PushManager { PushManager.shared }

    var body: some View {
        Form {
            Section("帳號") {
                LabeledContent("登入帳號", value: app.accountLabel)
                AskPromptReviewEntry()
                if let session = app.session {
                    LabeledContent("工作階段到期", value: session.expiresAt.formatted(date: .abbreviated, time: .shortened))
                }
            }
            Section {
                LabeledContent("轉錄完成通知", value: push.statusLabel)
                if app.config.canPush {
                    switch push.authorization {
                    case .notDetermined:
                        Button("開啟通知") { Task { await push.requestPermission() } }
                    default:
                        Button("前往系統設定") { openNotificationSettings() }
                    }
                }
            } header: {
                Text("通知")
            } footer: {
                Text("影片轉錄完成或失敗時通知你；通知會顯示影片標題，點一下即可開啟影片。")
            }
            Section {
                LabeledContent("伺服器", value: ServerAddress.display(app.serverURL))
                if let version = app.serverVersion {
                    LabeledContent("伺服器版本", value: version)
                }
                Button("變更伺服器") { showServer = true }
            } header: {
                Text("伺服器")
            }
            Section("App") {
                LabeledContent("版本", value: appVersion)
            }
            if app.authEnabled && app.session != nil {
                Section {
                    Button("登出", role: .destructive) {
                        Task {
                            working = true
                            await app.signOut()
                            working = false
                        }
                    }
                    Button("登出所有裝置", role: .destructive) { confirmSignOutEverywhere = true }
                } footer: {
                    Text("登出所有裝置會讓這個帳號在網頁與其他手機上的登入一併失效，並停止所有裝置的通知。")
                }
                .disabled(working)
            }
        }
        .navigationTitle("設定")
        .sheet(isPresented: $showServer) { ServerSheet() }
        .confirmationDialog("登出所有裝置？", isPresented: $confirmSignOutEverywhere, titleVisibility: .visible) {
            Button("登出所有裝置", role: .destructive) {
                Task {
                    working = true
                    await app.signOut(everywhere: true)
                    working = false
                }
            }
        }
        .task { await push.refreshAuthorization() }
    }

    private var appVersion: String {
        let info = Bundle.main.infoDictionary
        let version = info?["CFBundleShortVersionString"] as? String ?? "-"
        let build = info?["CFBundleVersion"] as? String ?? "-"
        return "\(version)（\(build)）"
    }

    private func openNotificationSettings() {
        if let url = URL(string: UIApplication.openNotificationSettingsURLString) {
            UIApplication.shared.open(url)
        }
    }
}
