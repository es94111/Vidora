// 由 frontend/src/share-manager.ts 編譯產生 static/share-manager.js；請勿手動編輯 static/share-manager.js。

type ShareManagerFieldKind = "text" | "password" | "datetime-local" | "number" | "checkbox" | "textarea" | "select";
type ShareManagerFieldElement<T extends ShareManagerFieldKind> =
  T extends "textarea" ? HTMLTextAreaElement : T extends "select" ? HTMLSelectElement : HTMLInputElement;
type ShareManagerMessageId = "shareManagerError" | "shareManagerStatus";

interface ShareManagerElementMap {
  sharePassword: HTMLInputElement;
  shareEmails: HTMLTextAreaElement;
  shareLinkList: HTMLDivElement;
  shareCreateFields: HTMLFieldSetElement;
  shareCreateButton: HTMLButtonElement;
  shareRefreshButton: HTMLButtonElement;
  shareWatermarkText: HTMLInputElement;
  shareWatermarkEnabled: HTMLInputElement;
  shareManagerDialog: HTMLDialogElement;
  shareManagerError: HTMLParagraphElement;
  shareManagerStatus: HTMLParagraphElement;
  shareMaxViews: HTMLInputElement;
  shareLabel: HTMLInputElement;
  shareExpires: HTMLInputElement;
  shareFolderVideos: ShareManagerPicker;
  shareCreateForm: HTMLFormElement;
  shareManagerVideo: HTMLParagraphElement;
  shareManagerTitle: HTMLHeadingElement;
  shareFolderSelection: HTMLElement;
  shareTimezone: HTMLElement;
  shareManagerUnavailable: HTMLElement;
  shareEmailUnavailable: HTMLParagraphElement;
  shareVideoButton: HTMLButtonElement;
  shareFolderButton: HTMLButtonElement;
  shareManagerClose: HTMLButtonElement;
  shareSubtitlesEnabled: HTMLInputElement;
  shareChaptersEnabled: HTMLInputElement;
}

interface ShareManagerPicker extends HTMLElement {
  __vidoraPicker?: { values: () => string[] };
}

interface ShareManagerDailyView {
  day: string;
  views?: number | string | null;
}

interface ShareManagerRecentView {
  started_at?: string | null;
  email?: string | null;
}

interface ShareManagerDelivery {
  recipient: string;
  status: string;
}

interface ShareManagerChange {
  id: string;
  created_at?: string | null;
  action?: string | null;
  title?: string | null;
  deliveries?: ShareManagerDelivery[] | null;
}

interface ShareManagerChangeSummary {
  revision?: number | null;
  added?: number | null;
  removed?: number | null;
}

interface ShareManagerItem {
  id: string;
  label?: string | null;
  status: string;
  path?: string | null;
  view_count?: number | string | null;
  max_views?: number | null;
  created_at?: string | null;
  expires_at?: string | null;
  last_view_at?: string | null;
  revoked_at?: string | null;
  password_protected?: boolean | null;
  allowed_emails?: string[] | null;
  watermark_enabled?: boolean | null;
  watermark_text?: string | null;
  subtitles_enabled?: boolean | null;
  allow_chapters?: boolean | null;
  allow_ai?: boolean | null;
  ai_anonymous_limit?: number | null;
  ai_anonymous_used?: number | null;
  settings_revision?: number | null;
  ai_revision?: number | null;
  video_ids?: string[] | null;
  daily_views?: ShareManagerDailyView[] | null;
  recent_views?: ShareManagerRecentView[] | null;
  changes?: ShareManagerChangeSummary | null;
  change_history?: ShareManagerChange[] | null;
}

interface ShareManagerVideo {
  id?: string | number | null;
  title?: string | null;
  translated_title?: string | null;
  duration_ms?: number | null;
  favorite?: boolean | null;
  has_media?: boolean | null;
  archived?: boolean | null;
  folder_archived?: boolean | null;
}

interface ShareManagerTarget {
  id?: string | number | null;
  name?: string | null;
  title?: string | null;
  translated_title?: string | null;
}

interface ShareManagerRequestOptions {
  method?: string;
  headers?: Record<string, string>;
  body?: string;
  credentials?: RequestCredentials;
  cache?: RequestCache;
}

interface ShareManagerApiResponse {
  share?: ShareManagerItem | null;
  shares?: ShareManagerItem[] | null;
  deliveries?: ShareManagerDelivery[] | null;
  sharing_enabled?: boolean | null;
  email_available?: boolean | null;
  videos?: ShareManagerVideo[] | null;
  total?: number | null;
}

interface ShareManagerRequestError extends Error {
  status?: number;
}

interface ShareManagerSettingsFields {
  label: HTMLInputElement;
  passwordMode: HTMLSelectElement;
  password: HTMLInputElement;
  expires: HTMLInputElement;
  initialExpiry: string;
  max: HTMLInputElement;
  emails: HTMLTextAreaElement;
  watermark: HTMLInputElement;
  watermarkText: HTMLInputElement;
  subtitles: HTMLInputElement;
  chapters: HTMLInputElement;
  clearPassword: () => void;
}

interface ShareManagerSettingsPayload {
  expected_settings_revision: number;
  label: string;
  max_views: number | null;
  allowed_emails: string[];
  watermark_enabled: boolean;
  watermark_text: string;
  subtitles_enabled: boolean;
  allow_chapters: boolean;
  expires_at?: string | null;
  password?: string;
}

interface ShareManagerCreatePayload {
  video_ids?: string[] | null;
  label: string;
  password?: string;
  expires_at: string | null;
  max_views: number | null;
  allowed_emails: string[];
  watermark_enabled: boolean;
  watermark_text: string;
  subtitles_enabled: boolean;
  allow_chapters: boolean;
}

interface ShareManagerInitOptions {
  dialog: HTMLDialogElement | null;
  request: (path: string, options?: ShareManagerRequestOptions) => Promise<ShareManagerApiResponse>;
  getVideo: () => ShareManagerTarget | null | undefined;
  getFolder?: () => ShareManagerTarget | null | undefined;
  openDialog: (dialog: HTMLDialogElement, trigger?: HTMLElement | null) => void;
  closeDialog: (dialog: HTMLDialogElement) => void;
}

interface ShareManagerGlobalApi {
  init: (options: ShareManagerInitOptions) => void;
}

(() => {
  "use strict";
  const $ = <K extends keyof ShareManagerElementMap>(id: K): ShareManagerElementMap[K] => document.getElementById(id) as ShareManagerElementMap[K];
  const statuses = { active: "分享中", expired: "已到期", revoked: "已取消", exhausted: "觀看次數已用完", source_changed: "影片已變更，請重建連結", unavailable: "目前無法觀看" };
  let hooks!: ShareManagerInitOptions;
  let dialog!: HTMLDialogElement;
  let revision = 0;
  let listRevision = 0;
  let videoId = "";
  let folderMode = false;
  let folderVideos: ShareManagerVideo[] = [];
  let folderVideosLoaded = false;
  let sharingEnabled = false;
  let emailAvailable = false;
  let loading = false;
  let submitting = false;
  let shares: ShareManagerItem[] = [];
  let settingsSequence = 0;

  function node<K extends keyof HTMLElementTagNameMap>(tag: K, text?: string | null, className?: string): HTMLElementTagNameMap[K] {
    const element = document.createElement(tag);
    if (text !== undefined) element.textContent = String(text);
    if (className) element.className = className;
    return element;
  }
  function message(id: ShareManagerMessageId, text: string) {
    $(id).textContent = text;
    $(id).hidden = !text;
  }
  function formatDate(value: string | null | undefined) {
    return window.VidoraTime.format(value, { withZone: true, empty: "未設定" });
  }
  function clearSettingsSecrets() {
    dialog?.querySelectorAll<HTMLInputElement>("[data-share-secret]").forEach((input) => { input.value = ""; });
  }
  function clearSecrets() {
    $("sharePassword").value = "";
    clearSettingsSecrets();
  }
  function reset() {
    revision += 1;
    listRevision += 1;
    videoId = "";
    submitting = false;
    loading = false;
    shares = [];
    folderVideos = [];
    folderVideosLoaded = false;
    clearSecrets();
    $("shareEmails").value = "";
    $("shareLinkList").replaceChildren();
    $("shareCreateFields").disabled = true;
  }
  function dismiss() {
    reset();
    hooks.closeDialog(dialog);
  }
  function current(scope: number) {
    if (scope !== revision || !dialog.open) return false;
    if (String((folderMode ? hooks.getFolder?.() : hooks.getVideo())?.id || "") !== videoId) {
      dismiss();
      return false;
    }
    return true;
  }
  function updateControls() {
    $("shareCreateFields").disabled = loading || submitting || !sharingEnabled || (folderMode && !folderVideosLoaded);
    $("shareCreateButton").disabled = loading || submitting || !sharingEnabled || (folderMode && !folderVideosLoaded);
    $("shareCreateButton").textContent = submitting ? "處理中…" : "建立分享連結";
    $("shareRefreshButton").disabled = loading || submitting;
    $("shareWatermarkText").disabled = !$("shareWatermarkEnabled").checked;
    dialog.querySelectorAll<HTMLButtonElement | HTMLFieldSetElement | HTMLInputElement>("[data-share-mutation]").forEach((control) => {
      control.disabled = loading || submitting || !sharingEnabled || (control.dataset.shareEmailRequired === "true" && !emailAvailable);
    });
  }
  function endpoint() {
    return `/api/${folderMode ? "folders" : "videos"}/${encodeURIComponent(videoId)}/shares`;
  }
  async function api(path: string, options: ShareManagerRequestOptions = {}): Promise<ShareManagerApiResponse> {
    return hooks.request(path, { credentials: "same-origin", cache: "no-store", ...options });
  }
  function pair(list: HTMLElement, label: string, value: string) {
    list.append(node("dt", label), node("dd", value));
  }
  function renderList(scope: number) {
    const list = $("shareLinkList");
    clearSettingsSecrets();
    list.replaceChildren();
    if (!shares.length) list.append(node("p", "尚未建立分享連結。", "share-manager-help"));
    shares.forEach((share) => {
      const card = node("article", undefined, "share-link-card");
      const heading = node("div", undefined, "share-link-heading");
      const status = node("span", statuses[share.status as keyof typeof statuses] || "狀態不明", "share-link-status");
      status.dataset.status = share.status;
      heading.append(node("h4", share.label || "未命名連結"), status);
      const facts = node("dl");
      pair(facts, "觀看次數", `${Number(share.view_count || 0)} / ${share.max_views == null ? "不限制" : share.max_views}`);
      if (folderMode) pair(facts, "通知用分享識別碼", share.id);
      pair(facts, "建立時間", formatDate(share.created_at));
      pair(facts, "到期時間", share.expires_at ? formatDate(share.expires_at) : "不限制");
      pair(facts, "最近觀看", share.last_view_at ? formatDate(share.last_view_at) : "尚無觀看");
      pair(facts, "觀看密碼", share.password_protected ? "已設定（不會顯示密碼）" : "未設定");
      pair(facts, "限定 Google 帳號", share.allowed_emails?.length ? share.allowed_emails.join("、") : "未限定");
      pair(facts, "視覺浮水印", share.watermark_enabled ? (share.watermark_text || "僅供授權觀看") : "關閉");
      pair(facts, "字幕", share.subtitles_enabled ? "允許觀看" : "不提供");
      pair(facts, "影片小節", share.allow_chapters ? "公開（唯讀）" : "不公開");
      pair(facts, "Ask AI", share.allow_ai
        ? (share.ai_anonymous_limit == null ? "已開放（匿名未設定，僅登入者可用）" : `已開放（匿名剩餘 ${Math.max(0, Number(share.ai_anonymous_limit) - Number(share.ai_anonymous_used || 0))} 次）`)
        : "未開放");
      if (share.revoked_at) pair(facts, "取消時間", formatDate(share.revoked_at));
      const details = node("details");
      details.append(node("summary", "觀看統計與最近紀錄"), node("p", "每次成功解鎖新頁面計一次觀看；每日日期依 UTC 統計，觀看時間依選取的顯示時區。"));
      const daily = node("ul");
      (share.daily_views || []).forEach((row) => daily.append(node("li", `${row.day}：${Number(row.views || 0)} 次`)));
      details.append(node("h5", "每日觀看"), daily.children.length ? daily : node("p", "尚無每日紀錄。"));
      const recent = node("ul");
      (share.recent_views || []).forEach((row) => recent.append(node("li", `${formatDate(row.started_at)} · ${row.email || "未驗證電子郵件的訪客"}`)));
      details.append(node("h5", "最近觀看（電子郵件已遮罩）"), recent.children.length ? recent : node("p", "尚無觀看紀錄。"));
      card.append(heading, linkControls(share, scope), generalSettings(share, scope), aiSettings(share, scope), facts, details);
      if (folderMode) card.append(folderSelectionEditor(share, scope), changeHistory(share, scope));
      const activeLink = !share.revoked_at && share.status !== "revoked";
      const actions = node("div", undefined, "share-link-actions");
      const controls: HTMLButtonElement[] = [];
      const restore = () => { actions.replaceChildren(...controls); };
      if (activeLink) {
        const revoke = node("button", "取消分享", "share-danger");
        revoke.type = "button";
        revoke.dataset.shareMutation = "true";
        revoke.addEventListener("click", () => {
          if (!current(scope) || submitting || loading) return;
          const warning = node("p", "確定取消此連結？此動作無法復原，已開啟的播放頁也會停止授權。");
          const confirm = node("button", "確定取消", "share-danger");
          const cancel = node("button", "保留連結");
          confirm.type = cancel.type = "button";
          confirm.dataset.shareMutation = cancel.dataset.shareMutation = "true";
          confirm.addEventListener("click", () => revokeShare(share.id, scope));
          cancel.addEventListener("click", () => { if (current(scope) && !submitting) { restore(); revoke.focus(); } });
          actions.replaceChildren(warning, cancel, confirm);
          cancel.focus();
        });
        controls.push(revoke);
      }
      const remove = node("button", "刪除", "share-danger");
      remove.type = "button";
      remove.dataset.shareMutation = "true";
      remove.addEventListener("click", () => {
        if (!current(scope) || submitting || loading) return;
        const stopped = share.status === "active" ? "此連結仍在分享中，刪除後已開啟的播放頁會停止授權；" : "";
        const warning = node("p", `確定刪除此連結？${stopped}此動作無法復原，觀看統計與相關紀錄會一併刪除。`);
        const confirm = node("button", "確定刪除", "share-danger");
        const cancel = node("button", "保留連結");
        confirm.type = cancel.type = "button";
        confirm.dataset.shareMutation = cancel.dataset.shareMutation = "true";
        confirm.addEventListener("click", () => deleteShare(share.id, scope));
        cancel.addEventListener("click", () => { if (current(scope) && !submitting) { restore(); remove.focus(); } });
        actions.replaceChildren(warning, cancel, confirm);
        cancel.focus();
      });
      controls.push(remove);
      restore();
      card.append(actions);
      list.append(card);
    });
    updateControls();
  }
  function localDateTime(value: string | null | undefined) {
    return window.VidoraTime.localInput(value);
  }
  function timezoneHelp() {
    return `依${window.VidoraTime.label()}顯示與輸入；留空則不限制。`;
  }
  window.addEventListener("vidora:timezone-beforechange", (event) => {
    if ($("shareManagerDialog")?.open) {
      event.preventDefault();
      message("shareManagerError", "請先關閉分享管理，再切換顯示時區。");
    }
  });
  function allowedEmails(value: string) {
    const emails = [...new Set<string>(value.split(/[\s,;，；]+/).filter(Boolean).map((email) => email.toLowerCase()))];
    if (emails.length > 20 || emails.some((email) => !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email))) throw new Error("請提供有效的電子郵件，最多 20 位收件者。這些電子郵件須能以 Google 帳號登入。");
    return emails;
  }
  function viewLimit(value: string) {
    const max = value.trim();
    if (max && (!/^\d+$/.test(max) || !Number.isSafeInteger(Number(max)) || Number(max) < 1 || Number(max) > 1000000)) throw new Error("觀看次數上限須為 1–1,000,000 的正整數。");
    return max ? Number(max) : null;
  }
  function settingsPayload(share: ShareManagerItem, fields: ShareManagerSettingsFields) {
    const label = fields.label.value.trim();
    const watermark = fields.watermarkText.value.trim() || "僅供授權觀看";
    if (label.length > 80 || watermark.length > 80) throw new Error("連結名稱與浮水印文字不可超過 80 個字元。");
    const payload: ShareManagerSettingsPayload = {
      expected_settings_revision: share.settings_revision ?? 0,
      label, max_views: viewLimit(fields.max.value), allowed_emails: allowedEmails(fields.emails.value),
      watermark_enabled: fields.watermark.checked, watermark_text: watermark, subtitles_enabled: fields.subtitles.checked,
      allow_chapters: fields.chapters.checked,
    };
    // Keep untouched instants exact, including expired dates and the repeated hour at a DST change.
    if (fields.expires.value !== fields.initialExpiry) payload.expires_at = localExpiry(fields.expires.value);
    if (fields.passwordMode.value === "change") {
      const password = fields.password.value;
      if (password.length < 8 || password.length > 128) throw new Error("新的觀看密碼須為 8–128 個字元。");
      payload.password = password;
    } else if (fields.passwordMode.value === "remove") payload.password = "";
    else if (fields.passwordMode.value !== "keep") throw new Error("請選擇保留、更換或移除觀看密碼。");
    return payload;
  }
  function focusSettings(id: string | number) {
    [...$("shareLinkList").querySelectorAll<HTMLElement>(".share-general-settings")].find((section) => section.dataset.shareId === String(id))?.querySelector("summary")?.focus();
  }
  async function saveSettings(share: ShareManagerItem, scope: number, editor: HTMLElement, fields: ShareManagerSettingsFields, status: HTMLElement) {
    if (!current(scope) || loading || submitting || !sharingEnabled || !$("shareLinkList").contains(editor)) return;
    let payload;
    try { payload = settingsPayload(share, fields); }
    catch (error) { status.textContent = (error as Error).message; status.hidden = false; return; }
    submitting = true;
    updateControls();
    message("shareManagerError", "");
    message("shareManagerStatus", "");
    status.textContent = "正在儲存一般分享設定…";
    status.hidden = false;
    try {
      const result = await api(`${endpoint()}/${encodeURIComponent(share.id)}`, {
        method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
      });
      if (!current(scope)) return;
      if (!result.share) throw new Error("伺服器未回傳更新後的分享設定。");
      shares = shares.map((row) => String(row.id) === String(share.id) ? { ...row, ...result.share } : row);
      renderList(scope);
      message("shareManagerStatus", "一般分享設定已更新，原網址與累計觀看統計保留不變。變更觀看權限後，訪客可能需要重新驗證。");
      focusSettings(share.id);
    } catch (error) {
      if (!current(scope)) return;
      status.hidden = true;
      if ((error as ShareManagerRequestError).status === 409) {
        const refreshed = await refresh(scope);
        if (current(scope)) {
          message("shareManagerError", refreshed
            ? "一般分享設定已被其他視窗更新，已重新載入最新內容。請確認後再儲存，不會覆寫其他人的變更。"
            : "一般分享設定已被其他視窗更新，且無法載入最新內容。請重新整理確認後再儲存。");
          focusSettings(share.id);
        }
        return;
      }
      if ((error as ShareManagerRequestError).status === 410) {
        shares = shares.map((row) => String(row.id) === String(share.id) ? { ...row, status: "revoked" } : row);
        renderList(scope);
        await refresh(scope);
        if (current(scope)) message("shareManagerError", "這個分享連結已取消，無法再調整設定；修改設定不會恢復已取消的連結。");
        return;
      }
      status.textContent = `一般分享設定未確認儲存：${(error as Error).message}。請重新整理確認結果後再操作。`;
      status.hidden = false;
    } finally {
      fields.clearPassword();
      if (current(scope)) { submitting = false; updateControls(); }
    }
  }
  function generalSettings(share: ShareManagerItem, scope: number) {
    const editor = node("details", undefined, "share-general-settings");
    editor.dataset.shareId = String(share.id);
    const summary = node("summary", "調整一般分享設定");
    editor.append(summary);
    if (share.revoked_at || share.status === "revoked") {
      editor.append(node("p", "此連結已取消，無法再調整設定，也不能恢復分享。", "share-manager-help"));
      return editor;
    }
    const prefix = `share-settings-${++settingsSequence}`;
    const group = node("fieldset", undefined, "share-settings-fields");
    group.dataset.shareMutation = "true";
    group.append(node("legend", "此連結的觀看設定"));
    const field = <T extends ShareManagerFieldKind>(name: string, text: string, type: T, value = "") => {
      const label = node("label", text);
      const input = node(type === "textarea" || type === "select" ? type : "input", undefined, `share-settings-${name}`) as ShareManagerFieldElement<T>;
      if (input.tagName === "INPUT") (input as HTMLInputElement).type = type;
      input.value = value;
      input.id = `${prefix}-${name}`;
      label.setAttribute("for", input.id);
      if (type === "checkbox") label.replaceChildren(input, document.createTextNode(text));
      else label.append(input);
      return { label, input };
    };
    const name = field("label", "連結名稱（選填）", "text", share.label || "");
    name.input.maxLength = 80;
    const mode = field("password-mode", "觀看密碼處理方式", "select", "keep");
    [["keep", share.password_protected ? "保留目前密碼" : "維持不要求密碼"], ["change", "設定新的觀看密碼"], ["remove", "移除觀看密碼"]].forEach(([value, text]) => {
      const option = node("option", text);
      option.value = value;
      mode.input.append(option);
    });
    mode.input.value = "keep";
    const password = field("password", "新的觀看密碼（8–128 個字元）", "password");
    password.input.minLength = 8;
    password.input.maxLength = 128;
    password.input.autocomplete = "new-password";
    password.input.dataset.shareSecret = "true";
    const expires = field("expires", "到期時間（留空＝不限制）", "datetime-local", localDateTime(share.expires_at));
    expires.input.step = "1";
    const timezone = node("small", timezoneHelp());
    timezone.id = `${prefix}-timezone`;
    expires.input.setAttribute("aria-describedby", timezone.id);
    expires.label.append(timezone);
    const max = field("max-views", "累計觀看次數上限（留空＝不限制）", "number", share.max_views == null ? "" : String(share.max_views));
    max.input.min = "1";
    max.input.max = "1000000";
    max.input.step = "1";
    max.input.inputMode = "numeric";
    const emails = field("emails", "限定 Google 帳號電子郵件（選填，最多 20 位）", "textarea", (share.allowed_emails || []).join("\n"));
    emails.input.rows = 2;
    emails.input.placeholder = "以逗號、分號或換行分隔";
    const emailHelp = node("p", "留空不限定帳號；指定後，觀看者須登入清單內的 Google 帳號。只驗證觀看身分，不授予工作區存取權，也不會寄送驗證碼。", "share-manager-help");
    emailHelp.id = `${prefix}-email-help`;
    emails.input.setAttribute("aria-describedby", emailHelp.id);
    const watermark = field("watermark-enabled", "顯示視覺浮水印（含已驗證的觀看者與時間）", "checkbox");
    watermark.label.className = "share-check";
    watermark.input.checked = Boolean(share.watermark_enabled);
    const watermarkText = field("watermark-text", "浮水印文字", "text", share.watermark_text || "僅供授權觀看");
    watermarkText.input.maxLength = 80;
    const subtitles = field("subtitles-enabled", "允許觀看現有字幕（原文／中文／雙語）", "checkbox");
    subtitles.label.className = "share-check";
    subtitles.input.checked = Boolean(share.subtitles_enabled);
    const chapters = field("allow-chapters", "公開影片小節（唯讀與跳播）", "checkbox");
    chapters.label.className = "share-check";
    chapters.input.checked = Boolean(share.allow_chapters);
    const grid = node("div", undefined, "share-form-grid");
    grid.append(name.label, mode.label, password.label, expires.label, max.label);
    const clearPassword = () => {
      password.input.value = "";
      mode.input.value = "keep";
      password.label.hidden = true;
      password.input.disabled = true;
    };
    clearPassword();
    mode.input.addEventListener("change", () => {
      password.input.value = "";
      password.label.hidden = mode.input.value !== "change";
      password.input.disabled = mode.input.value !== "change";
      if (mode.input.value === "change") password.input.focus();
    });
    const syncWatermark = () => { watermarkText.input.disabled = !watermark.input.checked; };
    watermark.input.addEventListener("change", syncWatermark);
    syncWatermark();
    const status = node("p", "", "share-settings-status");
    status.hidden = true;
    status.setAttribute("role", "alert");
    const actions = node("div", undefined, "share-settings-actions");
    const save = node("button", "儲存一般分享設定", "share-primary");
    const close = node("button", "收合設定");
    save.type = close.type = "button";
    save.dataset.shareMutation = close.dataset.shareMutation = "true";
    const fields = { label: name.input, passwordMode: mode.input, password: password.input, expires: expires.input, initialExpiry: expires.input.value, max: max.input,
      emails: emails.input, watermark: watermark.input, watermarkText: watermarkText.input, subtitles: subtitles.input, chapters: chapters.input, clearPassword };
    save.addEventListener("click", () => saveSettings(share, scope, editor, fields, status));
    close.addEventListener("click", () => { if (current(scope) && !submitting) { clearPassword(); editor.open = false; summary.focus(); } });
    editor.addEventListener("toggle", () => { if (!editor.open) clearPassword(); });
    actions.append(close, save);
    group.append(grid, emails.label, emailHelp, watermark.label, watermarkText.label, subtitles.label, chapters.label,
      node("p", "保留同一網址、觀看次數與紀錄。已到期或次數已用完的連結可延長期限、提高或清除上限；不會重設累計次數。", "share-manager-help"),
      node("p", "變更密碼、限定帳號、期限、浮水印、字幕或小節等觀看權限會使已開啟的觀看授權失效，訪客需重新驗證；只改名稱或次數上限不會中斷既有觀看。Ask AI、資料夾影片選取與變更通知須分別儲存。", "share-manager-help"),
      actions, status);
    editor.append(group);
    return editor;
  }
  async function saveAi(share: ShareManagerItem, revisionValue: number | null | undefined, scope: number, allow: HTMLInputElement, limitInput: HTMLInputElement, status: HTMLElement, button: HTMLButtonElement) {
    if (!current(scope) || loading || submitting) return;
    const raw = limitInput.value.trim();
    let limit = null;
    if (raw !== "") {
      if (!/^\d+$/.test(raw) || Number(raw) > 1000000) {
        status.textContent = "匿名上限需為 0–1000000 的整數，或留空表示不開放匿名提問。";
        status.hidden = false;
        limitInput.focus();
        return;
      }
      limit = Number(raw);
    }
    if (!allow.checked && limit !== null) {
      status.textContent = "取消勾選後不會開放匿名提問；仍會保留上限數字，重新勾選即可沿用。";
    }
    submitting = true;
    button.disabled = true;
    updateControls();
    message("shareManagerError", "");
    try {
      const result = await api(`${endpoint()}/${encodeURIComponent(share.id)}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ allow_ai: allow.checked, ai_anonymous_limit: limit, expected_revision: revisionValue }),
      });
      if (!current(scope)) return;
      const updated = result.share;
      if (!updated) throw new Error("伺服器未回傳更新後的分享設定。");
      shares = shares.map((row) => String(row.id) === String(share.id) ? { ...row, ...updated } : row);
      renderList(scope);
      message("shareManagerStatus", "Ask AI 設定已更新。匿名上限採累計次數，調高不會重設已用量。");
    } catch (error) {
      if (!current(scope)) return;
      if ((error as ShareManagerRequestError).status === 409) {
        await refresh(scope);
        if (current(scope)) message("shareManagerError", "Ask AI 設定已被其他視窗更新，已重新載入最新內容，請確認後再儲存。");
        return;
      }
      status.textContent = (error as ShareManagerRequestError).status === 410
        ? "這個分享連結已取消，無法再變更 Ask AI 設定。"
        : `Ask AI 設定未儲存：${(error as Error).message}`;
      status.hidden = false;
    } finally {
      if (current(scope)) { submitting = false; updateControls(); }
    }
  }
  function aiSettings(share: ShareManagerItem, scope: number) {
    const section = node("section", undefined, "share-ai-settings");
    section.append(node("h5", "Ask AI 提問"));
    if (share.revoked_at || share.status === "revoked" || share.status === "expired") {
      section.append(node("p", "此連結已失效，無法再調整 Ask AI。", "share-manager-help"));
      return section;
    }
    const toggle = node("label", undefined, "share-ai-toggle");
    const allow = document.createElement("input");
    allow.type = "checkbox";
    allow.checked = Boolean(share.allow_ai);
    toggle.append(allow, document.createTextNode("允許觀看者針對這部影片使用 Ask AI"));
    const limitLabel = node("label", "匿名累計提問上限（留空＝不開放匿名提問）", "share-ai-limit");
    const limit = document.createElement("input");
    limit.type = "number";
    limit.min = "0";
    limit.max = "1000000";
    limit.step = "1";
    limit.inputMode = "numeric";
    limit.placeholder = "留空表示不開放匿名提問";
    limit.value = share.ai_anonymous_limit == null ? "" : String(share.ai_anonymous_limit);
    limitLabel.append(limit);
    const used = Math.max(0, Number(share.ai_anonymous_used || 0));
    const remaining = share.ai_anonymous_limit == null ? null : Math.max(0, Number(share.ai_anonymous_limit) - used);
    const facts = node("p", share.ai_anonymous_limit == null
      ? `匿名提問目前未設定上限（不開放）；已使用 ${used} 次。`
      : `匿名提問已使用 ${used} 次，剩餘 ${remaining} 次；上限是累計次數，調高不會重設已用量。`,
      "share-manager-help");
    const help = node("p", "未勾選時所有觀看者都不能提問。已登入且具 AI 權限的觀看者一律使用自己的每月額度，不會佔用這裡的匿名次數。",
      "share-manager-help");
    const status = node("p", "", "share-manager-help share-ai-status");
    status.hidden = true;
    status.setAttribute("role", "status");
    status.setAttribute("aria-live", "polite");
    const save = node("button", "儲存 Ask AI 設定", "share-ai-save");
    save.type = "button";
    save.dataset.shareMutation = "true";
    save.addEventListener("click", () => saveAi(share, share.ai_revision, scope, allow, limit, status, save));
    const actions = node("div", undefined, "share-ai-actions");
    actions.append(save);
    section.append(toggle, limitLabel, facts, help, actions, status);
    return section;
  }
  function formatDuration(milliseconds: number | null | undefined) {
    if (!Number.isFinite(milliseconds) || milliseconds! <= 0) return "時長未提供";
    const seconds = Math.floor(milliseconds! / 1000);
    const minutes = Math.floor(seconds / 60);
    return minutes >= 60
      ? `${Math.floor(minutes / 60)}:${String(minutes % 60).padStart(2, "0")}:${String(seconds % 60).padStart(2, "0")}`
      : `${minutes}:${String(seconds % 60).padStart(2, "0")}`;
  }
  function videoTitle(video: ShareManagerVideo | null | undefined) {
    return String(video?.translated_title || video?.title || "影片");
  }
  function mountFolderChoices(container: ShareManagerPicker, selectedIds: Array<string | number> | null | undefined) {
    const selected = new Set((selectedIds || []).map(String));
    const known = new Set(folderVideos.map((video) => String(video.id)));
    container.replaceChildren();
    container.classList.add("folder-share-picker");
    if (!folderVideos.length) {
      container.append(node("p", "目前沒有可播放的影片。", "folder-share-empty"));
      container.__vidoraPicker = { values: () => [] };
      return;
    }
    const toolbar = node("div", undefined, "folder-share-toolbar");
    const search = node("input");
    search.type = "search";
    search.className = "folder-share-search";
    search.placeholder = "搜尋影片名稱…";
    search.setAttribute("aria-label", "搜尋可分享的影片");
    const selectAll = node("label", undefined, "folder-share-select-all");
    const selectAllInput = node("input");
    selectAllInput.type = "checkbox";
    selectAllInput.className = "folder-share-select-all-input";
    const selectAllLabel = node("span", "全選目前搜尋結果");
    selectAll.append(selectAllInput, selectAllLabel);
    const clear = node("button", "清除全部", "folder-share-clear");
    clear.type = "button";
    const count = node("p", "", "folder-share-selection-count");
    count.setAttribute("role", "status");
    count.setAttribute("aria-live", "polite");
    const list = node("ul", undefined, "folder-share-video-list");
    list.setAttribute("aria-label", "可分享的影片");
    const empty = node("p", "沒有符合搜尋的影片。", "folder-share-empty");
    empty.hidden = true;
    toolbar.append(search, selectAll, clear);
    container.append(toolbar, count, list, empty);
    const entries = folderVideos.map((video) => {
      const id = String(video.id);
      const item = node("li", undefined, "folder-share-video");
      const label = node("label", undefined, "folder-share-choice");
      const input = node("input");
      input.type = "checkbox";
      input.value = id;
      input.checked = selected.has(id);
      const text = node("span", undefined, "folder-share-video-text");
      const metaNode = node("span", [formatDuration(video.duration_ms), video.favorite ? "已收藏" : "", selected.has(id) ? "" : "未選取"].filter(Boolean).join(" · "), "folder-share-video-meta");
      text.append(node("span", videoTitle(video), "folder-share-video-title"), metaNode);
      label.append(input, text);
      item.append(label);
      list.append(item);
      input.addEventListener("change", () => {
        if (input.checked) selected.add(id);
        else selected.delete(id);
        metaNode.textContent = [formatDuration(video.duration_ms), video.favorite ? "已收藏" : "", input.checked ? "" : "未選取"].filter(Boolean).join(" · ");
        sync();
      });
      return { id, input, title: videoTitle(video) };
    });
    function visibleEntries() {
      const query = search.value.trim().toLowerCase();
      return entries.filter((entry) => !query || entry.title.toLowerCase().includes(query));
    }
    function sync() {
      const query = search.value.trim().toLowerCase();
      entries.forEach((entry) => { entry.input.closest("li")!.hidden = Boolean(query) && !entry.title.toLowerCase().includes(query); });
      const visible = visibleEntries();
      const checked = visible.filter((entry) => entry.input.checked);
      selectAllInput.disabled = !visible.length;
      selectAllInput.checked = Boolean(visible.length) && checked.length === visible.length;
      selectAllInput.indeterminate = checked.length > 0 && checked.length < visible.length;
      selectAllLabel.textContent = query ? `全選目前搜尋結果（${visible.length}）` : `全選全部影片（${visible.length}）`;
      clear.disabled = !selected.size;
      count.textContent = `已選取 ${selected.size} / ${entries.length} 部影片${query ? `（搜尋中顯示 ${visible.length} 部）` : ""}`;
      empty.hidden = Boolean(visible.length);
    }
    search.addEventListener("input", sync);
    selectAllInput.addEventListener("change", () => {
      visibleEntries().forEach((entry) => {
        entry.input.checked = selectAllInput.checked;
        if (selectAllInput.checked) selected.add(entry.id);
        else selected.delete(entry.id);
        const video = folderVideos.find((item) => String(item.id) === entry.id);
        entry.input.closest("li")!.querySelector(".folder-share-video-meta")!.textContent = [formatDuration(video?.duration_ms), video?.favorite ? "已收藏" : "", selectAllInput.checked ? "" : "未選取"].filter(Boolean).join(" · ");
      });
      sync();
    });
    clear.addEventListener("click", () => {
      selected.clear();
      entries.forEach((entry) => { entry.input.checked = false; });
      entries.forEach((entry) => {
        const video = folderVideos.find((item) => String(item.id) === entry.id);
        entry.input.closest("li")!.querySelector(".folder-share-video-meta")!.textContent = [formatDuration(video?.duration_ms), video?.favorite ? "已收藏" : "", "未選取"].filter(Boolean).join(" · ");
      });
      sync();
    });
    container.__vidoraPicker = {
      values: () => {
        const result = entries.filter((entry) => entry.input.checked).map((entry) => entry.id);
        const seen = new Set(result);
        [...(selected as Set<string>)].forEach((id) => { if (!known.has(id) && !seen.has(id)) result.push(id); });
        return result;
      },
    };
    sync();
  }
  function checkedVideoIds(container: ShareManagerPicker) {
    return container.__vidoraPicker ? container.__vidoraPicker.values() : [];
  }
  function folderSelectionEditor(share: ShareManagerItem, scope: number) {
    const group = node("fieldset", undefined, "folder-share-editor");
    group.append(node("legend", "此連結可觀看的影片"));
    const choices = node("div");
    mountFolderChoices(choices, share.video_ids || []);
    group.append(choices);
    const readOnly = share.status === "revoked" || Boolean(share.revoked_at);
    group.disabled = readOnly;
    if (!readOnly) {
      const save = node("button", "儲存影片選取（不寄送通知）");
      save.type = "button";
      save.dataset.shareMutation = "true";
      save.addEventListener("click", async () => {
        if (!current(scope) || submitting || loading || !folderVideosLoaded) return;
        const ids = checkedVideoIds(choices);
        submitting = true;
        updateControls();
        message("shareManagerError", "");
        try {
          const result = await api(`${endpoint()}/${encodeURIComponent(share.id)}`, {
            method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ video_ids: ids, expected_revision: share.changes?.revision ?? 0 }),
          });
          if (!current(scope)) return;
          const added = (result.share?.changes?.added ?? 0) - (share.changes?.added ?? 0);
          const removed = (result.share?.changes?.removed ?? 0) - (share.changes?.removed ?? 0);
          message("shareManagerStatus", `已儲存，未寄信。最近變更：新增 ${added} 部、移除 ${removed} 部；可在變更紀錄明確選取通知與收件者。新影片不會自動分享。`);
          await refresh(scope);
        } catch (error) { if (current(scope)) message("shareManagerError", `無法確認分享更新結果：${(error as Error).message}。請重新整理確認已儲存內容再操作；尚未寄送通知。`); }
        finally { if (current(scope)) { submitting = false; updateControls(); } }
      });
      group.append(save);
    }
    return group;
  }
  function changeHistory(share: ShareManagerItem, scope: number) {
    const group = node("details");
    group.append(node("summary", "分享內容變更與自選通知"));
    const summary = share.changes || {};
    group.append(node("p", `累計新增 ${summary.added || 0} 部、移除 ${summary.removed || 0} 部（不含建立時選取）。移出、來源／擁有者變更與封存的自動撤回也會記錄。`));
    group.append(node("p", "以下保留最近 1000 筆逐片變更；累計數不受清理影響。儲存不寄信；每次最多勾選 100 筆、每筆最多通知 20 位不同收件者，指定後才寄出數量摘要。不包含影片標題、密碼或驗證碼，也不訂閱後續通知。"));
    const choices: Array<{ checkbox: HTMLInputElement; id: string }> = [];
    const statuses = { sent: "已交付 SMTP", unknown: "失敗或結果不明（不自動重寄）", attempted: "處理中或結果不明（不自動重寄）" };
    (share.change_history || []).forEach((change) => {
      const label = node("label", undefined, "folder-share-choice");
      const checkbox = node("input");
      checkbox.type = "checkbox";
      checkbox.dataset.shareMutation = "true";
      choices.push({ checkbox, id: change.id });
      label.append(checkbox, node("span", `${formatDate(change.created_at)} · ${change.action === "added" ? "新增" : "移除"}：${change.title || "影片"}`));
      group.append(label);
      (change.deliveries || []).forEach((delivery) => group.append(node("p", `${delivery.recipient}：${statuses[delivery.status as keyof typeof statuses] || "結果不明"}`, "share-manager-help")));
    });
    if (!choices.length) group.append(node("p", "尚無內容變更。"));
    const label = node("label", "本次通知收件者（最多 20 位，以逗號分隔；不改變觀看權限）");
    const recipients = node("input");
    recipients.type = "text";
    recipients.placeholder = "viewer@example.com";
    recipients.disabled = !emailAvailable;
    label.append(recipients);
    const send = node("button", "寄送所選變更通知");
    send.type = "button";
    send.dataset.shareMutation = "true";
    send.dataset.shareEmailRequired = "true";
    send.addEventListener("click", async () => {
      if (!current(scope) || submitting || loading) return;
      if (!emailAvailable) { message("shareManagerError", "SMTP 尚未設定，內容已保留；未嘗試寄信。"); return; }
      const emails = [...new Set<string>(recipients.value.split(/[\s,;，；]+/).filter(Boolean).map((email) => email.toLowerCase()))];
      const ids = choices.filter((choice) => choice.checkbox.checked).map((choice) => choice.id);
      if (!ids.length || !emails.length || emails.length > 20 || emails.some((email) => !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email))) {
        message("shareManagerError", "請勾選變更，並輸入 1–20 位有效收件者。"); return;
      }
      submitting = true;
      updateControls();
      message("shareManagerError", "");
      try {
        const result = await api(`${endpoint()}/${encodeURIComponent(share.id)}`, {
          method: "PUT", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ notification: { change_ids: ids, recipients: emails } }),
        });
        if (!current(scope)) return;
        const uncertain = (result.deliveries || []).some((delivery) => delivery.status !== "sent");
        message("shareManagerStatus", uncertain ? "內容已保留；部分通知失敗、處理中或結果不明。為避免重複寄信，不會重寄相同紀錄給相同收件者。詳見紀錄。" : "內容已保留；通知已交付 SMTP（不保證送達信箱）。相同變更與收件者不會重複寄送。");
        await refresh(scope);
      } catch (error) {
        if (current(scope)) message("shareManagerError", `分享內容不受影響；通知未完成或回應遺失：${(error as Error).message}。重新整理查看寄送紀錄；重送相同選擇不會重複寄信。`);
      } finally { if (current(scope)) { submitting = false; updateControls(); } }
    });
    group.append(label, send);
    return group;
  }
  async function refresh(scope: number) {
    if (!current(scope)) return;
    const requestRevision = ++listRevision;
    loading = true;
    updateControls();
    message("shareManagerError", "");
    try {
      if (folderMode) {
        const videos = [];
        let total;
        do {
          const page = await api(`/api/videos?folder_id=${encodeURIComponent(videoId)}&limit=200&offset=${videos.length}`);
          if (!current(scope) || requestRevision !== listRevision) return;
          const batch = page.videos || [];
          videos.push(...batch);
          total = page.total ?? videos.length;
          if (!batch.length && videos.length < total) throw new Error("資料夾影片載入不完整。");
        } while (videos.length < total);
        folderVideos = videos.filter((video) => video.has_media && !video.archived && !video.folder_archived);
        folderVideosLoaded = true;
        mountFolderChoices($("shareFolderVideos"), []);
      }
      const result = await api(endpoint());
      if (!current(scope) || requestRevision !== listRevision) return;
      sharingEnabled = result.sharing_enabled === true;
      emailAvailable = result.email_available === true;
      shares = Array.isArray(result.shares) ? result.shares : [];
      $("shareManagerUnavailable").hidden = sharingEnabled;
      $("shareEmailUnavailable").hidden = !folderMode || emailAvailable;
      renderList(scope);
      return true;
    } catch (error) {
      if (current(scope) && requestRevision === listRevision) message("shareManagerError", `無法載入分享清單：${(error as Error).message}`);
    } finally {
      if (current(scope) && requestRevision === listRevision) { loading = false; updateControls(); }
    }
  }
  function localExpiry(value: string | null | undefined) {
    if (!value) return null;
    const date = new Date(window.VidoraTime.fromLocal(value)!);
    if (date.getTime() <= Date.now()) throw new Error("到期時間必須晚於現在。");
    return date.toISOString();
  }
  function createPayload(): ShareManagerCreatePayload {
    const password = $("sharePassword").value;
    if (password && (password.length < 8 || password.length > 128)) throw new Error("觀看密碼須為 8–128 個字元。");
    const max = viewLimit($("shareMaxViews").value);
    const emails = allowedEmails($("shareEmails").value);
    const label = $("shareLabel").value.trim();
    const watermark = $("shareWatermarkText").value.trim() || "僅供授權觀看";
    if (label.length > 80 || watermark.length > 80) throw new Error("連結名稱與浮水印文字不可超過 80 個字元。");
    const video_ids = folderMode ? checkedVideoIds($("shareFolderVideos")) : null;
    return { ...(folderMode ? { video_ids } : {}), label, ...(password ? { password } : {}), expires_at: localExpiry($("shareExpires").value), max_views: max, allowed_emails: emails, watermark_enabled: $("shareWatermarkEnabled").checked, watermark_text: watermark, subtitles_enabled: $("shareSubtitlesEnabled").checked, allow_chapters: $("shareChaptersEnabled").checked };
  }
  function absoluteShareUrl(path: string) {
    const url = new URL(path, window.location.origin);
    if (url.origin !== window.location.origin || !/^\/s\/[A-Za-z0-9_-]+\/$/.test(url.pathname) || url.search || url.hash) throw new Error("未取得有效分享網址，請重新整理清單或聯絡管理員。");
    return url.href;
  }
  function linkControls(share: ShareManagerItem, scope: number) {
    const group = node("div", undefined, "share-link-copy");
    let url: string;
    try {
      if (!share.path) throw new Error("分享目前無法使用，請確認登入設定或聯絡管理員。");
      url = absoluteShareUrl(share.path);
    } catch (error) { group.append(node("p", (error as Error).message, "share-manager-help")); return group; }
    const label = node("label", "分享網址");
    const row = node("div", undefined, "share-created-copy");
    const input = node("input");
    input.type = "text";
    input.readOnly = true;
    input.value = url;
    input.setAttribute("aria-label", `${share.label || "未命名連結"}的分享網址`);
    const copy = node("button", "複製網址");
    copy.type = "button";
    copy.addEventListener("click", async () => {
      if (!current(scope) || copy.disabled) return;
      copy.disabled = true;
      let copied = false;
      try {
        if (navigator.clipboard?.writeText) { await navigator.clipboard.writeText(url); copied = true; }
      } catch { /* A selected read-only field remains usable without clipboard permission. */ }
      if (!current(scope)) return;
      if (!copied) {
        input.focus();
        input.select();
        input.setSelectionRange(0, input.value.length);
        try { copied = Boolean(document.execCommand?.("copy")); } catch { copied = false; }
      }
      message("shareManagerStatus", copied ? "分享網址已複製。若有設定密碼，請另外傳送。" : "無法自動複製，網址已選取。請按 Ctrl+C（Mac：⌘C），或長按複製。");
      copy.disabled = false;
    });
    label.append(input);
    row.append(label, copy);
    group.append(row);
    if (share.status !== "active") group.append(node("p", "此連結目前無法讓新訪客入場；複製網址不會恢復授權。", "share-manager-help"));
    return group;
  }
  async function create(event: Event) {
    event.preventDefault();
    const scope = revision;
    if (!current(scope) || loading || submitting || !sharingEnabled || (folderMode && !folderVideosLoaded)) return;
    message("shareManagerError", "");
    let payload;
    try { payload = createPayload(); } catch (error) { message("shareManagerError", (error as Error).message); return; }
    submitting = true;
    updateControls();
    try {
      const result = await api(endpoint(), { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload) });
      if (!current(scope)) return;
      $("sharePassword").value = "";
      const share = result.share;
      if (!share) throw new Error("伺服器未回傳分享連結，請重新整理清單確認。");
      shares.unshift(share);
      renderList(scope);
      message("shareManagerStatus", "分享已建立。可隨時重新開啟分享清單，查看與複製完整網址。");
      await refresh(scope);
    } catch (error) {
      if (current(scope)) message("shareManagerError", `建立分享失敗：${(error as Error).message}`);
    } finally {
      if (current(scope)) { $("sharePassword").value = ""; submitting = false; updateControls(); }
    }
  }
  async function revokeShare(id: string, scope: number) {
    if (!current(scope) || submitting || loading) return;
    submitting = true;
    updateControls();
    message("shareManagerError", "");
    try {
      await api(`${endpoint()}/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (!current(scope)) return;
      shares = shares.map((share) => String(share.id) === String(id) ? { ...share, status: "revoked", revoked_at: new Date().toISOString() } : share);
      renderList(scope);
      message("shareManagerStatus", "已取消此分享連結。已開啟的播放頁會於下一次授權檢查停止（最遲約 15 秒）。");
      await refresh(scope);
    } catch (error) {
      if (current(scope)) message("shareManagerError", `取消分享失敗：${(error as Error).message}`);
    } finally {
      if (current(scope)) { submitting = false; updateControls(); }
    }
  }
  async function deleteShare(id: string, scope: number) {
    if (!current(scope) || submitting || loading) return;
    submitting = true;
    updateControls();
    message("shareManagerError", "");
    try {
      await api(`${endpoint()}/${encodeURIComponent(id)}?permanent=1`, { method: "DELETE" });
      if (!current(scope)) return;
      shares = shares.filter((share) => String(share.id) !== String(id));
      renderList(scope);
      message("shareManagerStatus", "已永久刪除分享連結，觀看統計一併移除。");
      await refresh(scope);
    } catch (error) {
      if (current(scope)) message("shareManagerError", `刪除分享連結失敗：${(error as Error).message}`);
    } finally {
      if (current(scope)) { submitting = false; updateControls(); }
    }
  }
  async function open(asFolder = false) {
    folderMode = asFolder;
    const video = folderMode ? hooks.getFolder?.() : hooks.getVideo();
    if (!video?.id) return;
    reset();
    const scope = revision;
    videoId = String(video.id);
    sharingEnabled = emailAvailable = false;
    $("shareCreateForm").reset();
    $("shareManagerVideo").textContent = folderMode ? video.name! : (video.translated_title || video.title || "影片");
    $("shareManagerTitle").textContent = folderMode ? "資料夾分享" : "外部影片分享";
    $("shareFolderSelection").hidden = !folderMode;
    $("shareFolderVideos").replaceChildren();
    $("shareTimezone").textContent = timezoneHelp();
    $("shareManagerUnavailable").hidden = true;
    $("shareEmailUnavailable").hidden = true;
    message("shareManagerError", "");
    message("shareManagerStatus", "正在載入分享設定…");
    hooks.openDialog(dialog, $(folderMode ? "shareFolderButton" : "shareVideoButton"));
    await refresh(scope);
    if (current(scope)) message("shareManagerStatus", "");
  }
  function init(options: ShareManagerInitOptions) {
    if (hooks) return;
    hooks = options;
    dialog = options.dialog!;
    if (!dialog) return;
    $("shareVideoButton").addEventListener("click", () => open(false));
    $("shareFolderButton")?.addEventListener("click", () => open(true));
    $("shareManagerClose").addEventListener("click", dismiss);
    dialog.addEventListener("cancel", (event) => { event.preventDefault(); dismiss(); });
    dialog.addEventListener("close", reset);
    $("shareCreateForm").addEventListener("submit", create);
    $("shareRefreshButton").addEventListener("click", () => { if (!loading && !submitting) refresh(revision); });
    $("shareWatermarkEnabled").addEventListener("change", updateControls);
  }
  (window as unknown as { VidoraSharing: ShareManagerGlobalApi }).VidoraSharing = { init };
})();
