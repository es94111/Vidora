# AI 文字層（PR-10b，切片 B1）

PR-10b 把 `vidora/ai.py`（2,506 行）、`speech.py`、`segmentation.py`、`subtitle_layout.py`、
`languages.py`、`corrections.py`、`quality.py`、`ask_suggestions.py`、`rag.py`、
`pricing_catalog.py`、`budget.py`、`share_ai.py`、`chapters.py` 搬到 Go。為了讓每個切片都能獨立
驗收，PR-10b 再切成三塊：

| 切片 | 內容 | 狀態 |
| --- | --- | --- |
| B1 | 文字層：預算、檢索、追問正規化、字幕修正、語言選擇 | 完成 |
| B2 | 文字排版與分段：grapheme、`display_width`、`segmentation` | 完成（見 `text.md`） |
| B3 | AI Provider、轉錄、摘要、翻譯、章節 | 待做 |

B1 全部是純函式，不碰網路、不碰資料庫，因此可以用產生物件而不是 mock server 來固定契約。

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
| `DefaultBudgetTokens` | 8,000 | 環境變數未設定時使用 |
| `ReservedOutputTokens` | 1,500 | 保留給模型輸出 |
| `MinUsefulTokens` | 200 | 低於此值就不再截斷，直接略過 |
| `BudgetEnv` | `VIDORA_ASK_BUDGET_TOKENS` | 覆寫來源 |

`BudgetTokens` 的規則是「非正整數等於未設定」：`"0"`、`"not-a-number"`、空字串、未設定全部
回 8,000；下限是 `ReservedOutputTokens + 500 = 2,000`，所以 `VIDORA_ASK_BUDGET_TOKENS=1234`
實際是 2,000，`context_limit` 是 500。明確傳入 `total = 0` 也走同一個下限。

`Allocate` 先滿足必要區段（按加入順序，超出就截斷並記 `shortened`），再按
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
PATH=/opt/homebrew/bin:$PATH go test -tags 'sqlite_fts5 sqlite_json1' -count=1 \
  ./internal/ai/ ./internal/corrections/ ./internal/store/
.venv/bin/python -m unittest tests.test_go_ai
```

`internal/ai/golden_test.go` 與 `internal/corrections/golden_test.go` 共用同一份 `ai.json`，
各自只認自己的區段；`internal/store/language_golden_test.go` 讀 `language.json`。
三支測試都是「JSON 正規化後 `reflect.DeepEqual`」，避免 `map[string]any` 的 typed-nil 讓
`nil` 與 `{}` 互相誤判。

## 8. 與 Python 的刻意差異

1. `BudgetTokens` 只接受純數字字串（Python 的 `str.isdigit()` 也接受全形數字，Go 端不接受
   全形，因為環境變數不會那樣設定）。
2. `selectionItemText` 只覆蓋 JSON 會出現的型別；Python 的 `str(item or "")` 對 list／dict
   會產生 `"['a']"` 這種字串，Go 端在 `selectionStrings` 就先以「語言清單必須是陣列。」拒絕。
3. 其餘輸出一律逐字相同，包含全形引號、句號與 `、` 分隔。
