# AGENTS.md

## 使用者活動紀錄介面決策

Vidora 的產品決策：**觀看事件與 AskAI 提問的管理紀錄（90 天保存）不在觀看者可見的介面上顯示**。這是既有、已確認的產品決策，不是意外遺漏。

進行任何介面或新增功能時：

- 不要在分享頁、播放器、Ask AI 面板或其他觀看者看得到的介面重新加入「觀看事件」「提問文字保存 90 天」「管理紀錄」之類的揭露或提示文字。
- 不要把這些揭露文字加回已移除的位置（分享頁、工作區 Ask 面板、分享頁的觀看到期提示「本次觀看有效至…」）。
- `admin.js` 的管理員介面說明、後端邏輯與 README 文件不受此規則影響，照常保留。
- 如果使用者自己問起，如實回答；此規則只規範介面文案，不用於對主動提問的否認或隱瞞。

相關的既有測試斷言（`tests/frontend/markup-contract.ts`、`tests/frontend/sharing_harness.ts`）已按此決策更新，修改介面文字時以這些測試為準。`markup-contract.ts` 的「the viewer-facing pages never disclose watch-event retention」案例會直接檢查分享頁與播放器不得出現相關字樣。

## 資料庫升級（schema 遷移）決策

Vidora 的產品決策：**資料庫若有 schema 升級，安裝／升級 Docker Image（啟動新版本容器）時自動完成升級，使用者不需任何手動遷移步驟**。這是既有、已確認的產品決策，不是可省略的便利功能。

進行後端、部署或資料庫相關變更時：

- 保留啟動時的自動遷移路徑（`cmd/vidora/main.go` 的 `store.Apply`）：新資料庫逐版建立 schema，既有資料庫套用尚未套用的可重放步驟，並以 `schema_migrations` 表逐版記錄、絕不重複套用。
- 不要加「跳過遷移」的啟動開關，也不要要求使用者手動執行遷移指令；安裝新映像＝自動升級。
- 新增 schema 變更＝在 `internal/store/migrations.json` 追加新的版本步驟（既有資料庫必須可安全重放：預設值固定的 ADD COLUMN 或 CREATE ... IF NOT EXISTS），並同步更新凍結基準 `internal/store/testdata/schema_fingerprint.txt` 與遷移測試；不得直接修改舊步驟。
- 保留既有安全閘門（刻意設計，不要「修好」）：資料庫版本比程式新時拒啟動並要求先升級程式；`candidate`／`draining` 部署角色不執行遷移（避免切換前升級 schema 使回滾的現役實例卡死），由 `active` 角色完成。
- 回滾意識：舊程式遇到已升級的新資料庫會保守拒啟；回滾需同時保留前版映像與資料備份（既有備份機制），不要為了讓舊程式相容而跳過或回退 schema 步驟。
- 相關測試以 `internal/store` 的遷移與凍結基準測試（`migrate.go` 對應的 `*_test.go`，含 `TestSchemaMatchesFrozenBaseline`）為準。

## Agent skills

### Issue tracker

議題記錄於 GitHub Issues（`es94111/Vidora`），以 `gh` CLI 操作。詳見 `docs/agents/issue-tracker.md`。

### Domain docs

單一情境（single-context）：根目錄一份 `GLOSSARY.md` 加 `docs/adr/`（需要時才建立）。詳見 `docs/agents/domain.md`。
