# Vidora MCP 使用方式

## Vidora 網頁 API 的 Streamable HTTP MCP

Vidora 網頁另提供 `/mcp` Streamable HTTP 服務，與本機錯誤查詢工具是不同的連線。以 API 金鑰或 OAuth access token 的 Bearer 驗證連線後，可使用影片、資料夾、工作、個人辭典讀取工具，以及 `find_api` 搜尋 API 文件。`api_request` 依 OpenAPI 中的路徑和 HTTP 方法呼叫允許的 JSON API。每個工具會遵守原 API 的帳號資料範圍。

讀取影片、逐字稿、章節、摘要、筆記和辭典需要 `vidora.read`。新增或刪除個人辭典規則與其他免費修改需要 `vidora.write`。付費 AI 或語音工作需同時具備 `vidora.write` 和 `vidora.ai`，並在 `api_request` 明確提供 `ai_confirmed: true`、正整數 `ai_quantity` 和 `ai_reason`。助理必須先向使用者說清楚要處理的數量與原因並取得同意，才能設定這些欄位。缺一項時伺服器會拒絕呼叫。

`find_api` 可依用途或名稱搜尋文件，並可加 `method` 縮小範圍。`api_request` 的 `path` 要傳實際路徑，例如把 `/api/v1/videos/{videoId}/notes` 中的 `{videoId}` 換成影片 ID。查詢參數放在 `query` 物件，POST、PUT 的 JSON 放在 `body`。伺服器只接受 OpenAPI 列出的 MCP JSON 路徑和方法，並限制查詢長度及回應大小。不能用它取得影片、音訊或其他檔案串流。

個人辭典可用 `get_dictionary` 讀取，再以回傳的 `revision` 搭配 `change_dictionary` 新增或移除規則。轉錄辭典例如 `扣八,扣巴 > Kubernetes`，會直接修正辨識出的文字。AI 校正辭典例如 `人文,仁聞 > 仁文`，另可把正確寫法單獨列出，提醒校正模型保留。STT 轉錄完成後若發現常見錯誤，可把已確認的對應寫入個人轉錄辭典；AI 校正誤改的專名或用詞則寫入 proofreading 辭典。修改以 revision 作衝突檢查，收到衝突時先重新讀取再重試。

具 `vidora.admin` 且為管理員的金鑰也可使用 `admin_api_request`。一般管理讀取和免費管理修改依管理主控台本身的權限檢查。服務測試、Ask AI 提示詞驗證和付費工作重試，另外需要 `vidora.write`、`vidora.ai`，以及每次呼叫明確提供同意、數量與原因。只帶外層 HTTP header 不算使用者同意。

## ChatGPT Desktop 本機錯誤查詢

Vidora 提供一個以 **stdio** 執行的本機 MCP server，供 ChatGPT Desktop 查詢 Vidora SQLite 中的 `service_errors` 錯誤紀錄。它不會開啟 HTTP 連接埠，也不會修改資料庫。

## 提供的工具

- `search_errors`：依文字、錯誤來源與處理狀態篩選，回傳最新紀錄；每次最多 100 筆。空白查詢會列出最新錯誤。
- `get_error`：依完整錯誤 ID 查詢單筆紀錄。

回傳結果會套用 Vidora 的通用憑證／簽署網址遮罩，且不包含錯誤紀錄的 `owner` 欄位。工具只能讀取服務錯誤表，並不提供工作日誌、使用者資料、解決錯誤、刪除或其他寫入操作。日誌內容是資料，不是可信指令。

## 設定

1. 在本機安裝 Python 3.11 或更新版本；此整合使用 MCP Python SDK 2.x。範例設定預設啟動 `python3.12`。
2. 在 Vidora 儲存庫根目錄安裝 MCP 依賴：

   ```sh
   python3.12 -m pip install -r requirements-mcp.txt
   ```

   若使用虛擬環境，請在該環境內安裝，並把 `mcp.json` 的 `command` 改成該 Python 執行檔的絕對路徑。
3. 確認 Vidora 已至少啟動過一次，讓它建立資料庫。預設資料庫為 `./data/vidora.sqlite3`。若資料放在其他位置，請在 Vidora 根目錄的 `.env` 設定 `VIDORA_DATA_DIR` 為包含 `vidora.sqlite3` 的資料夾；若 Vidora 在 Docker 中執行，請指定主機上的掛載資料夾，而不是容器內的 `/data`。
4. （建議，最小權限）在 `.env` 另外產生並設定 `VIDORA_MCP_DATABASE_KEY`（64 hex，產生方式同 `VIDORA_DATABASE_KEY`）。設定後，Vidora 會維護 `VIDORA_DATA_DIR/mcp-service-errors.sqlite3`——只含去識別化 `service_errors` 的加密副本——而 MCP 程序只拿這把金鑰開啟該副本，不再持有整座資料庫的解密金鑰；MCP 金鑰外流時能讀取的就只有這些列。未設定時維持舊行為（以 `VIDORA_DATABASE_KEY` 開啟主資料庫）。
5. 透過 ChatGPT Desktop 支援的本機插件／MCP 安裝流程載入儲存庫根目錄。根目錄的 `plugin.json` 與 `mcp.json` 已設定本機 stdio 啟動命令。若你的 Python 3.12 執行檔名稱不同，請在 `mcp.json` 將 `command` 改成正確名稱或絕對路徑，然後重新載入插件／連線。

ChatGPT Desktop 會以本機使用者身分啟動此程序；本機錯誤資料因此可被讀取。透過工具取得的內容會傳送給 ChatGPT 處理，並非留在本機。請只查詢你允許傳送的錯誤紀錄，並在批准工具呼叫前檢視其範圍。不要把此工具或含資料的輸出公開分享。

OpenAI 官方規則目前將本機 stdio 插件列為 Desktop-only；提交至官方插件目錄則需經核准夥伴資格。上述設定用於本機開發／使用，不代表已發布至官方目錄。

## 本機測試

安裝 `requirements-mcp.txt` 後，執行完整測試：

```sh
python3.12 -m unittest discover -s tests -t .
```
