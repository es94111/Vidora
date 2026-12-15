/**
 * Detail-dialog field builders (W12/W13). Pure translations of the legacy
 * `*Fields` helpers so masking and copy can be asserted without a DOM:
 * - usageFields/errorFields/fieldDetails: admin.ts:2092-2105
 * - activityFields (watch/login/ai branches, signal display): admin.ts:1771-1828
 * - job detail: admin.ts:2182; audit detail: admin.ts:1952
 * - alert detail: admin-operations.ts:271-297
 * - update detail: admin-updates.ts:86-98
 *
 * Values arrive already formatted (format.ts) with null rendered as "—"
 * (fieldDetails, admin.ts:2100-2105); M07 masking (anonymous/unknown
 * owners, fingerprint placeholders) happens in those helpers.
 */
import {
  activityOwner,
  activitySeconds,
  activitySource,
  activityType,
  duration,
  kindLabel,
  loginMismatchReasons,
  loginSignals,
  number,
  signalText,
  sourceLabel,
  watchReporting,
  type AdminClock,
} from "./format";
import type {
  AdminActivityRow,
  AdminAlertRow,
  AdminAuditRow,
  AdminErrorRow,
  AdminJobRow,
  AdminUpdateStatus,
  AdminUsageRow,
} from "./types";

export interface AdminDetailField {
  label: string;
  value: string | null;
  wide?: boolean;
}

const PLAYING_STATUS: Record<string, string> = {
  playing: "播放中",
  paused: "已暫停",
  ended: "已結束",
};

const AI_STATUS: Record<string, string> = {
  success: "成功",
  error: "失敗",
  blocked: "已阻擋",
  running: "進行中",
  retrieval: "字幕檢索",
  cancelled: "已取消",
};

/** Issue #248: the short event code shown to users; mirrors admin.EventCode. */
export function eventCode(id: string): string {
  const compact = id.replace(/-/g, "");
  return compact.length >= 8 ? `EVT-${compact.slice(0, 8).toUpperCase()}` : id;
}

export function usageFields(row: AdminUsageRow, clock: AdminClock): AdminDetailField[] {
  return [
    { label: "紀錄 ID", value: row.id },
    { label: "事件編號", value: eventCode(row.id) },
    { label: "使用者", value: row.owner },
    { label: "服務", value: row.serviceName || row.serviceId },
    { label: "服務類型", value: kindLabel(row.kind) },
    { label: "模型", value: row.model },
    { label: "操作", value: row.operation },
    { label: "結果", value: row.status },
    { label: "耗時", value: duration(row.durationMs) },
    // X28: unknown token counts stay "—", never 0.
    { label: "輸入 Token", value: number(row.inputTokens) },
    { label: "輸出 Token", value: number(row.outputTokens) },
    // Issue #248: provider-reported characters and the local estimate are
    // separate fields; unknown stays "—".
    { label: "供應商回報字元", value: number(row.reportedChars) },
    { label: "估計字元", value: number(row.estimatedChars) },
    { label: "上游 HTTP 狀態", value: number(row.upstreamStatus) },
    { label: "錯誤代碼", value: row.errorCode },
    { label: "朗讀版本", value: row.generationId ?? null },
    { label: "段落", value: row.segmentRef },
    { label: "請求 ID", value: row.requestId },
    { label: "供應商請求 ID", value: row.providerRequestId },
    { label: "影片 ID", value: row.videoId },
    { label: "工作 ID", value: row.jobId },
    { label: "時間（UTC）", value: clock.format(row.createdAt) },
    { label: "錯誤摘要", value: row.error, wide: true },
  ];
}

export function errorFields(row: AdminErrorRow, clock: AdminClock): AdminDetailField[] {
  return [
    { label: "紀錄 ID", value: row.id },
    { label: "事件編號", value: eventCode(row.id) },
    { label: "使用者", value: row.owner },
    { label: "來源", value: sourceLabel(row.source) },
    { label: "操作", value: row.operation },
    { label: "服務 ID", value: row.serviceId },
    { label: "工作 ID", value: row.jobId },
    { label: "影片 ID", value: row.videoId },
    { label: "狀態", value: row.resolved ? "已處理" : "待處理" },
    { label: "時間（UTC）", value: clock.format(row.createdAt) },
    { label: "錯誤摘要", value: row.message, wide: true },
  ];
}

export function auditFields(row: AdminAuditRow, detailText: string, clock: AdminClock): AdminDetailField[] {
  return [
    { label: "紀錄 ID", value: row.id },
    { label: "執行者", value: row.actor },
    { label: "操作", value: row.action },
    { label: "對象", value: row.target },
    { label: "時間（UTC）", value: clock.format(row.createdAt) },
    { label: "變更摘要", value: detailText, wide: true },
  ];
}

export function jobFields(row: AdminJobRow, clock: AdminClock): AdminDetailField[] {
  return [
    { label: "工作 ID", value: row.id },
    { label: "影片 ID", value: row.videoId },
    { label: "影片標題", value: row.videoTitle },
    { label: "擁有者", value: row.owner },
    { label: "工作類型", value: kindLabel(row.kind) },
    { label: "狀態", value: row.status },
    { label: "處理步驟", value: row.step },
    { label: "嘗試次數", value: number(row.attempt) },
    { label: "建立時間（UTC）", value: clock.format(row.createdAt) },
    { label: "更新時間（UTC）", value: clock.format(row.updatedAt) },
    { label: "錯誤摘要", value: row.error, wide: true },
  ];
}

/** admin.ts:1771-1828 activityFields — watch / login / ai branches. */
export function activityFields(row: AdminActivityRow, clock: AdminClock, now: number): AdminDetailField[] {
  const fields: AdminDetailField[] = [
    { label: "紀錄 ID", value: row.id },
    { label: "活動類型", value: activityType(row.type) },
    { label: "使用者", value: activityOwner(row) },
    { label: "時間（UTC）", value: clock.format(row.createdAt) },
    { label: "最後更新（UTC）", value: clock.format(row.updatedAt) },
    { label: "影片名稱", value: row.videoTitle },
    { label: "影片 ID", value: row.videoId },
    { label: "分享 ID", value: row.shareId },
  ];
  if (row.type === "watch") {
    fields.push(
      { label: "播放狀態", value: PLAYING_STATUS[row.status] || row.status },
      { label: "累計觀看時間", value: activitySeconds(row.watchSeconds) },
      { label: "播放位置", value: `${activitySeconds(row.position)} / ${activitySeconds(row.duration)}` },
      { label: "播放位置百分比", value: row.progress == null ? "—" : `${number(row.progress)}%` },
      { label: "播放工作階段", value: row.sessionId },
      { label: "已接收事件數", value: number(row.eventCount) },
      { label: "回報狀態", value: watchReporting(row, now) },
    );
    return fields;
  }
  if (row.type === "login") {
    const signals = loginSignals(row);
    const mismatch = loginMismatchReasons(row);
    // Client Hints are structured-header quoted strings; legacy rows store
    // the raw value, so quotes are stripped before the empty check (M07).
    const model = signalText(signals.model);
    const platform = [signalText(signals.platform), signalText(signals.platform_version)].filter(Boolean).join(" ");
    const arch = signalText(signals.arch);
    const bitness = signalText(signals.bitness);
    fields.push(
      { label: "登入結果", value: row.status === "success" ? "成功" : "失敗" },
      { label: "IP 位址", value: row.ipAddress },
      { label: "裝置", value: row.deviceType },
      { label: "瀏覽器", value: [row.device?.browser, row.device?.version].filter(Boolean).join(" ") },
      { label: "作業系統", value: row.device?.os ?? null },
      {
        label: "硬體指紋（HMAC 雜湊）",
        // Masked fingerprint; pre-upgrade rows say so instead of faking one.
        value: row.deviceFp || "（升級前的舊紀錄未擷取）",
        wide: true,
      },
      { label: "硬體型號", value: model || "瀏覽器未回報" },
      { label: "平台 / 版本", value: platform || "—" },
      {
        label: "架構 / 記憶體",
        value: [
          [arch, bitness ? `${bitness}-bit` : ""].filter(Boolean).join(" "),
          signals.device_memory ? `${signals.device_memory} GB` : "",
        ].filter(Boolean).join(" · ") || "—",
      },
      {
        label: "TLS 連線指紋",
        value: signals.tls
          ? `${signals.tls}${signals.tls_terminated_here ? "（TLS 在本程序終止，伺服器實測）" : ""}`
          : "反向代理終止 TLS，未採集；其餘訊號仍經伺服器加簽",
      },
      {
        label: "JA4 指紋",
        value: signals.ja4 || "未採集（僅在 Cloudflare Enterprise Bot Management 轉送 cf-ja4 時有值）",
      },
      {
        label: "訊號一致性",
        value: mismatch.length ? `⚠ 訊號矛盾，疑似偽造：${mismatch.join("、")}` : "一致",
        wide: true,
      },
      { label: "風險等級", value: row.risk },
      { label: "失敗原因", value: row.reason, wide: true },
    );
    return fields;
  }
  if (row.type === "web" || row.type === "api") {
    fields.push(
      { label: "結果", value: row.status === "success" ? "成功" : "失敗" },
      { label: "來源", value: activitySource(row.source) },
      { label: "動作", value: row.action, wide: true },
      { label: "對象", value: row.target, wide: true },
      { label: "HTTP 狀態碼", value: row.statusCode == null ? "—" : String(row.statusCode) },
      { label: "IP 位址", value: row.ipAddress },
    );
    if (row.type === "api") {
      fields.push(
        { label: "金鑰 ID", value: row.tokenId },
        { label: "OAuth 用戶端", value: row.clientId || "—（個人金鑰）" },
      );
    }
    return fields;
  }
  fields.push(
    { label: "請求狀態", value: AI_STATUS[row.status] || row.status },
    { label: "操作", value: row.operation },
    { label: "服務", value: row.serviceName },
    { label: "服務類型", value: kindLabel(row.kind) },
    { label: "模型", value: row.model },
    { label: "耗時", value: duration(row.durationMs) },
    { label: "輸入 Token", value: number(row.inputTokens) },
    { label: "輸出 Token", value: number(row.outputTokens) },
    { label: "總 Token", value: number(row.totalTokens) },
    {
      label: "提問時影片位置",
      value: row.snapshotTimeMs == null ? "—" : activitySeconds(row.snapshotTimeMs / 1000),
    },
    {
      label: "提問全文",
      value: row.question ?? "未收集（舊紀錄或非 AskAI 操作）",
      wide: true,
    },
    {
      label: "AI 回答全文",
      value: row.answer || "未保存（舊紀錄、未產生回答或非 AskAI 操作）",
      wide: true,
    },
  );
  return fields;
}

/** admin-operations.ts:271-297 opsAlertDetail (viewer roles: no metadata). */
export function alertFields(alert: AdminAlertRow, metadataText: string, clock: AdminClock): AdminDetailField[] {
  const severityLabels: Record<string, string> = { info: "資訊", warning: "警告", critical: "嚴重" };
  return [
    { label: "通知 ID", value: alert.id },
    { label: "類型", value: alert.kind },
    { label: "嚴重度", value: severityLabels[alert.severity] || alert.severity || "—" },
    { label: "條件狀態", value: alert.active ? "異常中" : "已恢復" },
    { label: "發生次數", value: number(alert.occurrences) },
    { label: "首次建立（UTC）", value: clock.format(alert.createdAt) },
    { label: "最後更新（UTC）", value: clock.format(alert.updatedAt) },
    { label: "確認狀態", value: alert.acknowledgedAt ? "已確認" : "待確認" },
    { label: "確認者", value: alert.acknowledgedBy },
    { label: "確認時間（UTC）", value: clock.format(alert.acknowledgedAt) },
    { label: "Webhook 狀態", value: alert.webhookState },
    { label: "投遞嘗試", value: number(alert.attempts) },
    { label: "下次嘗試（UTC）", value: clock.format(alert.nextAttemptAt) },
    { label: "最後投遞時間（UTC）", value: clock.format(alert.deliveredAt) },
    { label: "投遞錯誤", value: alert.deliveryError, wide: true },
    {
      label: "中繼資料",
      // Viewer roles never receive metadata; the placeholder says so (M01).
      value: metadataText,
      wide: true,
    },
  ];
}

/** admin-updates.ts:86-98 — Docker image update status fields. */
export function updateFields(status: AdminUpdateStatus, clock: AdminClock): AdminDetailField[] {
  return [
    { label: "目前網頁版本", value: status.appVersion },
    { label: "目前程式提交", value: status.buildCommit },
    { label: "執行中映像版本", value: status.currentVersion },
    { label: "可用映像版本", value: status.latestVersion },
    { label: "執行中映像 ID", value: status.currentImageId, wide: true },
    { label: "可用映像 ID", value: status.latestImageId, wide: true },
    { label: "最後檢查（UTC）", value: clock.format(status.checkedAt) },
    { label: "操作完成（UTC）", value: clock.format(status.finishedAt) },
  ];
}
