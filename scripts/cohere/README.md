# Mac 本機逐字轉錄與模型調校

先用 [Cohere Transcribe 2](https://huggingface.co/CohereLabs/cohere-transcribe-2.0) 的 [MLX BF16 權重](https://huggingface.co/mlx-community/cohere-transcribe-2.0-bf16) 在 Apple Silicon 辨識。Vidora 會先將模型原稿存為獨立版本，再處理顯示用字幕。

```text
原音 → Mac 本機 MLX → 逐字稿版本 stt-verbatim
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

## 設定 Vidora

若 Vidora 程序直接在同一台 Mac 執行，使用以下設定，另將 `VIDORA_TRANSCRIPTION_API_KEY` 設為上述服務的專用金鑰。容器或另一台主機的 127.0.0.1 指向它自己，必須改成能連到該 Mac 的私網位址。

```dotenv
VIDORA_TRANSCRIPTION_MODEL=mlx-community/cohere-transcribe-2.0-bf16
VIDORA_TRANSCRIPTION_BASE_URL=http://127.0.0.1:8766/v1
VIDORA_TRANSCRIPTION_PROTOCOL=openai
VIDORA_TRANSCRIPTION_CONCURRENCY=1
```

也可在管理後台把這個模型設為啟用中的預設語音轉錄服務，選用 OpenAI 相容協定。明確指定本機模型的環境設定優先。僅本機、私有 IP、Tailscale 位址及本機容器主機名稱可用。服務停機、回應重新導向、模型名稱不符或未確認逐字模式時，轉錄會失敗，音訊不會改送雲端備援。換回原服務需恢復原設定。

- 逐字模式使用 `transcript_mode=verbatim` 和逐字時間。保留口頭禪、改口、重複與原本繁簡字，不帶校正詞庫或翻譯提示。時間資訊用於定位，仍可能有辨識或對齊誤差。此服務不會標記講者身分。
- 可固定語言或用自動偵測。自動模式下這版 MLX 不回傳偵測結果的代碼，已知是中文時可直接指定中文。
- 同步轉錄僅存原稿。背景工作在原稿存妥後才進入 AI 校正。校正輪數為 0 時會略過詞庫和字幕整理。翻譯、摘要和小節依工作設定另行執行，中文影片沿用單一中文字幕。
- 啟用對話 AI 仍可能將文字送往該服務，並依使用量計費。此模式不會呼叫第二個語音供應商重聽。只要本機逐字稿時，使用同步轉錄。
- 首次啟動新伺服器會依現有程序套用資料庫第 76 版遷移。升級前保留資料庫備份與前版映像，回復時一起還原。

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
