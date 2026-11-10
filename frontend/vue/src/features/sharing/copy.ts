/**
 * Share manager copy — transcribed verbatim from the legacy owner UI
 * (frontend/src/share-manager.ts + static/index.html:688-731). Line numbers
 * below point at the legacy source of each string so behaviour-equivalence
 * review can diff them directly (S15 keeps the viewer-facing pages free of any
 * retention disclosure — nothing viewer-facing lives here; this dialog is the
 * owner's management UI only).
 */

/** share-manager.ts:197 — status chip labels; unknown states read 狀態不明. */
export const SHARE_STATUS_LABELS: Record<string, string> = {
  active: "分享中",
  expired: "已到期",
  revoked: "已取消",
  exhausted: "觀看次數已用完",
  source_changed: "影片已變更，請重建連結",
  unavailable: "目前無法觀看",
};

export const SHARE_STATUS_UNKNOWN = "狀態不明";

export function shareStatusLabel(status: string): string {
  return SHARE_STATUS_LABELS[status] ?? SHARE_STATUS_UNKNOWN;
}

/** share-manager.ts:804 — change delivery status labels. */
export const SHARE_DELIVERY_LABELS: Record<string, string> = {
  sent: "已交付 SMTP",
  unknown: "失敗或結果不明（不自動重寄）",
  attempted: "處理中或結果不明（不自動重寄）",
};

export const SHARE_DELIVERY_UNKNOWN = "結果不明";

export function shareDeliveryLabel(status: string): string {
  return SHARE_DELIVERY_LABELS[status] ?? SHARE_DELIVERY_UNKNOWN;
}

export const SHARE_COPY = {
  /* ── dialog shell (index.html:688-700, share-manager.ts:1012-1032) ────── */
  titleVideo: "外部影片分享",
  titleFolder: "資料夾分享",
  closeLabel: "關閉分享管理", // index.html:691
  intro: "訪客可在獨立頁面播放影片、調整個人觀看設定與截圖；只有你開放 Ask AI 時才能提問，不能上傳影片或修改工作區資料。影片與資料夾可建立多個連結，各自調整設定或取消分享。",
  unavailableTitle: "目前無法對外分享",
  unavailableBody: "為保護本機模式的影片與 API，請先請管理員啟用 Google 登入，再建立外部分享連結。",
  listUrlHelp: "分享清單會持續顯示完整網址，可隨時重新開啟並複製。舊版分享會提供同一分享的固定網址，原網址仍有效；請妥善保管，勿公開張貼。",
  loading: "正在載入分享設定…", // share-manager.ts:1029
  refreshError: (message: string): string => `無法載入分享清單：${message}`, // :883
  folderVideosIncomplete: "資料夾影片載入不完整。", // :868

  /* ── create form (index.html:701-726) ─────────────────────────────────── */
  createLegend: "建立新連結",
  createHelp: "建立後可在下方每個連結的「調整一般分享設定」修改觀看限制，網址與統計保持不變；資料夾影片選取、Ask AI 與變更通知分別管理。",
  folderSelectionTitle: "選取可觀看的影片",
  folderSelectionHelp: "僅分享明確選取且可播放的影片。可清空選取並保留同一連結，之後再加入影片；新增或移入資料夾的影片不會自動加入任何分享連結。",
  labelField: "連結名稱（選填）",
  labelPlaceholder: "例如：客戶審閱",
  passwordField: "觀看密碼（選填）",
  passwordHelp: "8–128 個字元；不填則不要求密碼。請另行傳送密碼。",
  expiresField: "到期時間（選填）",
  expiresHelp: "未填寫即代表此連結不會過期，直到你手動取消。",
  maxViewsField: "觀看次數上限（選填）",
  maxViewsPlaceholder: "不限制",
  viewCountHelp: "每次新開或重新載入頁面並成功解鎖計為一次觀看；不是不重複人數，也不會按影片串流請求重複計算。",
  emailsField: "限定 Google 帳號電子郵件（選填，最多 20 位）",
  emailsPlaceholder: "以逗號、分號或換行分隔",
  emailsHelp: "不填則不限定帳號；指定後，觀看者須登入清單內的 Google 帳號。只驗證觀看身分，不授予工作區存取權，不會寄送驗證碼，也不需要寄信服務。",
  emailUnavailable: "尚未設定寄信服務（SMTP），無法寄送資料夾變更通知；不影響限定 Google 帳號觀看。請聯絡管理員設定通知寄信服務。",
  watermarkEnabled: "顯示視覺浮水印（含已驗證的收件者與時間）", // index.html:720
  watermarkTextField: "浮水印文字",
  subtitlesEnabled: "允許觀看現有字幕（中文／雙語）", // index.html:722
  chaptersEnabled: "公開影片小節（唯讀與跳播）",
  watermarkHelp: "浮水印僅供嚇阻，不是 DRM；隱藏下載按鈕也無法防止錄影、截圖或技術性下載。",
  createButton: "建立分享連結",
  creating: "處理中…", // share-manager.ts:263
  createDone: "分享已建立。可隨時重新開啟分享清單，查看與複製完整網址。", // :967
  createMissingShare: "伺服器未回傳分享連結，請重新整理清單確認。", // :965
  createFailed: (message: string): string => `建立分享失敗：${message}`, // :970
  passwordInvalid: "觀看密碼須為 8–128 個字元。", // :898

  /* ── list shell (index.html:728-731) ──────────────────────────────────── */
  listTitle: "連結與觀看統計",
  refreshButton: "重新整理",
  listHelp: "可隨時查看、複製完整網址與觀看統計。展開「調整一般分享設定」可修改名稱、密碼、期限、次數、Google 帳號、浮水印與字幕，不需重建連結。取消分享無法復原，所有對應網址與觀看授權都會失效；已開啟的播放頁最遲約 15 秒停止。",
  listEmpty: "尚未建立分享連結。", // share-manager.ts:265
  unnamedLink: "未命名連結", // :272

  /* ── card facts (share-manager.ts:275-302) ────────────────────────────── */
  factViews: "觀看次數",
  factShareId: "通知用分享識別碼",
  factCreated: "建立時間",
  factExpires: "到期時間",
  factLastView: "最近觀看",
  factPassword: "觀看密碼",
  factEmails: "限定 Google 帳號",
  factWatermark: "視覺浮水印",
  factSubtitles: "字幕",
  factChapters: "影片小節",
  factAi: "Ask AI",
  factRevoked: "取消時間",
  notSet: "未設定", // formatDate empty (share-manager.ts:223-225)
  noLimit: "不限制",
  noViewsYet: "尚無觀看",
  passwordSet: "已設定（不會顯示密碼）",
  passwordUnset: "未設定",
  emailsUnlimited: "未限定",
  watermarkOff: "關閉",
  watermarkDefault: "僅供授權觀看",
  subtitlesAllowed: "允許觀看",
  subtitlesNone: "不提供",
  chaptersPublic: "公開（唯讀）",
  chaptersHidden: "不公開",
  aiOpenNoAnon: "已開放（匿名未設定，僅登入者可用）",
  aiOpenRemaining: (remaining: number): string => `已開放（匿名剩餘 ${remaining} 次）`,
  aiClosed: "未開放",

  /* ── stats details (share-manager.ts:303-316) ─────────────────────────── */
  statsSummary: "觀看統計與最近紀錄",
  statsHelp: "每次成功解鎖新頁面計一次觀看；每日日期依 UTC 統計，觀看時間依選取的顯示時區。",
  dailyTitle: "每日觀看",
  dailyRow: (day: string, views: number): string => `${day}：${views} 次`,
  dailyEmpty: "尚無每日紀錄。",
  recentTitle: "最近觀看（電子郵件已遮罩）",
  recentGuest: "未驗證電子郵件的訪客",
  recentEmpty: "尚無觀看紀錄。",

  /* ── link controls (share-manager.ts:907-949) ─────────────────────────── */
  linkUnavailable: "分享目前無法使用，請確認登入設定或聯絡管理員。", // :915
  linkInvalid: "未取得有效分享網址，請重新整理清單或聯絡管理員。", // :909
  shareUrlLabel: "分享網址",
  copyButton: "複製網址",
  copyDone: "分享網址已複製。若有設定密碼，請另外傳送。", // :944
  copyFailed: "無法自動複製，網址已選取。請按 Ctrl+C（Mac：⌘C），或長按複製。", // :944
  linkInactive: "此連結目前無法讓新訪客入場；複製網址不會恢復授權。", // :947

  /* ── actions (share-manager.ts:318-355) ───────────────────────────────── */
  revokeButton: "取消分享",
  revokeConfirm: "確定取消此連結？此動作無法復原，已開啟的播放頁也會停止授權。",
  revokeConfirmButton: "確定取消",
  keepLink: "保留連結",
  deleteButton: "刪除",
  deleteConfirmActive: "此連結仍在分享中，刪除後已開啟的播放頁會停止授權；",
  deleteConfirm: (prefix: string): string =>
    `確定刪除此連結？${prefix}此動作無法復原，觀看統計與相關紀錄會一併刪除。`,
  deleteConfirmButton: "確定刪除",
  revokedNotice: "此連結已取消，無法再調整設定，也不能恢復分享。", // :459
  revokeDone: "已取消此分享連結。已開啟的播放頁會於下一次授權檢查停止（最遲約 15 秒）。", // :986
  revokeFailed: (message: string): string => `取消分享失敗：${message}`, // :989
  deleteDone: "已永久刪除分享連結，觀看統計一併移除。", // :1004
  deleteFailed: (message: string): string => `刪除分享連結失敗：${message}`, // :1007

  /* ── general settings (share-manager.ts:452-556) ──────────────────────── */
  settingsSummary: "調整一般分享設定",
  settingsLegend: "此連結的觀看設定",
  settingsLabelField: "連結名稱（選填）",
  passwordModeField: "觀看密碼處理方式",
  passwordModeKeepProtected: "保留目前密碼",
  passwordModeKeepOpen: "維持不要求密碼",
  passwordModeChange: "設定新的觀看密碼",
  passwordModeRemove: "移除觀看密碼",
  passwordNewField: "新的觀看密碼（8–128 個字元）",
  expiresEmptyHelp: "留空則不限制", // timezoneHelp, :362-364
  maxViewsSettingsField: "累計觀看次數上限（留空＝不限制）",
  emailsSettingsField: "限定 Google 帳號電子郵件（選填，最多 20 位）",
  emailsSettingsHelp: "留空不限定帳號；指定後，觀看者須登入清單內的 Google 帳號。只驗證觀看身分，不授予工作區存取權，也不會寄送驗證碼。",
  watermarkSettingsEnabled: "顯示視覺浮水印（含已驗證的觀看者與時間）", // :512
  subtitlesSettingsEnabled: "允許觀看現有字幕（原文／中文／雙語）", // :517
  chaptersSettingsEnabled: "公開影片小節（唯讀與跳播）",
  settingsKeepHelp: "保留同一網址、觀看次數與紀錄。已到期或次數已用完的連結可延長期限、提高或清除上限；不會重設累計次數。",
  settingsRightsHelp: "變更密碼、限定帳號、期限、浮水印、字幕或小節等觀看權限會使已開啟的觀看授權失效，訪客需重新驗證；只改名稱或次數上限不會中斷既有觀看。Ask AI、資料夾影片選取與變更通知須分別儲存。",
  settingsClose: "收合設定",
  settingsSave: "儲存一般分享設定",
  settingsSaving: "正在儲存一般分享設定…", // :417
  settingsSaved: "一般分享設定已更新，原網址與累計觀看統計保留不變。變更觀看權限後，訪客可能需要重新驗證。", // :424
  settingsConflict: "一般分享設定已被其他視窗更新，已重新載入最新內容。未修改的欄位會保留其他視窗的變更；同一欄位若也有修改，將以本次編輯為準。", // :432（X12 草稿保留後的實際行為）
  settingsConflictReloadFailed: "一般分享設定已被其他視窗更新，且無法載入最新內容。請重新整理確認後再儲存。", // :433
  settingsGone: "這個分享連結已取消，無法再調整設定；修改設定不會恢復已取消的連結。", // :443
  settingsUnconfirmed: (message: string): string =>
    `一般分享設定未確認儲存：${message}。請重新整理確認結果後再操作。`, // :447
  settingsMissingShare: "伺服器未回傳更新後的分享設定。", // :422
  settingsResetDraft: "放棄草稿並重新載入",
  settingsChangedElsewhere: (fields: string): string => `其他視窗已變更的欄位：${fields}。`,

  /* ── validation (share-manager.ts:371-406, :873-905) ──────────────────── */
  emailsInvalid: "請提供有效的電子郵件，最多 20 位收件者。這些電子郵件須能以 Google 帳號登入。", // :373
  viewLimitInvalid: "觀看次數上限須為 1–1,000,000 的正整數。", // :377
  labelTooLong: "連結名稱與浮水印文字不可超過 80 個字元。", // :384/:901
  passwordSettingsInvalid: "新的觀看密碼須為 8–128 個字元。", // :400
  passwordModeInvalid: "請選擇保留、更換或移除觀看密碼。", // :402
  expiryInPast: "到期時間必須晚於現在。", // :892

  /* ── Ask AI settings (share-manager.ts:557-645) ───────────────────────── */
  aiTitle: "Ask AI 提問",
  aiInvalidNotice: "此連結已失效，無法再調整 Ask AI。", // :608
  aiAllowLabel: "允許觀看者針對這部影片使用 Ask AI",
  aiLimitField: "匿名累計提問上限（留空＝不開放匿名提問）",
  aiLimitPlaceholder: "留空表示不開放匿名提問",
  aiUsageNoLimit: (used: number): string => `匿名提問目前未設定上限（不開放）；已使用 ${used} 次。`,
  aiUsageRemaining: (used: number, remaining: number): string =>
    `匿名提問已使用 ${used} 次，剩餘 ${remaining} 次；上限是累計次數，調高不會重設已用量。`,
  aiHelp: "未勾選時所有觀看者都不能提問。已登入且具 AI 權限的觀看者一律使用自己的每月額度，不會佔用這裡的匿名次數。",
  aiSave: "儲存 Ask AI 設定",
  aiLimitInvalid: "匿名上限需為 0–1000000 的整數，或留空表示不開放匿名提問。", // :565
  aiUncheckedNote: "取消勾選後不會開放匿名提問；仍會保留上限數字，重新勾選即可沿用。", // :570
  aiSaved: "Ask AI 設定已更新。匿名上限採累計次數，調高不會重設已用量。", // :593
  aiConflict: "Ask AI 設定已被其他視窗更新，已重新載入最新內容，請確認後再儲存。", // :597
  aiGone: "這個分享連結已取消，無法再變更 Ask AI 設定。", // :600
  aiFailed: (message: string): string => `Ask AI 設定未儲存：${message}`, // :601
  aiChangedElsewhere: (fields: string): string => `其他視窗已變更的欄位：${fields}。`,

  /* ── folder selection editor (share-manager.ts:763-795) ───────────────── */
  selectionLegend: "此連結可觀看的影片",
  selectionSave: "儲存影片選取（不寄送通知）",
  selectionSaved: (added: number, removed: number): string =>
    `已儲存，未寄信。最近變更：新增 ${added} 部、移除 ${removed} 部；可在變更紀錄明確選取通知與收件者。新影片不會自動分享。`, // :778
  selectionFailed: (message: string): string =>
    `無法確認分享更新結果：${message}。請重新整理確認已儲存內容再操作；尚未寄送通知。`, // :791

  /* ── change history + notifications (share-manager.ts:797-851) ────────── */
  changesSummary: "分享內容變更與自選通知",
  changesCounts: (added: number, removed: number): string =>
    `累計新增 ${added} 部、移除 ${removed} 部（不含建立時選取）。移出、來源／擁有者變更與封存的自動撤回也會記錄。`,
  changesHelp: "以下保留最近 1000 筆逐片變更；累計數不受清理影響。儲存不寄信；每次最多勾選 100 筆、每筆最多通知 20 位不同收件者，指定後才寄出數量摘要。不包含影片標題、密碼或驗證碼，也不訂閱後續通知。",
  changeRow: (when: string, action: string, title: string): string => `${when} · ${action}：${title}`,
  changeAdded: "新增",
  changeRemoved: "移除",
  changeFallbackTitle: "影片",
  changesEmpty: "尚無內容變更。",
  notifyRecipientsField: "本次通知收件者（最多 20 位，以逗號分隔；不改變觀看權限）",
  notifyRecipientsPlaceholder: "viewer@example.com",
  notifySend: "寄送所選變更通知",
  notifyNoEmail: "SMTP 尚未設定，內容已保留；未嘗試寄信。", // :828
  notifyInvalid: "請勾選變更，並輸入 1–20 位有效收件者。", // :834
  notifyUncertain: "內容已保留；部分通知失敗、處理中或結果不明。為避免重複寄信，不會重寄相同紀錄給相同收件者。詳見紀錄。", // :844
  notifySent: "內容已保留；通知已交付 SMTP（不保證送達信箱）。相同變更與收件者不會重複寄送。", // :844
  notifyFailed: (message: string): string =>
    `分享內容不受影響；通知未完成或回應遺失：${message}。重新整理查看寄送紀錄；重送相同選擇不會重複寄信。`, // :847

  /* ── folder picker (share-manager.ts:658-758) ─────────────────────────── */
  pickerEmpty: "目前沒有可播放的影片。",
  pickerSearchPlaceholder: "搜尋影片名稱…",
  pickerSearchLabel: "搜尋可分享的影片",
  pickerSelectAllFiltered: (count: number): string => `全選目前搜尋結果（${count}）`,
  pickerSelectAll: (count: number): string => `全選全部影片（${count}）`,
  pickerClear: "清除全部",
  pickerCount: (selected: number, total: number): string => `已選取 ${selected} / ${total} 部影片`,
  pickerCountFiltered: (visible: number): string => `（搜尋中顯示 ${visible} 部）`,
  pickerListLabel: "可分享的影片",
  pickerNoMatch: "沒有符合搜尋的影片。",
  pickerFavorite: "已收藏",
  pickerUnselected: "未選取",
  durationMissing: "時長未提供", // formatDuration, :647-654
  defaultVideoTitle: "影片", // videoTitle, :655-657

  /* ── misc ─────────────────────────────────────────────────────────────── */
  timezoneGuardMessage: "請先關閉分享管理，再切換顯示時區。", // :368
} as const;

/** Settings-field labels for the X12 conflict comparison line. */
export const SHARE_SETTING_FIELD_LABELS: Record<string, string> = {
  label: "連結名稱",
  max_views: "觀看次數上限",
  allowed_emails: "限定 Google 帳號",
  watermark_enabled: "視覺浮水印",
  watermark_text: "浮水印文字",
  subtitles_enabled: "字幕",
  allow_chapters: "影片小節",
  expires_at: "到期時間",
  password: "觀看密碼",
  allow_ai: "Ask AI",
  ai_anonymous_limit: "匿名累計提問上限",
};
