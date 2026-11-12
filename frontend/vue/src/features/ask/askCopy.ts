/**
 * Ask AI copy — every sentence is the legacy workspace string verbatim
 * (static/index.html:286-319, frontend/src/app.ts call sites noted per item),
 * so the migrated panel keeps byte-level copy parity.
 *
 * AGENTS.md/§1.4.8 (V01/X33): nothing here discloses watch events, record
 * retention or administrator logs — this panel is member-facing and carries
 * only the legacy question/context copy.
 */
import { formatTime } from "../../core/format";
import type { AskSuggestion } from "./types";

/** index.html:296-299 — four generic starters, hardcoded (建議不呼叫 AI). */
export const ASK_SUGGESTIONS: readonly AskSuggestion[] = [
  { label: "核心內容", question: "請簡介這部影片的核心內容與重點" },
  { label: "目前畫面", question: "請詳細解釋目前時間點與畫面在做什麼？" },
  { label: "關鍵步驟", question: "這部影片有哪些關鍵概念或操作步驟？" },
  { label: "常見問題", question: "根據原文摘要總結這部影片常見問題" },
];

/** Video-learning prompts are inserted into the draft; selecting never submits. */
export const ASK_PROMPT_TEMPLATES = [
  { label: "整理核心重點", prompt: "請用 3 個重點摘要這部影片，並依出現順序整理。" },
  { label: "解釋目前概念", prompt: "請用白話解釋目前時間點提到的概念，並提供一個例子。" },
  { label: "列出操作步驟", prompt: "請整理影片中的操作步驟，說明每一步的目的與常見錯誤。" },
  { label: "建立自我測驗", prompt: "請根據影片內容設計 5 題自我測驗，附上答案與對應時間。" },
] as const;

export const ASK_COPY = {
  /** index.html:289. */
  heading: "影片學習助理",
  /** index.html:291. */
  intro: "自動使用整部逐字稿、目前時間與影片畫面回答；超出長度上限會提示裁切。",
  /** index.html:294. */
  suggestionLabel: "你可以問",
  /** index.html:290 — clear entry + its assistive names. */
  clear: "清除對話",
  clearAria: "清除聊天記錄",
  /** index.html:304. */
  questionPlaceholder: "問一個關於影片的問題…",
  questionAria: "問題內容",
  /** index.html:306-309. */
  includeFrame: "附上目前畫面",
  captureFrame: "擷取畫面",
  webSearch: "網路搜尋",
  followPlay: "跟隨播放",
  /** index.html:317. */
  stop: "■ 停止",
  stopAria: "停止生成",
  submitAria: "送出問題",
  /** index.html:319. */
  privacyNote: "送出時自動附上逐字稿與時間；可取消附上畫面。",
  /** index.html:314 + :315 frame attachment names. */
  frameAlt: "提問當下的影片畫面",
  framePreviewAlt: "目前影片畫面預覽",
  removeFrameAria: "移除畫面附件",
  /** app.ts:3646-3648 / :3664-3667 — source list labels. */
  sourcesLabel: "參考片段",
  webSourcesLabel: "外部搜尋資料",
  /** app.ts:3617-3618 + :3546-3560 — answer copy button. */
  copy: "複製",
  copied: "已複製",
  copyAria: "複製這則回答",
  /** app.ts:3633. */
  retry: "重試這個問題",
  /** app.ts:5788. */
  reload: "重新載入",
} as const;

/** Legacy strings used by the flows (app.ts call sites per item). */
export const ASK_MESSAGES = {
  /** app.ts:3709. */
  generating: "上一個問題還在生成中，請先等待或按「停止」。",
  /** app.ts:3715. */
  needTranscript: "請先匯入字幕或完成語音轉錄",
  /** app.ts:3746-3747 — frame capture gave up before the request. */
  captureFailed: "無法擷取目前畫面，問題尚未送出。請等影片載入完成後重試，或取消勾選「附上目前畫面」。",
  /** app.ts:3917 — stop during capture never reached the provider. */
  captureCancelled: "已取消擷取畫面，問題尚未送出。",
  /** app.ts:3928-3930. */
  stopped: "已停止生成，這次的內容不會保存。供應商可能仍在處理這次請求。",
  /** app.ts:5838. */
  clearFailed: (message: string): string => `清除失敗，這些對話仍然存在：${message}`,
  /** app.ts:6432 — the badge text names the captured moment. */
  captured: (badge: string): string => `已擷取 ${badge} 的畫面`,
  /** app.ts:5815 / :5818-5819 — conversation placeholders. */
  loadFailed: "這次對話載入失敗，請再試一次。",
  needSubtitles: "匯入字幕後，就可以開始詢問影片內容。",
  /** app.ts:3788 — an empty answer body. */
  noContent: "（沒有內容）",
  /** app.ts:3799-3800 — failure under a still-visible question. */
  failedNotice: "這次詢問沒有完成，請再試一次。",
  /** app.ts:3558-3568 — clipboard outcomes. */
  copied: "已複製這則回答",
  copiedPlain: "已複製這則回答（純文字）",
  copyDenied: "瀏覽器未授權剪貼簿存取，請手動選取文字複製",
  /** app.ts:3755 — capture/wait errors surfaced verbatim. */
  frameNotReady: "影片畫面尚未載入",
  frameLoadFailed: "影片畫面無法載入",
  frameWaitTimeout: "等待影片畫面逾時",
  frameWaitCancelled: "已取消擷取畫面",
  frameInvalid: "無法擷取影片畫面",
} as const;

/** index.html:306-312 + app.ts:2110-2123 — capability-driven control titles. */
export function includeFrameTitle(visionAvailable: boolean): string {
  return visionAvailable ? "每次提問自動擷取目前畫面；手動擷取可固定畫面" : "目前設定的模型不支援畫面";
}

export function captureFrameTitle(visionAvailable: boolean): string {
  return visionAvailable
    ? "手動擷取並固定畫面與時間；未固定時，每次提問會自動擷取目前畫面"
    : "目前設定的模型不支援畫面";
}

/** app.ts:2111-2112 — `使用${searchStatus.label || "網路"}搜尋`. */
export function webSearchTitle(available: boolean, searchLabel: string | null): string {
  return available ? `使用${searchLabel || "網路"}搜尋` : "目前未啟用網路搜尋";
}

/** app.ts:2116-2117. */
export const WEB_SEARCH_UNAVAILABLE = "網路搜尋尚未開放，請聯絡管理員。";

/** index.html:309-311 + app.ts:4381-4383 — time badge copy. */
export function timeBadgeText(fixed: boolean, timeMs: number): string {
  return fixed ? `固定 ${formatTime(timeMs)}` : formatTime(timeMs);
}

export function timeBadgeTitle(fixed: boolean): string {
  return fixed ? "點一下回到固定的時間" : "跟著目前播放時間；擷取畫面後會固定在該時間";
}

/** index.html:311. */
export const TIME_BADGE_RESET_TITLE = "回到目前播放時間";

/** app.ts:3978-3981 — inline timestamp button names. */
export function timestampTitle(milliseconds: number): string {
  return `跳到 ${formatTime(milliseconds)}`;
}

export function timestampAriaLabel(text: string): string {
  return `跳到影片的 ${text}`;
}
