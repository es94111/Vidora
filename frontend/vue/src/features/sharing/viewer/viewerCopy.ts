/**
 * SharePage viewer copy — transcribed verbatim from the legacy guest page
 * (static/share.html + frontend/src/share.ts; line refs per item) so the Vue
 * page keeps byte-level copy parity (S15).
 *
 * AGENTS.md / §1.4.8 / X33: this is a viewer-facing surface. Nothing here may
 * disclose watch-event retention, question retention or administrator logs —
 * the strings below are exactly the legacy guest strings and no retention
 * wording is re-introduced anywhere (tests/vue/components/viewer-copy.test.ts
 * scans this tree).
 */

/** share.html:9 / :58 / share.ts:430 — page + heading + document title. */
export const SHARE_PAGE_TITLE = "分享影片";
export function shareDocumentTitle(title: string): string {
  return `${title} · Vidora 分享`;
}

export const SHARE_VIEWER_COPY = {
  /* ── access block (share.html:94-119, share.ts:420-424, :2238-2241) ──── */
  checking: "正在確認分享連結…",
  stopped: "觀看已停止。",
  fallbackError: "此分享目前無法觀看，請聯絡影片擁有者。",
  networkError: "目前無法連線或回應逾時，請稍後重試。",
  clearChatFailed: "無法清除對話，請稍後重試。",
  askFailed: "提問失敗，請稍後再試。",
  invalidLink: "分享連結無效，請確認完整網址。",
  expired: "觀看期限已到，請聯絡影片擁有者。",
  authorizationLost: "此分享的觀看授權已失效。",
  invalidExpiry: "觀看期限無效，請重新確認分享。",
  invalidView: "分享內容無效，請重新確認連結。",
  invalidFolder: "資料夾內容無效。",
  invalidMediaUrl: "分享媒體網址無效。",
  passwordRequired: "請輸入觀看密碼。",
  googleRequiredFirst: "請先使用獲准的 Google 帳號驗證。",
  notUnlocked: "尚未解鎖影片。",
  unlockTitle: "驗證觀看權限",
  unlockLegend: "分享連結驗證",
  passwordLabel: "觀看密碼",
  googleHelp:
    "此分享僅供指定 Google 帳號觀看。使用 Google 驗證電子郵件，不會寄送驗證碼。若此 Google 帳號已是 Vidora 成員，驗證後會一併登入 Vidora 並保持登入；非成員只會取得這個分享的觀看權限，不會建立 Vidora 帳號。",
  googleIdle: "尚未使用 Google 驗證。",
  googleAuthorized: (email: string): string => `${email}：已獲准觀看`,
  googleDenied: (email: string): string => `${email}：未在獲准名單，請切換帳號`,
  googleLogin: "使用 Google 驗證",
  googleRelogin: "切換 Google 帳號",
  privacyNote:
    "觀看密碼不會放入網址或瀏覽器儲存空間。Google 驗證返回後，請視需要重新輸入觀看密碼。每次新開或重新載入頁面並成功解鎖，會計為一次觀看；切換影片不另計次。",
  unlockSubmit: "驗證並觀看",
  unlockBusy: "驗證中…",
  googleCancelled: "已取消 Google 驗證，可再試一次。",
  googleDeniedNotice: "這個 Google 帳號未獲准觀看，請切換獲准的帳號。",
  googleFailed: "Google 驗證未完成，請稍後再試。",
  selectionHint: "選擇影片後，即可在這裡觀看。",
  selectionEmpty: "目前沒有開放觀看的影片，請稍後重新整理清單。",
  retry: "重新確認分享連結",
  noscript: "請啟用 JavaScript，才能驗證並觀看此分享影片。",
  reconnecting: "服務暫時無法連線，正在等待重新連線；目前畫面、影片與播放位置會保留。",
  reconnected: "服務已重新連線，目前畫面與播放位置已保留。",
  sourceChanged: "影片來源已變更，請重新開啟分享連結。",

  /* ── folder list (share.html:39-52, share.ts:1147-1235) ───────────────── */
  listTitle: "影片清單",
  listToggleOpen: "開啟影片清單",
  listToggleCollapse: "收合影片清單",
  listToggleExpand: "展開影片清單",
  listAria: "獲准觀看的影片",
  listRefresh: "重新整理影片清單",
  listEmpty: "目前沒有開放觀看的影片。",
  videoSelected: "已選取",
  videoChoose: "選取播放",
  videoCompleted: "✓ 已看完",
  videoLastPosition: (time: string): string => `上次 ${time}`,
  durationMissing: "時長未提供",
  listCountLabel: (total: number, completed: number): string =>
    `影片清單（${total}）${completed ? `· 已看完 ${completed}` : ""}`,

  /* ── toolbar / actions menu (share.html:63-91) ────────────────────────── */
  toolbarAria: "影片工具",
  captionsTool: "字幕樣式",
  chaptersTool: "小節",
  askTool: "Ask AI",
  moreActions: "更多動作",
  moreLabel: "更多",
  viewingLegend: "個人觀看操作",
  playGroup: "播放",
  play: "播放",
  pause: "暫停",
  seekBack: "−10 秒",
  seekForward: "+10 秒",
  speedLabel: "速度",
  mute: "靜音",
  unmute: "取消靜音",
  volumeLabel: "音量",
  loop: "重複播放",
  watchGroup: "觀看",
  theater: "劇院模式",
  snapshot: "截圖",
  fullscreen: "全螢幕",
  fullscreenExit: "離開全螢幕",
  fullscreenTitle: "全螢幕（F）",
  fullscreenUnavailableTitle: "此瀏覽器不支援全螢幕播放。",
  shortcutsSummary: "快速鍵",
  shortcuts:
    "空白鍵或 K 播放／暫停、←／→ 或 J／L 跳轉 10 秒、0–9 跳至影片比例、M 靜音、C 字幕、F 全螢幕、T 劇院模式、,／. 調整速度。輸入或操作控制項時不會觸發。",

  /* ── caption bar (share.html:130-140) ─────────────────────────────────── */
  captionModeLabel: "字幕",
  captionNone: "無",
  captionTranslated: "中文",
  captionBilingual: "雙語",
  captionLanguageAria: "字幕語言",
  captionFormatLabel: "字幕格式",
  captionFormatTitle: "切換畫面字幕呈現",

  /* ── player notices (share.ts:680, :934-1064) ────────────────────────── */
  fullscreenFallback: "此瀏覽器不支援全螢幕播放，請繼續使用頁內播放器。",
  fullscreenFailed: "無法開啟全螢幕，請繼續使用頁內播放器。",
  mediaNetworkPaused: "影片連線暫時中斷，正在重試；播放位置會保留。",
  retryingPlayback: "正在重試播放…",
  playbackPending: "影片暫時無法播放，準備完成後會自動重試。",
  playbackFailed: "影片無法播放，請嘗試其他瀏覽器。",
  jumpedTo: (time: string): string => `已跳到 ${time}。`,
  operationUnavailable: "此操作暫時無法使用，請確認影片已載入後再試。",

  /* ── snapshot figure (share.html:144-149, share.ts:965-1064) ──────────── */
  snapshotCanvasAria: "影片截圖，包含目前字幕",
  snapshotCaption: (time: string): string => `影片截圖 · ${time}（保留目前字幕）`,
  snapshotSave: "儲存截圖 PNG",
  snapshotClear: "清除截圖",
  snapshotTakenFullscreen: "已擷取截圖，離開全螢幕後可預覽與儲存。",
  snapshotTaken: "已擷取截圖，可於播放器下方預覽與儲存 PNG。",
  snapshotFailed: "此瀏覽器目前無法截圖，請確認影片已載入後重試。",
  snapshotSaveFailed: "無法儲存截圖，請重新擷取後再試。",
  snapshotCleared: "截圖已清除。",
  snapshotFilename: "vidora-screenshot.png",

  /* ── caption style panel (share.html:201-209, share.ts:816-821) ───────── */
  captionStyleLegend: "字幕樣式",
  captionStyleHelp: "調整僅儲存在此瀏覽器的此分享／影片，不會修改分享者資料。",
  captionStyleReset: "恢復分享者預設",
  captionStyleResetDone:
    "已清除我的字幕調整與記住的設定值，恢復目前分享者的預設；播放設定未變更。",

  /* ── viewer identity (share.html:151, share.ts:493-500) ───────────────── */
  historyLink: "個人觀看紀錄",
  historyLinkLabel: (email: string): string => `${email}：個人觀看紀錄`,
  historyLinkTitle: "已登入 Vidora",

  /* ── dock (share.html:154-160) ────────────────────────────────────────── */
  dockAria: "學習工具",
  dockTabsAria: "學習工具分頁",
  dockClose: "關閉側邊面板",

  /* ── ask panel (share.html:161-198, share.ts:1795-2141) ───────────────── */
  askHeading: "影片學習助理",
  askBadge: "AI",
  askClear: "清除對話",
  askClearAria: "清除對話",
  askHistoryAria: "對話紀錄",
  askQuestionAria: "針對這部影片提問",
  askQuestionPlaceholder: "問一個關於影片的問題…",
  askIncludeFrame: "附上目前畫面",
  askCapture: "擷取畫面",
  askCaptureTitle: "手動擷取並固定畫面與時間；清除截圖後恢復自動擷取",
  askWebSearch: "網路搜尋",
  askFollowTime: "跟著目前播放時間",
  askPinnedTimeTitle: "清除截圖後回到目前播放時間",
  askFramePreviewAria: "附上的影片畫面",
  askFrameRemove: "移除畫面附件",
  askStop: "■ 停止",
  askStopAria: "停止生成",
  askSubmitAria: "送出提問",
  askSourcesAria: "引用字幕",
  askWebSourcesAria: "外部網路來源",
  askRoleUser: "你的問題",
  askRolePending: "AI 正在回答",
  askRoleAssistant: "AI 回答",
  askCopy: "複製",
  askCopyAria: "複製這則回答",
  askCopied: "已複製這則回答。",
  askCopyDenied: "瀏覽器未授權剪貼簿存取，請手動選取文字複製。",
  askSourcesLabel: "參考片段",
  askWebSourcesLabel: "外部搜尋資料",
  askSourceFallback: "字幕片段",
  askEmptyAnswer: "目前沒有可用的回答。",
  askTooLong: "問題最多 2000 字，請縮短後再送出。",
  askFrameFailedNotice: "無法擷取目前畫面，這次提問會略過影格，仍使用逐字稿與時間。",
  askStopped: "已停止生成，這次的內容不會保存。",
  // share.ts:2137/2141 stopAsk uses the semicolon form; `askStopped` (comma)
  // stays for the submit-cancelled fallback (share.ts:2077).
  askStopRequested: "已停止生成；這次的內容不會保存。",
  askStopMissed: "這則回答已完成或已離開，停止要求未變更任何內容。",
  askStopFailed: (message: string): string => `停止要求未完成：${message}`,
  askClearFailed: (message: string): string => `清除失敗，這些對話仍然存在：${message}`,
  askClearedScoped: "對話已清除；這個分享連結與影片不再保留你的提問。",
  askCleared: "對話已清除。",
  askDuplicate: "這個提問已送出過，請按「清除對話」後重新提問。",
  askIncomplete: (message: string): string => `提問未完成：${message}`,
  askPinned: "已固定目前畫面與時間，送出提問時會附上這張畫面。",
  askPinFailed: "目前無法擷取畫面，請確認影片已載入後再試。",
  askFrameAttached: "送出時會附上固定截圖，或自動擷取目前畫面與時間。",
  askFrameSkipped: "這次只使用逐字稿與時間，不附上畫面。",
  askFrameRemoved: "已移除畫面附件，這次提問只使用逐字稿與時間。",
  askFrameDisabled: "目前設定的模型不支援畫面",
  askFrameEnabled: "每次提問自動擷取目前畫面；手動擷取可固定畫面",
  askQuotaAnonymous: (remaining: number, limit: number): string =>
    `匿名提問剩餘 ${remaining} 次（累計上限 ${limit} 次，用過不重置）。若你已登入 Vidora，會優先使用自己的每月額度。`,
  askQuotaClosed: "分享者未開放匿名提問；已登入且具 AI 權限的觀看者仍可使用自己的額度。",
  askWebSearchTitle: (label: string): string => `使用 ${label} 搜尋網路`,
} as const;

/** share.html:171-174 — the four generic starters (never AI-generated, Q01). */
export const SHARE_ASK_SUGGESTIONS: readonly { question: string; label: string }[] = [
  { label: "核心內容", question: "請簡介這部影片的核心內容與重點" },
  { label: "目前畫面", question: "請詳細解釋目前時間點與畫面在做什麼？" },
  { label: "關鍵步驟", question: "這部影片有哪些關鍵概念或操作步驟？" },
  { label: "常見問題", question: "根據原文摘要總結這部影片常見問題" },
];

/** share.ts:1178-1183 `listDuration` verbatim. */
export function listDurationLabel(milliseconds: number | null | undefined): string {
  const value = Number(milliseconds);
  if (!Number.isFinite(value) || value <= 0) return SHARE_VIEWER_COPY.durationMissing;
  const seconds = Math.floor(value / 1000);
  const minutes = Math.floor(seconds / 60);
  return minutes >= 60
    ? `${Math.floor(minutes / 60)}:${String(minutes % 60).padStart(2, "0")}:${String(seconds % 60).padStart(2, "0")}`
    : `${minutes}:${String(seconds % 60).padStart(2, "0")}`;
}

/** share.ts:1653-1659 `askTime` verbatim (snapshot/moment badges). */
export function askTimeLabel(milliseconds: number | null | undefined): string {
  const total = Math.max(0, Math.floor((Number(milliseconds) || 0) / 1000));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = total % 60;
  const two = (value: number): string => String(value).padStart(2, "0");
  return hours ? `${hours}:${two(minutes)}:${two(seconds)}` : `${minutes}:${two(seconds)}`;
}

/** share.ts:2238 / :2253-2255 — the three `?google=` outcome notices. */
export function googleOutcomeNotice(outcome: string | null): string {
  if (outcome === "cancelled") return SHARE_VIEWER_COPY.googleCancelled;
  if (outcome === "denied") return SHARE_VIEWER_COPY.googleDeniedNotice;
  if (outcome === "failed") return SHARE_VIEWER_COPY.googleFailed;
  return "";
}
