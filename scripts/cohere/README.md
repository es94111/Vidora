# Mac 本機逐字轉錄與模型調校

先用 [Cohere Transcribe 2](https://huggingface.co/CohereLabs/cohere-transcribe-2.0) 的 [MLX BF16 權重](https://huggingface.co/mlx-community/cohere-transcribe-2.0-bf16) 在 Apple Silicon 辨識。Vidora 會先將模型原稿存為獨立版本，再處理顯示用字幕。

```text
原音 → Mac 本機 MLX → 逐字稿版本 stt-verbatim（可再加三模型投票）
                          ├─ 背景工作 → 詞庫、AI 校正 → 字幕整理 → 外語翻譯
                          └─ 後台聽校 → 人工確認 → WAV + JSONL → 調校與評估
```

## 在 Mac 準備服務

需要 Apple Silicon、支援 Metal 的 macOS、Python 3.12、uv 與約 4.34 GB 的模型空間。Vidora 主機須備有 FFmpeg 和 FFprobe。以下指令從 Vidora 根目錄執行。初次下載需要網路，推論、調校和評測都會讀取本機檔案。

```sh
uv venv --python 3.12 data/venv
uv pip install --python data/venv/bin/python -r scripts/cohere/requirements.txt
data/venv/bin/hf download mlx-community/cohere-transcribe-2.0-bf16 --local-dir data/cohere-transcribe-2.0-bf16
data/venv/bin/python -m unittest discover -s scripts/cohere
```

將專用語音服務金鑰透過自己的憑證管理工具提供給 Mac 程序的 `STT_API_KEY`。啟動時缺少金鑰會停止。若金鑰已經在本機的私有環境檔中，可以改用 `uv run --no-project --python data/venv/bin/python --env-file 檔案路徑 python scripts/cohere/local_stt.py`。

```sh
data/venv/bin/python scripts/cohere/local_stt.py
```

預設只接受本機連線。Vidora 與 Mac 分處不同主機時，請透過已加密的私有網路連線，例如用 `--host` 指定 Mac 的 Tailscale IPv4 位址。不要把連接埠轉發到公網。服務一次執行一份推論。只接收 16 kHz、單聲道、PCM16 的 WAV，每段上限 240 秒。Vidora 會從原片自動提取，後台的單檔模型測試則請直接選用這種 WAV。

## 短句加三模型投票（選用，中文）

單用 Cohere 時，錯字可能聽起來很通順。開啟投票後，服務會在停頓處把中文錄音切成 4 到 20 秒的短句，讓三個模型各聽一次。要不要投票、哪個模型當主要模型，可以在[管理後台選擇](#在管理後台選擇模型)。下圖是預設的組合。

```text
短句 ─┬─ Cohere Transcribe 2 ──→ 原稿
      ├─ Qwen3-ASR ───────────┐
      └─ BlackBear-ASR ────────┴→ 兩者寫法一致、又和原稿不同，才改那幾個字
```

- 比較時忽略標點、繁簡和同音助詞，寫回去的是模型輸出的文字。
- Cohere 卡住重複同一段字、另外兩個模型沒有時，整句改用另一個模型的結果。
- 任何一個模型沒有回應，那一句就沿用 Cohere 原稿，並在工作紀錄寫出句數。
- 只用於中文。自動偵測語言時，先看 Cohere 的結果是不是中文，其他語言照舊只用 Cohere。

Vidora 會先封存 Cohere 原稿（`stt-verbatim`），再把投票結果存成下一版字幕，之後才做 AI 校正。校正輪數為 0 時也會套用投票。同步轉錄只存原稿。投票完全在 Mac 上執行，不使用對話 AI。三個模型聽到的不一樣時，可以再[請 AI 看三份文字決定](../../docs/administration.md#三份文字判讀)，這一步會使用對話 AI。

另外需要約 10.5 GB 空間。Qwen 的權重可以直接下載。BlackBear 要先在[模型頁面](https://huggingface.co/OpenFormosa/blackbear-asr)用自己的帳號閱讀並同意條款，再用 `hf auth login` 登入。它的套件版本和 Cohere 不同，所以裝在獨立環境。

```sh
data/venv/bin/hf download Qwen/Qwen3-ASR-1.7B --revision 7278e1e70fe206f11671096ffdd38061171dd6e5 --local-dir data/Qwen3-ASR-1.7B
data/venv/bin/hf download OpenFormosa/blackbear-asr --revision fb9e3fb4b2fa596eb7222d17755205b800ac83ce --local-dir data/blackbear/model
uv venv --python 3.12 data/blackbear/venv
uv pip install --python data/blackbear/venv/bin/python "blackbear-asr[mlx] @ git+https://github.com/OpenFormosa/blackbear-asr@fc18503c56f8f8668d902cc4343d59a85517bfd8"
data/venv/bin/python scripts/cohere/local_stt.py --vote
```

權重放在別處時，用 `--qwen` 和 `--blackbear` 指定目錄。

`--vote` 會在啟動時載入三個模型，缺少檔案或模型無法啟動時，服務會停止並說明原因。Vidora 沒有指定模型時也會投票。不加 `--vote` 時，另外兩個模型在第一次用到時才載入。

在一台 64 GB 記憶體的 Mac 上，用兩份人工確認過的中文錄音（共 19.6 分鐘、6,476 字）經過 Vidora 的切段與請求流程測試：

| | 錯字 | 準確率 | 時間 |
|---|--:|--:|--:|
| 只用 Cohere | 163 | 97.48% | 23 秒 |
| 短句加三模型投票 | 126 | 98.05% | 154 秒 |

樣本不多，別的錄音結果會不同。三個模型合計約占 12 GB 記憶體，啟動時約 18 GB。

## 使用其他 Mac 或多台 Mac

轉錄服務可以裝在任何一台符合條件的 Apple Silicon Mac。在那台 Mac 完成上面的安裝，用 `--host` 指定它的內網或 Tailscale IPv4 位址，再把 Vidora 的 `VIDORA_TRANSCRIPTION_BASE_URL` 指向它。

有多台時，將其餘位址填入 `VIDORA_TRANSCRIPTION_MORE_MACS`，用逗號分隔：

```dotenv
VIDORA_TRANSCRIPTION_BASE_URL=http://100.64.0.10:8766/v1
VIDORA_TRANSCRIPTION_MORE_MACS=http://100.64.0.11:8766/v1
VIDORA_TRANSCRIPTION_CONCURRENCY=2
```

- 每段錄音送到當下工作最少的一台。連不上或轉錄失敗就換下一台，失敗的那台一分鐘內排到最後。
- 所有 Mac 使用同一把服務金鑰，也要安裝後台所選的模型。沒有在後台選擇時，每台都要一致啟用或停用 `--vote`，否則同一部影片會混用兩種做法。
- 所有位址都必須是本機、內網或 Tailscale。只要有一個不是，就不會送出錄音。
- `VIDORA_TRANSCRIPTION_CONCURRENCY` 設為 Mac 的台數。每台一次處理一段，超過的會排隊。

## 在管理後台選擇模型

1. 在 **AI 設定 → 服務與金鑰 → AI 金鑰** 新增一把金鑰，內容和 Mac 上的 `STT_API_KEY` 相同。
2. 到 **AI 服務** 按「新增 AI 服務」，服務類型選「語音轉錄（我的 Mac）」。
3. 填入 Mac 位址，例如 `http://100.64.0.10:8766/v1`，並選擇剛才的金鑰。按「檢查這台 Mac 裝了哪些模型」可以確認連線。
4. 選擇主要模型、要不要投票，以及第二、第三個模型。三個位置不會重複。
5. 勾選「設為此類型的預設服務」後儲存，再用「測試轉錄」確認。

逐字原稿以主要模型為準。用 613 句人工確認過的中文錄音（36,442 字，刻意挑了較多難句）比較：

| 主要模型 | 單獨使用 | 三模型投票 | 逐字時間 |
|---|--:|--:|---|
| Cohere Transcribe 2（建議） | 94.07% | 97.34% | 有 |
| Qwen3-ASR 1.7B | 95.89% | 96.69% | 沒有 |
| BlackBear ASR | 94.98% | 96.71% | 沒有 |

- 要投票時選 Cohere。不投票時 Qwen 的錯字較少，但沒有逐字時間，字幕的切點會比較粗。
- 第二和第三個模型對調，結果幾乎相同。
- 主要模型不是 Cohere 時，中文以外的語言仍由 Cohere 轉錄。
- 所選模型沒有安裝，或 Mac 上的轉錄程式太舊時，轉錄會停下來並說明原因，不會改用別的模型。

## 用環境變數設定

若 Vidora 程序直接在同一台 Mac 執行，使用以下設定，另將 `VIDORA_TRANSCRIPTION_API_KEY` 設為上述服務的專用金鑰。容器或另一台主機的 127.0.0.1 指向它自己，必須改成能連到該 Mac 的私網位址。

```dotenv
VIDORA_TRANSCRIPTION_MODEL=mlx-community/cohere-transcribe-2.0-bf16
VIDORA_TRANSCRIPTION_BASE_URL=http://127.0.0.1:8766/v1
VIDORA_TRANSCRIPTION_PROTOCOL=openai
VIDORA_TRANSCRIPTION_CONCURRENCY=1
```

後台的預設語音轉錄服務是 Mac 而且金鑰可用時，以後台為準。後台的預設是雲端服務時，這裡指定的本機模型優先，錄音不會送往雲端。僅本機、私有 IP、Tailscale 位址及本機容器主機名稱可用。服務停機、回應重新導向、模型名稱不符或未確認逐字模式時，轉錄會失敗，音訊不會改送雲端備援。換回原服務需恢復原設定。

- 逐字模式使用 `transcript_mode=verbatim` 和逐字時間。保留口頭禪、改口、重複與原本繁簡字，不帶校正詞庫或翻譯提示。時間資訊用於定位，仍可能有辨識或對齊誤差。此服務不會標記講者身分。
- 可固定語言或用自動偵測。自動模式下這版 MLX 不回傳偵測結果的代碼，已知是中文時可直接指定中文。
- 同步轉錄僅存原稿。背景工作在原稿存妥後才進入 AI 校正。校正輪數為 0 時會略過詞庫和字幕整理。翻譯、摘要和小節依工作設定另行執行，中文影片沿用單一中文字幕。
- 啟用對話 AI 仍可能將文字送往該服務，並依使用量計費。此模式不會呼叫第二個語音供應商重聽，投票用的模型也都在 Mac 上。只要本機逐字稿時，使用同步轉錄。
- 首次啟動新伺服器會依現有程序套用資料庫第 77 版遷移。升級前保留資料庫備份與前版映像，回復時一起還原。

## 回聽長句

Vue 管理後台的 **AI 設定 → 轉錄校正** 位於 `/admin#stt`。只有完整管理員可取用自己帳號的原片。選擇影片後，優先使用當前來源最新的逐字版本。舊片只將現有原文字幕列為提示，不將譯文或校正稿直接當成答案。

1. 選一段 4 到 30 秒、至少 16 個文字或數字的長句。遇到已知講者切換、重疊、超過 0.9 秒的停頓或句末標點，就不再接下一條字幕。
2. 按「重播這句」聽完整段，選擇錄音語言。依原音寫下說出的內容，保留語氣詞、口誤和重複。遇到切字、重疊、無法確認或無權訓練的錄音就排除。
3. 確認後才能匯出。回到待核對可撤回標註。聽校紀錄與播放字幕分開，不會改寫影片。請分別保存每部影片的 ZIP。內含 `audio/*.wav` 與 `manifest.jsonl`，來源以雜湊分組。

對應的管理員 API 為 `GET /api/admin/stt`、`GET/PUT /api/admin/stt/samples?video_id=…` 和 `GET /api/admin/stt/export?video_id=…`。詳見 [OpenAPI](../../internal/openapi/openapi.yaml)。寫入需要樣本編號、當前標註版本、狀態、語言及逐字稿。收到 409 時先保留自己的草稿，再載入最新句子。匯出檔與本機模型應保存在私有目錄，請勿提交到 Git。

## 在 Mac 反覆調校

這是 Vidora 針對上述 MLX 權重的實驗性調校程式。LoRA 只訓練解碼器最後四層注意力的少量新增參數，基礎模型、編碼器與對齊頭維持不變。訓練和驗證請使用不同影片，盲測另留一次都沒參與選版的影片。相同來源或完全相同的音訊跨組會被拒絕。相同講者或近似片段仍需人工分組。不要用同一盲測集反覆挑選版本。

以下假設已將不同來源的 ZIP 分別命名為 train、validation、test，並準備一段與訓練資料分開的 16 kHz 單聲道 PCM16 WAV 用於檢查長錄音。每輪實驗使用新目錄。

```sh
data/venv/bin/python scripts/cohere/tune.py --train data/train.zip --validation data/validation.zip --epochs 4 --lr 0.000025 --output data/run-01
data/venv/bin/python scripts/cohere/tune.py --stress data/long.wav --language zh --output data/run-01
data/venv/bin/python scripts/cohere/tune.py --test data/test.zip --output data/run-01
```

- 訓練會儲存每輪權重和 `report.json`。比較字元錯誤率（CER，錯、漏、多出的字數總和除以答案字數）。比較時忽略空白、標點和大小寫，中文另將繁簡視為相同。報告也列出保留繁簡差異的 `script_sensitive_cer`。訓練標註和模型原稿不做繁簡轉換。
- 如果 `best` 為空，維持原模型。若有候選，再以 `--stress` 批次提供一段或多段真實長錄音，每段最長 240 秒。檢查輸出暴增、大量漏字和無法對齊的詞，記錄在 `stress.json`。這項檢查不衡量逐字正確率。
- 最後以未參與選版的人工標註資料執行 `--test`，比較原版和候選版並寫入 `test.json`。兩種評測遇到明顯退步會回傳失敗。請保留報告與權重在同一目錄。每次執行只寫一份各類報告，驗證資料有變動時另開新實驗。
- 評測不會自動替換服務。只有真實逐字稿評測和人工回聽都確認改善後，才在 Mac 啟動參數附上 `--adapter data/run-01/epoch-N.safetensors`，其中 N 使用報告選出的輪次。服務會檢查同目錄中已有的評測，拒絕已知失敗或版本不符的調校檔。將 Vidora 的模型名稱改為啟動時印出的完整名稱，包含 `@版本`。要回復原版，移除啟動參數並還原模型名稱。
