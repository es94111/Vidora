# AI 層（PR-10b，切片 B1–B3）

PR-10b 把 `vidora/ai.py`（2,506 行）、`speech.py`、`segmentation.py`、`subtitle_layout.py`、
`languages.py`、`corrections.py`、`quality.py`、`ask_suggestions.py`、`rag.py`、
`pricing_catalog.py`、`budget.py`、`share_ai.py`、`chapters.py` 搬到 Go。為了讓每個切片都能獨立
驗收，PR-10b 再切成三塊：

| 切片 | 內容 | 狀態 |
| --- | --- | --- |
| B1 | 文字層：預算、檢索、追問正規化、字幕修正、語言選擇 | 完成 |
| B2 | 文字排版與分段：grapheme、`display_width`、`segmentation` | 完成（見 `text.md`） |
| B3 | AI Provider、轉錄、摘要、翻譯、章節 | 完成（見第 9–12 節） |

B1 與 B3 都不碰資料庫，樣本因此可以只靠產生物件固定契約；需要網路的地方一律注入 `http.Client` 與 `Script`，測試不連外、不用金鑰。

## 1. 樣本

`scripts/export_ai.py` 從 Python 模組直接算出期望值，寫出兩份樣本：

| 檔案 | 區段 | 內容 |
| --- | --- | --- |
| `internal/ai/testdata/ai.json` | `corrections`、`budget`、`rag`、`suggestions` | 7 個子區段（修正規則）＋ 3 個（預算）＋ 7 個（檢索）＋ 5 個（追問） |
| `internal/store/testdata/language.json` | `language` | `constants`、`catalogue`、`summaries`、`resolved`、`described`、`labels` |

兩份樣本都由 `--check` 當漂移守門，並由 `tests/test_go_ai.py::test_fixtures_match_python` 在
Python 測試套件裡執行。任何一邊改了行為卻沒有重跑產生器，CI 就會紅。

`export_ai.py` 用 `outcome(call)` 包住每次呼叫，回傳 `{"value": ...}` 或
`{"error": {"type": ..., "message": ...}}`。這一點很重要：`summary`／`resolve`／`describe`
在成功時回傳的是 dict，早期版本只記錯誤訊息，導致成功案例的期望值全部變成 `null`，
測試等於沒驗到。

## 2. 預算（`budget.py` → `internal/ai/budget.go`）

單次請求的字數上限。常數直接固定：

| 常數 | 值 | 意義 |
| --- | --- | --- |
| `CharsPerToken` | 4 | `len(text) / 4` 向上取整，字元數以 rune 計 |
| `FallbackBudgetTokens` | 8,000 | 長度超限重試時的縮短預算 |
| `ReservedOutputTokens` | 1,500 | 保留給模型輸出 |
| `MinUsefulTokens` | 200 | 低於此值就不再截斷，直接略過 |
| `BudgetEnv` | `VIDORA_ASK_BUDGET_TOKENS` | 覆寫來源 |

`BudgetTokens` 自 v1.58.9 起刻意偏離 Python 對照基準：`"0"`、`"not-a-number"`、空字串、未設定與
明確的 `total <= 0` 全部回 0，表示**不設上限**（`Budget.Unlimited`），所有區段全文送出，
`Total` 與 `ContextLimit` 回報 0。設定正整數時下限是 `ReservedOutputTokens + 500 = 2,000`，
所以 `VIDORA_ASK_BUDGET_TOKENS=1234` 實際是 2,000，`context_limit` 是 500。供應商回應指出
請求超過模型視窗時（`ai.IsContextOverflow`），以 `FallbackBudgetTokens` 重建縮短請求重試一次。

`Allocate` 在不設上限時保留全部區段（空白選用區段照舊不算）；有上限時先滿足必要區段（按加入
順序，超出就截斷並記 `shortened`），再按
`cues → transcript → summary → history → web` 的順序配選用區段；剩餘空間不夠 200 tokens 時
直接 `omitted`，不會產生一句被切成兩半的提示。`dropped` 依同一個順序穩定排序，未知區段名稱
排在最後（以既有順序為準），因此同一組輸入永遠得到同一份 `report`。

## 3. 檢索（`rag.py` → `internal/ai/rag.go`）

`Retrieve` 把問題切成 ASCII 詞與相鄰 CJK 二字，去掉 37 個停用詞後計分：
`score = 命中詞數 / len(query)**0.55`，整句命中再加 2 分。排序是 `score` 遞減、`start_ms`
遞增，也就是同分時先播出的片段優先，這是使用者在「相關片段」清單裡看到的順序。

`Nearby` 以毫秒半徑取同一段時間的片段；`time_ms` 不是數字時回空清單而不是報錯，因為前端
可能還沒拿到播放位置。`end_ms` 缺漏或為 0 時視為與 `start_ms` 相同。

`AnswerFromContext` 沒有命中時固定回
「我在目前匯入的字幕中找不到與這個問題相關的內容。」；有命中但呼叫端沒提供 `generate` 時，
回前 4 筆的項目清單（`• [hh:mm:ss] 翻譯或原文`）。這段文字是使用者直接看到的，因此逐字固定。

## 4. 追問建議（`ask_suggestions.py` → `internal/ai/suggestions.go`）

`QuestionKey` 是 `re.sub(r"[\W_]+", "", text.casefold())`：Python 的 `\W` 保留 CJK 與全形
字母，所以 `ＧＰＵ` 只會變成 `ｇｐｕ`，不會被刪掉。Go 端以 `unicode.IsLetter || IsDigit`
實作，兩者結果一致。

`NormalizeSuggestions` 每組最多 3 題、`seen` 跨組共用（同一題不會同時出現在「相似」與
「相關」）、長度上限 160 字，候選不足時補上 7 個固定備援問題。`ParseJSONReply` 容忍 BOM、
零寬字元與 ` ```json ` 圍欄，並在解析失敗時退回「第一個 `{` 到最後一個 `}`」；仍然失敗且
回覆看起來是純文字時，整段當作答案而不是丟棄。

## 5. 字幕修正（`corrections.py` → `internal/corrections/corrections.go`）

| 常數 | 值 |
| --- | --- |
| `MaxRules` | 200 |
| `MaxFieldLength` | 120 |
| `MaxNoteLength` | 160 |

長度以 UTF-16 code unit 計，因為那是瀏覽器 `maxlength` 的單位：`中文` 是 2、`😀` 是 2、
`𠀋` 是 2。用 rune 數會讓代理對字元通過後端卻在表單被截斷。

比對是字面、大小寫敏感，詞界只認 `[A-Za-z0-9_]`（CJK 不算詞界，所以「台積電很高」可以整段
換掉）。同一位置取最長的來源字串，不同位置取最左邊的優先，且單次不連鎖：把 `cat` 換成
`貓` 不會讓 `貓` 再被另一條規則換掉。

`Clean` 在超過 200 條時直接停在 200 條而不是報錯，讓管理員一次貼上長清單仍然可用。
`ApplyToSegments` 沒有規則時回傳淺拷貝，呼叫端不會意外改到原始字幕。

## 6. 語言選擇（`languages.py` → `internal/store/language.go`）

模式只有 `auto`、`fixed`、`candidates` 三種，各自拒絕無法履行的組合（`fixed` 必須剛好一個、
`candidates` 必須 2 到 4 個）。`auto` 一律清空 `ids`，因為 provider 會自行偵測。

`es-ES` 與 `es-MX` 共用 provider 代碼 `es`，所以 `candidate_codes` 會去重；`labels` 仍然保留
兩個地區名稱。`describe` 的 `mismatch` 只在「有偵測結果」且「偵測結果不在候選代碼內」時為
true：provider 不支援限制候選語言，與其假裝限制了，不如讓呼叫端自己判斷並提示使用者。

錯誤型別是 `LanguageSelectionError`，訊息就是介面顯示的那一句（例如
「候選語言最多 4 種。」）。`NormaliseSelectionValue` 額外接受介面送來的
`{"mode": ..., "ids": [...]}` 映射，並退回舊欄位 `languages`。

## 7. 驗證

```bash
PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_ai.py --check
PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_ai3.py --check
PATH=/opt/homebrew/bin:$PATH go test -tags 'sqlite_fts5 sqlite_json1' -count=1 \
  ./internal/ai/ ./internal/chapters/ ./internal/speech/ \
  ./internal/corrections/ ./internal/store/
.venv/bin/python -m unittest tests.test_go_ai tests.test_go_ai3
```

`internal/ai/golden_test.go` 與 `internal/corrections/golden_test.go` 共用同一份 `ai.json`，
各自只認自己的區段；`internal/store/language_golden_test.go` 讀 `language.json`。
三支測試都是「JSON 正規化後 `reflect.DeepEqual`」，避免 `map[string]any` 的 typed-nil 讓
`nil` 與 `{}` 互相誤判。

## 8. 與 Python 的刻意差異（B1）

1. `BudgetTokens` 只接受純數字字串（Python 的 `str.isdigit()` 也接受全形數字，Go 端不接受
   全形，因為環境變數不會那樣設定）。
2. `selectionItemText` 只覆蓋 JSON 會出現的型別；Python 的 `str(item or "")` 對 list／dict
   會產生 `"['a']"` 這種字串，Go 端在 `selectionStrings` 就先以「語言清單必須是陣列。」拒絕。
3. 其餘輸出一律逐字相同，包含全形引號、句號與 `、` 分隔。

## 9. B3 樣本

`scripts/export_ai3.py` 從 Python 模組算出期望值，寫出三份樣本。它與 `export_ai.py` 分開，是因為
B3 需要 **注入 `Script`**（依序回放 completion）與 **假的 HTTP client**，錄製方式不同。

| 檔案 | 區段 | 內容 |
| --- | --- | --- |
| `internal/ai/testdata/provider.json` | `constants`、`provider`（`defaults` 84、`resolve` 84、`openai_base` 63、`environment` 12、`correction_passes` 22、`transcription_protocol` 12、`vision` 8、`is_gemini`/`is_meta`/`roots` 21、`is_gemini_model`/`is_meta_model`/`is_live_model` 12、`language_map` 16、`language_from_tag` 8、`live_urls` 4、`gemini_provider` 4） | 端點、協定、環境變數、語言映射 |
| 同上 | `shaping`、`replies`、`summary`、`translate`、`correction`、`normalize` | 轉錄整形、錯誤回覆、摘要、翻譯、校正 |
| `internal/chapters/testdata/chapters.json` | `constants`、`validate` 20、`timed` 8、`chunks` 5、`parse` 13、`merged_points` 5、`normalize` 7、`generate` 5 | 章節產生流程 |
| `internal/speech/testdata/speech.json` | `constants`、`settings` 12、`normalize` 6 | 切段設定、逐字稿正規化（靜音偵測與舊切段的樣本已隨 v1.129.0 移除） |

`outcome` 只有兩種形狀：`{"value": ...}` 或 `{"error": {"type", "message", "detail"?}}`。
Go 端 `testsupport.ExpectOutcome` 只比 `message`；`detail` 由 Python 端的
`tests/test_go_ai3.py` 認欄位存在性，不逐一比對字串長度。

`chapters.generate` 與 `speech` 的樣本另外錄 `calls`（每次 completion 的 `messages` 與
`json_mode`）、`replies`（回放的內容）、`checks`（`should_stop` 被呼叫的時機）與 `progress`
（`(done, total)` 序列）。`run_generate` 用 `long_pair` 這個兩段兩萬字的字幕把 chunk budget
壓成兩塊，五個案例才真的跨 chunk。

## 10. B3 各層

| 層 | 檔案 | 內容 |
| --- | --- | --- |
| 端點 | `internal/ai/urlsplit.go` | `LoopbackHost`、`ReachableURL`（容器內的 `localhost` 換成 `host.docker.internal`） |
| 協定 | `internal/ai/protocol.go` | `NormalizeProtocol`、`ResolveProtocol`、`IsGemini`/`IsMeta`/`IsMAI`、`IsGeminiModel`/`IsMetaModel`/`IsMAIModel`/`IsMAIStreamingModel`/`IsMAIBatchModel`/`IsLiveModel`、`MetaTranscriptionURL`、`MetaLanguageName`/`MAILanguageCode`、`MAIRealtimeURLs`/`MAIBatchURL`、逾時與重試上限常數 |
| Provider | `internal/ai/provider.go` | `Provider`、`EnvironmentChatProvider`、`EnvironmentTranscriptionProvider`、`VisionAvailable`、`HasAPIKey`、`TranscriptionProtocol`、`GeminiTranscriptionProvider`、`CorrectionPasses` |
| 錯誤 | `internal/ai/errors.go` | `PlainError` 與 `CompleteFunc` 的錯誤語意 |
| 整形 | `internal/ai/shaping.go` | `DisplayWidth`、`JoinWords`、`OffsetSeconds`/`DurationSeconds`、`GeminiSegments`、`GeminiTranscript`、`MetaTranscript`、`MAITranscript`（批次 phrases／words／speaker 整形）、`LiveTokens`/`LiveWords`/`LiveTranscript`、`LiveMessage` 系列 |
| HTTP | `internal/ai/httpx.go` | `Open`（逾時、重試、`Doer` 注入）、`RetryAfter`、`HTTPErrorText` |
| 串流轉錄 | `internal/ai/live.go` | `geminiLiveTranscribe`、`geminiLiveSession`、`LiveTranscript` 工作階段：`setup`／`setupComplete`、3200 bytes PCM 影格、`audioStreamEnd`、`liveCollect` 的定稿收集、`readLiveWAV` 快路徑與 FFmpeg 轉檔 |
| MAI 串流轉錄 | `internal/ai/realtime.go` | `maiRealtimeTranscribe`、`maiRealtimeSession` 的 `session.created`／`session.update`／`session.updated`、100 毫秒 PCM 影格、停頓／秒數上限的 `input_audio_buffer.commit`、`maiCollect` 對 `delta` 累積與 `completed` 的區間對應（未完成時以累積 delta 兜底）、`MAIHTTPMessage` 握手錯誤 |
| MAI 批次轉錄 | `internal/ai/transcribe.go` | `maiBatchTranscribe` 的 Fast Transcription multipart（`definition`：`enhancedMode.model`＋`modelOptions.timestamps: "word"`＋`diarization`＋`locales`），回應交 `MAITranscript` 保留詞級時間戳記、說話者與偵測語言 |
| 翻譯 | `internal/ai/translate.go`、`internal/ai/taiwan_wording.go` | `TranslateBatch`、`TranslateTitle`、`TranslateCueBatch`、`GlossaryTerms`、`TranslationDetail`、`CleanTitleTranslation`、`Taiwanese`（譯文改用台灣用語） |
| 校正 | `internal/proofread`、`internal/ai/correct.go` | `proofread.Run`（通讀、盲審、定案、重聽、再判斷，最多 7 輪）、`proofread.NewReport`、`CorrectionUsable`、`CorrectionDictionary` |
| 摘要 | `internal/ai/summary.go` | `SearchKeywords`、`TranscriptLines`、`SplitTranscript`、`SummariseChunks`、`RenderChunkSummaries`、`RenderStructuredSummary`、`CompleteSummaryMarkdown`、`NormalizeReadingAsset`、`GenerateReadingAssets` |
| 章節 | `internal/chapters/chapters.go` | `ChapterText`、`Validate`、`TimedSegments`、`TranscriptChunks`、`ParseGeneration`、`MergedPoints`、`MergeDrafts`、`NormalizeGenerated`、`Generate` |
| 語音 | `internal/speech` | `PlanRecording`／`PlanClips`（依音量找切點，涵蓋整段錄音）、`JoinClips`（以兩段都聽到的字接合）、`Repair`（比對文字與聲音，重聽漏掉的段落）、`ClipSeconds`、`ClipWorkers`、`NormalizeClip`、`TranscribeVideo` |

`CompleteFunc`、`Provider` 與 `Script` 都是注入的：`CompleteFunc` 收一組 messages 與
`jsonMode`，回字串或錯誤。因此 `translate`/`correct`/`summary`/`chapters` 的測試不需要網路，
`speech.TranscribeVideo` 只要求 `Extract`、`Transcribe`、`ShouldStop` 三個回呼。

### 10.1 章節流程

`Generate` 的順序是：驗證 → 切 chunk → 每 chunk 前後 `check()` → `CompleteFunc` → `ParseGeneration`
→ 邊界合併（`MergedPoints` + `MergeDrafts`）→ `NormalizeGenerated` → 再 `check()`。
`check()` 的呼叫次數是契約的一部分（單 chunk 失敗 2 次、成功 4 次；兩 chunk 成功 8 次、
合併失敗 6 次），樣本把它錄成計數，Go 端逐案例比對。

### 10.2 轉錄流程

`TranscribeVideo` 先用 `SilenceRanges`/`SpeechSpans`/`ClipRanges` 切出音訊，再以
`ClipWorkers` 個 goroutine 平行處理；每個 clip 走 `Transcribe` → `NormalizeClip`。語言取
**clip 順序第一個非空偵測值**（不是最後一個），與 Python 相同。任何 clip 用盡重試後就回
`TranscriptionClipError`，其餘 clip 不再派工。

## 11. B3 驗證

```bash
PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_ai3.py --check
PATH=/opt/homebrew/bin:$PATH go test -tags 'sqlite_fts5 sqlite_json1' -count=1 \
  ./internal/ai/ ./internal/chapters/ ./internal/speech/
PATH=/opt/homebrew/bin:$PATH go test -race -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/speech/
.venv/bin/python -m unittest tests.test_go_ai3
```

golden 測試分佈：`internal/ai/provider_test.go`（27 區段）、`shaping_test.go`（13 區段）、
`replies_test.go`（4 區段）、`translate_test.go`（7）、`correct_test.go`（5）、
`summary_test.go`（10）、`internal/chapters/chapters_test.go`（8 群組、63 個樣本案例）、
`internal/speech/speech_test.go`（5 區段 + 5 個 `TranscribeVideo` 情境）。
`tests/test_go_ai3.py` 另外用 29 個測試守住「樣本存在、樣本沒過期、Go 套件真的跑過」。

## 12. 與 Python 的刻意差異（B3）

1. `speech.NormalizeClip` 回 `(segments, language, error)`，不拋例外；錯誤訊息與 Python 相同，
   呼叫端不需要 `try`。
2. `speech.TranscribeVideo` 用固定 worker 數量與 channel，而不是 `ThreadPoolExecutor`；
   取消是透過 `ShouldStop` 輪詢，不是 `Future.cancel`。
3. `TranscriptionClipError` 的訊息格式相同（`第 N 段音訊（a–b 秒）在 K 次嘗試後仍失敗：...`），
   但結尾的型別名稱由 Go 的 `errorName` 產生（例如 `errorString`），Python 端是 `RuntimeError`。
   這是唯一的字串差異，已反映在樣本與測試。
4. `chapters.MaxEvidence`、`ChunkBudget` 等原本散在函式內的常數改成具名常數；值不變。
5. chunk 大小以 **rune 數** 計（`ai.PyRuneLen`），對應 Python 的 `len(str)`；Go 的 `len(string)`
   會多算 UTF-8 位元組。
6. `vidora/speech.py` 為了錄樣本把 `_normalize_clip(start, end, transcription)` 抽成獨立函式，
   `_transcribe_clip` 只留 extract + transcribe + 呼叫它；行為不變，Python 測試全綠。
7. **唯一的第三方依賴是 `github.com/coder/websocket`。** PR-09 只搬 `GeminiLive*` 常數與
   `LiveTranscript` 系列（URL 與訊息整形），WebSocket 連線延到 PR-13 才補上：`internal/ai/live.go`
   實作 `setup` → `setupComplete` → 100 毫秒 PCM 影格 → `audioStreamEnd` → 收集定稿
   `inputTranscription` 的完整工作階段，對應 Python 的 `_gemini_live_transcribe` 系列；握手 404
   會改試下一個候選網址，其餘狀態直接回報。`-transcribe-live` 模型因此不再走錯誤路徑，
   也就不再需要 Python 的 `websockets` 套件。
