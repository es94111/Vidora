# ChatGPT Desktop 本機錯誤查詢（MCP）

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
