# 文字排版與分段（PR-10b，切片 B2）

PR-10b 把 Python 的文字層搬到 Go，切成三塊的切片表見 `docs/migration/ai.md`；本篇只談 **B2**：
`vidora/subtitle_layout.py`（1,599 行）與 `vidora/segmentation.py`（525 行）。

| 項目 | 說明 |
| --- | --- |
| 目標 | 播放器看到的換行位置、每行寬度、讀速警告、字幕如何切段，除第 8 節列出的刻意差異外，與移植時的 Python 逐位元組相同 |
| 不碰的東西 | 不讀資料庫、不呼叫 provider、不寫檔案；兩個模組都是純函式，輸入相同就輸出相同 |
| 等價性來源 | `scripts/export_text.py` 產生的兩份歷史樣本及九個與六個 golden 區段。後續修正的個案以第 8 節列出的 Go 回歸測試為準 |
| 影響面 | `internal/textlayout`（排版）、`internal/segmentation`（切段）；PR-11 的路由接上後才會對外 |

B2 沒有型別轉換以外的「新功能」。真正的風險是浮點數與 Unicode 的細節漂移，因此整篇的重點在
「哪些地方刻意照抄 CPython 的行為」。

## 1. 樣本

`scripts/export_text.py` 從 Python 模組直接算出期望值，寫出兩份樣本，`--check` 逐位元組比較：

| 檔案 | 區段 |
| --- | --- |
| `internal/textlayout/testdata/layout.json`（165,552 bytes） | `constants`、`policy`、`graphemes`、`widths`、`text`、`subtitle`、`segments`、`wrap`、`language_mode` |
| `internal/segmentation/testdata/segmentation.json`（15,131 bytes） | `constants`、`display_width`、`boundary_ranks`、`splits`、`cues`、`segments` |

`internal/textlayout/golden_test.go` 與 `internal/segmentation/golden_test.go` 各自只認自己的區段，
以「JSON 正規化後 `reflect.DeepEqual`」比對。`tests/test_go_text.py` 在 Python 套件裡執行
`--check` 並確認十八個 Go 測試真的跑過。

## 2. Grapheme 與寬度（`internal/textlayout/grapheme.go`）

`GraphemeClusters` 只實作排版需要的子集，不追求 UAX #29 全集：

| 規則 | 例子 |
| --- | --- |
| CR LF 成對 | `a\r\nb` → `["a", "\r\n", "b"]`，CRLF 的 `width_em` 是 0 |
| 組合字元黏在基底 | `a\u0301bc` → `["a\u0301", "b", "c"]`，邊界 `[0, 2, 3, 4]` |
| 全形／寬字元算 2 em | `你好world` = 4 |
| 變體選擇符、膚色修飾、國旗指示符、emoji tag 不外溢 | `👍🏽` = 2、`🇹🇼` = 1、`❤️` = 1 |
| 行內空白只有 `\u3000` 這類全形空白不算可見字元 | `\u3000` = 0、`a b` = 2 |

`unicode_tables.go` 是 `scripts/gen_unicode_tables.py` 掃 Python 3.12 的 `unicodedata` 產生的
壓縮區間表（東亞寬度 121 段、組合類別 192 段）。不用 `golang.org/x/text` 是刻意的：
`go.mod` 目前只有 `go-sqlcipher`，多一個相依就多一份授權與升級負擔，而這張表只依賴
Unicode 版本，重新產生即可。表頭固定寫著 `Code generated ... DO NOT EDIT.` 與
`Source: Python 3.12.14 unicodedata (Unicode 15.0.0)`。

**三個 `_is_extend` 不是同一個函式**，這是 Python 端的既有分歧，Go 端照抄：

| 模組 | 認定 | Go |
| --- | --- | --- |
| `subtitle_layout._is_extend` | combining 或 Mn/Me/**Cf** ＋ VS ＋ 膚色 ＋ tag ＋ `0x20E3` | 內部 `isLayoutExtend` |
| `segmentation._is_extend` | combining 或 Mn/Me/**Cf**（不含 VS／膚色／tag） | `IsSplitterExtend` |
| `textlayout` 的可見字元判斷 | Mn/**Mc**/Me ＋ VS ＋ 膚色 ＋ tag ＋ `0x20E3` | 內部 `isLineBreakCluster` |

`EstimateTextWidth` 的累加必須用 `pySum`：從 CPython 3.12 起，`sum()` 對 float 改用 Neumaier
補償求和，逐項 `+=` 會在第三位小數出現差異。同理，Go 在 arm64 會把 `a*b + c` 收縮成 FMA，
所以乘法與加法不可寫在同一個累加式裡。`Hello world` 的期望值 `127.60000000000001` 就是這個
機制的產物，換成一般加法會得到 `127.6`。

## 3. 顯示寬度（`internal/segmentation/segmentation.go`）

`DisplayWidth` 是**整數**且以「可見 grapheme」為單位，與 `EstimateTextWidth` 的浮點 em 不同：

| 輸入 | 值 |
| --- | --- |
| `你好` | 4 |
| `abc` | 3 |
| `你好world` | 9 |
| `ＡＢＣ`／`ａｂｃ` | 6 |
| `\u3000` | 0 |

分隔線與空白完全不算，`x\r\ny` = 2。這個值直接餵給 `SplitCue` 的 `max_width`，因此
「68 個半形字」的預設值是使用者感受到的換行長度。

## 4. 版面政策（`internal/textlayout/policy.go`）

`DefaultPolicy()` 就是播放器沒有覆寫時使用的值：

| 欄位 | 預設 | 備註 |
| --- | --- | --- |
| `font_size` | 22.0 | |
| `max_width` | 640.0 | 與 `font_size` 同一個抽象像素空間 |
| `max_lines` | 2 | 單一語言 |
| `min_duration`／`max_duration` | 1.0／7.0 | 讀速與時長的品質警告門檻 |
| `line_spacing` | 0.0 | |
| `keep_manual_breaks` | true | 使用者手動斷行優先 |
| `read_speed_limits` | `{"zh":12.0,"zh-hant":12.0,"en":20.0}` | 每秒可見 grapheme |

`PolicyFromMapping` 從 `DefaultPolicy()` 起算，**只在 key 出現時覆蓋**。這一點踩過坑：
早期版本對缺席的 key 一律寫回零值，導致只傳 `{"font_size": 40}` 的請求把 `max_width` 清成 0。
別名表只做「舊拼法 → 正式欄位」的單向對應：

`width`→`max_width`、`available_width`→`max_width`、`font`→`font_size`、`height`→`max_height`、
`height_ratio`→`max_height_ratio`、`total_max_lines`→`max_total_lines`、
`read_speed`→`read_speed_limits`、`measure`→`measure_width`。

注意 `font_px`／`line_height_px`／`spacing_px` **不是**別名，它們是各自獨立的欄位
（樣本證實 `{"font_px": 40}` 之後 `font_size` 仍是 22.0）。

`read_speed_limits` 可以是純量（所有語言共用）或 `{"zh": 12, ...}`。`limitForLanguage` 同時接受
`map[string]float64`（預設值）與 `map[string]any`（JSON 進來），而且 **key 一律 `strings.ToLower`**
——Python 是 `{str(key).lower(): float(value)}`。原本只認 `map[string]any`，結果用預設政策時
`reading_speed_exceeded` 永遠不產生。

## 5. 保護區與斷行點（`internal/textlayout/protect.go`）

斷行前先把不可分割的片段標成 locked range，排序時再排除落在线範圍內的候選點：

- 格式標籤（`{\an8}` 之類）：`protect_format_tags` 為真時整段鎖住。
- 專有名詞：`terms`／`phrases`／`names` 三組，另有 16 條內建的東亞常見詞（`DefaultCJKPhrases`）。
- 拉丁縮寫與數字：`Mr.`、`3.14` 不算句尾。
- 使用者手動斷行：`keep_manual_breaks` 為真時，`manual_breaks` 的位置一律是斷行點。

候選點依品質給分（句子結尾 > 子句 > 空白 > 硬切），`breakQuality`／`linePenalty` 決定挑哪一個。
`LayoutSubtitle` 的 `locked_ranges` 沒有值時輸出 `[]` 而不是 `null`，因為前端會直接 `.map()`。

`manual_breaks` 的輸出鍵固定是 `{"source": [...], "translated": ...}`，只有三者任一有值時才出現。
`translated` 缺席時是 JSON `null` 而不是 `[]`：呼叫端要能分辨「沒有手動斷行」與「手動斷行在第 0 個
字」。Go 端 `intsToAny(nil)` 直接回 `nil`，就是為了保住這個區別。

## 6. 讀速與時長警告（`internal/textlayout/layout.go`）

`languageQualityWarnings` 對原文與譯文各跑一次，因此 3 秒的中英字幕會得到兩條
`reading_speed_exceeded`：`zh` 13.00 > 12.00、`en` 26.00 > 20.00。訊息文字逐字固定
（`approximately 13.00 visible graphemes/second`、`configured limit of 12.00`），因為它會出現在
管理員的品質報告裡。時長警告同理：`duration_too_short` 的門檻是 1.00 秒、`duration_too_long`
是 7.00 秒，`details` 保留 `duration_seconds` 與對應的 `minimum`／`maximum`。

`NormalizeLanguageMode` 只認 `original`、`bilingual`、`translation` 三種；`" Original "` 會正規化成
`original`，其他任何值（`""`、`null`、`7`、`"auto"`）一律退回 `bilingual`。

## 7. 換行與分段（`internal/segmentation`）

`WrapLines(text, maxWidth, *WrapOptions)`：`maxWidth` 是抽象寬度，`WrapOptions` 可覆寫
`font_px`、`spacing_px`、`scale_x`、`protect_format_tags`、`language`、`protected_terms`、
`locked_ranges`、`manual_breaks`。回傳的 `[]string` 用 `\n` 接起來就是 `WrapText`。

`SplitCue(cue, maxSeconds, maxWidth)`：

| 常數 | 值 |
| --- | --- |
| `DefaultMaxSeconds` | 7.0 |
| `DefaultMaxWidth` | 68 |
| `MinPieceMS` | 200 |
| `MaxPiecesPerCue` | 200 |
| `rankPenalty` | `{0:0, 1:18, 2:26, 3:40}` |

切點只在 `boundaryRanks` 找到的邊界上，句子結尾（rank 0）零罰分、子句（rank 1／2）次之、硬切
（rank 3）最貴。切出來的片段必須連續：前一片的 `end_ms` 等於後一片的 `start_ms`，且只保留原
`id` 在第一片，其餘 `id` 為 `null`（它們是新的資料列）。`word_timings` 即使沒有內容也要是 `[]`。

`boundary_ranks` 的關鍵值：`第一句。第二句！` 是 `{"4":0,"8":0}`；`Mr. Smith went to Washington.`
只在句尾（`29`）斷，`Mr.` 的 `4` 不產生邊界；`編號 1. 第二項` 的 `3` 是 rank 2（數字不算句尾）。

`SplitSegments` 對每段呼叫 `SplitCue`，最後把 `ordinal` 從 0 重編。因此「第一段切成兩片」會得到
`ordinal` 0／1，第二段的 `id` 仍保留它原本的值——重編的只有 `ordinal`。

## 8. 與 Python 的刻意差異

1. **`unicode_tables.go` 綁定 Python 3.12 的 Unicode 15.0**。升級 Python 或 Unicode 時必須重跑
   `scripts/gen_unicode_tables.py`，否則東亞寬度判定會與產生樣本的 Python 不同。
2. **`pyInt` 需要認得 `json.Number`**。Go 從 JSON 讀進來的數字都是 `json.Number`，早期只認
   `float64`／`int`，導致 `cueTiming` 失敗、時間退化成 `[0, 1]`、`capSpans` 上限變 1，全部 cue
   都只切出一片——但每片的內容都對，測試看起來「差一點」而不像壞掉。
3. **`trimmedText` 用 rune 位移，不是 byte 位移**。`strings.TrimSpace(layout.slice(span[0], span[1]))`
   才是 Python `text[start:end]` 的語意；直接用 `layout.text[a:b]` 會把中文字切成半個字。
4. `toFloat`／`toInt` 對 bool 回 `false`（Python `float(True)` 是 1.0）。樣本未觸發此路徑，
   若日後有呼叫端傳 bool 進來再補。

5. **v1.127.0 字幕品質變更**。混排切段會保留英文單字、程式碼、數字與單位的完整性。`internal/segmentation/testdata/segmentation.json` 中這些案例已依 Go 的預期分界更新。雙語顯示分頁以可用整秒為上限，頁面等分時間，單語依各頁字寬分配時間並保留至少一秒。`internal/captions/testdata/ass_parity.json` 的分頁時間也已更新。這些個案由 `reading_test.go`、`quality_test.go` 和 `ass_test.go` 驗證，重新匯出舊 Python 樣本時須保留上述刻意差異。

## 9. 驗證

```bash
PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_text.py --check
PATH=/opt/homebrew/bin:$PATH go test -tags 'sqlite_fts5 sqlite_json1' -count=1 \
  ./internal/textlayout/ ./internal/segmentation/
.venv/bin/python -m unittest tests.test_go_text
```

`python scripts/gen_unicode_tables.py --check` 可確認 Unicode 表沒有過期。
