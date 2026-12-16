# 舊版 Vidora Restic 備份

v1.123.0 起移除 Vidora 專用的 Restic 工作程式、Compose 設定和管理介面。既有 Restic 儲存庫與快照保留在原本的位置。

- 新備份請使用部署平台及物件儲存的備份工具，並驗證資料庫和媒體可一起還原。參見 [PostgreSQL 備份與還原](postgresql.md#備份及還原)。
- 必須還原舊快照時，可在隔離環境依 [v1.122.0 的歷史手冊](https://github.com/es94111/Vidora/blob/v1.122.0/docs/migration/restic.md) 使用既有 Restic 儲存庫與金鑰。
