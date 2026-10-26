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
  let lastCaption = "off";
  let snapshotRevision = 0;
  let downloadUrl = null;
  let downloadTimer = null;
  let folderMode = false;
  let selectedVideo = null;
  let choosingVideo = false;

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
    if (document.webkitFullscreenElement === wrapper && document.webkitExitFullscreen) document.webkitExitFullscreen();
    if (video.webkitDisplayingFullscreen && video.webkitExitFullscreen) video.webkitExitFullscreen();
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
    $("shareViewingFields").disabled = true;
    $("shareCaptions").replaceChildren(new Option("無字幕", "off"));
    $("shareCaptions").value = lastCaption = "off";
    clearSnapshot();
    message("sharePlayerMessage", "");
  }
  function reset() {
    generation += 1;
    active = busy = polling = false;
    requirements = watermark = null;
    folderMode = choosingVideo = false;
    selectedVideo = null;
    delete $("sharePage").dataset.view;
    $("shareFolder").hidden = true;
    $("shareSelectionHint").hidden = true;
    $("shareFolderVideos").replaceChildren();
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
  function syncPlaybackControls() {
    $("shareViewingFields").disabled = !active;
    $("sharePlayPause").textContent = video.paused ? "播放" : "暫停";
    $("shareSpeed").value = String(video.playbackRate);
    $("shareMute").textContent = video.muted ? "取消靜音" : "靜音";
    $("shareMute").setAttribute("aria-pressed", String(video.muted));
    $("shareVolume").value = String(Math.round((video.muted ? 0 : video.volume) * 100));
    $("shareSnapshot").disabled = !active || video.seeking || video.readyState < 2 || !video.videoWidth || !video.videoHeight;
    $("shareFullscreen").disabled = !active || !(wrapper.requestFullscreen || wrapper.webkitRequestFullscreen || (!watermark?.enabled && video.webkitEnterFullscreen));
    $("shareFullscreen").textContent = document.fullscreenElement === wrapper ? "離開全螢幕" : "全螢幕";
    $("shareFullscreen").title = $("shareFullscreen").disabled ? "此瀏覽器不支援包含浮水印的全螢幕播放。" : "全螢幕保留視覺浮水印（F）";
  }
  function selectedValue(id, allowed, fallback) {
    const value = $(id).value;
    return allowed.includes(value) ? value : fallback;
  }
  function applyCaptionStyle() {
    video.dataset.captionSize = selectedValue("shareCaptionSize", ["small", "normal", "large", "xlarge"], "normal");
    video.dataset.captionColor = selectedValue("shareCaptionColor", ["white", "yellow", "green", "cyan"], "white");
    video.dataset.captionBackground = selectedValue("shareCaptionBackground", ["dim", "black", "none"], "dim");
    video.dataset.captionOutline = String($("shareCaptionOutline").checked);
    const line = { top: 12, middle: 45, bottom: 82 }[selectedValue("shareCaptionPosition", ["top", "middle", "bottom"], "bottom")];
    Array.from(video.textTracks || []).forEach((track) => Array.from(track.cues || []).forEach((cue) => {
      cue.snapToLines = false;
      cue.line = line;
      cue.lineAlign = "start";
      cue.position = 50;
      cue.positionAlign = "center";
      cue.align = "center";
      cue.size = 92;
    }));
  }
  function chooseCaptions() {
    const selected = $("shareCaptions").value;
    video.querySelectorAll("track").forEach((element, index) => {
      const mode = String(index) === selected ? "showing" : "disabled";
      if (element.track && element.track.mode !== mode) element.track.mode = mode;
    });
    if (selected !== "off") lastCaption = selected;
    applyCaptionStyle();
  }
  function resetViewingSettings() {
    video.playbackRate = 1;
    video.volume = 1;
    video.muted = video.loop = false;
    $("shareLoop").checked = false;
    $("shareCaptionSize").value = "normal";
    $("shareCaptionColor").value = "white";
    $("shareCaptionBackground").value = "dim";
    $("shareCaptionPosition").value = "bottom";
    $("shareCaptionOutline").checked = true;
    $("sharePage").dataset.theater = "false";
    $("shareTheater").setAttribute("aria-pressed", "false");
    applyCaptionStyle();
    syncPlaybackControls();
  }
  function seekBy(seconds) {
    if (Number.isFinite(video.duration)) video.currentTime = Math.min(video.duration, Math.max(0, video.currentTime + seconds));
  }
  function togglePlayback() {
    if (video.paused) return video.play();
    video.pause();
  }
  function toggleTheater() {
    const enabled = $("sharePage").dataset.theater !== "true";
    $("sharePage").dataset.theater = String(enabled);
    $("shareTheater").setAttribute("aria-pressed", String(enabled));
  }
  async function toggleFullscreen() {
    if (!checkExpiry()) return;
    try {
      if (document.fullscreenElement === wrapper) await document.exitFullscreen();
      else if (document.webkitFullscreenElement === wrapper && document.webkitExitFullscreen) document.webkitExitFullscreen();
      else if (wrapper.requestFullscreen) await wrapper.requestFullscreen();
      else if (wrapper.webkitRequestFullscreen) wrapper.webkitRequestFullscreen();
      else if (!watermark?.enabled && video.webkitEnterFullscreen) video.webkitEnterFullscreen();
      else message("sharePlayerMessage", "此瀏覽器不支援包含浮水印的全螢幕，請使用劇院模式。");
    } catch (_) { message("sharePlayerMessage", "無法開啟全螢幕，請繼續使用頁內播放器。"); }
  }
  function clearSnapshot() {
    snapshotRevision += 1;
    clearTimeout(downloadTimer);
    downloadTimer = null;
    if (downloadUrl) URL.revokeObjectURL(downloadUrl);
    downloadUrl = null;
    const canvas = $("shareSnapshotCanvas");
    canvas.width = canvas.height = 0;
    $("shareSnapshotPreview").hidden = true;
    $("shareSnapshotTime").textContent = "";
  }
  function wrappedLines(context, text, width) {
    return String(text).split("\n").flatMap((paragraph) => {
      const lines = [];
      let line = "";
      for (const character of paragraph) {
        if (line && context.measureText(line + character).width > width) { lines.push(line); line = ""; }
        line += character;
      }
      lines.push(line);
      return lines;
    });
  }
  function captureSnapshot() {
    if (!checkExpiry() || video.seeking || video.readyState < 2 || !video.videoWidth || !video.videoHeight) return;
    clearSnapshot();
    const canvas = $("shareSnapshotCanvas");
    canvas.width = Math.min(1920, video.videoWidth);
    canvas.height = Math.round(canvas.width * video.videoHeight / video.videoWidth);
    try {
      const context = canvas.getContext("2d");
      if (!context) throw new Error("Canvas unavailable");
      context.drawImage(video, 0, 0, canvas.width, canvas.height);
      const fontSize = Math.max(12, canvas.height * 0.045 * ({ small: 0.8, normal: 1, large: 1.3, xlarge: 1.7 }[video.dataset.captionSize] || 1));
      context.font = `${fontSize}px sans-serif`;
      context.textBaseline = "top";
      const captions = Array.from(video.textTracks || []).filter((track) => track.mode === "showing").flatMap((track) => Array.from(track.cues || []).filter((cue) => video.currentTime >= cue.startTime && video.currentTime < cue.endTime).map((cue) => cue.getCueAsHTML().textContent));
      const lines = captions.flatMap((text) => wrappedLines(context, text, canvas.width * 0.9));
      const lineHeight = fontSize * 1.3;
      let y = canvas.height * ({ top: 0.12, middle: 0.45, bottom: 0.82 }[$("shareCaptionPosition").value] || 0.82);
      y = Math.max(0, Math.min(y, canvas.height - lineHeight * lines.length));
      context.textAlign = "center";
      lines.forEach((line) => {
        if (video.dataset.captionBackground !== "none") {
          context.fillStyle = video.dataset.captionBackground === "black" ? "#000" : "#000a";
          context.fillRect((canvas.width - context.measureText(line).width) / 2 - 5, y, context.measureText(line).width + 10, lineHeight);
        }
        context.fillStyle = { white: "#fff", yellow: "#ffef70", green: "#a4f0b5", cyan: "#9fe7ff" }[video.dataset.captionColor] || "#fff";
        context.shadowColor = "#000";
        context.shadowBlur = $("shareCaptionOutline").checked ? 3 : 0;
        context.fillText(line, canvas.width / 2, y);
        y += lineHeight;
      });
      if (watermark?.enabled) {
        const mark = $("shareWatermark");
        const size = Math.max(11, canvas.width * 0.017);
        context.font = `${size}px sans-serif`;
        context.fillStyle = "#ffffff9c";
        context.shadowColor = "#000";
        context.shadowBlur = 4;
        const right = mark.dataset.corner?.endsWith("right");
        context.textAlign = right ? "right" : "left";
        let markY = canvas.height * (mark.dataset.corner?.startsWith("middle") ? 0.48 : 0.12);
        wrappedLines(context, mark.textContent, canvas.width * 0.7).forEach((line) => {
          context.fillText(line, canvas.width * (right ? 0.96 : 0.04), markY);
          markY += size * 1.5;
        });
      }
      $("shareSnapshotTime").textContent = `影片截圖 · ${Math.floor(video.currentTime / 60)}:${String(Math.floor(video.currentTime % 60)).padStart(2, "0")}（保留目前字幕與浮水印）`;
      $("shareSnapshotPreview").hidden = false;
      message("sharePlayerMessage", document.fullscreenElement === wrapper ? "已擷取截圖，離開全螢幕後可預覽與儲存。" : "已擷取截圖，可於播放器下方預覽與儲存 PNG。");
    } catch (_) { clearSnapshot(); message("sharePlayerMessage", "此瀏覽器目前無法截圖，請確認影片已載入後重試。"); }
  }
  function saveSnapshot() {
    if (!checkExpiry() || $("shareSnapshotPreview").hidden) return;
    const scope = generation;
    const snapshot = snapshotRevision;
    try {
      $("shareSnapshotCanvas").toBlob((blob) => {
        if (!blob || scope !== generation || snapshot !== snapshotRevision || !checkExpiry()) return;
        clearTimeout(downloadTimer);
        if (downloadUrl) URL.revokeObjectURL(downloadUrl);
        downloadUrl = URL.createObjectURL(blob);
        const link = document.createElement("a");
        link.href = downloadUrl;
        link.download = "vidora-screenshot.png";
        document.body.append(link);
        link.click();
        link.remove();
        downloadTimer = setTimeout(() => { URL.revokeObjectURL(downloadUrl); downloadUrl = null; downloadTimer = null; }, 10000);
      }, "image/png");
    } catch (_) { message("sharePlayerMessage", "無法儲存截圖，請重新擷取後再試。"); }
  }
  function viewingAction(action) {
    return async (event) => {
      if (!checkExpiry()) return;
      const scope = generation;
      try { await action(event); } catch (_) {
        if (scope === generation) message("sharePlayerMessage", "此操作暫時無法使用，請確認影片已載入後再試。");
      }
      if (scope === generation) syncPlaybackControls();
    };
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
      const result = await request(folderMode && selectedVideo ? `videos/${selectedVideo}/status` : "status");
      if (scope !== generation || !active) return;
      if (result.active !== true) throw new Error("此分享的觀看授權已失效。");
      setExpiry(result.expires_at);
    } catch (error) {
      if (scope === generation && active) stopPlayback(error.message);
    } finally {
      if (scope === generation) polling = false;
    }
  }
  function renderFolder(folder) {
    if (!folder || !Array.isArray(folder.videos)) throw new Error("資料夾內容無效。");
    folderMode = active = true;
    if (!setExpiry(folder.expires_at)) return;
    $("shareFolderTitle").textContent = String(folder.title || "分享資料夾");
    const changes = folder.changes;
    message("shareFolderChanges", changes?.revision ? `分享內容曾變更：累計新增 ${Number(changes.added || 0)} 部、移除 ${Number(changes.removed || 0)} 部；最近更新 ${new Date(changes.changed_at).toLocaleString("zh-TW")}。僅顯示目前獲准觀看的影片。` : "");
    $("shareFolderVideos").replaceChildren();
    folder.videos.forEach((item) => {
      if (!/^[A-Za-z0-9-]+$/.test(item.id)) return;
      const button = document.createElement("button");
      button.type = "button";
      button.textContent = String(item.translated_title || item.title || "分享影片");
      button.dataset.sharedVideo = item.id;
      button.setAttribute("aria-current", String(item.id === selectedVideo));
      button.addEventListener("click", () => selectFolderVideo(item.id));
      const entry = document.createElement("li");
      entry.append(button);
      $("shareFolderVideos").append(entry);
    });
    if (!folder.videos.length) {
      const entry = document.createElement("li");
      entry.textContent = "目前沒有開放觀看的影片。";
      $("shareFolderVideos").append(entry);
    }
    $("sharePage").dataset.view = "folder";
    $("shareFolder").hidden = false;
    $("shareSelectionHint").hidden = !$("sharePlayback").hidden;
    $("shareUnlockForm").hidden = true;
    $("shareRetry").hidden = true;
    clearSecrets();
    message("shareStatus", "驗證成功，請選取資料夾內的影片。");
    clearInterval(pollTimer);
    pollTimer = setInterval(checkStatus, 15000);
  }
  async function selectFolderVideo(id) {
    if (!checkExpiry() || choosingVideo) return;
    choosingVideo = true;
    const scope = generation;
    try {
      const result = await request(`videos/${id}`);
      if (scope !== generation || !active) return;
      clearTimers();
      clearMedia();
      selectedVideo = id;
      renderView(result.view);
      $("shareFolderVideos").querySelectorAll("button").forEach((button) => {
        const current = button.dataset.sharedVideo === id;
        button.setAttribute("aria-current", String(current));
        if (current) button.scrollIntoView?.({ block: "nearest" });
      });
      if (window.matchMedia?.("(max-width: 900px)")?.matches) $("sharePlayback").scrollIntoView?.({ behavior: "smooth", block: "start" });
    } catch (error) {
      if (scope === generation) stopPlayback(error.message);
    } finally {
      if (scope === generation) choosingVideo = false;
    }
  }
  async function refreshFolder() {
    if (!folderMode || !checkExpiry()) return;
    const scope = generation;
    try {
      const result = await request("videos");
      if (scope !== generation || !active) return;
      if (selectedVideo && !result.folder.videos.some((item) => item.id === selectedVideo)) {
        clearTimers();
        clearMedia();
        selectedVideo = null;
      }
      renderFolder(result.folder);
    } catch (error) { if (scope === generation) stopPlayback(error.message); }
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
    const scope = generation;
    $("shareCaptions").replaceChildren(new Option("無字幕", "off"));
    $("shareCaptions").value = lastCaption = "off";
    $("shareCaptions").disabled = $("shareCaptionFields").disabled = tracks.length === 0;
    tracks.forEach((track, index) => {
      const element = document.createElement("track");
      element.kind = "subtitles";
      element.label = String(track.label || "字幕");
      element.srclang = String(track.language || "zh-Hant");
      element.src = track.url;
      element.default = Boolean(track.default) && !defaultAssigned;
      $("shareCaptions").append(new Option(element.label, String(index)));
      if (element.default) { defaultAssigned = true; $("shareCaptions").value = lastCaption = String(index); }
      element.addEventListener("load", () => { if (scope === generation && active && element.parentElement === video) chooseCaptions(); });
      video.append(element);
    });
    chooseCaptions();
    video.load();
    watermark = view.watermark || { enabled: false };
    renderWatermark();
    if (watermark.enabled) watermarkTimer = setInterval(renderWatermark, 10000);
    pollTimer = setInterval(checkStatus, 15000);
    $("shareUnlockForm").hidden = true;
    $("sharePlayback").hidden = false;
    $("shareSelectionHint").hidden = true;
    $("shareRetry").hidden = true;
    message("shareStatus", "驗證成功，可以開始觀看。");
    message("shareError", "");
    clearSecrets();
    applyCaptionStyle();
    syncPlaybackControls();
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
      if (result.folder) renderFolder(result.folder);
      else renderView(result.view);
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
  $("shareFolderRefresh").addEventListener("click", refreshFolder);
  ["shareGuestEmail", "shareGuestPassword"].forEach((id) => $(id).addEventListener("input", () => { clearChallenge(); setBusy(busy); }));
  $("shareFullscreen").addEventListener("click", toggleFullscreen);
  $("sharePlayPause").addEventListener("click", viewingAction(togglePlayback));
  $("shareSeekBack").addEventListener("click", viewingAction(() => seekBy(-10)));
  $("shareSeekForward").addEventListener("click", viewingAction(() => seekBy(10)));
  $("shareSpeed").addEventListener("change", viewingAction(() => { video.playbackRate = Math.max(0.25, Math.min(3, Number($("shareSpeed").value) || 1)); }));
  $("shareMute").addEventListener("click", viewingAction(() => { video.muted = !video.muted; }));
  $("shareVolume").addEventListener("input", viewingAction(() => { video.volume = Math.max(0, Math.min(1, Number($("shareVolume").value) / 100 || 0)); video.muted = video.volume === 0; }));
  $("shareLoop").addEventListener("change", viewingAction(() => { video.loop = $("shareLoop").checked; }));
  $("shareTheater").addEventListener("click", viewingAction(toggleTheater));
  $("shareCaptions").addEventListener("change", viewingAction(chooseCaptions));
  ["shareCaptionSize", "shareCaptionColor", "shareCaptionBackground", "shareCaptionPosition", "shareCaptionOutline"].forEach((id) => $(id).addEventListener("change", viewingAction(applyCaptionStyle)));
  $("shareResetSettings").addEventListener("click", viewingAction(resetViewingSettings));
  $("shareSnapshot").addEventListener("click", captureSnapshot);
  $("shareSaveSnapshot").addEventListener("click", saveSnapshot);
  $("shareClearSnapshot").addEventListener("click", () => { clearSnapshot(); message("sharePlayerMessage", "截圖已清除。"); });
  ["play", "pause", "ratechange", "volumechange", "loadedmetadata", "loadeddata", "seeking", "seeked", "emptied", "ended"].forEach((event) => video.addEventListener(event, syncPlaybackControls));
  video.textTracks?.addEventListener("change", () => {
    if (!checkExpiry()) return;
    const showing = Array.from(video.textTracks).findIndex((track) => track.mode === "showing");
    $("shareCaptions").value = showing < 0 ? "off" : String(showing);
    if (showing >= 0) lastCaption = String(showing);
    applyCaptionStyle();
  });
  document.addEventListener("fullscreenchange", syncPlaybackControls);
  document.addEventListener("keydown", viewingAction((event) => {
    if (event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey || event.metaKey || event.target?.isContentEditable || event.target?.closest?.("input, textarea, select, button, summary, [contenteditable]")) return;
    const key = event.key.toLowerCase();
    if (![" ", "arrowleft", "arrowright", "m", "c", "f", "t", ",", "."].includes(key) && !/^[0-9]$/.test(key)) return;
    event.preventDefault();
    if (key === " ") return togglePlayback();
    if (key === "arrowleft" || key === "arrowright") seekBy(key === "arrowleft" ? -10 : 10);
    else if (/^[0-9]$/.test(key) && Number.isFinite(video.duration)) video.currentTime = video.duration * Number(key) / 10;
    else if (key === "m") video.muted = !video.muted;
    else if (key === "c") { $("shareCaptions").value = $("shareCaptions").value === "off" ? lastCaption : "off"; chooseCaptions(); }
    else if (key === "f") return toggleFullscreen();
    else if (key === "t") toggleTheater();
    else if (key === "," || key === ".") video.playbackRate = Math.max(0.25, Math.min(3, video.playbackRate + (key === "." ? 0.25 : -0.25)));
  }));
  video.addEventListener("play", () => { if (!checkExpiry()) video.pause(); });
  video.addEventListener("timeupdate", checkExpiry);
  video.addEventListener("webkitbeginfullscreen", () => { if (watermark?.enabled && video.webkitExitFullscreen) video.webkitExitFullscreen(); });
  video.addEventListener("enterpictureinpicture", () => { if (document.exitPictureInPicture) document.exitPictureInPicture().catch(() => {}); });
  document.addEventListener("visibilitychange", () => { if (!document.hidden && checkExpiry()) checkStatus(); });
  window.addEventListener("pagehide", () => { suspended = true; reset(); });
  window.addEventListener("pageshow", (event) => { if (event.persisted || suspended) initialize(); });
  resetViewingSettings();
  initialize();
})();
