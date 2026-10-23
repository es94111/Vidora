(() => {
  "use strict";
  const $ = (id) => document.getElementById(id);
  const statuses = { active: "分享中", expired: "已到期", revoked: "已取消", exhausted: "觀看次數已用完", source_changed: "影片已變更，請重建連結", unavailable: "目前無法觀看" };
  let hooks;
  let dialog;
  let revision = 0;
  let listRevision = 0;
  let videoId = "";
  let sharingEnabled = false;
  let emailAvailable = false;
  let loading = false;
  let submitting = false;
  let shares = [];
  const freshLinks = new Map();

  function node(tag, text, className) {
    const element = document.createElement(tag);
    if (text !== undefined) element.textContent = String(text);
    if (className) element.className = className;
    return element;
  }
  function message(id, text) {
    $(id).textContent = text;
    $(id).hidden = !text;
  }
  function formatDate(value) {
    if (!value) return "未設定";
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? "日期無效" : date.toLocaleString("zh-TW", { timeZoneName: "short" });
  }
  function clearSecrets() {
    $("sharePassword").value = "";
    freshLinks.clear();
    $("shareCreatedLinks").replaceChildren();
    $("shareCreated").hidden = true;
  }
  function reset() {
    revision += 1;
    listRevision += 1;
    videoId = "";
    submitting = false;
    loading = false;
    shares = [];
    clearSecrets();
    $("shareEmails").value = "";
    $("shareLinkList").replaceChildren();
    $("shareCreateFields").disabled = true;
  }
  function dismiss() {
    reset();
    hooks.closeDialog(dialog);
  }
  function current(scope) {
    if (scope !== revision || !dialog.open) return false;
    if (String(hooks.getVideo()?.id || "") !== videoId) {
      dismiss();
      return false;
    }
    return true;
  }
  function updateControls() {
    $("shareCreateFields").disabled = loading || submitting || !sharingEnabled;
    $("shareCreateButton").disabled = loading || submitting || !sharingEnabled;
    $("shareCreateButton").textContent = submitting ? "處理中…" : "建立分享連結";
    $("shareRefreshButton").disabled = loading || submitting;
    $("shareEmails").disabled = !emailAvailable;
    $("shareWatermarkText").disabled = !$("shareWatermarkEnabled").checked;
    dialog.querySelectorAll("[data-share-mutation]").forEach((button) => { button.disabled = loading || submitting; });
  }
  function endpoint() {
    return `/api/videos/${encodeURIComponent(videoId)}/shares`;
  }
  async function api(path, options = {}) {
    return hooks.request(path, { credentials: "same-origin", cache: "no-store", ...options });
  }
  function pair(list, label, value) {
    list.append(node("dt", label), node("dd", value));
  }
  function renderList(scope) {
    const list = $("shareLinkList");
    list.replaceChildren();
    if (!shares.length) list.append(node("p", "尚未建立分享連結。", "share-manager-help"));
    shares.forEach((share) => {
      const card = node("article", undefined, "share-link-card");
      const heading = node("div", undefined, "share-link-heading");
      const status = node("span", statuses[share.status] || "狀態不明", "share-link-status");
      status.dataset.status = share.status;
      heading.append(node("h4", share.label || "未命名連結"), status);
      const facts = node("dl");
      pair(facts, "觀看次數", `${Number(share.view_count || 0)} / ${share.max_views == null ? "不限制" : share.max_views}`);
      pair(facts, "建立時間", formatDate(share.created_at));
      pair(facts, "到期時間", share.expires_at ? formatDate(share.expires_at) : "不限制");
      pair(facts, "最近觀看", share.last_view_at ? formatDate(share.last_view_at) : "尚無觀看");
      pair(facts, "觀看密碼", share.password_protected ? "已設定（不會顯示密碼）" : "未設定");
      pair(facts, "限定收件者", share.allowed_emails?.length ? share.allowed_emails.join("、") : "未限定");
      pair(facts, "視覺浮水印", share.watermark_enabled ? (share.watermark_text || "僅供授權觀看") : "關閉");
      pair(facts, "字幕", share.subtitles_enabled ? "允許觀看" : "不提供");
      if (share.revoked_at) pair(facts, "取消時間", formatDate(share.revoked_at));
      const details = node("details");
      details.append(node("summary", "觀看統計與最近紀錄"), node("p", "每次成功解鎖新頁面計一次觀看；每日日期依伺服器統計時區（UTC），觀看時間以本機時區顯示。"));
      const daily = node("ul");
      (share.daily_views || []).forEach((row) => daily.append(node("li", `${row.day}：${Number(row.views || 0)} 次`)));
      details.append(node("h5", "每日觀看"), daily.children.length ? daily : node("p", "尚無每日紀錄。"));
      const recent = node("ul");
      (share.recent_views || []).forEach((row) => recent.append(node("li", `${formatDate(row.started_at)} · ${row.email || "未驗證電子郵件的訪客"}`)));
      details.append(node("h5", "最近觀看（電子郵件已遮罩）"), recent.children.length ? recent : node("p", "尚無觀看紀錄。"));
      card.append(heading, facts, details);
      if (!share.revoked_at && share.status !== "revoked") {
        const actions = node("div", undefined, "share-link-actions");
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
          cancel.addEventListener("click", () => { if (current(scope) && !submitting) { actions.replaceChildren(revoke); revoke.focus(); } });
          actions.replaceChildren(warning, cancel, confirm);
          cancel.focus();
        });
        actions.append(revoke);
        card.append(actions);
      }
      list.append(card);
    });
    updateControls();
  }
  async function refresh(scope) {
    if (!current(scope)) return;
    const requestRevision = ++listRevision;
    loading = true;
    updateControls();
    message("shareManagerError", "");
    try {
      const result = await api(endpoint());
      if (!current(scope) || requestRevision !== listRevision) return;
      sharingEnabled = result.sharing_enabled === true;
      emailAvailable = result.email_available === true;
      shares = Array.isArray(result.shares) ? result.shares : [];
      $("shareManagerUnavailable").hidden = sharingEnabled;
      $("shareEmailUnavailable").hidden = emailAvailable;
      if (!emailAvailable) $("shareEmails").value = "";
      renderList(scope);
    } catch (error) {
      if (current(scope) && requestRevision === listRevision) message("shareManagerError", `無法載入分享清單：${error.message}`);
    } finally {
      if (current(scope) && requestRevision === listRevision) { loading = false; updateControls(); }
    }
  }
  function localExpiry(value) {
    if (!value) return null;
    const match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(value);
    if (!match) throw new Error("請輸入有效的本機到期時間。");
    const [year, month, day, hour, minute, second] = match.slice(1).map((part) => Number(part || 0));
    const date = new Date(year, month - 1, day, hour, minute, second);
    if (date.getFullYear() !== year || date.getMonth() !== month - 1 || date.getDate() !== day || date.getHours() !== hour || date.getMinutes() !== minute || date.getSeconds() !== Number(second)) throw new Error("此本機時間不存在，請確認日期或日光節約時間。");
    if (date.getTime() <= Date.now()) throw new Error("到期時間必須晚於現在。");
    return date.toISOString();
  }
  function createPayload() {
    const password = $("sharePassword").value;
    if (password && (password.length < 8 || password.length > 128)) throw new Error("觀看密碼須為 8–128 個字元。");
    const max = $("shareMaxViews").value.trim();
    if (max && (!/^\d+$/.test(max) || !Number.isSafeInteger(Number(max)) || Number(max) < 1 || Number(max) > 1000000)) throw new Error("觀看次數上限須為 1–1,000,000 的正整數。");
    const emails = emailAvailable ? [...new Set($("shareEmails").value.split(/[\s,;，；]+/).filter(Boolean).map((email) => email.toLowerCase()))] : [];
    if (emails.length > 20 || emails.some((email) => !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email))) throw new Error("請提供有效的電子郵件，最多 20 位收件者。");
    const label = $("shareLabel").value.trim();
    const watermark = $("shareWatermarkText").value.trim() || "僅供授權觀看";
    if (label.length > 80 || watermark.length > 80) throw new Error("連結名稱與浮水印文字不可超過 80 個字元。");
    return { label, ...(password ? { password } : {}), expires_at: localExpiry($("shareExpires").value), max_views: max ? Number(max) : null, allowed_emails: emails, watermark_enabled: $("shareWatermarkEnabled").checked, watermark_text: watermark, subtitles_enabled: $("shareSubtitlesEnabled").checked };
  }
  function absoluteShareUrl(path) {
    const url = new URL(path, window.location.origin);
    if (url.origin !== window.location.origin || !/^\/s\/[A-Za-z0-9_-]+\/$/.test(url.pathname) || url.search || url.hash) throw new Error("分享已建立，但未取得有效網址。請重新建立連結並取消剛才的分享。");
    return url.href;
  }
  function renderFreshLinks(scope) {
    const list = $("shareCreatedLinks");
    list.replaceChildren();
    $("shareCreated").hidden = freshLinks.size === 0;
    [...freshLinks.values()].reverse().forEach((link) => {
      const group = node("div", undefined, "share-created-link");
      const label = node("label", `${link.label || "未命名連結"} · 新分享網址`);
      const row = node("div", undefined, "share-created-copy");
      const input = node("input");
      input.type = "text";
      input.readOnly = true;
      input.value = link.url;
      input.setAttribute("aria-label", `${link.label || "未命名連結"}的分享網址`);
      const copy = node("button", "複製網址");
      copy.type = "button";
      copy.addEventListener("click", async () => {
        if (!current(scope) || copy.disabled) return;
        copy.disabled = true;
        let copied = false;
        try {
          if (navigator.clipboard?.writeText) { await navigator.clipboard.writeText(link.url); copied = true; }
        } catch (_) { /* A selected read-only field remains usable without clipboard permission. */ }
        if (!current(scope)) return;
        if (!copied) {
          input.focus();
          input.select();
          input.setSelectionRange(0, input.value.length);
          try { copied = Boolean(document.execCommand?.("copy")); } catch (_) { copied = false; }
        }
        message("shareManagerStatus", copied ? "分享網址已複製。請另外傳送密碼。" : "無法自動複製，網址已選取。請按 Ctrl+C（Mac：⌘C），或長按複製。");
        copy.disabled = false;
      });
      label.append(input);
      row.append(label, copy);
      group.append(row);
      list.append(group);
    });
  }
  async function create(event) {
    event.preventDefault();
    const scope = revision;
    if (!current(scope) || loading || submitting || !sharingEnabled) return;
    message("shareManagerError", "");
    let payload;
    try { payload = createPayload(); } catch (error) { message("shareManagerError", error.message); return; }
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
      const url = absoluteShareUrl(share.path);
      freshLinks.set(String(share.id), { label: share.label, url });
      renderFreshLinks(scope);
      message("shareManagerStatus", "分享已建立。請立即複製保存完整網址，關閉視窗後無法取回。");
      await refresh(scope);
    } catch (error) {
      if (current(scope)) message("shareManagerError", `建立分享失敗：${error.message}`);
    } finally {
      if (current(scope)) { submitting = false; updateControls(); }
    }
  }
  async function revokeShare(id, scope) {
    if (!current(scope) || submitting || loading) return;
    submitting = true;
    updateControls();
    message("shareManagerError", "");
    try {
      await api(`${endpoint()}/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (!current(scope)) return;
      shares = shares.map((share) => String(share.id) === String(id) ? { ...share, status: "revoked", revoked_at: new Date().toISOString() } : share);
      freshLinks.delete(String(id));
      renderFreshLinks(scope);
      renderList(scope);
      message("shareManagerStatus", "已取消此分享連結。已開啟的播放頁會於下一次授權檢查停止（最遲約 15 秒）。");
      await refresh(scope);
    } catch (error) {
      if (current(scope)) message("shareManagerError", `取消分享失敗：${error.message}`);
    } finally {
      if (current(scope)) { submitting = false; updateControls(); }
    }
  }
  async function open() {
    const video = hooks.getVideo();
    if (!video?.id) return;
    reset();
    const scope = revision;
    videoId = String(video.id);
    sharingEnabled = emailAvailable = false;
    $("shareCreateForm").reset();
    $("shareManagerVideo").textContent = video.translated_title || video.title || "影片";
    $("shareTimezone").textContent = `依本機時區：${Intl.DateTimeFormat().resolvedOptions().timeZone || "瀏覽器時區"}；不填則不限制。`;
    $("shareManagerUnavailable").hidden = true;
    $("shareEmailUnavailable").hidden = true;
    message("shareManagerError", "");
    message("shareManagerStatus", "正在載入分享設定…");
    hooks.openDialog(dialog, $("shareVideoButton"));
    await refresh(scope);
    if (current(scope)) message("shareManagerStatus", "");
  }
  function init(options) {
    if (hooks) return;
    hooks = options;
    dialog = options.dialog;
    if (!dialog) return;
    $("shareVideoButton").addEventListener("click", open);
    $("shareManagerClose").addEventListener("click", dismiss);
    dialog.addEventListener("cancel", (event) => { event.preventDefault(); dismiss(); });
    dialog.addEventListener("close", reset);
    $("shareCreateForm").addEventListener("submit", create);
    $("shareRefreshButton").addEventListener("click", () => { if (!loading && !submitting) refresh(revision); });
    $("shareWatermarkEnabled").addEventListener("change", updateControls);
  }
  window.VidoraSharing = { init };
})();
