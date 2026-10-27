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
  let pollTimer = null;
  let expiryTimer = null;
  let watermarkTimer = null;
  let expiresAt = null;
  let polling = false;
  let connectionInterrupted = false;
  let watermark = null;
  let watermarkPosition = 0;
  let suspended = false;
  let lastCaption = "bilingual";
  let captionEngine = null;
  let captionData = null;
  let captionOverrides = {};
  let captionPreferenceKey = "";
  const captionPreferences = new Map();
  const CAPTION_MODES = ["original", "translated", "bilingual", "none"];
  const CAPTION_PREFIX = "shareCaption_";
  let snapshotRevision = 0;
  let downloadUrl = null;
  let downloadTimer = null;
  let folderMode = false;
  let selectedVideo = null;
  let choosingVideo = false;
  let refreshingFolder = false;
  let sharedVideos = [];
  let listExpanded = true;
  const listViewport = window.matchMedia?.("(max-width: 900px)");
  let progressReady = false;
  let progressSaveTimer = null;
  let requestedResumeVideo = new URLSearchParams(window.location.search).get("resume");
  let shareAi = null;
  let askHistory = [];
  let askBusy = false;
  let askSeq = 0;
  let askRequestId = "";
  let askController = null;
  let askBlocked = "";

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
  function clearSecrets() {
    $("shareGuestPassword").value = "";
  }
  function clearMedia() {
    clearSharePlayback();
    clearTimeout(progressSaveTimer);
    progressSaveTimer = null;
    progressReady = false;
    clearCaptions();
    if ([wrapper, video].includes(document.fullscreenElement) && document.exitFullscreen) document.exitFullscreen().catch(() => {});
    if ([wrapper, video].includes(document.webkitFullscreenElement) && document.webkitExitFullscreen) document.webkitExitFullscreen();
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
    clearSnapshot();
    clearAsk();
    message("sharePlayerMessage", "");
  }
  function reset() {
    generation += 1;
    active = busy = polling = connectionInterrupted = false;
    requirements = watermark = null;
    folderMode = choosingVideo = refreshingFolder = false;
    selectedVideo = null;
    sharedVideos = [];
    listExpanded = true;
    delete $("sharePage").dataset.view;
    $("shareFolder").hidden = true;
    $("shareFolderTitle").textContent = "影片清單";
    $("shareFolderRefresh").disabled = false;
    $("shareFolderRefresh").removeAttribute("aria-busy");
    $("shareSelectionHint").hidden = true;
    $("shareFolderVideos").replaceChildren();
    message("shareFolderChanges", "");
    message("shareListCurrent", "");
    $("shareListToggleLabel").textContent = "影片清單";
    syncListDisclosure();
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
    const timeout = setTimeout(() => controller.abort(), 10000);
    pending.set(controller, timeout);
    try {
      const response = await fetch(base + action, {
        method: payload === undefined ? "GET" : "POST",
        credentials: "same-origin", cache: "no-store", redirect: "error", signal: controller.signal,
        headers: { Accept: "application/json", ...(payload === undefined ? {} : { "Content-Type": "application/json" }) },
        ...(payload === undefined ? {} : { body: JSON.stringify(payload) }),
      });
      const result = await response.json().catch(() => ({}));
      if (!response.ok) {
        const error = new Error(result?.error || "此分享目前無法觀看，請聯絡影片擁有者。");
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
  async function sessionInfo() {
    try {
      return await request("viewer");
    } catch { return null; }
  }
  async function showViewerAccount() {
    const link = $("shareHistoryLink");
    const session = await sessionInfo();
    const email = typeof session?.email === "string" ? session.email : "";
    if (!session?.authenticated || !email) return;
    link.textContent = `${email}：個人觀看紀錄`;
    link.title = "已登入 Vidora";
  }
  function progressAction() {
    return folderMode && selectedVideo ? `videos/${selectedVideo}/progress` : "progress";
  }
  function progressContextCurrent(scope, action, media) {
    return scope === generation && active && action === progressAction() && media === video.src;
  }
  async function restoreProgress(scope) {
    progressReady = false;
    const action = progressAction();
    const media = video.src;
    try {
      const result = await request(action);
      if (!progressContextCurrent(scope, action, media)) return;
      const position = result.position_ms;
      const restore = async () => {
        if (!progressContextCurrent(scope, action, media)) return;
        const updateRestored = await window.VidoraUpdates?.restorePlayer?.(video);
        if (!progressContextCurrent(scope, action, media)) return;
        if (!updateRestored && Number.isSafeInteger(position) && position > 0 && Number.isFinite(video.duration) &&
            video.duration > 0 && position < Math.max(0, video.duration * 1000 - 1500)) {
          video.currentTime = Math.min(position / 1000, Math.max(0, video.duration - 0.25));
        }
        progressReady = true;
      };
      if (video.readyState >= 1) await restore();
      else video.addEventListener("loadedmetadata", restore, { once: true });
    } catch (_) {
      if (progressContextCurrent(scope, action, media)) progressReady = true;
    }
  }
  function saveProgress(keepalive = false, context = null) {
    if (context && !progressContextCurrent(context.scope, context.action, context.media)) return;
    if (!progressReady || !active || video.seeking || video.readyState < 1 || !Number.isFinite(video.currentTime)) return;
    const payload = { position_ms: Math.max(0, Math.floor(video.currentTime * 1000)) };
    const action = context?.action || progressAction();
    if (keepalive) {
      fetch(base + action, {
        method: "POST", credentials: "same-origin", cache: "no-store", keepalive: true,
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      }).catch(() => {});
      return;
    }
    request(action, payload).catch(() => {});
  }
  function queueProgress(immediate = false) {
    if (!progressReady || !active || video.seeking) return;
    const context = { scope: generation, action: progressAction(), media: video.src };
    if (immediate) {
      clearTimeout(progressSaveTimer);
      progressSaveTimer = null;
      saveProgress(false, context);
      return;
    }
    if (progressSaveTimer !== null) return;
    let timer;
    timer = setTimeout(() => {
      if (progressSaveTimer !== timer) return;
      progressSaveTimer = null;
      saveProgress(false, context);
    }, 4000);
    progressSaveTimer = timer;
  }
  function setBusy(value) {
    busy = value;
    $("shareUnlockFields").disabled = value;
    $("shareGoogleLogin").disabled = value;
    $("shareUnlockButton").disabled = value || Boolean(requirements?.google_required && !requirements.google_authorized);
    $("shareUnlockButton").textContent = value ? "驗證中…" : "驗證並觀看";
  }
  function credentials() {
    const result = {};
    if (requirements?.password_required) {
      const password = $("shareGuestPassword").value;
      if (!password) throw new Error("請輸入觀看密碼。");
      result.password = password;
    }
    if (requirements?.google_required && !requirements.google_authorized) throw new Error("請先使用獲准的 Google 帳號驗證。");
    return result;
  }
  async function startGoogle() {
    if (!requirements?.google_required || busy || active) return;
    const scope = generation;
    message("shareError", "");
    setBusy(true);
    try {
      const result = await request("google", {});
      if (scope !== generation) return;
      const url = new URL(result.authorization_url);
      if (url.origin !== "https://accounts.google.com" || url.username || url.password) throw new Error("Google 驗證網址無效，請稍後重試。");
      clearSecrets();
      window.location.assign(url.href);
    } catch (error) {
      if (scope === generation) message("shareError", error.message);
    } finally {
      if (scope === generation) setBusy(false);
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
  function normaliseCaptionOverrides(value) {
    if (!value || typeof value !== "object" || Array.isArray(value)) return {};
    const normalised = VidoraCaptions.normaliseValues(value, captionData?.schema);
    const result = {};
    for (const field of captionData?.schema.fields || []) {
      if (Object.hasOwn(value, field.key)) result[field.key] = normalised[field.key];
    }
    if (CAPTION_MODES.includes(value.caption_mode)) result.caption_mode = value.caption_mode;
    if (["vtt", "ass"].includes(value.caption_format)) result.caption_format = value.caption_format;
    return result;
  }
  function readCaptionPreferences() {
    if (!captionPreferenceKey) return {};
    if (captionPreferences.has(captionPreferenceKey)) return normaliseCaptionOverrides(captionPreferences.get(captionPreferenceKey));
    try {
      const raw = window.localStorage.getItem(captionPreferenceKey);
      return raw && raw.length <= 16384 ? normaliseCaptionOverrides(JSON.parse(raw)) : {};
    } catch (_) { return {}; }
  }
  function saveCaptionPreferences(clear = false) {
    if (!captionPreferenceKey) return;
    captionPreferences.set(captionPreferenceKey, { ...captionOverrides });
    try {
      if (clear) window.localStorage.removeItem(captionPreferenceKey);
      else window.localStorage.setItem(captionPreferenceKey, JSON.stringify(captionOverrides));
    } catch (_) { /* Caption adjustments still work in memory when storage is blocked. */ }
  }
  function captionSettings() {
    const defaults = captionData?.settings || {};
    const values = { ...defaults, ...captionOverrides };
    const mode = captionOverrides.caption_mode || VidoraCaptions.captionMode(defaults, captionData?.layout);
    return { ...VidoraCaptions.normaliseValues(values, captionData?.schema),
      caption_format: values.caption_format === "ass" ? "ass" : "vtt",
      caption_mode: mode, caption_language_override: mode === "none" ? null : mode };
  }
  function applyCaptionSettings() {
    if (!captionEngine) return;
    const settings = captionSettings();
    $("shareCaptions").value = settings.caption_mode;
    $("shareCaptionFormat").value = settings.caption_format;
    if (settings.caption_mode !== "none") lastCaption = settings.caption_mode;
    captionEngine.apply();
  }
  function updateCaptionOverrides(values) {
    if (!captionEngine || !checkExpiry()) return;
    captionOverrides = normaliseCaptionOverrides({ ...captionOverrides, ...values });
    saveCaptionPreferences();
    applyCaptionSettings();
  }
  function clearCaptions() {
    captionEngine?.setData(null);
    captionEngine?.clear();
    captionEngine?.destroy();
    captionEngine = captionData = null;
    captionOverrides = {};
    captionPreferenceKey = "";
    lastCaption = "bilingual";
    $("shareCaptions").value = "none";
    $("shareCaptionFormat").value = "vtt";
    ["shareCaptions", "shareCaptionFormat", "shareCaptionFields", "shareResetSettings"].forEach((id) => { $(id).disabled = true; });
    ["shareCaptionModeLabel", "shareCaptionFormatLabel", "shareCaptionFields", "shareCaptionOverlay"].forEach((id) => { $(id).hidden = true; });
    $("shareCaptionStylePanel").replaceChildren();
    message("shareCaptionNote", "");
  }
  function configureCaptions(payload) {
    if (payload?.enabled !== true) return;
    captionData = { ...payload, schema: VidoraCaptions.styleSchema(payload.schema) };
    const scope = payload.preference_scope;
    if (/^[A-Za-z0-9-]{1,80}$/.test(scope?.share_id || "") && /^[A-Za-z0-9-]{1,80}$/.test(scope?.video_id || "") && scope.video_id === payload.id) {
      captionPreferenceKey = `vidora:share-captions:v1:${scope.share_id}:${scope.video_id}`;
    }
    captionOverrides = readCaptionPreferences();
    const track = document.createElement("track");
    track.kind = "subtitles";
    track.label = "目前字幕";
    track.srclang = "und";
    video.append(track);
    captionEngine = VidoraCaptions.create({
      player: video, container: wrapper, overlay: $("shareCaptionOverlay"),
      source: $("shareCaptionSource"), translation: $("shareCaptionTranslation"),
      track, panel: $("shareCaptionStylePanel"), controlPrefix: CAPTION_PREFIX,
      schema: () => captionData?.schema,
      data: () => captionData ? { ...captionData, settings: captionSettings() } : null,
      onStyleInput: (values, event) => {
        const key = event.target.id.slice(CAPTION_PREFIX.length);
        updateCaptionOverrides({ [key]: values[key] });
      },
      onPresentationChange: ({ note }) => message("shareCaptionNote", note),
    });
    ["shareCaptions", "shareCaptionFormat", "shareCaptionFields", "shareResetSettings"].forEach((id) => { $(id).disabled = false; });
    ["shareCaptionModeLabel", "shareCaptionFormatLabel", "shareCaptionFields"].forEach((id) => { $(id).hidden = false; });
    captionEngine.renderControls();
    applyCaptionSettings();
  }
  function chooseCaptions() {
    updateCaptionOverrides({ caption_mode: $("shareCaptions").value });
  }
  function resetCaptionSettings() {
    if (!captionEngine) return;
    captionOverrides = {};
    saveCaptionPreferences(true);
    applyCaptionSettings();
    message("sharePlayerMessage", "已清除我的字幕調整，恢復目前分享者的預設；播放設定未變更。");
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
  function drawSnapshotCaptions(context, canvas) {
    if (!captionEngine || !captionData?.enabled) return;
    captionEngine.render();
    const selected = captionEngine.snapshot();
    if (selected.mode === "none") return;
    const style = captionEngine.style();
    const values = style.values;
    const overlayVisible = !$("shareCaptionOverlay").hidden;
    const renderedLines = (element) => element.hidden ? [] : element.classList.contains("approved-layout-lines")
      ? Array.from(element.children, (line) => line.textContent) : element.textContent.split("\n");
    // ASS captures the engine's actual current page, including approved whitespace.
    // Native tracks use the same selection as the common WebVTT generator.
    const groups = overlayVisible ? [
      { lines: renderedLines($("shareCaptionTranslation")), source: false },
      { lines: renderedLines($("shareCaptionSource")), source: selected.mode !== "translated" },
    ] : [
      { lines: selected.translatedLines, source: false },
      { lines: selected.sourceLines, source: true },
    ];
    const scale = canvas.width / video.videoWidth;
    const baseFont = style.fontSize * 1.9 * scale;
    const rows = [];
    for (const group of groups) {
      const size = baseFont * (group.source ? VidoraCaptions.SOURCE_FONT_SCALE : 1);
      const font = `${values.italic ? "italic " : ""}${values.bold ? "bold " : ""}${size}px ${values.font_family}`;
      context.font = font;
      for (const text of group.lines || []) {
        const plain = !overlayVisible && style.format === "ass" && values.inline_font_scale
          ? text.replace(/\{\\fs\d+(?:\.\d+)?\}/g, "") : text;
        const lines = overlayVisible ? [plain] : wrappedLines(context, plain, canvas.width * 0.9);
        lines.forEach((line) => { if (line) rows.push({ line, font, size, height: size * 1.45 }); });
      }
    }
    if (!rows.length) return;
    const height = rows.reduce((sum, row) => sum + row.height, 0);
    const margin = style.marginVertical * scale;
    let y = style.position === "top" ? margin : style.position === "middle" ? (canvas.height - height) / 2 : canvas.height - height - margin;
    y = Math.max(0, Math.min(y, canvas.height - height));
    const horizontal = ["left", "center", "right"][style.horizontal];
    const x = horizontal === "left" ? style.marginLeft * scale : horizontal === "right" ? canvas.width - style.marginRight * scale : canvas.width / 2;
    context.save();
    context.textAlign = horizontal;
    context.textBaseline = "top";
    context.fillStyle = style.fontColor;
    context.strokeStyle = values.outline_color;
    context.lineWidth = style.outline * scale;
    context.shadowColor = values.outline_color;
    context.shadowBlur = style.shadow * scale;
    rows.forEach(({ line, font, height: lineHeight }) => {
      context.font = font;
      const width = context.measureText(line).width;
      if (style.borderStyle === "box") {
        context.fillStyle = style.background;
        context.fillRect(x - (horizontal === "center" ? width / 2 : horizontal === "right" ? width : 0) - 5, y, width + 10, lineHeight);
      }
      context.fillStyle = style.fontColor;
      if (style.borderStyle === "outline" && style.outline > 0) context.strokeText(line, x, y);
      context.fillText(line, x, y);
      y += lineHeight;
    });
    context.restore();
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
      drawSnapshotCaptions(context, canvas);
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
  function retainDuringReconnect(error) {
    const status = Number(error?.status || 0);
    const transient = window.VidoraUpdates?.isTransientError?.(error)
      ?? (status >= 500 || status === 408 || status === 429 || !status);
    if (!transient) return false;
    connectionInterrupted = true;
    window.VidoraUpdates?.noteUnavailable?.();
    message("shareStatus", "服務暫時無法連線，正在等待重新連線；目前畫面、影片與播放位置會保留。");
    return true;
  }
  async function checkStatus() {
    if (!checkExpiry() || polling) return;
    const scope = generation;
    let received = false;
    polling = true;
    try {
      const result = await request(folderMode && selectedVideo ? `videos/${selectedVideo}/status` : "status");
      received = true;
      if (scope !== generation || !active) return;
      if (result.active !== true || !Object.hasOwn(result, "expires_at")
        || (result.expires_at !== null && typeof result.expires_at !== "string")) {
        throw new Error("此分享的觀看授權已失效。");
      }
      setExpiry(result.expires_at);
      if (active && connectionInterrupted) {
        connectionInterrupted = false;
        message("shareStatus", "服務已重新連線，目前畫面與播放位置已保留。");
      }
    } catch (error) {
      if (scope !== generation || !active) return;
      if (!received && retainDuringReconnect(error)) return;
      stopPlayback(error.message);
    } finally {
      if (scope === generation) polling = false;
    }
  }
  function syncListDisclosure() {
    const narrow = listViewport?.matches === true;
    const expanded = !narrow || listExpanded;
    const content = $("shareListContent");
    $("shareListToggle").hidden = !narrow;
    if (!expanded && content.contains(document.activeElement)) $("shareListToggle").focus();
    $("shareListToggle").setAttribute("aria-expanded", String(expanded));
    $("shareListToggleAction").textContent = expanded ? "收合" : "展開";
    content.hidden = !expanded;
  }
  function setListExpanded(expanded) {
    listExpanded = expanded;
    syncListDisclosure();
  }
  function listTitle(item) {
    return String(item.translated_title || item.title || "分享影片");
  }
  function listDuration(milliseconds) {
    if (!Number.isFinite(milliseconds) || milliseconds <= 0) return "時長未提供";
    const seconds = Math.floor(milliseconds / 1000);
    const minutes = Math.floor(seconds / 60);
    return minutes >= 60 ? `${Math.floor(minutes / 60)}:${String(minutes % 60).padStart(2, "0")}:${String(seconds % 60).padStart(2, "0")}`
      : `${minutes}:${String(seconds % 60).padStart(2, "0")}`;
  }
  function syncListSelection() {
    let title = "";
    $("shareFolderVideos").querySelectorAll(".share-video-row").forEach((row) => {
      const current = !folderMode || row.dataset.sharedVideo === selectedVideo;
      row.setAttribute("aria-current", String(current));
      row.querySelector(".share-video-state").textContent = current ? "已選取" : "選取播放";
      if (current) title = row.querySelector(".share-video-title").textContent;
    });
    message("shareListCurrent", title ? `目前：${title}` : "");
  }
  function renderVideoList(items) {
    sharedVideos = folderMode ? items.filter((item) => item && /^[A-Za-z0-9-]+$/.test(item.id)) : items;
    $("shareFolderVideos").replaceChildren();
    sharedVideos.forEach((item) => {
      const row = document.createElement(folderMode ? "button" : "div");
      row.className = "share-video-row";
      if (folderMode) {
        row.type = "button";
        row.dataset.sharedVideo = item.id;
        row.addEventListener("click", () => selectFolderVideo(item.id));
      }
      const title = document.createElement("span");
      title.className = "share-video-title";
      title.textContent = listTitle(item);
      const meta = document.createElement("span");
      meta.className = "share-video-meta";
      const duration = document.createElement("span");
      duration.className = "share-video-duration";
      duration.textContent = listDuration(item.duration_ms);
      const state = document.createElement("span");
      state.className = "share-video-state";
      meta.append(duration, state);
      row.append(title, meta);
      const entry = document.createElement("li");
      entry.append(row);
      $("shareFolderVideos").append(entry);
    });
    if (!sharedVideos.length) {
      const entry = document.createElement("li");
      entry.className = "share-list-empty";
      entry.textContent = "目前沒有開放觀看的影片。";
      $("shareFolderVideos").append(entry);
    }
    $("shareListToggleLabel").textContent = `影片清單（${sharedVideos.length}）`;
    syncListSelection();
  }
  function renderFolder(folder) {
    if (!folder || !Array.isArray(folder.videos)) throw new Error("資料夾內容無效。");
    folderMode = active = true;
    if (!setExpiry(folder.expires_at)) return;
    const title = String(folder.title || "分享資料夾");
    $("shareFolderTitle").textContent = title;
    const changes = folder.changes;
    message("shareFolderChanges", changes?.revision ? `分享內容曾變更：累計新增 ${Number(changes.added || 0)} 部、移除 ${Number(changes.removed || 0)} 部；最近更新 ${new Date(changes.changed_at).toLocaleString("zh-TW")}。僅顯示目前獲准觀看的影片。` : "");
    renderVideoList(folder.videos);
    applyShareAi(folder.ai);
    if (!selectedVideo) {
      $("shareTitle").textContent = title;
      document.title = `${title} · Vidora 分享`;
      listExpanded = true;
    }
    $("sharePage").dataset.view = "folder";
    $("shareFolder").hidden = false;
    $("shareFolderRefresh").hidden = false;
    $("shareListHelp").textContent = "只顯示擁有者選取的影片；每次解鎖資料夾計為一次觀看，切換影片不另計次。";
    $("shareSelectionHint").textContent = sharedVideos.length ? "選擇影片後，即可在這裡觀看。" : "目前沒有開放觀看的影片，請稍後重新整理清單。";
    $("shareSelectionHint").hidden = !$("sharePlayback").hidden;
    $("shareUnlockForm").hidden = true;
    $("shareRetry").hidden = true;
    syncListDisclosure();
    clearSecrets();
    message("shareStatus", selectedVideo ? "影片清單已更新，目前播放未變更。" : sharedVideos.length ? "驗證成功，請選取資料夾內的影片。" : "目前沒有開放觀看的影片，可重新整理清單。");
    clearInterval(pollTimer);
    pollTimer = setInterval(checkStatus, 15000);
    const resumeVideo = requestedResumeVideo;
    requestedResumeVideo = null;
    if (resumeVideo && sharedVideos.some((item) => item.id === resumeVideo)) {
      queueMicrotask(() => selectFolderVideo(resumeVideo));
    }
  }
  async function selectFolderVideo(id) {
    if (!folderMode || !checkExpiry() || choosingVideo || !sharedVideos.some((item) => item.id === id)) return;
    if (id === selectedVideo && !$("sharePlayback").hidden) { setListExpanded(false); return; }
    choosingVideo = true;
    const scope = generation;
    let received = false;
    try {
      const result = await request(`videos/${id}`);
      received = true;
      if (scope !== generation || !active || !sharedVideos.some((item) => item.id === id)) return;
      clearTimers();
      clearMedia();
      selectedVideo = id;
      renderView(result.view);
      syncListSelection();
      setListExpanded(false);
      if (listViewport?.matches) $("sharePlayback").scrollIntoView?.({ block: "start" });
      else Array.from($("shareFolderVideos").querySelectorAll("button")).find((button) => button.dataset.sharedVideo === id)?.scrollIntoView?.({ block: "nearest" });
    } catch (error) {
      if (scope !== generation) return;
      if (!received && retainDuringReconnect(error)) return;
      stopPlayback(error.message);
    } finally {
      if (scope === generation) choosingVideo = false;
    }
  }
  async function refreshFolder() {
    if (!folderMode || !checkExpiry() || refreshingFolder) return;
    refreshingFolder = true;
    $("shareFolderRefresh").disabled = true;
    $("shareFolderRefresh").setAttribute("aria-busy", "true");
    const scope = generation;
    let received = false;
    try {
      const result = await request("videos");
      received = true;
      if (scope !== generation || !active) return;
      if (selectedVideo && !result.folder.videos.some((item) => item.id === selectedVideo)) {
        clearTimers();
        clearMedia();
        selectedVideo = null;
      }
      renderFolder(result.folder);
    } catch (error) {
      if (scope !== generation) return;
      if (!received && retainDuringReconnect(error)) return;
      stopPlayback(error.message);
    } finally {
      if (scope === generation) {
        refreshingFolder = false;
        $("shareFolderRefresh").disabled = false;
        $("shareFolderRefresh").removeAttribute("aria-busy");
      }
    }
  }
  let sharePlayback = null;

  function sharePlaybackNotice(text) {
    let notice = document.getElementById("shareWebmStatus");
    if (!notice) {
      notice = document.createElement("p");
      notice.id = "shareWebmStatus";
      notice.className = "video-meta";
      notice.setAttribute("role", "status");
      notice.setAttribute("aria-live", "polite");
      $("sharePlayback").append(notice);
    }
    notice.textContent = text;
    notice.hidden = !text;
  }

  function clearSharePlayback() {
    if (!sharePlayback) return;
    clearTimeout(sharePlayback.timer);
    delete video.dataset.playbackSource;
    video.removeEventListener("error", sharePlayback.onError);
    if (sharePlayback.restore) video.removeEventListener("loadedmetadata", sharePlayback.restore);
    sharePlayback = null;
    sharePlaybackNotice("");
  }

  function configureSharePlayback(view, original) {
    clearSharePlayback();
    const info = view.playback;
    if (!info) { video.src = original; return; }
    video.dataset.playbackSource = protectedUrl(info.webm_url);
    const supported = Boolean(video.canPlayType?.(info.mime_type || 'video/webm; codecs="vp9, opus"'));
    const scope = generation;
    const selection = selectedVideo;
    const context = { sourceId: info.source_id, timer: null, restore: null, webm: false, disabled: false };
    sharePlayback = context;
    const current = () => sharePlayback === context && active && generation === scope && selectedVideo === selection;
    const switchSource = (url, webm) => {
      if (!current()) return;
      if (context.restore) video.removeEventListener("loadedmetadata", context.restore);
      const position = Number(video.currentTime) || 0;
      const paused = video.paused;
      const rate = video.playbackRate;
      const preserve = (progressReady && video.readyState >= 1) || position > 0;
      progressReady = false;
      clearTimeout(progressSaveTimer);
      progressSaveTimer = null;
      context.webm = webm;
      if (preserve) {
        context.restore = () => {
          if (!current() || video.src !== url) return;
          video.currentTime = Number.isFinite(video.duration) ? Math.min(position, Math.max(0, video.duration - 0.1)) : position;
          video.playbackRate = rate;
          progressReady = true;
          if (!paused) video.play().catch(() => {});
          context.restore = null;
        };
        video.addEventListener("loadedmetadata", context.restore, { once: true });
      }
      video.src = url;
      video.load();
      if (!preserve) void restoreProgress(scope);
    };
    context.onError = () => {
      if (!current()) return;
      if (video.error?.code === 2 && window.VidoraUpdates?.noteUnavailable) {
        window.VidoraUpdates.noteUnavailable();
        sharePlaybackNotice("影片連線暫時中斷，正在重試；播放位置會保留。");
        return;
      }
      if (context.webm) {
        context.disabled = true;
        clearTimeout(context.timer);
        sharePlaybackNotice("WebM 無法播放，改用原始影片。");
        switchSource(original, false);
      } else {
        sharePlaybackNotice(supported && !context.disabled
          ? "原始影片目前無法播放；WebM 準備完成後將自動重試。"
          : "原始影片也無法播放，請嘗試其他瀏覽器。");
      }
    };
    video.addEventListener("error", context.onError);
    context.webm = supported && info.state === "ready";
    video.src = context.webm ? protectedUrl(info.webm_url) : original;
    if (!supported) { sharePlaybackNotice("此瀏覽器不支援 WebM，改用原始影片。"); return; }
    if (context.webm) { sharePlaybackNotice("WebM 串流播放。"); return; }
    const action = new URL(protectedUrl(info.status_url)).pathname.slice(base.length);
    const poll = async () => {
      if (!current() || context.disabled) return;
      let delay = 5;
      try {
        const result = await request(action);
        if (!current() || context.disabled) return;
        const playback = result.playback;
        if (!playback || playback.source_id !== context.sourceId) {
          stopPlayback("影片來源已變更，請重新開啟分享連結。");
          return;
        }
        if (playback.state === "ready") {
          sharePlaybackNotice("WebM 串流播放。");
          switchSource(protectedUrl(playback.webm_url), true);
          return;
        }
        sharePlaybackNotice(playback.state === "failed"
          ? "WebM 製作失敗，暫用原始影片；稍後將重試。"
          : playback.state === "busy" ? "WebM 製作忙碌，暫用原始影片；稍後將重試。"
          : "WebM 正在準備，暫用原始影片播放。");
        delay = Math.max(2, Math.min(300, Number(playback.retry_after) || 5));
      } catch (error) {
        if (!current()) return;
        if ([401, 403, 404, 410].includes(error.status)) { stopPlayback(error.message); return; }
        sharePlaybackNotice("無法確認 WebM 狀態，暫用原始影片；稍後將重試。");
        delay = 30;
      }
      if (current() && !context.disabled) context.timer = setTimeout(poll, delay * 1000);
    };
    sharePlaybackNotice("WebM 正在準備，暫用原始影片播放。");
    void poll();
  }

  function renderView(view) {
    if (!view || typeof view !== "object") throw new Error("分享內容無效，請重新確認連結。");
    const media = protectedUrl(view.media_url);
    active = true;
    if (!setExpiry(view.expires_at)) return;
    const title = String(view.translated_title || view.title || "分享影片");
    $("shareTitle").textContent = title;
    document.title = `${title} · Vidora 分享`;
    if (!folderMode) {
      $("sharePage").dataset.view = "video";
      $("shareFolderTitle").textContent = "影片清單";
      $("shareFolder").hidden = false;
      $("shareFolderRefresh").hidden = true;
      $("shareListHelp").textContent = "此連結僅開放這一部影片。";
      renderVideoList([view]);
      setListExpanded(false);
    }
    configureSharePlayback(view, media);
    const scope = generation;
    watermark = view.watermark || { enabled: false };
    configureCaptions(view.captions);
    applyShareAi(view.ai);
    video.load();
    restoreProgress(scope);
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
    applyCaptionSettings();
    syncPlaybackControls();
  }
  function askAnonymous() {
    const anonymous = shareAi?.anonymous || {};
    return {
      configured: Boolean(anonymous.configured),
      used: Math.max(0, Number(anonymous.used) || 0),
      limit: Math.max(0, Number(anonymous.limit) || 0),
      remaining: Math.max(0, Number(anonymous.remaining) || 0),
    };
  }
  function askPath() {
    return folderMode && selectedVideo ? `videos/${encodeURIComponent(selectedVideo)}/ai` : "ai";
  }
  /* --- answer rendering ---------------------------------------------------
     The answer is written straight into DOM nodes: nothing the model wrote is
     ever read back as markup, so a reply can never turn into a script. Only an
     absolute http(s) address becomes a link, and the moments in the text become
     seek buttons, the same way the signed-in reader offers them. */
  const SAFE_LINK = /^https?:\/\/[^\s]+$/i;
  const INLINE_TIMESTAMP = /(?<![\d:.])((?:\d{1,2}:)?\d{1,2}:\d{2})(?![\d:])/g;
  const INLINE_MARKDOWN = /(\*\*[^*\n]+\*\*|__[^_\n]+__|`[^`\n]+`|\*[^*\n]+\*|_[^_\n]+_|\[[^\]\n]+\]\([^)\s]+\))/g;
  const LIST_ITEM = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
  const HEADING = /^(#{1,6})\s+(.*)$/;
  const RULE = /^\s*((?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,})$/;
  const FENCE = /^\s*```\s*([A-Za-z0-9_+-]*)\s*$/;
  function askLinkTarget(value) {
    const text = String(value ?? "").trim();
    return SAFE_LINK.test(text) ? text : null;
  }
  function parseTimestamp(text) {
    const parts = String(text ?? "").split(":").map(Number);
    if (parts.some((part) => !Number.isInteger(part) || part < 0)) return null;
    if (parts.length === 2) return (parts[0] * 60 + parts[1]) * 1000;
    if (parts.length === 3) return (parts[0] * 3600 + parts[1] * 60 + parts[2]) * 1000;
    return null;
  }
  function seekSharedVideo(milliseconds) {
    if (!checkExpiry()) return;
    video.currentTime = milliseconds / 1000;
    video.play?.()?.catch?.(() => {});
    message("sharePlayerMessage", `已跳到 ${listDuration(milliseconds)}。`);
  }
  /* A moment is only a button while it is inside the shared video. */
  function timestampWithinVideo(milliseconds) {
    const seconds = Number(video.duration);
    if (!Number.isFinite(seconds) || seconds <= 0) return true;
    return milliseconds >= 0 && milliseconds <= seconds * 1000;
  }
  function appendTimestampNode(parent, text) {
    const milliseconds = parseTimestamp(text);
    if (milliseconds === null || !timestampWithinVideo(milliseconds)) {
      parent.append(document.createTextNode(text));
      return;
    }
    const button = document.createElement("button");
    button.type = "button";
    button.className = "share-ask-timestamp";
    button.textContent = text;
    button.title = `跳到 ${listDuration(milliseconds)}`;
    button.setAttribute("aria-label", `跳到影片的 ${text}`);
    button.addEventListener("click", () => seekSharedVideo(milliseconds));
    parent.append(button);
  }
  function appendTextWithMoments(parent, text) {
    const source = String(text ?? "");
    let index = 0;
    INLINE_TIMESTAMP.lastIndex = 0;
    let found = INLINE_TIMESTAMP.exec(source);
    while (found) {
      if (found.index > index) parent.append(document.createTextNode(source.slice(index, found.index)));
      appendTimestampNode(parent, found[1]);
      index = found.index + found[1].length;
      found = INLINE_TIMESTAMP.exec(source);
    }
    if (index < source.length) parent.append(document.createTextNode(source.slice(index)));
  }
  function appendInlineMarkdown(parent, text) {
    String(text ?? "").split(INLINE_MARKDOWN).forEach((piece) => {
      if (!piece) return;
      const link = /^\[([^\]\n]+)\]\(([^)\s]+)\)$/.exec(piece);
      if (link) {
        const target = askLinkTarget(link[2]);
        if (!target) {
          appendTextWithMoments(parent, piece);
          return;
        }
        const anchor = document.createElement("a");
        anchor.href = target;
        anchor.target = "_blank";
        anchor.rel = "noopener noreferrer";
        anchor.textContent = link[1];
        parent.append(anchor);
        return;
      }
      const wrapped = /^(\*\*|__|`|\*|_)([\s\S]+)\1$/.exec(piece);
      if (wrapped) {
        const marker = wrapped[1];
        // Code and emphasis keep their text as it is: a moment inside code is
        // not a moment, so it stays plain text instead of becoming a button.
        const element = document.createElement(marker === "`" ? "code" : marker.length === 2 ? "strong" : "em");
        element.textContent = wrapped[2];
        parent.append(element);
        return;
      }
      String(piece).split("\n").forEach((line, position) => {
        if (position) parent.append(document.createElement("br"));
        if (line) appendTextWithMoments(parent, line);
      });
    });
  }
  function renderAnswerBlocks(parent, text) {
    const lines = String(text ?? "").replace(/\r\n?/g, "\n").split("\n");
    let index = 0;
    while (index < lines.length) {
      const line = lines[index];
      if (!line.trim()) { index += 1; continue; }
      const fence = FENCE.exec(line);
      if (fence) {
        const body = [];
        index += 1;
        while (index < lines.length && !/^\s*```\s*$/.test(lines[index])) body.push(lines[index++]);
        index += 1;
        const pre = document.createElement("pre");
        const code = document.createElement("code");
        if (fence[1]) code.className = `language-${fence[1]}`;
        code.textContent = body.join("\n");
        pre.append(code);
        parent.append(pre);
        continue;
      }
      const heading = HEADING.exec(line);
      if (heading) {
        // The panel owns the h2, so a level-1 title renders as h3 and below.
        const element = document.createElement(`h${Math.min(6, heading[1].length + 2)}`);
        appendInlineMarkdown(element, heading[2]);
        parent.append(element);
        index += 1;
        continue;
      }
      if (RULE.test(line)) { parent.append(document.createElement("hr")); index += 1; continue; }
      if (/^\s*>/.test(line)) {
        const body = [];
        while (index < lines.length && /^\s*>/.test(lines[index])) {
          body.push(lines[index++].replace(/^\s*>\s?/, ""));
        }
        const quote = document.createElement("blockquote");
        appendInlineMarkdown(quote, body.join("\n"));
        parent.append(quote);
        continue;
      }
      const item = LIST_ITEM.exec(line);
      if (item) {
        const ordered = item[2].endsWith(".") || item[2].endsWith(")");
        const list = document.createElement(ordered ? "ol" : "ul");
        while (index < lines.length) {
          const next = LIST_ITEM.exec(lines[index]);
          if (!next || (next[2].endsWith(".") || next[2].endsWith(")")) !== ordered) break;
          const entry = document.createElement("li");
          appendInlineMarkdown(entry, next[3]);
          list.append(entry);
          index += 1;
        }
        parent.append(list);
        continue;
      }
      const paragraph = [];
      while (index < lines.length && lines[index].trim()) {
        const candidate = lines[index];
        if (HEADING.test(candidate) || RULE.test(candidate) || FENCE.test(candidate)
          || /^\s*>/.test(candidate) || LIST_ITEM.test(candidate)) break;
        paragraph.push(candidate);
        index += 1;
      }
      if (!paragraph.length) { paragraph.push(lines[index]); index += 1; }
      const element = document.createElement("p");
      appendInlineMarkdown(element, paragraph.join("\n"));
      parent.append(element);
    }
    if (!parent.children.length) parent.append(document.createTextNode("目前沒有可用的回答。"));
  }
  function updateAskControls() {
    const section = $("shareAsk");
    if (!shareAi?.enabled) { section.hidden = true; return; }
    section.hidden = false;
    const anonymous = askAnonymous();
    const quota = anonymous.configured
      ? `匿名提問剩餘 ${anonymous.remaining} 次（累計上限 ${anonymous.limit} 次，用過不重置）。若你已登入 Vidora，會優先使用自己的每月額度。`
      : "分享者未開放匿名提問；已登入且具 AI 權限的觀看者仍可使用自己的額度。";
    $("shareAskQuota").textContent = shareAi.notice ? `${quota} ${shareAi.notice}` : quota;
    // The switch only appears when the deployment can actually search, so a
    // guest is never offered a control that cannot do anything.
    const search = shareAi.web_search || {};
    const searchLabel = String(search.label || "").trim();
    $("shareAskWebSearchToggle").hidden = !search.available;
    $("shareAskWebSearchToggle").title = searchLabel ? `使用 ${searchLabel} 搜尋網路` : "";
    if (!search.available) $("shareAskWebSearch").checked = false;
    $("shareAskForm").hidden = false;
    $("shareAskSubmit").disabled = askBusy || Boolean(askBlocked);
    $("shareAskStop").disabled = !askBusy;
    $("shareAskClear").disabled = askBusy || !askHistory.length;
  }
  function renderAskHistory() {
    const list = $("shareAskHistory");
    list.replaceChildren();
    askHistory.forEach((turn) => {
      const item = document.createElement("li");
      item.className = "share-ask-turn";
      item.dataset.role = turn.role;
      const role = document.createElement("p");
      role.className = "share-ask-role";
      role.textContent = turn.role === "user" ? "你的問題" : "AI 回答";
      const text = document.createElement("div");
      if (turn.role === "user") {
        text.className = "share-ask-text";
        text.textContent = turn.content;
      } else {
        // An answer arrives as Markdown, so it is rendered into blocks; the
        // question stays exactly the text the viewer typed.
        text.className = "share-ask-text share-ask-rich";
        renderAnswerBlocks(text, turn.content);
      }
      item.append(role, text);
      list.append(item);
    });
    list.scrollTop = list.scrollHeight;
    updateAskControls();
  }
  function renderAskSources(sources) {
    const list = $("shareAskSources");
    list.replaceChildren();
    (Array.isArray(sources) ? sources : []).slice(0, 8).forEach((source) => {
      const start = Math.max(0, Number(source.start_ms) || 0);
      const button = document.createElement("button");
      button.type = "button";
      button.className = "share-ask-source";
      const label = String(source.translated_text || source.source_text || "").replace(/\s+/g, " ").trim().slice(0, 110);
      button.textContent = `${listDuration(start)} · ${label || "字幕片段"}`;
      button.addEventListener("click", () => {
        if (!checkExpiry()) return;
        video.currentTime = start / 1000;
        video.play?.()?.catch?.(() => {});
        message("sharePlayerMessage", `已跳到 ${listDuration(start)}。`);
      });
      const item = document.createElement("li");
      item.append(button);
      list.append(item);
    });
  }
  function renderAskWebSources(sources) {
    const list = $("shareAskWebSources");
    list.replaceChildren();
    (Array.isArray(sources) ? sources : []).slice(0, 8).forEach((source) => {
      // Only an absolute http(s) address becomes a link, so a crafted source
      // can never turn into a javascript: target.
      const target = askLinkTarget(source?.url);
      if (!target) return;
      const anchor = document.createElement("a");
      anchor.href = target;
      anchor.target = "_blank";
      anchor.rel = "noopener noreferrer";
      anchor.className = "share-ask-web-source";
      anchor.textContent = String(source.title || target).replace(/\s+/g, " ").trim().slice(0, 120);
      const item = document.createElement("li");
      item.append(anchor);
      list.append(item);
    });
    list.hidden = !list.children.length;
  }
  function clearAsk() {
    askSeq += 1;
    if (askBusy && askRequestId) {
      fetch(base + askPath() + "/stop", {
        method: "POST", credentials: "same-origin", cache: "no-store", keepalive: true,
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify({ request_id: askRequestId }),
      }).catch(() => {});
    }
    if (askController) askController.abort();
    askController = null;
    askHistory = [];
    askBusy = false;
    askRequestId = "";
    askBlocked = "";
    $("shareAskHistory").replaceChildren();
    $("shareAskSources").replaceChildren();
    renderAskWebSources([]);
    $("shareAskQuestion").value = "";
    $("shareAskIncludeFrame").checked = false;
    $("shareAskWebSearch").checked = false;
    message("shareAskNotice", "");
    updateAskControls();
  }
  function applyShareAi(payload) {
    shareAi = payload && typeof payload === "object" ? payload : null;
    if (!shareAi?.enabled) { clearAsk(); $("shareAsk").hidden = true; return; }
    $("shareAsk").hidden = false;
    askBlocked = "";
    updateAskControls();
  }
  function askFrame() {
    if (!$("shareAskIncludeFrame").checked) return "";
    const source = $("shareSnapshotCanvas");
    if (!source.width || !source.height) return null;
    const scale = Math.min(1, 960 / source.width);
    const copy = document.createElement("canvas");
    copy.width = Math.max(1, Math.round(source.width * scale));
    copy.height = Math.max(1, Math.round(source.height * scale));
    copy.getContext("2d")?.drawImage(source, 0, 0, copy.width, copy.height);
    return copy.toDataURL("image/jpeg", 0.72);
  }
  async function askRequest(action, payload) {
    const controller = new AbortController();
    askController = controller;
    const timeout = setTimeout(() => controller.abort(), 120000);
    try {
      const response = await fetch(base + action, {
        method: "POST", credentials: "same-origin", cache: "no-store", redirect: "error", signal: controller.signal,
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      const result = await response.json().catch(() => ({}));
      if (!response.ok) {
        const error = new Error(result.error || "提問失敗，請稍後再試。");
        error.status = response.status;
        throw error;
      }
      return result;
    } finally {
      clearTimeout(timeout);
      if (askController === controller) askController = null;
    }
  }
  async function submitAsk(event) {
    event.preventDefault();
    if (!active || !shareAi?.enabled || askBusy || !checkExpiry()) return;
    if (askBlocked) { message("shareAskNotice", askBlocked); return; }
    const question = $("shareAskQuestion").value.trim();
    if (!question) { $("shareAskQuestion").focus(); return; }
    if (question.length > 2000) { message("shareAskNotice", "問題最多 2000 字，請縮短後再送出。"); return; }
    const frame = askFrame();
    if (frame === null) {
      message("shareAskNotice", "勾選附上畫面時，請先按播放器下方的「截圖」取得目前畫面。");
      $("shareAskIncludeFrame")?.focus?.();
      return;
    }
    const webSearch = Boolean($("shareAskWebSearch").checked && shareAi?.web_search?.available);
    const scope = generation;
    askSeq += 1;
    const sequence = askSeq;
    askBusy = true;
    askBlocked = "";
    askRequestId = window.crypto?.randomUUID?.() || `ask-${Date.now()}-${Math.random().toString(36).slice(2, 12)}`;
    const history = askHistory.slice(-10).map((turn) => ({ role: turn.role, content: turn.content }));
    askHistory.push({ role: "user", content: question });
    if (askHistory.length > 24) askHistory = askHistory.slice(-24);
    $("shareAskQuestion").value = "";
    message("shareAskNotice", "");
    $("shareAskSources").replaceChildren();
    renderAskWebSources([]);
    renderAskHistory();
    try {
      const result = await askRequest(askPath(), {
        question,
        request_id: askRequestId,
        history,
        snapshot_time_ms: Math.max(0, Math.round((Number(video.currentTime) || 0) * 1000)),
        ...(frame ? { frame_data_url: frame } : {}),
        ...(webSearch ? { google_search: true } : {}),
      });
      if (scope !== generation || sequence !== askSeq) return;
      if (result.ai) applyShareAi(result.ai);
      if (result.cancelled) {
        message("shareAskNotice", result.notice || "已停止生成，這次仍會計一次。");
        return;
      }
      askHistory.push({ role: "assistant", content: String(result.answer || "目前沒有可用的回答。") });
      if (askHistory.length > 24) askHistory = askHistory.slice(-24);
      renderAskHistory();
      renderAskSources(result.sources);
      renderAskWebSources(result.web_sources);
      if (result.notice) message("shareAskNotice", result.notice);
    } catch (error) {
      if (scope !== generation || sequence !== askSeq) return;
      const status = Number(error.status) || 0;
      if (status === 403 || status === 429) askBlocked = error.message;
      if (status === 410) { stopPlayback(error.message); return; }
      message("shareAskNotice", status === 409
        ? "這個提問已送出過，請按「清除對話」後重新提問。"
        : status === 429 || status === 403 ? error.message : `提問未完成：${error.message}`);
      if (status === 401 || status === 400) askBlocked = error.message;
    } finally {
      if (scope === generation && sequence === askSeq) {
        askBusy = false;
        askRequestId = "";
        updateAskControls();
      }
    }
  }
  async function stopAsk() {
    if (!askBusy || !askRequestId) return;
    const requestId = askRequestId;
    const action = askPath() + "/stop";
    askSeq += 1;
    askBusy = false;
    askController?.abort?.();
    updateAskControls();
    try {
      const result = await askRequest(action, { request_id: requestId });
      message("shareAskNotice", result.cancelled
        ? "已停止生成；這次不顯示內容，但仍會計一次。"
        : "這則回答已完成或已離開，停止要求未變更任何內容。");
    } catch (error) {
      message("shareAskNotice", `停止要求未完成：${error.message}`);
    }
  }
  async function unlock(event) {
    event?.preventDefault();
    if (!requirements || busy || active) return;
    const scope = generation;
    message("shareError", "");
    let identity;
    try {
      identity = credentials();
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
      requirements = { password_required: Boolean(result.password_required), google_required: Boolean(result.google_required),
        google_authorized: Boolean(result.google_authorized) };
      $("sharePasswordRow").hidden = !requirements.password_required;
      $("shareGuestPassword").required = requirements.password_required;
      $("shareGoogleRow").hidden = !requirements.google_required;
      const email = typeof result.google_email === "string" ? result.google_email : "";
      message("shareGoogleStatus", requirements.google_required
        ? email ? `${email}：${requirements.google_authorized ? "已獲准觀看" : "未在獲准名單，請切換帳號"}` : "尚未使用 Google 驗證。" : "");
      $("shareGoogleLogin").textContent = email ? "切換 Google 帳號" : "使用 Google 驗證";
      setBusy(false);
      if (!requirements.password_required && (!requirements.google_required || requirements.google_authorized)) await unlock();
      else {
        $("shareUnlockForm").hidden = false;
        message("shareStatus", "請完成驗證以觀看影片。");
        const outcome = new URLSearchParams(window.location.search).get("google");
        const notices = { cancelled: "已取消 Google 驗證，可再試一次。", denied: "這個 Google 帳號未獲准觀看，請切換獲准的帳號。", failed: "Google 驗證未完成，請稍後再試。" };
        if (notices[outcome]) message("shareError", notices[outcome]);
        $(requirements.google_required && !requirements.google_authorized ? "shareGoogleLogin" : "shareGuestPassword").focus();
      }
    } catch (error) {
      if (scope === generation) stopPlayback(error.message);
    }
  }
  video.disablePictureInPicture = true;
  video.disableRemotePlayback = true;
  $("shareUnlockForm").addEventListener("submit", unlock);
  $("shareGoogleLogin").addEventListener("click", startGoogle);
  $("shareRetry").addEventListener("click", initialize);
  $("shareFolderRefresh").addEventListener("click", refreshFolder);
  $("shareListToggle").addEventListener("click", () => setListExpanded(!listExpanded));
  if (listViewport?.addEventListener) listViewport.addEventListener("change", syncListDisclosure);
  else window.addEventListener("resize", syncListDisclosure);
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
  $("shareCaptionFormat").addEventListener("change", viewingAction(() => updateCaptionOverrides({ caption_format: $("shareCaptionFormat").value })));
  $("shareResetSettings").addEventListener("click", viewingAction(resetCaptionSettings));
  $("shareSnapshot").addEventListener("click", captureSnapshot);
  $("shareAskForm").addEventListener("submit", submitAsk);
  $("shareAskStop").addEventListener("click", () => { stopAsk(); });
  $("shareAskClear").addEventListener("click", () => { clearAsk(); message("shareAskNotice", "對話已清除。"); });
  $("shareAskIncludeFrame").addEventListener("change", () => {
    message("shareAskNotice", $("shareAskIncludeFrame").checked && !$("shareSnapshotCanvas").width
      ? "請先按播放器下方的「截圖」，才能把畫面附在提問中。"
      : "");
  });
  $("shareSaveSnapshot").addEventListener("click", saveSnapshot);
  $("shareClearSnapshot").addEventListener("click", () => { clearSnapshot(); message("sharePlayerMessage", "截圖已清除。"); });
  ["play", "pause", "ratechange", "volumechange", "loadedmetadata", "loadeddata", "seeking", "seeked", "emptied", "ended"].forEach((event) => video.addEventListener(event, syncPlaybackControls));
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
    else if (key === "c" && captionEngine) { $("shareCaptions").value = $("shareCaptions").value === "none" ? lastCaption : "none"; chooseCaptions(); }
    else if (key === "f") return toggleFullscreen();
    else if (key === "t") toggleTheater();
    else if (key === "," || key === ".") video.playbackRate = Math.max(0.25, Math.min(3, video.playbackRate + (key === "." ? 0.25 : -0.25)));
  }));
  video.addEventListener("play", () => { if (!checkExpiry()) video.pause(); });
  video.addEventListener("timeupdate", () => { checkExpiry(); queueProgress(); });
  video.addEventListener("pause", () => queueProgress(true));
  video.addEventListener("seeked", () => queueProgress(true));
  video.addEventListener("ended", () => queueProgress(true));
  function protectWatermarkFullscreen(event) {
    if (!watermark?.enabled || !active) return;
    const native = event?.type === "webkitbeginfullscreen" || document.fullscreenElement === video
      || document.webkitFullscreenElement === video || video.webkitPresentationMode === "fullscreen" || video.webkitDisplayingFullscreen;
    if (!native) return;
    try {
      if (document.fullscreenElement === video) document.exitFullscreen?.()?.catch?.(() => {});
      if (document.webkitFullscreenElement === video) document.webkitExitFullscreen?.();
      video.webkitExitFullscreen?.();
    } catch (_) { /* Native fullscreen APIs differ across browsers; keep the limitation visible. */ }
    message("sharePlayerMessage", "此分享必須保留浮水印，不支援原生影片全螢幕；請使用包含浮水印的全螢幕按鈕或劇院模式。");
  }
  document.addEventListener("fullscreenchange", protectWatermarkFullscreen);
  document.addEventListener("webkitfullscreenchange", protectWatermarkFullscreen);
  video.addEventListener("webkitbeginfullscreen", protectWatermarkFullscreen);
  video.addEventListener("webkitpresentationmodechanged", protectWatermarkFullscreen);
  video.addEventListener("enterpictureinpicture", () => { if (document.exitPictureInPicture) document.exitPictureInPicture().catch(() => {}); });
  document.addEventListener("visibilitychange", () => { if (!document.hidden && checkExpiry()) checkStatus(); });
  window.addEventListener("pagehide", () => { saveProgress(true); suspended = true; reset(); });
  window.addEventListener("pageshow", (event) => { if (event.persisted || suspended) initialize(); });
  syncPlaybackControls();
  initialize();
  showViewerAccount();
})();
