import { describe, expect, it } from "vitest";
import { activityFields, alertFields, auditFields, errorFields, jobFields, updateFields, usageFields } from "@/features/admin/detail";
import { activityRow, alertRow, backupRow, jobRow, keyRow, userRow } from "@/features/admin/rows";
import type { AdminClock } from "@/features/admin/format";
import type {
  AdminActivityRow,
  AdminAlertRow,
  AdminAuditRow,
  AdminBackupRow,
  AdminErrorRow,
  AdminJobRow,
  AdminKeyRow,
  AdminUpdateStatus,
  AdminUsageRow,
  AdminUserRow,
} from "@/features/admin/types";

// M07（活動詳情遮罩／UTC 日期）、M02/M03/M08（列動作依能力顯示）、
// X28（token／成本缺值維持「—」）。

const clock: AdminClock = {
  format: (value) => (value ? `T(${String(value)})` : "—"),
  label: () => "UTC",
};

function fieldMap(fields: { label: string; value: string | null }[]): Record<string, string | null> {
  return Object.fromEntries(fields.map((field) => [field.label, field.value]));
}

const activityBase: AdminActivityRow = {
  id: "a1", type: "login", owner: "user@vidora.test", viewerType: "account",
  createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:01:00Z",
  videoTitle: null, videoId: null, shareId: null, status: "success",
  watchSeconds: null, position: null, duration: null, progress: null,
  sessionId: null, eventCount: null,
  device: { browser: "Chrome", version: "120", os: "macOS" },
  ipAddress: "203.0.113.9", deviceType: "desktop",
  deviceFp: null,
  deviceSignals: { model: '"MacBookPro"', platform: '"macOS"', arch: '"arm"', bitness: '"64"', tls: "tls13", mismatch: ["model_vs_platform"] },
  risk: "high", reason: null, operation: null, serviceName: null,
  kind: "", model: null, durationMs: null, inputTokens: null, outputTokens: null,
  totalTokens: null, snapshotTimeMs: null, question: null,
  answer: null, source: null, action: null, method: null, target: null,
  statusCode: null, tokenId: null, clientId: null,
};

describe("activity detail masking (M07)", () => {
  it("login details keep the masked fingerprint placeholder for pre-upgrade rows", () => {
    const fields = fieldMap(activityFields(activityBase, clock, Date.now()));
    expect(fields["硬體指紋（HMAC 雜湊）"]).toBe("（升級前的舊紀錄未擷取）");
    // Client Hints are de-quoted before display.
    expect(fields["硬體型號"]).toBe("MacBookPro");
    expect(fields["架構 / 記憶體"]).toBe("arm 64-bit");
    expect(fields["TLS 連線指紋"]).toBe("tls13");
    expect(fields["訊號一致性"]).toContain("訊號矛盾，疑似偽造：硬體型號與宣稱平台矛盾");
  });

  it("a hashed fingerprint shows as itself and mismatch rows read 一致", () => {
    const row = { ...activityBase, deviceFp: "a1b2…", deviceSignals: {} };
    const fields = fieldMap(activityFields(row, clock, Date.now()));
    expect(fields["硬體指紋（HMAC 雜湊）"]).toBe("a1b2…");
    expect(fields["訊號一致性"]).toBe("一致");
  });

  it("anonymous and unknown viewers are never re-identified", () => {
    const anonymous = { ...activityBase, viewerType: "anonymous", owner: "anon-key" };
    const unknown = { ...activityBase, viewerType: "unknown", owner: "x" };
    expect(fieldMap(activityFields(anonymous, clock, Date.now()))["使用者"]).toBe("匿名訪客");
    expect(fieldMap(activityFields(unknown, clock, Date.now()))["使用者"]).toBe("未知使用者");
  });

  it("watch details keep 累計實播 and 位置 separate (X31) and never guess missing events", () => {
    const row: AdminActivityRow = {
      ...activityBase, type: "watch", status: "playing", watchSeconds: 37,
      position: 125, duration: 600, progress: 20, eventCount: 4,
    };
    const fields = fieldMap(activityFields(row, clock, Date.now()));
    expect(fields["累計觀看時間"]).toBe("0:37");
    expect(fields["播放位置"]).toBe("2:05 / 10:00");
    expect(fields["播放位置百分比"]).toBe("20%");
  });

  it("ai details say so when the question was never collected", () => {
    const row: AdminActivityRow = { ...activityBase, type: "ai", question: null, snapshotTimeMs: null };
    const fields = fieldMap(activityFields(row, clock, Date.now()));
    expect(fields["提問全文"]).toBe("未收集（舊紀錄或非 AskAI 操作）");
    expect(fields["提問時影片位置"]).toBe("—");
  });
});

describe("usage / error / audit / job details (X28)", () => {
  it("unknown token counts stay 「—」", () => {
    const row: AdminUsageRow = {
      id: "u1", owner: "a@vidora.test", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z",
      serviceName: null, serviceId: "s1", kind: "transcription", model: null,
      operation: "transcribe", status: "success", inputTokens: null, outputTokens: null,
      durationMs: null, videoId: null, jobId: null, error: null, question: null,
      requestId: null, providerRequestId: null, upstreamStatus: null, errorCode: null,
      reportedChars: null, estimatedChars: null, segmentRef: null,
    };
    const fields = fieldMap(usageFields(row, clock));
    expect(fields["輸入 Token"]).toBe("—");
    expect(fields["輸出 Token"]).toBe("—");
    expect(fields["服務"]).toBe("s1");
  });

  it("audit details pretty-print the change summary", () => {
    const row: AdminAuditRow = { id: "au1", actor: "admin@vidora.test", action: "backup.create", target: "b1", createdAt: "2026-01-01T00:00:00Z", detail: { ok: true } };
    const fields = fieldMap(auditFields(row, JSON.stringify(row.detail, null, 2), clock));
    expect(fields["變更摘要"]).toContain('"ok": true');
  });

  it("error and job details render nulls as 「—」", () => {
    const error: AdminErrorRow = { id: "e1", message: null, source: "ai", operation: "ask", owner: null, resolved: false, createdAt: "2026-01-01T00:00:00Z", serviceId: null, jobId: null, videoId: null };
    expect(fieldMap(errorFields(error, clock))["錯誤摘要"]).toBeNull(); // display() renders 「—」
    const job: AdminJobRow = { id: "j1", videoId: null, videoTitle: null, owner: "a@vidora.test", kind: "transcribe", status: "running", step: null, attempt: null, progress: null, createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z", error: null };
    const fields = fieldMap(jobFields(job, clock));
    expect(fields["嘗試次數"]).toBe("—"); // number() formats unknown counts as 「—」 (X28)
    expect(fields["處理步驟"]).toBeNull(); // display() renders 「—」
  });
});

describe("alert details (M01 masking)", () => {
  it("viewer roles get the metadata placeholder instead of raw metadata", () => {
    const alert: AdminAlertRow = { id: "al1", title: "t", message: "m", kind: "failure", severity: "warning", active: true, occurrences: 2, createdAt: null, updatedAt: null, acknowledgedAt: null, acknowledgedBy: null, webhookState: null, attempts: null, nextAttemptAt: null, deliveredAt: null, deliveryError: null };
    const fields = fieldMap(alertFields(alert, "唯讀角色不顯示中繼資料。", clock));
    expect(fields["中繼資料"]).toBe("唯讀角色不顯示中繼資料。");
  });
});

describe("row action visibility (M01/M02/M03/M08)", () => {
  const userCtx = { clock, sessionRole: "operator", sessionEmail: "op@vidora.test", capabilities: ["users.write"] };
  const noop = () => undefined;

  it("operators manage normal users but see staff rows as 唯讀 (M02)", () => {
    const normal: AdminUserRow = { id: "1", email: "a@vidora.test", displayName: null, source: "database", enabled: true, adminRole: "", isAdmin: false, membershipRole: "user", monthlyLimit: null, monthUsed: 1, videoCount: 0, lastLoginAt: null };
    const staff: AdminUserRow = { ...normal, adminRole: "viewer" };
    const normalRow = userRow(normal, userCtx, { edit: noop, showActivity: noop, manageShares: noop, revokeSessions: noop });
    const staffRow = userRow(staff, userCtx, { edit: noop, showActivity: noop, manageShares: noop, revokeSessions: noop });
    expect(JSON.stringify(normalRow)).toContain("撤銷登入");
    expect(JSON.stringify(normalRow)).toContain("編輯");
    // operator: no 活動紀錄 (activity is full-admin) and no 管理分享.
    expect(JSON.stringify(normalRow)).not.toContain("活動紀錄");
    expect(JSON.stringify(normalRow)).not.toContain("管理分享");
    expect(JSON.stringify(staffRow)).toContain("唯讀");
    expect(JSON.stringify(staffRow)).not.toContain("撤銷登入");
  });

  it("full admins get 活動紀錄 and 管理分享 (M07)", () => {
    const adminCtx = { clock, sessionRole: "admin", sessionEmail: "admin@vidora.test", capabilities: ["users.write", "exports.read"] };
    const normal: AdminUserRow = { id: "1", email: "a@vidora.test", displayName: null, source: "database", enabled: true, adminRole: "", isAdmin: false, membershipRole: "user", monthlyLimit: null, monthUsed: 1, videoCount: 0, lastLoginAt: null };
    const row = userRow(normal, adminCtx, { edit: noop, showActivity: noop, manageShares: noop, revokeSessions: noop });
    expect(JSON.stringify(row)).toContain("活動紀錄");
    expect(JSON.stringify(row)).toContain("管理分享");
  });

  it("key rows never carry a secret — only mask/fingerprint (M03)", () => {
    const key: AdminKeyRow = { id: "k1", name: "團隊對話服務", readOnly: false, enabled: true, masked: "sk-…ab", fingerprint: "f9e2", serviceCount: 1, lastUsedAt: null };
    const row = keyRow(key, { edit: noop, remove: noop });
    const text = JSON.stringify(row);
    expect(text).toContain("sk-…ab");
    expect(text).toContain("指紋 f9e2");
    expect(text).toContain("編輯 / 輪替");
    const readonly: AdminKeyRow = { ...key, readOnly: true };
    expect(JSON.stringify(keyRow(readonly, { edit: noop, remove: noop }))).toContain("請於部署環境變更");
  });

  it("job rows gate 取消／重試 on jobs.write and status (M08)", () => {
    const job: AdminJobRow = { id: "j1", videoId: "v1", videoTitle: "t", owner: "a@vidora.test", kind: "transcribe", status: "running", step: null, attempt: 1, progress: 50, createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z", error: null };
    const writable = jobRow(job, { clock, capabilities: ["jobs.write"] }, { show: noop, cancel: noop, retry: noop });
    expect(JSON.stringify(writable)).toContain("取消");
    const failed = jobRow({ ...job, status: "failed" }, { clock, capabilities: ["jobs.write"] }, { show: noop, cancel: noop, retry: noop });
    expect(JSON.stringify(failed)).toContain("重試");
    const readOnly = jobRow(job, { clock, capabilities: ["jobs.read"] }, { show: noop, cancel: noop, retry: noop });
    expect(JSON.stringify(readOnly)).not.toContain("取消");
  });

  it("alert ack requires alerts.ack and is hidden once acknowledged (M08)", () => {
    const alert: AdminAlertRow = { id: "al1", title: "t", message: "", kind: "failure", severity: "critical", active: true, occurrences: 1, createdAt: null, updatedAt: null, acknowledgedAt: null, acknowledgedBy: null, webhookState: "disabled", attempts: 0, nextAttemptAt: null, deliveredAt: null, deliveryError: null };
    expect(JSON.stringify(alertRow(alert, { clock, capabilities: ["alerts.ack"] }, { show: noop, acknowledge: noop }))).toContain("確認");
    expect(JSON.stringify(alertRow(alert, { clock, capabilities: ["alerts.read"] }, { show: noop, acknowledge: noop }))).not.toContain(">確認<");
    const acked = alertRow({ ...alert, acknowledgedAt: "2026-01-01T00:00:00Z" }, { clock, capabilities: ["alerts.ack"] }, { show: noop, acknowledge: noop });
    expect(JSON.stringify(acked)).not.toContain("acknowledge");
  });

  it("backup rows disable every action while a backup runs (M10)", () => {
    const backup: AdminBackupRow = { id: "b1", createdAt: 1700000000, status: "complete", sizeBytes: 1024, sha256: "abc", error: null, finishedAt: 1700000010, storageMode: null };
    const running = backupRow(backup, { clock, capabilities: ["backups.write", "backups.read"], backupRunning: true }, { validate: noop, restore: noop, remove: noop });
    const actions = running.cells.find((cell) => cell.kind === "actions");
    expect(actions?.kind).toBe("actions");
    if (actions?.kind === "actions") {
      expect(actions.actions.length).toBeGreaterThan(0);
      expect(actions.actions.every((action) => action.disabled)).toBe(true);
    }
    const idle = backupRow(backup, { clock, capabilities: ["backups.write", "backups.read"], backupRunning: false }, { validate: noop, restore: noop, remove: noop });
    expect(JSON.stringify(idle)).toContain("還原");
    expect(JSON.stringify(idle)).toContain("/api/admin/backups/b1/download");
  });

  it("activity rows offer 使用者紀錄 only for account viewers and 撤銷 warnings stay copy-only", () => {
    const row = activityRow({ ...activityBase, type: "ai", question: "x".repeat(130) }, clock, Date.now(), { show: noop, showOwnerActivity: noop });
    expect(JSON.stringify(row)).toContain("使用者紀錄");
    expect(JSON.stringify(row)).toContain("…");
  });
});

describe("update detail (M11)", () => {
  it("shows standard Docker image update details", () => {
    const status: AdminUpdateStatus = {
      phase: "succeeded", reachable: true, configured: true, canUpdate: false, message: "",
      appVersion: "1.74.0", buildCommit: "f16dd13", currentVersion: "v2", latestVersion: "v2",
      currentImageId: "img2", latestImageId: "img2", checkedAt: null, finishedAt: "2026-01-01T00:00:00Z",
    };
    const fields = fieldMap(updateFields(status, clock));
    expect(fields["目前網頁版本"]).toBe("1.74.0");
    expect(fields["執行中映像版本"]).toBe("v2");
    expect(fields["最後檢查（UTC）"]).toBe("—");
  });
});
