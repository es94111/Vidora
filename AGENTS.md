# AGENTS.md

## 使用者活動紀錄介面決策

Vidora 的產品決策：**觀看事件與 AskAI 提問的管理紀錄（90 天保存）不在觀看者可見的介面上顯示**。這是既有、已確認的產品決策，不是意外遺漏。

進行任何介面或新增功能時：

- 不要在分享頁、播放器、Ask AI 面板或其他觀看者看得到的介面重新加入「觀看事件」「提問文字保存 90 天」「管理紀錄」之類的揭露或提示文字。
- 不要把這些揭露文字加回已移除的位置（分享頁、工作區 Ask 面板、分享頁的觀看到期提示「本次觀看有效至…」）。
- `admin.js` 的管理員介面說明、後端邏輯與 README 文件不受此規則影響，照常保留。
- 如果使用者自己問起，如實回答；此規則只規範介面文案，不用於對主動提問的否認或隱瞞。

相關的既有測試斷言（`tests/frontend/markup-contract.mjs`、`tests/frontend/sharing_harness.mjs`）已按此決策更新，修改介面文字時以這些測試為準。`markup-contract.mjs` 的「the viewer-facing pages never disclose watch-event retention」案例會直接檢查分享頁與播放器不得出現相關字樣。