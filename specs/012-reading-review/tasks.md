# 驗收方式

- 執行 `go test -tags 'sqlite_fts5 sqlite_json1' ./...` 和同標籤的 `go vet`。驗證短句補送、複審回退、跨段詞組、不同講者、時間與原始資料保護。
- 在 frontend 執行 lint、兩種型別檢查、build 及單元測試。從根目錄執行 `node tests/frontend/run-all.ts`。核對額外輪數預設為零，選兩輪時傳送數字。
- 使用 Redocly CLI 檢查 OpenAPI。以兩份本機字幕離線重建下載檔，檢查內容、時間順序和 ZIP 完整性。模型實際語感須另以使用者選用的服務驗收。
