(() => {
  "use strict";
  const $ = (id) => document.getElementById(id);
  const video = $("sharedVideo");
  const wrapper = $("sharePlayerWrap");
  const match = /^\/s\/([A-Za-z0-9_-]+)\/?$/.exec(window.location.pathname);
  const base = match ? `/s/${match[1]}/` : "";
  const pending = new Map();
  let generation = 0;
  let requirements = null;
  let active = false;
  let busy = false;
  let challenge = "";
  let challengeCredentials = "";
  let credentialRevision = 0;
  let pollTimer = null;
  let expiryTimer = null;
  let watermarkTimer = null;
  let expiresAt = null;
  let polling = false;
  let watermark = null;
  let watermarkPosition = 0;
  let suspended = false;

  function message(id, text) {
    $(id).textContent = text;
    $(id).hidden = !text;
  }
  function clearTimers() {
    clearInterval(pollTimer);
    clearTimeout(expiryTimer);
    clearInterval(watermarkTimer);
    pollTimer = expiryTimer = watermarkTimer = null;
  }
  function clearChallenge() {
    challenge = challengeCredentials = "";
    credentialRevision += 1;
    $("shareGuestCode").value = "";
    $("shareGuestCode").required = false;
    $("shareGuestCode").disabled = true;
    $("shareCodeRow").hidden = true;
    message("shareCodeStatus", "");
  }
  function clearSecrets() {
    clearChallenge();
    $("shareGuestPassword").value = "";
    $("shareGuestEmail").value = "";
  }
  function clearMedia() {
    if (document.fullscreenElement === wrapper && document.exitFullscreen) document.exitFullscreen().catch(() => {});
    if (document.pictureInPictureElement === video && document.exitPictureInPicture) document.exitPictureInPicture().catch(() => {});
    video.pause();
    Array.from(video.textTracks || []).forEach((track) => { track.mode = "disabled"; });
    video.querySelectorAll("track, source").forEach((track) => { track.removeAttribute("src"); track.remove(); });
    video.removeAttribute("src");
    video.load();
    $("shareWatermark").textContent = "";
    $("shareWatermark").hidden = true;
    $("sharePlayback").hidden = true;
    $("shareExpiry").textContent = "";
  }
  function reset() {
    generation += 1;
    active = busy = polling = false;
    requirements = watermark = null;
    expiresAt = null;
    clearTimers();
    pending.forEach((timeout, controller) => { clearTimeout(timeout); controller.abort(); });
    pending.clear();
    clearMedia();
    clearSecrets();
    $("shareUnlockForm").hidden = true;
    $("shareTitle").textContent = "分享影片";
    document.title = "分享影片 · Vidora";
    return generation;
  }
  function stopPlayback(reason) {
    reset();
    message("shareStatus", "觀看已停止。");
    message("shareError", reason || "此分享目前無法觀看，請聯絡影片擁有者。");
    $("shareRetry").hidden = false;
  }
  async function request(action, payload) {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), action === "code" ? 60000 : 10000);
    pending.set(controller, timeout);
    try {
      const response = await fetch(base + action, {
        method: payload === undefined ? "GET" : "POST",
        credentials: "same-origin", cache: "no-store", redirect: "error", signal: controller.signal,
        headers: { Accept: "application/json", ...(payload === undefined ? {} : { "Content-Type": "application/json" }) },
        ...(payload === undefined ? {} : { body: JSON.stringify(payload) }),
      });
      const result = await response.json();
      if (!response.ok) {
        const error = new Error(result.error || "此分享目前無法觀看，請聯絡影片擁有者。");
        error.status = response.status;
        throw error;
      }
      return result;
    } catch (error) {
      if (error.status) throw error;
      throw new Error("目前無法連線或回應逾時，請稍後重試。");
    } finally {
      clearTimeout(timeout);
      pending.delete(controller);
    }
  }
  function setBusy(value) {
    busy = value;
    $("shareUnlockFields").disabled = value;
    $("shareSendCode").disabled = value;
    $("shareUnlockButton").disabled = value || Boolean(requirements?.email_required && !challenge);
    $("shareUnlockButton").textContent = value ? "驗證中…" : "驗證並觀看";
  }
  function credentials() {
    const result = {};
    if (requirements?.password_required) {
      const password = $("shareGuestPassword").value;
      if (!password) throw new Error("請輸入觀看密碼。");
      result.password = password;
    }
    if (requirements?.email_required) {
      const email = $("shareGuestEmail").value.trim().toLowerCase();
      if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) throw new Error("請輸入有效的收件者電子郵件。");
      result.email = email;
    }
    return result;
  }
  async function sendCode() {
    if (!requirements?.email_required || busy || active) return;
    const scope = generation;
    message("shareError", "");
    let identity;
    try { identity = credentials(); } catch (error) { message("shareError", error.message); return; }
    clearChallenge();
    const version = credentialRevision;
    setBusy(true);
    try {
      const result = await request("code", identity);
      if (scope !== generation || version !== credentialRevision) return;
      if (typeof result.challenge !== "string" || !result.challenge) throw new Error("驗證信寄送未完成，請重試。");
      challenge = result.challenge;
      challengeCredentials = JSON.stringify(identity);
      $("shareGuestCode").disabled = false;
      $("shareGuestCode").required = true;
      $("shareCodeRow").hidden = false;
      message("shareCodeStatus", result.message || "若符合授權條件，驗證碼將寄至此電子郵件，請於 10 分鐘內輸入。");
    } catch (error) {
      if (scope === generation) message("shareError", error.message);
    } finally {
      if (scope === generation) {
        setBusy(false);
        if (challenge && version === credentialRevision) $("shareGuestCode").focus();
      }
    }
  }
  function protectedUrl(value) {
    if (typeof value !== "string" || !value) throw new Error("分享媒體網址無效。");
    const url = new URL(value, window.location.origin);
    if (url.origin !== window.location.origin || !url.pathname.startsWith(base) || url.search || url.hash) throw new Error("分享媒體網址無效。");
    return url.href;
  }
  function checkExpiry() {
    if (!active) return false;
    if (expiresAt !== null && Date.now() >= expiresAt) {
      stopPlayback("觀看期限已到，請聯絡影片擁有者。");
      return false;
    }
    return true;
  }
  function scheduleExpiry() {
    clearTimeout(expiryTimer);
    expiryTimer = null;
    if (!checkExpiry() || expiresAt === null) return;
    expiryTimer = setTimeout(scheduleExpiry, Math.min(expiresAt - Date.now(), 2147483647));
  }
  function setExpiry(value) {
    expiresAt = value == null ? null : new Date(value).getTime();
    if (expiresAt !== null && !Number.isFinite(expiresAt)) throw new Error("觀看期限無效，請重新確認分享。");
    $("shareExpiry").textContent = expiresAt === null ? "此分享未設定到期時間。" : `本次觀看有效至 ${new Date(expiresAt).toLocaleString("zh-TW", { timeZoneName: "short" })}`;
    scheduleExpiry();
    return active;
  }
  function renderWatermark() {
    if (!checkExpiry() || !watermark?.enabled) return;
    const target = $("shareWatermark");
    target.textContent = [watermark.text || "僅供授權觀看", watermark.viewer || "", new Date().toLocaleString("zh-TW")].filter(Boolean).join("\n");
    target.dataset.corner = ["top-left", "top-right", "middle-right", "middle-left"][watermarkPosition++ % 4];
    target.hidden = false;
  }
  async function checkStatus() {
    if (!checkExpiry() || polling) return;
    const scope = generation;
    polling = true;
    try {
      const result = await request("status");
      if (scope !== generation || !active) return;
      if (result.active !== true) throw new Error("此分享的觀看授權已失效。");
      setExpiry(result.expires_at);
    } catch (error) {
      if (scope === generation && active) stopPlayback(error.message);
    } finally {
      if (scope === generation) polling = false;
    }
  }
  function renderView(view) {
    if (!view || typeof view !== "object") throw new Error("分享內容無效，請重新確認連結。");
    const media = protectedUrl(view.media_url);
    const tracks = (Array.isArray(view.caption_tracks) ? view.caption_tracks : []).map((track) => ({ ...track, url: protectedUrl(track.url) }));
    active = true;
    if (!setExpiry(view.expires_at)) return;
    const title = String(view.translated_title || view.title || "分享影片");
    $("shareTitle").textContent = title;
    document.title = `${title} · Vidora 分享`;
    video.src = media;
    let defaultAssigned = false;
    tracks.forEach((track) => {
      const element = document.createElement("track");
      element.kind = "subtitles";
      element.label = String(track.label || "字幕");
      element.srclang = String(track.language || "zh-Hant");
      element.src = track.url;
      element.default = Boolean(track.default) && !defaultAssigned;
      if (element.default) defaultAssigned = true;
      element.addEventListener("load", () => { if (active && element.default && element.track) element.track.mode = "showing"; });
      video.append(element);
    });
    video.load();
    watermark = view.watermark || { enabled: false };
    renderWatermark();
    if (watermark.enabled) watermarkTimer = setInterval(renderWatermark, 10000);
    pollTimer = setInterval(checkStatus, 15000);
    $("shareUnlockForm").hidden = true;
    $("sharePlayback").hidden = false;
    $("shareRetry").hidden = true;
    message("shareStatus", "驗證成功，可以開始觀看。");
    message("shareError", "");
    clearSecrets();
    $("shareFullscreen").disabled = typeof wrapper.requestFullscreen !== "function";
    $("shareFullscreen").title = $("shareFullscreen").disabled ? "此瀏覽器不支援包含浮水印的全螢幕播放。" : "全螢幕保留視覺浮水印";
  }
  async function unlock(event) {
    event?.preventDefault();
    if (!requirements || busy || active) return;
    const scope = generation;
    message("shareError", "");
    let identity;
    try {
      identity = credentials();
      if (requirements.email_required) {
        if (!challenge || JSON.stringify(identity) !== challengeCredentials) throw new Error("請先寄送電子郵件驗證碼。");
        const code = $("shareGuestCode").value.trim();
        if (!/^\d{6}$/.test(code)) throw new Error("請輸入 6 位數驗證碼。");
        identity = { ...identity, code, challenge };
      }
    } catch (error) { message("shareError", error.message); return; }
    setBusy(true);
    try {
      const result = await request("open", identity);
      if (scope !== generation) return;
      renderView(result.view);
    } catch (error) {
      if (scope !== generation) return;
      if (active) stopPlayback(error.message);
      else {
        message("shareError", error.message);
        message("shareStatus", "尚未解鎖影片。");
        $("shareRetry").hidden = false;
      }
    } finally {
      if (scope === generation) setBusy(false);
    }
  }
  async function initialize() {
    const scope = reset();
    suspended = false;
    $("shareRetry").hidden = true;
    message("shareError", "");
    message("shareStatus", "正在確認分享連結…");
    if (!base) { stopPlayback("分享連結無效，請確認完整網址。"); return; }
    try {
      const result = await request("info");
      if (scope !== generation) return;
      requirements = { password_required: Boolean(result.password_required), email_required: Boolean(result.email_required) };
      $("sharePasswordRow").hidden = !requirements.password_required;
      $("shareGuestPassword").required = requirements.password_required;
      $("shareEmailRow").hidden = !requirements.email_required;
      $("shareGuestEmail").required = requirements.email_required;
      setBusy(false);
      if (!requirements.password_required && !requirements.email_required) await unlock();
      else {
        $("shareUnlockForm").hidden = false;
        message("shareStatus", "請完成驗證以觀看影片。");
        $(requirements.password_required ? "shareGuestPassword" : "shareGuestEmail").focus();
      }
    } catch (error) {
      if (scope === generation) stopPlayback(error.message);
    }
  }
  video.disablePictureInPicture = true;
  video.disableRemotePlayback = true;
  $("shareUnlockForm").addEventListener("submit", unlock);
  $("shareSendCode").addEventListener("click", sendCode);
  $("shareRetry").addEventListener("click", initialize);
  ["shareGuestEmail", "shareGuestPassword"].forEach((id) => $(id).addEventListener("input", () => { clearChallenge(); setBusy(busy); }));
  $("shareFullscreen").addEventListener("click", async () => {
    if (!checkExpiry()) return;
    try {
      if (document.fullscreenElement === wrapper) await document.exitFullscreen();
      else if (wrapper.requestFullscreen) await wrapper.requestFullscreen();
    } catch (_) { message("shareError", "無法開啟全螢幕，請繼續使用頁內播放器。"); }
  });
  video.addEventListener("play", () => { if (!checkExpiry()) video.pause(); });
  video.addEventListener("timeupdate", checkExpiry);
  video.addEventListener("webkitbeginfullscreen", () => { if (watermark?.enabled && video.webkitExitFullscreen) video.webkitExitFullscreen(); });
  video.addEventListener("enterpictureinpicture", () => { if (document.exitPictureInPicture) document.exitPictureInPicture().catch(() => {}); });
  document.addEventListener("visibilitychange", () => { if (!document.hidden && checkExpiry()) checkStatus(); });
  window.addEventListener("pagehide", () => { suspended = true; reset(); });
  window.addEventListener("pageshow", (event) => { if (event.persisted || suspended) initialize(); });
  initialize();
})();
