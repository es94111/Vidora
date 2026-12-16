# 驗收方式

- 執行 `go test -tags 'sqlite_fts5 sqlite_json1' ./...`，檢查提示詞、子句、字幕時間及 ZIP 各檔與單檔一致。快取測試等待背景檢查結束再驗證第二次清理。
- 在 frontend 執行 `npm run test:unit -- --run` 和 `npm run build`，再回根目錄執行 `node tests/frontend/run-all.ts`。確認單檔選項保留且字幕 ZIP 不受其他下載選單影響。
- 執行 `npx --yes @redocly/cli@2.85.0 lint internal/openapi/openapi.yaml`。對照凍結契約與測試矩陣，確認 API 相容、使用者說明為繁中，且沒有將私有樣本加入版本控制。
