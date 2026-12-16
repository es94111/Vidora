# 驗收清單

- [x] 核對繁體文件、OpenAPI、端點清單和影片詳情測試資料。
- [x] 測試缺少字詞時間、短音節、中英混用、跨批語境和多義詞。
- [x] 核對播放、閱讀、字幕下載及可匯回的 JSON 資料。
- [x] 以 Go 測試、前端測試及契約檢查驗證既有行為。

## 發版前複審

- [x] 點擊 Vue 字幕編輯器的原文、譯文與來源按鈕，確認時間標示及編輯表單的原始時間。兩版皆驗證合併譯文與同來源獨立譯文各自的跳轉位置。

- [x] 以 Go 驗證短尾段、混合毫秒時間與中英半句。舊版播放器以編譯後的播放回呼驗證資料載入、編輯失效與重新載入，Vue 以字幕狀態測試驗證。
- [x] 核對舊 ASS 中因百分之一秒精度而共用起點的連續字幕，驗證單一與多個原文片段的譯文定位，並確認不同講者、非量化形態的重疊及中間有空檔的片段不會一起挪動。
- [x] 驗證文字 ZIP 保留逐句時間，JSON v2 仍可回存。
- [x] 確認影片詳情的字幕欄位通過 OpenAPI 方言與合成資料驗證。

## 重現方式

在專案根目錄執行下列指令。前端使用專案鎖定的相依套件，整合測試需有 FFmpeg。

```sh
go test -tags 'sqlite_fts5 sqlite_json1' -count=1 -timeout 600s ./...
npx --yes @redocly/cli@2.85.0 lint internal/openapi/openapi.yaml
(cd frontend && npm run typecheck && npm run typecheck:vue && npm run test:unit -- --run && npm run build)
node tests/frontend/run-all.ts
# 查看逐項驗收輸出
(cd frontend && npm run test:unit -- --run ../tests/vue/captions/subtitle-editor-mutations.test.ts --reporter=verbose)
go test -tags 'sqlite_fts5 sqlite_json1' -count=1 -v ./internal/web ./internal/ai ./internal/segmentation ./internal/captions -run '^Test(CaptionTimelineContract|OpenAPICaptionTimeline|ChineseWholePhraseTranslation|SparseChineseWordTimes|TaiwanTermCoverage|TaiwanCorrectionAndReview|ShortChineseTail|BundleOriginalTimestamps|ReadableTimeline|MixedCollapsedTimes|LegacyChineseGroupKeepsBothSourceIDs|ShortAlignedBoundary|ReimportedASSClock)$'
go test -count=10 -v ./internal/media -run '^TestDescribeInconclusiveProbeGraceThenEncodeFallback$'
node -e 'console.log(JSON.stringify({schema:require("./tests/frontend/fixtures/captions-schema.json"),normalisationCases:require("./tests/frontend/fixtures/captions-normalisation.json")}))' | node tests/frontend/captions-harness.ts
```

[驗收輸出](../../docs/migration/test-matrix.md#中文轉錄及字幕修復)列出個別測試結果。影片詳情測試使用合成舊稿。原始第一句在 1 毫秒結束，播放器應在 6 秒結束，兩種 JSON 下載仍為 1 毫秒。
