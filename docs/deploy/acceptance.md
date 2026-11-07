# 零中斷更新驗收清單（計畫 §4.5，T1–T13）

每項標註：自動化產物（可重跑）或實地手續（NAS 導入／維護窗口）。證據留存於更新紀錄與 observer log。
「本機」＝開發機或 CI；「NAS」＝正式環境（導入階段執行）。

| # | 測試 | 執行方式 | 覆蓋／自動化 | 層級 |
| --- | --- | --- | --- | --- |
| T1 | readiness／候選煙霧／外部 HTTPS | `vidora-deploy update`（內部 Verify hook）＋ `scripts/cutover-check.sh https://<網域> <版本>` | 單元：`internal/web/readyz_test.go`；實測：cutover-check 於正式 transport 全綠 | 本機＋NAS |
| T2 | 整場外部請求觀測 | `scripts/update-observer.sh https://<網域> 0.1` 全程記錄 | 觀察器本身；每次更新附 log | NAS |
| T3 | 候選失敗與啟動副作用 | 單元＋整合自動化 | `internal/media/uploads_store_test.go`、`tests/deploy`（candidate 零副作用、拒啟動） | 本機 |
| T4 | 分塊上傳跨色與崩潰 | 自動化 | `tests/deploy`（跨程序續傳、byte 驗證）、`internal/media`（原子 Take、崩潰 recover） | 本機 |
| T5 | OAuth／分享登入跨色 | 自動化（stub Google；真實交換另抽查） | `tests/deploy`（恰好一次＋重放拒）、`internal/auth/state_test.go` | 本機 |
| T6 | 長請求與播放 | `update-observer.sh`＋人工播放/Ask AI 抽查 | 觀察器＋runbook 手續 | NAS |
| T7 | worker／維護交接 | 自動化 | `internal/jobs/drain_test.go`、`internal/deploy`（SIGUSR 交還、recover 重建角色） | 本機 |
| T8 | schema 及回退 | 自動化 | `internal/deploy/compatgate_test.go`、`review_fixes_test.go`；不相容拒絕於 Begin 前 | 本機 |
| T9 | 部署控制故障注入 | 自動化 | `internal/deploy`（每 phase 中斷恢復表、Resume、stale 寫入、鎖） | 本機 |
| T10 | 併發觸發與舊 updater | 自動化 | `internal/admin/deploy_updates_test.go`（忙碌拒）、`internal/updater/mode_test.go` | 本機 |
| T11 | 健康但業務失敗 | 自動化＋NAS 抽查 | `internal/deploy/switch_test.go`（觀察失敗回切、寫入保留） | 本機＋NAS |
| T12 | 舊前端／新 API | 自動化 | `tests/deploy`＋`tests/fixtures/frontend_api_contract.json` | 本機 |
| T13 | NAS 容量與退役期限 | `update-observer.sh`＋資源監看；門檻依實測訂定 | 手續 | NAS |

## 完成簽核（計畫 §7）

- [ ] §7.1-2：T1–T13 全數通過並留存證據（含 T2 log 與版本對）。
- [ ] §7.1-3：首次導入於經同意的維護窗口完成（runbook 第 1 節）。
- [ ] §7.1-4：兩次真實版本更新以 `update` 單一指令完成（runbook 第 2 節）。
- [ ] §7.1-5：回切兩路徑驗證（舊色仍活／舊色已停）＋切換後寫入保留。
- [ ] §7.1-6：未參與實作者照 runbook 操作成功。
- [ ] §7.2：排程啟用前再次確認允許版本集、窗口與通知管道（runbook 第 6 節）。
