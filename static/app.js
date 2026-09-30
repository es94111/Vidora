const $ = (selector) => document.querySelector(selector);
const state = { videos: [], video: null, toastTimer: null, saveTimer: null };

async function request(path, options = {}) {
  const response = await fetch(path, options);
  const type = response.headers.get("content-type") || "";
  const payload = type.includes("application/json") ? await response.json() : {};
  if (!response.ok) throw new Error(payload.error || `Request failed (${response.status})`);
  return payload;
}

function notify(message) {
  const toast = $("#toast");
  toast.textContent = message;
  toast.classList.add("show");
  clearTimeout(state.toastTimer);
  state.toastTimer = setTimeout(() => toast.classList.remove("show"), 3000);
}

function escapeText(value) {
  return String(value || "");
}

function formatTime(milliseconds) {
  const total = Math.max(0, Math.floor(Number(milliseconds || 0) / 1000));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = total % 60;
  return [hours, minutes, seconds].map((part) => String(part).padStart(2, "0")).join(":");
}

function formatDuration(milliseconds) {
  if (!milliseconds) return "時間長將在影片載入後更新";
  const total = Math.floor(milliseconds / 1000);
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${minutes} 分 ${String(seconds).padStart(2, "0")} 秒`;
}

function activeSegments() {
  return state.video?.segments || [];
}

async function refreshVideos(preferredId = state.video?.id) {
  const payload = await request("/api/videos");
  state.videos = payload.videos || [];
  $("#videoCount").textContent = state.videos.length;
  renderVideoNav();
  const nextId = preferredId && state.videos.some((video) => video.id === preferredId)
    ? preferredId
    : state.videos[0]?.id;
  if (nextId) {
    await openVideo(nextId);
  } else {
    state.video = null;
    $("#emptyState").hidden = false;
    $("#studyView").hidden = true;
  }
}

function renderVideoNav() {
  const nav = $("#videoList");
  nav.replaceChildren();
  state.videos.forEach((video, index) => {
    const button = document.createElement("button");
    button.className = `nav-video${state.video?.id === video.id ? " active" : ""}`;
    button.type = "button";
    const thumb = document.createElement("span");
    thumb.className = "nav-thumb";
    thumb.textContent = video.has_media ? "▶" : "▤";
    const title = document.createElement("span");
    title.className = "nav-video-title";
    title.textContent = video.title;
    button.title = video.title;
    button.append(thumb, title);
    button.addEventListener("click", () => openVideo(video.id));
    nav.append(button);
  });
}

async function openVideo(videoId) {
  const payload = await request(`/api/videos/${videoId}`);
  state.video = payload.video;
  $("#emptyState").hidden = true;
  $("#studyView").hidden = false;
  $("#breadcrumbTitle").textContent = state.video.title;
  $("#videoTitle").textContent = state.video.title;
  $("#videoMeta").textContent = `${formatDuration(state.video.duration_ms)} · ${state.video.segment_count || state.video.segments.length} 個字幕片段`;
  renderVideoNav();
  renderTranscript();
  renderGlossary();
  applySettings();
  const player = $("#videoPlayer");
  if (state.video.has_media) {
    const mediaKey = state.video.media_key;
    const source = `/media/${state.video.id}?v=${encodeURIComponent(mediaKey)}`;
    if (player.dataset.mediaKey !== mediaKey) {
      player.src = source;
      player.dataset.mediaKey = mediaKey;
      player.load();
    }
    player.hidden = false;
    $("#playerPlaceholder").hidden = true;
  } else {
    player.pause();
    player.removeAttribute("src");
    delete player.dataset.mediaKey;
    player.load();
    player.hidden = true;
    $("#playerPlaceholder").hidden = false;
  }
  $("#chatMessages").replaceChildren();
  const welcome = document.createElement("div");
  welcome.className = "assistant-welcome";
  const icon = document.createElement("span");
  icon.textContent = "✳";
  const copy = document.createElement("p");
  copy.textContent = activeSegments().length ? "這部影片的字幕已就緒，試著問一個問題。" : "匯入字幕後，就可以開始詢問影片內容。";
  welcome.append(icon, copy);
  $("#chatMessages").append(welcome);
}

async function createVideo() {
  const title = window.prompt("這部影片要叫什麼名字？", "新的學習影片");
  if (!title?.trim()) return;
  try {
    const result = await request("/api/videos", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ title }),
    });
    await refreshVideos(result.video.id);
    $("#videoFileInput").click();
  } catch (error) {
    notify(error.message);
  }
}

async function uploadVideo(file) {
  if (!state.video || !file) return;
  if (state.video.media_key && activeSegments().length &&
      !window.confirm("替換影片會清除目前的字幕與翻譯。要繼續嗎？")) {
    $("#videoFileInput").value = "";
    return;
  }
  const button = $("#uploadVideoButton");
  button.disabled = true;
  button.textContent = "正在上傳…";
  try {
    await request(`/api/videos/${state.video.id}/media?filename=${encodeURIComponent(file.name)}`, {
      method: "PUT",
      headers: { "Content-Type": file.type || "application/octet-stream" },
      body: file,
    });
    notify("影片已上傳");
    await refreshVideos(state.video.id);
  } catch (error) {
    notify(error.message);
  } finally {
    button.disabled = false;
    button.innerHTML = "<span>↑</span> 上傳影片";
    $("#videoFileInput").value = "";
  }
}

function showUrlImportDialog() {
  const dialog = $("#videoUrlDialog");
  $("#videoUrlInput").value = "";
  $("#urlImportStatus").hidden = true;
  $("#urlImportStatus").textContent = "";
  $("#submitUrlImportButton").disabled = false;
  $("#submitUrlImportButton").textContent = "下載並匯入";
  $("#cancelUrlImportButton").disabled = false;
  dialog.showModal();
  $("#videoUrlInput").focus();
}

async function importVideoFromUrl(url) {
  const submit = $("#submitUrlImportButton");
  const cancel = $("#cancelUrlImportButton");
  const status = $("#urlImportStatus");
  submit.disabled = true;
  cancel.disabled = true;
  submit.textContent = "下載中…";
  status.textContent = "正在取得影片並下載到你的影片庫，請保持此頁面開啟。";
  status.hidden = false;
  try {
    const result = await request("/api/videos/import-url", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ url }),
    });
    $("#videoUrlDialog").close();
    await refreshVideos(result.video.id);
    notify("影片已從網址匯入");
  } catch (error) {
    status.textContent = error.message;
    submit.disabled = false;
    cancel.disabled = false;
    submit.textContent = "重試匯入";
  }
}

async function importTranscript(file) {
  if (!state.video || !file) return;
  try {
    const text = await file.text();
    const result = await request(`/api/videos/${state.video.id}/transcript`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text, format: file.name }),
    });
    notify(`已匯入 ${result.count} 個字幕片段`);
    await refreshVideos(state.video.id);
  } catch (error) {
    notify(error.message);
  } finally {
    $("#transcriptFileInput").value = "";
  }
}

function appendHighlighted(parent, text, query) {
  const source = escapeText(text);
  if (!query) {
    parent.textContent = source;
    return;
  }
  const lower = source.toLocaleLowerCase();
  const needle = query.toLocaleLowerCase();
  let cursor = 0;
  let at = lower.indexOf(needle);
  while (at >= 0) {
    parent.append(document.createTextNode(source.slice(cursor, at)));
    const mark = document.createElement("mark");
    mark.textContent = source.slice(at, at + query.length);
    parent.append(mark);
    cursor = at + query.length;
    at = lower.indexOf(needle, cursor);
  }
  parent.append(document.createTextNode(source.slice(cursor)));
}

function renderTranscript() {
  const segments = activeSegments();
  const query = $("#transcriptSearch").value.trim();
  const filtered = query
    ? segments.filter((item) => `${item.source_text} ${item.translated_text}`.toLocaleLowerCase().includes(query.toLocaleLowerCase()))
    : segments;
  $("#segmentCount").textContent = segments.length;
  $("#transcriptEmpty").hidden = segments.length > 0;
  $("#transcriptFooter").hidden = segments.length === 0;
  const list = $("#transcriptList");
  list.replaceChildren();
  filtered.forEach((segment) => {
    const row = document.createElement("article");
    row.className = "transcript-row";
    const seek = document.createElement("button");
    seek.className = "transcript-time";
    seek.type = "button";
    seek.textContent = formatTime(segment.start_ms);
    seek.addEventListener("click", () => seekTo(segment.start_ms));
    const copy = document.createElement("div");
    copy.className = "transcript-copy";
    const original = document.createElement("p");
    appendHighlighted(original, segment.source_text, query);
    copy.append(original);
    if (segment.translated_text) {
      const translation = document.createElement("p");
      translation.className = "translation";
      appendHighlighted(translation, segment.translated_text, query);
      copy.append(translation);
    }
    row.append(seek, copy);
    list.append(row);
  });
  if (query && !filtered.length) {
    const empty = document.createElement("div");
    empty.className = "transcript-empty";
    empty.textContent = "沒有符合的字幕";
    list.append(empty);
  }
}

function seekTo(milliseconds) {
  const player = $("#videoPlayer");
  if (player.hidden || !Number.isFinite(player.duration)) {
    notify("請先上傳並載入影片");
    return;
  }
  player.currentTime = Math.max(0, milliseconds / 1000);
  player.play().catch(() => {});
}

function applySettings() {
  const settings = state.video?.settings || {};
  const fontSize = Number(settings.font_size || 22);
  const opacity = Number(settings.background_opacity ?? 78);
  $("#fontSizeInput").value = fontSize;
  $("#fontSizeLabel").textContent = `${fontSize} px`;
  $("#fontColorInput").value = settings.font_color || "#ffffff";
  $("#backgroundColorInput").value = settings.background_color || "#111827";
  $("#opacityInput").value = opacity;
  $("#opacityLabel").textContent = `${opacity}%`;
  $("#positionInput").value = settings.position || "bottom";
  const overlay = $("#captionOverlay");
  overlay.classList.remove("position-top", "position-middle");
  if (settings.position === "top") overlay.classList.add("position-top");
  if (settings.position === "middle") overlay.classList.add("position-middle");
  ["#captionSource", "#captionTranslation"].forEach((selector) => {
    const line = $(selector);
    line.style.fontSize = `${fontSize}px`;
    line.style.color = settings.font_color || "#ffffff";
    line.style.backgroundColor = hexToRgba(settings.background_color || "#111827", opacity / 100);
  });
  renderCurrentCaption();
}

function hexToRgba(hex, alpha) {
  const value = hex.replace("#", "");
  const full = value.length === 3 ? value.split("").map((part) => part + part).join("") : value;
  const number = Number.parseInt(full, 16);
  if (!Number.isFinite(number)) return `rgba(17,24,39,${alpha})`;
  return `rgba(${(number >> 16) & 255},${(number >> 8) & 255},${number & 255},${alpha})`;
}

function renderCurrentCaption() {
  const player = $("#videoPlayer");
  if (player.hidden || !state.video) return;
  const milliseconds = player.currentTime * 1000;
  const segment = activeSegments().find((item) => milliseconds >= item.start_ms && milliseconds <= item.end_ms);
  const overlay = $("#captionOverlay");
  if (!segment || (!segment.source_text && !segment.translated_text)) {
    overlay.hidden = true;
    return;
  }
  $("#captionSource").textContent = segment.source_text;
  $("#captionTranslation").textContent = segment.translated_text;
  $("#captionTranslation").hidden = !segment.translated_text;
  overlay.hidden = false;
}

function settingsFromForm() {
  return {
    font_size: Number($("#fontSizeInput").value),
    font_color: $("#fontColorInput").value,
    background_color: $("#backgroundColorInput").value,
    background_opacity: Number($("#opacityInput").value),
    position: $("#positionInput").value,
  };
}

function saveSettings() {
  if (!state.video) return;
  state.video.settings = { ...state.video.settings, ...settingsFromForm() };
  applySettings();
  clearTimeout(state.saveTimer);
  state.saveTimer = setTimeout(async () => {
    try {
      await request(`/api/videos/${state.video.id}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ settings: state.video.settings }),
      });
    } catch (error) {
      notify(error.message);
    }
  }, 350);
}

function renderGlossary() {
  const list = $("#glossaryList");
  list.replaceChildren();
  (state.video?.settings?.glossary || []).forEach((term, index) => {
    const chip = document.createElement("span");
    chip.className = "glossary-term";
    chip.append(document.createTextNode(`${term.source} → ${term.target}`));
    const remove = document.createElement("button");
    remove.type = "button";
    remove.textContent = "×";
    remove.setAttribute("aria-label", `移除 ${term.source}`);
    remove.addEventListener("click", () => updateGlossary(index));
    chip.append(remove);
    list.append(chip);
  });
}

async function updateGlossary(removeIndex = -1, addTerm = null) {
  const glossary = [...(state.video?.settings?.glossary || [])];
  if (removeIndex >= 0) glossary.splice(removeIndex, 1);
  if (addTerm) glossary.push(addTerm);
  state.video.settings = { ...state.video.settings, glossary };
  try {
    const result = await request(`/api/videos/${state.video.id}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ settings: state.video.settings }),
    });
    state.video = result.video;
    renderGlossary();
    notify("術語對照已儲存");
  } catch (error) {
    notify(error.message);
  }
}

async function runTranscription() {
  if (!state.video?.has_media) return notify("請先上傳影片");
  const button = $("#transcribeButton");
  button.disabled = true;
  button.textContent = "分析語音中…";
  try {
    const result = await request(`/api/videos/${state.video.id}/transcribe`, { method: "POST" });
    notify(`轉錄完成，共 ${result.count} 個語音片段`);
    await refreshVideos(state.video.id);
  } catch (error) {
    notify(error.message);
  } finally {
    button.disabled = false;
    button.innerHTML = "自動轉錄 <span>✳</span>";
  }
}

async function runTranslation() {
  if (!state.video || !activeSegments().length) return;
  const button = $("#translateButton");
  button.disabled = true;
  button.textContent = "翻譯中…";
  try {
    const result = await request(`/api/videos/${state.video.id}/translate`, { method: "POST" });
    notify(`已翻譯 ${result.count} 個字幕片段`);
    await refreshVideos(state.video.id);
  } catch (error) {
    notify(error.message);
  } finally {
    button.disabled = false;
    button.innerHTML = "翻譯成繁體中文 <span>→</span>";
  }
}

function addChatMessage(role, content, options = {}) {
  const message = document.createElement("div");
  message.className = `chat-message ${role}`;
  message.textContent = content;
  $("#chatMessages").append(message);
  if (options.notice) {
    const notice = document.createElement("div");
    notice.className = "chat-notice";
    notice.textContent = options.notice;
    message.append(notice);
  }
  if (options.sources?.length) {
    const sources = document.createElement("div");
    sources.className = "source-list";
    const label = document.createElement("span");
    label.textContent = "相關影片片段";
    label.style.color = "#9ba39c";
    label.style.fontSize = "9px";
    sources.append(label);
    options.sources.forEach((source) => {
      const link = document.createElement("button");
      link.type = "button";
      link.className = "source-link";
      link.textContent = `${formatTime(source.start_ms)} · ${source.translated_text || source.source_text}`;
      link.addEventListener("click", () => seekTo(source.start_ms));
      sources.append(link);
    });
    message.append(sources);
  }
  $("#chatMessages").scrollTop = $("#chatMessages").scrollHeight;
  return message;
}

async function askQuestion(question) {
  const normalized = question.trim();
  if (!normalized || !state.video) return;
  if (!activeSegments().length) return notify("請先匯入字幕或完成語音轉錄");
  addChatMessage("user", normalized);
  const pending = addChatMessage("assistant", "正在搜尋影片字幕…");
  try {
    const result = await request(`/api/videos/${state.video.id}/ask`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ question: normalized }),
    });
    pending.remove();
    addChatMessage("assistant", result.answer, { notice: result.notice, sources: result.sources });
  } catch (error) {
    pending.remove();
    addChatMessage("assistant", error.message);
  }
}

function downloadExport(format) {
  if (!state.video) return;
  const link = document.createElement("a");
  link.href = `/api/videos/${state.video.id}/captions?format=${encodeURIComponent(format)}&language=bilingual`;
  link.download = `vidora-bilingual.${format}`;
  document.body.append(link);
  link.click();
  link.remove();
}

function wireEvents() {
  $("#newVideoButton").addEventListener("click", createVideo);
  $("#emptyCreateButton").addEventListener("click", createVideo);
  $("#uploadVideoButton").addEventListener("click", () => $("#videoFileInput").click());
  $("#importVideoUrlButton").addEventListener("click", showUrlImportDialog);
  $("#emptyUrlImportButton").addEventListener("click", showUrlImportDialog);
  $("#cancelUrlImportButton").addEventListener("click", () => $("#videoUrlDialog").close());
  $("#videoUrlDialog").addEventListener("cancel", (event) => {
    if ($("#submitUrlImportButton").disabled) event.preventDefault();
  });
  $("#videoUrlForm").addEventListener("submit", (event) => {
    event.preventDefault();
    importVideoFromUrl($("#videoUrlInput").value.trim());
  });
  $("#placeholderUploadButton").addEventListener("click", () => $("#videoFileInput").click());
  $("#videoFileInput").addEventListener("change", (event) => uploadVideo(event.target.files[0]));
  $("#importTranscriptButton").addEventListener("click", () => $("#transcriptFileInput").click());
  $("#transcriptFileInput").addEventListener("change", (event) => importTranscript(event.target.files[0]));
  $("#transcribeButton").addEventListener("click", runTranscription);
  $("#translateButton").addEventListener("click", runTranslation);
  $("#transcriptSearch").addEventListener("input", renderTranscript);
  $("#videoPlayer").addEventListener("timeupdate", renderCurrentCaption);
  $("#videoPlayer").addEventListener("loadedmetadata", async (event) => {
    if (!state.video || !Number.isFinite(event.target.duration)) return;
    const durationMs = Math.round(event.target.duration * 1000);
    if (Math.abs(durationMs - (state.video.duration_ms || 0)) < 100) return;
    state.video.duration_ms = durationMs;
    $("#videoMeta").textContent = `${formatDuration(durationMs)} · ${activeSegments().length} 個字幕片段`;
    try {
      await request(`/api/videos/${state.video.id}`, {
        method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ duration_ms: durationMs }),
      });
    } catch (_) { /* Playback should remain usable if metadata could not be saved. */ }
  });
  $("#captionSettingsButton").addEventListener("click", () => {
    $("#settingsBody").hidden = false;
    $("#settingsToggle").setAttribute("aria-expanded", "true");
    $("#settingsCard").scrollIntoView({ behavior: "smooth", block: "nearest" });
  });
  $("#settingsToggle").addEventListener("click", (event) => {
    const button = event.currentTarget;
    const expanded = button.getAttribute("aria-expanded") === "true";
    button.setAttribute("aria-expanded", String(!expanded));
    $("#settingsBody").hidden = expanded;
  });
  ["#fontSizeInput", "#fontColorInput", "#backgroundColorInput", "#opacityInput", "#positionInput"].forEach((selector) => {
    $(selector).addEventListener("input", () => {
      if (selector === "#fontSizeInput") $("#fontSizeLabel").textContent = `${$(selector).value} px`;
      if (selector === "#opacityInput") $("#opacityLabel").textContent = `${$(selector).value}%`;
      saveSettings();
    });
    $(selector).addEventListener("change", saveSettings);
  });
  $("#glossaryToggleButton").addEventListener("click", () => {
    $("#glossaryPanel").hidden = !$("#glossaryPanel").hidden;
  });
  $("#addGlossaryButton").addEventListener("click", async () => {
    const source = $("#glossarySource").value.trim();
    const target = $("#glossaryTarget").value.trim();
    if (!source || !target) return notify("請輸入原文與對應譯名");
    await updateGlossary(-1, { source, target });
    $("#glossarySource").value = "";
    $("#glossaryTarget").value = "";
  });
  $("#askForm").addEventListener("submit", (event) => {
    event.preventDefault();
    const input = $("#questionInput");
    const question = input.value;
    input.value = "";
    askQuestion(question);
  });
  document.querySelectorAll("[data-question]").forEach((button) => {
    button.addEventListener("click", () => askQuestion(button.dataset.question));
  });
  $("#exportButton").addEventListener("click", () => {
    $("#exportMenu").hidden = !$("#exportMenu").hidden;
  });
  $("#exportMenu").querySelectorAll("[data-format]").forEach((link) => {
    link.addEventListener("click", (event) => {
      event.preventDefault();
      $("#exportMenu").hidden = true;
      downloadExport(link.dataset.format);
    });
  });
  document.addEventListener("click", (event) => {
    if (!event.target.closest(".transcript-tools")) $("#exportMenu").hidden = true;
  });
  $("#deleteVideoButton").addEventListener("click", async () => {
    if (!state.video || !window.confirm(`要刪除「${state.video.title}」與它的字幕嗎？`)) return;
    try {
      await request(`/api/videos/${state.video.id}`, { method: "DELETE" });
      state.video = null;
      await refreshVideos();
      notify("影片已刪除");
    } catch (error) {
      notify(error.message);
    }
  });
}

wireEvents();
refreshVideos().catch((error) => notify(`Vidora 無法載入：${error.message}`));
