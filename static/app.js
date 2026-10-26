const $ = (selector) => document.querySelector(selector);
const state = {
  videos: [], folders: [], activeFolders: [], archivedFolders: [], video: null, currentFolderId: null, archived: false, search: "",
  tags: [], libraryTotal: 0, refreshToken: 0, videoOpenToken: 0, searchTimer: null,
  selectedVideoIds: new Set(), folderOrder: [], folderOrderRevision: null, folderOrderFolderId: null,
  moveUndos: [], libraryMutating: false, draggedVideoId: null,
  config: {}, session: {}, toastTimer: null, saveTimer: null, progressTimer: null,
  currentJob: null, jobPolling: false, refreshedJobIds: new Set(), openedTranslationPreviewIds: new Set(),
  translationPreview: null, translationPreviewOpener: null,
  jobs: [], jobCenterTimer: null, jobBadgeTimer: null, elapsedTimer: null, folderDialogId: null,
  lexicon: { entries: [], revision: 0, limit: 0, max_source_length: 0},
  correctionLexicon: { entries: [], revision: 0, limit: 0, max_field_length: 0, dirty: false},
  importLanguage: { mode: "auto", ids: [] },
  readingStatus: { revision: 0, needs_update: false, stale_kinds: []}, readingVersions: [],
  languages: [], languageMaxCandidates: 4, subtitleRevisions: [],
  chatHistory: [], chatToken: 0, activeGenerationId: null, askSnapshot: null,
  askFixedTimeMs: null, askFixedTimeVideoId: "",
  promptHistory: [], promptIndex: -1, promptDraft: "",
  readingDocuments: [], activeReadingKind: "", activeReadingBody: "", editingSegmentId: null,
  editingTranslationCueId: null, splittingTranslationCueId: null, uploadTargetId: null,
  captionOutputMode: "embed",
  activeSubtitleLayout: null, subtitleLayoutHistory: [], subtitleLayoutDraft: null,
  subtitleLayoutPreview: null, subtitleLayoutContentHash: "", subtitleLayoutBaseRevision: null,
  subtitleLayoutActiveRevision: null, subtitleLayoutRequestToken: 0,
  subtitleLayoutSelectedCue: null, subtitleLayoutDialogVideoId: null,
};
const libraryVideoButtons = new Map();
let nativeCaptionTrackUrl = "";
let nativeCaptionTrackSignature = "";

const AI_KEY_HINT = "請先設定 AI 服務金鑰（VIDORA_CHAT_API_KEY 或 OPENAI_API_KEY）";
const TRANSCRIPTION_KEY_HINT = "請先設定轉錄服務金鑰（VIDORA_TRANSCRIPTION_API_KEY 或 OPENAI_API_KEY）";
const MISSING_TRANSLATION = "（尚未翻譯）";

async function request(path, options = {}) {
  const response = await fetch(path, options);
  const type = response.headers.get("content-type") || "";
  let payload = {};
  if (type.includes("application/json")) {
    try { payload = await response.json(); } catch (_) { payload = {}; }
  }
  if (!response.ok) {
    if (response.status === 401) window.location.assign("/login");
    const error = new Error(payload.error || payload.message || `Request failed (${response.status})`);
    error.status = response.status;
    error.payload = payload;
    error.response = response;
    throw error;
  }
  return payload;
}

function renderSession() {
  const email = state.session.email || "";
  const name = state.session.display_name || "";
  $("#sessionName").textContent = name;
  $("#sessionName").hidden = !name;
  $("#sessionEmail").textContent = email;
  $("#globalSession").title = email ? `已登入：${email}` : "";
  $("#globalSession").hidden = !state.session.auth_enabled;
  $("#appShell").classList.toggle("authenticated", Boolean(state.session.auth_enabled));
}

function uploadRequest(path, file, onProgress) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("PUT", path);
    xhr.setRequestHeader("Content-Type", file.type || "application/octet-stream");
    xhr.upload.addEventListener("progress", (event) => {
      if (event.lengthComputable) onProgress(Math.round(event.loaded * 100 / event.total));
    });
    xhr.addEventListener("load", () => {
      let payload = {};
      try { payload = JSON.parse(xhr.responseText || "{}"); } catch (_) { /* Keep the HTTP fallback message. */ }
      if (xhr.status < 200 || xhr.status >= 300) reject(new Error(payload.error || `Request failed (${xhr.status})`));
      else resolve(payload);
    });
    xhr.addEventListener("error", () => reject(new Error("上傳連線中斷，請確認網路後重試。")));
    xhr.addEventListener("abort", () => reject(new Error("上傳已取消。")));
    xhr.send(file);
  });
}

/** Open a dialog and remember what to focus when it closes (G13). */
const DIALOG_OPENERS = new Map();

function openDialog(dialog, opener) {
  if (!dialog) return;
  DIALOG_OPENERS.set(dialog, opener || (typeof document.activeElement !== "undefined" ? document.activeElement : null));
  if (!dialog.open) dialog.showModal();
}

function closeDialog(dialog) {
  if (!dialog) return;
  const opener = DIALOG_OPENERS.get(dialog);
  DIALOG_OPENERS.delete(dialog);
  if (dialog.open) dialog.close();
  // A menu item closes its menu, so the focus goes back to the button that opened that menu.
  const target = opener?.closest?.("#videoActionsMenu") ? $("#moreActionsButton") : opener;
  if (target && typeof target.focus === "function") target.focus();
}

function openDialogById(id, opener) {
  return openDialog($(id), opener);
}

function closeDialogById(id) {
  return closeDialog($(id));
}

function anyDialogOpen() {
  return typeof document.querySelector === "function" && document.querySelector("dialog[open]") !== null;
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

/** Elapsed run time as MM:SS; minutes keep counting past 59 for long jobs. */
function formatElapsed(milliseconds) {
  const total = Math.max(0, Math.floor(Number(milliseconds || 0) / 1000));
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}`;
}

function formatDuration(milliseconds) {
  if (!milliseconds) return "時間長將在影片載入後更新";
  const total = Math.floor(milliseconds / 1000);
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${minutes} 分 ${String(seconds).padStart(2, "0")} 秒`;
}

function formatFileSize(bytes) {
  const value = Number(bytes || 0);
  if (value <= 0) return "大小未提供";
  if (value >= 1024 ** 3) return `${(value / 1024 ** 3).toFixed(2)} GB`;
  if (value >= 1024 ** 2) return `${(value / 1024 ** 2).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(value / 1024))} KB`;
}

function formatRelativeDate(value) {
  if (!value) return "";
  const then = new Date(value);
  if (Number.isNaN(then.getTime())) return "";
  const minutes = Math.round((Date.now() - then.getTime()) / 60000);
  if (minutes < 1) return "剛剛";
  if (minutes < 60) return `${minutes} 分鐘前`;
  const hours = Math.round(minutes / 60);
  if (hours < 24) return `${hours} 小時前`;
  const days = Math.round(hours / 24);
  if (days < 30) return `${days} 天前`;
  return then.toLocaleDateString();
}

function videoTags(video) {
  return Array.isArray(video?.tags) ? video.tags : [];
}

function allKnownTags() {
  const seen = new Map();
  state.videos.forEach((video) => {
    videoTags(video).forEach((tag) => {
      const key = tag.toLocaleLowerCase();
      if (!seen.has(key)) seen.set(key, tag);
    });
  });
  return [...seen.values()].sort((left, right) => left.localeCompare(right, "zh-Hant"));
}

function libraryFilterActive() {
  return Boolean(state.search.trim()) || state.tags.length > 0;
}

function libraryRequestParams() {
  const params = new URLSearchParams({ archived: state.archived ? "1" : "0" });
  const search = state.search.trim();
  if (search) params.set("q", search);
  if (state.tags.length) params.set("tags", state.tags.join(","));
  return params;
}

function collapseSpaces(value) {
  return String(value ?? "").trim().replace(/\s+/g, " ");
}

function videoTitleText(video = state.video) {
  return collapseSpaces(video?.translated_title) || collapseSpaces(video?.title) || "影片標題";
}

function renderVideoTitle() {
  if (!state.video) return;
  const original = collapseSpaces(state.video.title);
  const shown = videoTitleText();
  const differs = Boolean(original) && original !== shown;
  const heading = $("#videoTitle");
  if (heading) {
    heading.textContent = shown;
    heading.title = differs ? `原文：${original}` : "";
  }
  const breadcrumb = $("#breadcrumbTitle");
  if (breadcrumb) breadcrumb.textContent = differs ? `${shown}（原文：${original}）` : shown;
  const originalLine = $("#videoOriginalTitle");
  if (originalLine) {
    originalLine.hidden = !differs;
    originalLine.textContent = differs ? `原文：${original}` : "";
  }
  const readingTitle = $("#readingTitle");
  if (readingTitle) readingTitle.textContent = `${shown}｜摘要與逐字稿`;
}

function renderVideoMeta() {
  if (!state.video) return;
  const details = state.video.has_media
    ? `${state.video.filename || "影片檔"} · ${formatFileSize(state.video.media_size_bytes)} · ${formatDuration(state.video.duration_ms)}`
    : formatDuration(state.video.duration_ms);
  $("#videoMeta").textContent = `${details} · ${state.video.segments?.length || state.video.segment_count || 0} 個字幕片段`;
}

function activeSegments() {
  return state.video?.segments || [];
}

function activeTranslationCues() {
  return Array.isArray(state.video?.translation_cues) ? state.video.translation_cues : [];
}

function setTranslationCues(cues, revision = null) {
  if (!state.video || !Array.isArray(cues)) return;
  state.video = {
    ...state.video,
    translation_cues: cues,
    ...(typeof revision === "number" ? { current_subtitle_revision: revision } : {}),
  };
  renderTranscript();
  renderCurrentCaption();
}

function clearSubtitleLayoutPreview() {
  state.subtitleLayoutDraft = null;
  state.subtitleLayoutPreview = null;
  const preview = $("#subtitleLayoutPreview");
  const summary = $("#subtitleLayoutSummary");
  if (preview) preview.replaceChildren();
  if (summary) {
    summary.hidden = true;
    summary.textContent = "";
  }
}

function clearSubtitleLayoutState() {
  state.activeSubtitleLayout = null;
  state.subtitleLayoutHistory = [];
  state.subtitleLayoutContentHash = "";
  state.subtitleLayoutBaseRevision = null;
  state.subtitleLayoutActiveRevision = null;
  state.subtitleLayoutSelectedCue = null;
  clearSubtitleLayoutPreview();
}

function subtitleLayoutItems(value) {
  if (!value || typeof value !== "object") return [];
  if (Array.isArray(value)) return value;
  for (const key of ["layouts", "layout_results", "results", "cues", "segments", "items"]) {
    if (Array.isArray(value[key])) return value[key];
  }
  // History rows carry summary lines and a revision UUID, not a standalone cue.
  const history = value.layout_revision != null && value.cue_id == null
    && value.source_text == null && value.translated_text == null
    && ("layout_json" in value || "layout" in value);
  const cue = value.cue_id != null || value.source_text != null || value.translated_text != null
    || Array.isArray(value.source_lines) || Array.isArray(value.translated_lines)
    || (value.source && typeof value.source === "object")
    || (value.translated && typeof value.translated === "object");
  if (cue && !history) return [value];
  for (const nested of [value.layout_json, value.layout]) {
    if (nested && typeof nested === "object" && nested !== value) {
      const items = subtitleLayoutItems(nested);
      if (items.length) return items;
    }
  }
  if ("layout_json" in value || "layout" in value) return [];
  if (value.id != null || value.ordinal != null) return [value];
  return [];
}

function normaliseSubtitleLayoutPayload(payload) {
  const source = payload && typeof payload === "object" ? payload : {};
  const nested = source.preview && typeof source.preview === "object" ? source.preview : null;
  const active = source.active || source.layout?.active || nested?.active || null;
  const layouts = Array.isArray(source.layouts) ? source.layouts
    : Array.isArray(nested?.layouts) ? nested.layouts
      : subtitleLayoutItems(source);
  return {
    currentRevision: source.current_revision ?? nested?.current_revision ?? source.base_subtitle_revision ?? null,
    contentHash: source.content_hash || nested?.content_hash || "",
    active,
    layouts,
    warnings: source.warnings || nested?.warnings || [],
    reasons: source.reasons || nested?.reasons || [],
    preview: source.preview || (Array.isArray(layouts) ? { ...source, layouts } : null),
  };
}

function canonicalCaptionLanguage(value) {
  if (value && typeof value === "object") {
    return canonicalCaptionLanguage(value.mode ?? value.language_mode);
  }
  const mode = String(value ?? "").trim().toLowerCase();
  return ["original", "translated", "bilingual"].includes(mode) ? mode : null;
}

function subtitleLayoutLanguageMode(value) {
  if (!value || typeof value !== "object") return null;
  const candidates = [
    value.language_mode,
    value.layout_context?.language_mode,
    value.layout_json?.language_mode,
    value.layout?.language_mode,
    value.metadata?.language_mode,
    value.layout_json?.layout_context?.language_mode,
    value.layout?.layout_context?.language_mode,
  ];
  for (const candidate of candidates) {
    const mode = canonicalCaptionLanguage(candidate);
    if (mode) return mode;
  }
  return null;
}

function activeCaptionLanguageDefault() {
  return subtitleLayoutLanguageMode(state.activeSubtitleLayout) || "bilingual";
}

function playerCaptionMode() {
  const settings = state.video?.settings || {};
  if (settings.caption_mode === "none") return "none";
  return canonicalCaptionLanguage(settings.caption_language_override) || activeCaptionLanguageDefault();
}

function playerCaptionSelection() {
  const settings = state.video?.settings || {};
  return settings.caption_mode === "none" ? "none"
    : canonicalCaptionLanguage(settings.caption_language_override) || "auto";
}

function selectPlayerCaptionMode(mode) {
  if (!state.video) return;
  state.video.settings = { ...state.video.settings,
    caption_language_override: canonicalCaptionLanguage(mode) };
  $("#captionModeSelect").value = mode;
  saveSettings();
  syncCaptionModeButtons();
}

function subtitleLayoutCueFor(segment, index, layout = state.activeSubtitleLayout) {
  const items = subtitleLayoutItems(layout);
  if (!items.length) return null;
  const id = segment?.id ?? segment?.cue_id;
  const ordinal = segment?.ordinal;
  let match = items.find((item) => item && id != null
    && String(item.cue_id ?? item.id ?? "") === String(id));
  if (!match && ordinal != null) {
    match = items.find((item) => item && item.ordinal != null
      && (id == null || (item.cue_id == null && item.id == null))
      && String(item.ordinal) === String(ordinal));
  }
  if (!match && items[index] && items.every((item) => item
      && item.id == null && item.cue_id == null && item.ordinal == null)) match = items[index];
  return match || null;
}

function explicitSubtitleLines(cue, language) {
  if (!cue || typeof cue !== "object") return [];
  const direct = language === "source" ? cue.source_lines : cue.translated_lines;
  const nested = cue[language]?.lines;
  const lines = Array.isArray(direct) ? direct : nested;
  return Array.isArray(lines) ? lines.map((line) => String(line ?? "")) : [];
}

function currentSubtitleLayoutRevision() {
  return state.video?.current_subtitle_revision ?? state.subtitleLayoutBaseRevision ?? 0;
}

function subtitleLayoutBaseBody() {
  const body = {
    base_subtitle_revision: currentSubtitleLayoutRevision(),
  };
  if (state.subtitleLayoutContentHash) body.content_hash = state.subtitleLayoutContentHash;
  return body;
}

function subtitleLayoutIsCurrent(layout) {
  if (!layout) return false;
  const revision = Number(layout.base_subtitle_revision);
  if (Number.isFinite(revision) && state.subtitleLayoutBaseRevision != null
      && revision !== Number(state.subtitleLayoutBaseRevision)) return false;
  if (layout.content_hash && state.subtitleLayoutContentHash
      && layout.content_hash !== state.subtitleLayoutContentHash) return false;
  return true;
}

function renderSubtitleLayoutPreview(payload) {
  const preview = $("#subtitleLayoutPreview");
  const summary = $("#subtitleLayoutSummary");
  if (!preview || !summary) return;
  preview.replaceChildren();
  const normalised = normaliseSubtitleLayoutPayload(payload);
  const rows = subtitleLayoutItems(normalised.preview || payload);
  const warnings = [...normalised.warnings, ...normalised.reasons];
  const languageMode = normalised.preview?.language_mode || payload?.language_mode || "bilingual";
  summary.hidden = false;
  summary.textContent = `${rows.length} 個字幕片段 · ${languageMode === "original" ? "原文" : languageMode === "translated" ? "繁中" : "雙語"} · ${warnings.length ? `有 ${warnings.length} 個閱讀提示，仍保留完整內容` : "未發現排版警告"}`;
  rows.forEach((cue, index) => {
    const item = document.createElement("div");
    item.className = "subtitle-layout-preview-item";
    item.setAttribute("role", "listitem");
    const title = document.createElement("strong");
    title.textContent = `字幕 ${cue.ordinal ?? index + 1}`;
    item.append(title);
    const languageMode = normalised.preview?.language_mode || payload?.language_mode || "bilingual";
    const sections = [];
    if (languageMode !== "translated") sections.push(["原文", explicitSubtitleLines(cue, "source")]);
    if (languageMode !== "original") sections.push(["繁中", explicitSubtitleLines(cue, "translated")]);
    sections.forEach(([label, lines]) => {
      if (!lines.length) return;
      const text = document.createElement("pre");
      text.textContent = `${label}：${lines.join("\n")}`;
      item.append(text);
    });
    preview.append(item);
  });
}
async function loadSubtitleLayouts(videoId, token = state.subtitleLayoutRequestToken) {
  const base = `/api/videos/${videoId}/subtitle-layouts`;
  try {
    const [collectionPayload, activePayload] = await Promise.all([
      request(base),
      request(`${base}/active`),
    ]);
    if (token !== state.subtitleLayoutRequestToken || state.video?.id !== videoId) return;
    const collection = normaliseSubtitleLayoutPayload(collectionPayload);
    const activeResult = normaliseSubtitleLayoutPayload(activePayload);
    state.subtitleLayoutBaseRevision = collection.currentRevision ?? activeResult.currentRevision
      ?? state.video?.current_subtitle_revision ?? 0;
    state.subtitleLayoutContentHash = collection.contentHash || activeResult.contentHash || "";
    state.subtitleLayoutHistory = collection.layouts || [];
    const candidate = activeResult.active || collection.active;
    state.activeSubtitleLayout = subtitleLayoutIsCurrent(candidate) ? candidate : null;
    state.subtitleLayoutActiveRevision = state.activeSubtitleLayout?.layout_revision ?? null;
    $("#captionModeSelect").value = playerCaptionSelection();
    syncCaptionModeButtons();
    renderCurrentCaption();
  } catch (error) {
    if (token !== state.subtitleLayoutRequestToken || state.video?.id !== videoId) return;
    // Layout support is additive; a legacy server must not make the player unusable.
    state.activeSubtitleLayout = null;
    state.subtitleLayoutHistory = [];
    state.subtitleLayoutContentHash = "";
    state.subtitleLayoutBaseRevision = state.video?.current_subtitle_revision ?? 0;
    state.subtitleLayoutActiveRevision = null;
    $("#captionModeSelect").value = playerCaptionSelection();
    syncCaptionModeButtons();
    renderCurrentCaption();
    if (error.status !== 404) notify(`字幕排版載入失敗：${error.message}`);
  }
}

async function refreshSubtitleLayoutsAfterMutation(videoId) {
  if (!state.video || state.video.id !== videoId) return;
  state.subtitleLayoutRequestToken += 1;
  clearSubtitleLayoutState();
  await loadSubtitleLayouts(videoId, state.subtitleLayoutRequestToken);
}

async function fetchLibraryVideos(params) {
  const query = new URLSearchParams(params);
  query.set("limit", "200");
  const videos = [];
  let total;
  do {
    query.set("offset", String(videos.length));
    const page = await request(`/api/videos?${query}`);
    const batch = page.videos || [];
    videos.push(...batch);
    total = page.total ?? videos.length;
    if (!batch.length && videos.length < total) throw new Error("影片清單載入不完整，請重新整理。");
  } while (videos.length < total);
  return { videos, total };
}

async function refreshVideos(preferredId = state.video?.id, options = {}) {
  if (options.saveProgress !== false) persistPlaybackProgress();
  const token = ++state.refreshToken;
  const openToken = state.videoOpenToken;
  const [activeFolderPayload, archivedFolderPayload, videoPayload, undoPayload] = await Promise.all([
    request("/api/folders?archived=0"),
    request("/api/folders?archived=1"),
    fetchLibraryVideos(libraryRequestParams()),
    request("/api/videos/move-undos"),
  ]);
  if (token !== state.refreshToken) return;  // a newer refresh already rendered
  state.activeFolders = activeFolderPayload.folders || [];
  state.archivedFolders = archivedFolderPayload.folders || [];
  state.folders = state.archived ? state.archivedFolders : state.activeFolders;
  state.videos = videoPayload.videos || [];
  state.libraryTotal = videoPayload.total ?? state.videos.length;
  if (!state.folders.some((folder) => folder.id === state.currentFolderId)) {
    state.currentFolderId = state.folders[0]?.id || null;
  }
  const folderId = state.currentFolderId;
  const ordered = folderId ? await request(`/api/folders/${encodeURIComponent(folderId)}/order`) : { videos: [], revision: null };
  if (token !== state.refreshToken) return;
  state.folderOrder = ordered.videos.map((video) => video.id);
  state.folderOrderRevision = ordered.revision;
  state.folderOrderFolderId = folderId;
  state.moveUndos = undoPayload.undos || [];
  const visibleIds = new Set(visibleLibraryVideos().map((video) => video.id));
  state.selectedVideoIds = new Set([...state.selectedVideoIds].filter((id) => visibleIds.has(id)));
  populateFolderSelect();
  renderFolderNav();
  renderVideoNav();
  renderTagFilter();
  const visibleVideos = visibleLibraryVideos();
  // The viewer may have switched videos while this refresh was in flight; their
  // choice wins over the video that was open when the refresh started.
  const userSwitched = openToken !== state.videoOpenToken;
  if (userSwitched && visibleVideos.some((video) => video.id === state.video?.id)) return;
  const nextId = preferredId && visibleVideos.some((video) => video.id === preferredId)
    ? preferredId
    : visibleVideos[0]?.id;
  if (nextId) {
    await openVideo(nextId);
  } else {
    state.video = null;
    $("#emptyState").hidden = false;
    $("#studyView").hidden = true;
    $("#videoTitle").textContent = "影片標題";
    $("#videoCount").textContent = String(visibleVideos.length);
  }
}

function populateFolderSelect() {
  const selects = [$("#urlImportFolderSelect"), $("#uploadFolderSelect"), $("#moveVideoFolderSelect")].filter(Boolean);
  selects.forEach((target) => {
    target.replaceChildren();
    state.activeFolders.filter((folder) => !folder.archived).forEach((folder) => {
      const option = document.createElement("option");
      option.value = folder.id;
      option.textContent = folder.name;
      target.append(option);
    });
  });
  $("#urlImportFolderSelect").value = activeFolderId(state.currentFolderId) || "";
  $("#uploadFolderSelect").value = activeFolderId(state.currentFolderId) || "";
  if (state.video?.folder_id) $("#moveVideoFolderSelect").value = state.video.folder_id;
  $(".move-video-action").hidden = state.archived || !state.activeFolders.length;
}

function activeFolderId(preferredId = state.currentFolderId) {
  return state.activeFolders.find((folder) => folder.id === preferredId)?.id
    || state.activeFolders[0]?.id
    || null;
}

async function createFolder() {
  const name = window.prompt("新資料夾名稱");
  if (!name?.trim()) return;
  try {
    const result = await request("/api/folders", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name: name.trim() }),
    });
    state.currentFolderId = result.folder.id;
    await refreshVideos();
    notify("資料夾已建立");
  } catch (error) { notify(error.message); }
}

function renderVideoTags() {
  const editor = $("#tagEditor");
  const list = $("#videoTagList");
  const tags = videoTags(state.video);
  editor.hidden = !state.video;
  list.replaceChildren();
  tags.forEach((tag) => {
    const chip = document.createElement("span");
    chip.className = "tag-chip";
    const label = document.createElement("button");
    label.type = "button";
    label.className = "tag-label";
    label.textContent = tag;
    label.title = "以此標籤篩選媒體庫";
    label.addEventListener("click", () => toggleTagFilter(tag));
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "tag-remove";
    remove.textContent = "×";
    remove.setAttribute("aria-label", `移除標籤 ${tag}`);
    remove.addEventListener("click", () => saveVideoTags(tags.filter((item) => item !== tag)));
    chip.append(label, remove);
    list.append(chip);
  });
  const suggestions = $("#tagSuggestions");
  suggestions.replaceChildren();
  allKnownTags()
    .filter((tag) => !tags.includes(tag))
    .forEach((tag) => {
      const option = document.createElement("option");
      option.value = tag;
      suggestions.append(option);
    });
}

function renderTagFilter() {
  const bar = $("#tagFilterBar");
  const list = $("#activeTagList");
  bar.hidden = !state.tags.length;
  list.replaceChildren();
  state.tags.forEach((tag) => {
    const chip = document.createElement("button");
    chip.type = "button";
    chip.className = "tag-chip active";
    chip.textContent = `${tag} ×`;
    chip.setAttribute("aria-label", `取消標籤篩選 ${tag}`);
    chip.addEventListener("click", () => toggleTagFilter(tag));
    list.append(chip);
  });
}

async function toggleTagFilter(tag) {
  const key = tag.toLocaleLowerCase();
  const existing = state.tags.some((item) => item.toLocaleLowerCase() === key);
  state.tags = existing
    ? state.tags.filter((item) => item.toLocaleLowerCase() !== key)
    : [...state.tags, tag];
  await refreshVideos(undefined, { saveProgress: false });
}

async function saveVideoTags(tags) {
  if (!state.video) return;
  try {
    const payload = await request(`/api/videos/${state.video.id}`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ tags }),
    });
    const index = state.videos.findIndex((video) => video.id === state.video.id);
    if (index >= 0) state.videos[index] = { ...state.videos[index], tags: payload.video.tags };
    state.video = { ...state.video, tags: payload.video.tags };
    renderVideoTags();
    renderVideoNav();
    if (libraryFilterActive()) {
      // A tag edit can move the video in or out of the active filter.
      await refreshVideos(state.video.id, { saveProgress: false });
    }
  } catch (error) { notify(error.message); }
}

async function commitTagInput() {
  const input = $("#tagInput");
  const value = collapseSpaces(input.value).slice(0, 40);
  input.value = "";
  if (!value || !state.video) return;
  const tags = videoTags(state.video);
  if (tags.some((tag) => tag.toLocaleLowerCase() === value.toLocaleLowerCase())) return;
  await saveVideoTags([...tags, value]);
}

function folderScopeText(folder) {
  const videos = state.videos.filter((video) => video.folder_id === folder.id);
  const playable = videos.filter((video) => video.has_media).length;
  return [
    `${videos.length} 部影片`,
    playable ? `其中 ${playable} 部有媒體檔案` : "沒有媒體檔案",
    folder.total_duration_ms ? `總時長 ${formatDuration(folder.total_duration_ms)}` : "",
    folder.media_size_bytes ? `媒體大小 ${formatFileSize(folder.media_size_bytes)}` : "",
  ].filter(Boolean).join(" · ");
}

function openFolderDialog(folder) {
  state.folderDialogId = folder.id;
  const dialog = $("#folderDialog");
  const archived = Boolean(folder.archived);
  $("#folderDialogTitle").textContent = folder.name;
  $("#folderDialogMeta").textContent = archived ? "已封存資料夾" : "使用中的資料夾";
  $("#folderNameInput").value = folder.name;
  $("#folderDialogScope").textContent = folderScopeText(folder);
  $("#folderDialogError").hidden = true;
  $("#folderRestoreButton").hidden = !archived;
  $("#folderArchiveButton").hidden = archived;
  $("#folderDeleteButton").hidden = !archived;
  $("#folderSaveButton").hidden = archived;
  $("#folderNameInput").disabled = archived;
  dialog.showModal();
  if (!archived) $("#folderNameInput").select();
}

function folderDialogError(message) {
  const box = $("#folderDialogError");
  box.textContent = message;
  box.hidden = !message;
}

function currentFolderDialogFolder() {
  return [...state.activeFolders, ...state.archivedFolders]
    .find((folder) => folder.id === state.folderDialogId) || null;
}

async function updateFolder(folderId, values, message, apply) {
  try {
    await request(`/api/folders/${folderId}`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(values),
    });
    if (apply) apply();
    $("#folderDialog").close();
    await refreshVideos();
    notify(message);
    return true;
  } catch (error) {
    folderDialogError(error.message);
    return false;
  }
}

async function deleteFolder(folder) {
  const scope = folderScopeText(folder);
  if (!window.confirm(`永久刪除「${folder.name}」？\n\n刪除範圍：${scope}，以及這些影片的字幕版本、閱讀素材與工作紀錄。磁碟或 S3 中的媒體檔案會一併清除，無法復原。`)) return;
  try {
    const result = await request(`/api/folders/${folder.id}`, { method: "DELETE" });
    $("#folderDialog").close();
    if (state.currentFolderId === folder.id) state.currentFolderId = null;
    await refreshVideos();
    notify(`已刪除「${result.name}」與 ${result.video_count} 部影片`);
  } catch (error) {
    folderDialogError(error.message);
  }
}

function visibleLibraryVideos() {
  // Searching and tag filtering happen on the server, which matches a video's own
  // title and file name; a parent folder name never makes a video match.
  if (libraryFilterActive()) return state.videos;
  const videos = state.videos.filter((video) => !state.currentFolderId || video.folder_id === state.currentFolderId);
  if (!state.currentFolderId) return videos;
  const positions = new Map(state.folderOrder.map((id, index) => [id, index]));
  return videos.sort((a, b) => (positions.get(a.id) ?? Infinity) - (positions.get(b.id) ?? Infinity));
}

function canReorderLibrary() {
  return Boolean(state.currentFolderId) && state.folderOrderFolderId === state.currentFolderId
    && Number.isInteger(state.folderOrderRevision) && state.folderOrder.length <= 1000
    && !state.archived && !libraryFilterActive() && !state.libraryMutating;
}

function renderLibraryActions() {
  const select = $("#bulkMoveFolderSelect");
  if (!select) return;
  const previous = select.value;
  select.replaceChildren();
  state.activeFolders.filter((folder) => !folder.archived).forEach((folder) => {
    const option = document.createElement("option");
    option.value = folder.id;
    option.textContent = folder.name;
    select.append(option);
  });
  if (state.activeFolders.some((folder) => folder.id === previous)) select.value = previous;
  $("#librarySelectionCount").textContent = `已選 ${state.selectedVideoIds.size} 部`;
  $("#libraryBulkActions").dataset.count = String(state.selectedVideoIds.size);
  $("#libraryBulkActions").hidden = state.archived;
  select.disabled = state.libraryMutating;
  $("#bulkMoveButton").disabled = state.libraryMutating || !state.selectedVideoIds.size || !state.activeFolders.length;
  $("#clearVideoSelection").disabled = state.libraryMutating || !state.selectedVideoIds.size;
  $("#shareFolderButton").hidden = state.archived || !state.currentFolderId;
  $("#shareFolderButton").disabled = state.libraryMutating;
  $("#folderOrderHelp").hidden = !state.currentFolderId || state.archived;
  $("#folderOrderHelp").textContent = libraryFilterActive() ? "清除搜尋與標籤篩選後可調整順序。" : state.folderOrder.length > 1000 ? "資料夾超過 1,000 部影片，無法一次調整完整排序。" : "拖曳或用 ↑ ↓ 調整順序（自動儲存）";
  renderMoveUndos();
}

function renderMoveUndos() {
  const list = $("#moveUndoList");
  list.replaceChildren();
  const undos = state.moveUndos.filter((undo) => Date.parse(undo.expires_at) > Date.now());
  $("#moveUndoSection").hidden = !undos.length;
  undos.forEach((undo) => {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "text-button";
    button.textContent = `復原 ${undo.video_count} 部移動（${new Date(undo.created_at).toLocaleString()}）`;
    button.title = `到期：${new Date(undo.expires_at).toLocaleString()}；不恢復分享授權`;
    button.disabled = state.libraryMutating;
    button.addEventListener("click", () => undoLibraryMove(undo.id));
    list.append(button);
  });
}

async function undoLibraryMove(undoId) {
  if (state.libraryMutating) return;
  state.libraryMutating = true;
  renderVideoNav();
  try {
    await request(`/api/videos/move-undos/${encodeURIComponent(undoId)}/undo`, { method: "POST" });
    state.selectedVideoIds.clear();
    await refreshVideos(undefined, { saveProgress: false });
    notify("已還原原資料夾與排序；分享授權不會自動恢復");
  } catch (error) {
    if (error.status === 409) await refreshVideos(undefined, { saveProgress: false }).catch(() => {});
    notify(error.message);
  } finally { state.libraryMutating = false; renderVideoNav(); }
}

async function reorderFolderVideo(videoId, targetId) {
  if (!canReorderLibrary() || videoId === targetId) return;
  const folderId = state.currentFolderId;
  const order = [...state.folderOrder];
  const from = order.indexOf(videoId);
  const to = order.indexOf(targetId);
  if (from < 0 || to < 0) return;
  order.splice(from, 1);
  order.splice(to, 0, videoId);
  state.libraryMutating = true;
  renderVideoNav();
  try {
    await request(`/api/folders/${encodeURIComponent(folderId)}/order`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ video_ids: order, expected_revision: state.folderOrderRevision }),
    });
    await refreshVideos(state.video?.id, { saveProgress: false });
    notify("影片順序已儲存");
  } catch (error) {
    if (error.status === 409) {
      state.folderOrderRevision = null;
      await refreshVideos(state.video?.id, { saveProgress: false }).catch(() => {});
    }
    notify(error.message);
  }
  finally {
    state.libraryMutating = false;
    renderVideoNav();
    document.querySelector(`[data-library-video="${videoId}"]`)?.focus();
  }
}

async function moveSelectedVideos() {
  const folderId = $("#bulkMoveFolderSelect").value;
  if (state.libraryMutating || !state.selectedVideoIds.size || !state.activeFolders.some((folder) => folder.id === folderId && !folder.archived)) return;
  state.libraryMutating = true;
  renderVideoNav();
  try {
    await request("/api/videos/move", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ video_ids: [...state.selectedVideoIds], folder_id: folderId }),
    });
    state.selectedVideoIds.clear();
    await refreshVideos(undefined, { saveProgress: false });
    notify("已移動所選影片，24 小時內可復原；不自動恢復分享授權");
  } catch (error) { notify(error.message); }
  finally { state.libraryMutating = false; renderVideoNav(); }
}

function renderFolderNav() {
  const nav = $("#folderList");
  nav.replaceChildren();
  const query = state.search.trim().toLocaleLowerCase();
  const folders = state.folders.filter((folder) => !query || folder.name.toLocaleLowerCase().includes(query));
  folders.forEach((folder) => {
    const row = document.createElement("div");
    row.className = `folder-row${state.currentFolderId === folder.id ? " active" : ""}`;
    const select = document.createElement("button");
    select.className = "folder-select";
    select.type = "button";
    select.setAttribute("aria-current", String(state.currentFolderId === folder.id));
    const name = document.createElement("span");
    name.className = "folder-name";
    name.textContent = folder.name;
    const count = document.createElement("span");
    count.className = "folder-count";
    count.textContent = String(folder.video_count || 0);
    const summary = document.createElement("span");
    summary.className = "folder-meta";
    const parts = [`${folder.video_count || 0} 部`];
    if (folder.total_duration_ms) parts.push(formatDuration(folder.total_duration_ms));
    if (folder.media_size_bytes) parts.push(formatFileSize(folder.media_size_bytes));
    const updated = formatRelativeDate(folder.updated_at);
    if (updated) parts.push(`更新 ${updated}`);
    summary.textContent = parts.join(" · ");
    summary.title = [
      `${folder.video_count || 0} 部影片`,
      folder.playable_count ? `可播放 ${folder.playable_count} 部` : "",
      folder.total_duration_ms ? `總時長 ${formatDuration(folder.total_duration_ms)}` : "",
      folder.media_size_bytes ? `媒體大小 ${formatFileSize(folder.media_size_bytes)}` : "",
      folder.updated_at ? `更新時間 ${new Date(folder.updated_at).toLocaleString()}` : "",
    ].filter(Boolean).join(" · ");
    select.append(name, count, summary);
    select.addEventListener("click", () => {
      state.currentFolderId = folder.id;
      state.selectedVideoIds.clear();
      state.folderOrder = [];
      saveLibrarySelection();
      refreshVideos(null).catch((error) => notify(error.message));
    });
    const actions = document.createElement("button");
    actions.type = "button";
    actions.className = "folder-actions";
    actions.textContent = "⋯";
    actions.setAttribute("aria-label", `管理資料夾：${folder.name}`);
    actions.title = state.archived ? "還原資料夾" : "重新命名或封存資料夾";
    actions.addEventListener("click", (event) => {
      event.stopPropagation();
      openFolderDialog(folder);
    });
    row.append(select, actions);
    nav.append(row);
  });
  if (!folders.length) {
    const empty = document.createElement("p");
    empty.className = "library-empty-note";
    empty.textContent = query ? "沒有符合的資料夾" : "目前沒有資料夾";
    nav.append(empty);
  }
  $("#activeFolderTab").classList.toggle("active", !state.archived);
  $("#activeFolderTab").setAttribute("aria-selected", String(!state.archived));
  $("#archivedFolderTab").classList.toggle("active", state.archived);
  $("#archivedFolderTab").setAttribute("aria-selected", String(state.archived));
  $("#activeFolderCount").textContent = String(state.activeFolders.length);
  $("#archivedFolderCount").textContent = String(state.archivedFolders.length);
  $("#newFolderButton").hidden = state.archived;
}

function renderVideoNav() {
  const nav = $("#videoList");
  nav.replaceChildren();
  libraryVideoButtons.clear();
  const videos = visibleLibraryVideos();
  renderLibraryActions();
  $("#videoCount").textContent = videos.length;
  videos.forEach((video, index) => {
    const button = document.createElement("button");
    button.className = `nav-video${state.video?.id === video.id ? " active" : ""}`;
    button.type = "button";
    button.dataset.libraryVideo = video.id;
    libraryVideoButtons.set(video.id, button);
    const thumb = document.createElement("span");
    thumb.className = "nav-thumb";
    thumb.textContent = video.has_media ? "▶" : "▤";
    const title = document.createElement("span");
    title.className = "nav-video-title";
    const shownTitle = videoTitleText(video);
    title.textContent = shownTitle;
    button.title = shownTitle !== collapseSpaces(video.title)
      ? `${shownTitle}\n原文：${video.title}`
      : video.title;
    const details = document.createElement("span");
    details.className = "nav-video-details";
    const extension = video.filename?.includes(".") ? video.filename.split(".").pop().toUpperCase() : "";
    const lastPlayed = video.last_played_ms > 0 ? `上次 ${formatTime(video.last_played_ms)}` : formatFileSize(video.media_size_bytes);
    const tags = videoTags(video);
    const tagHint = tags.length ? `#${tags.slice(0, 2).join(" #")}${tags.length > 2 ? ` +${tags.length - 2}` : ""}` : "";
    details.textContent = `${video.favorite ? "★ · " : ""}${lastPlayed}${extension ? ` · ${extension}` : ""}${tagHint ? ` · ${tagHint}` : ""}`;
    details.title = [
      formatDuration(video.duration_ms),
      formatFileSize(video.media_size_bytes),
      video.last_played_ms > 0 ? `上次播放 ${formatTime(video.last_played_ms)}` : "",
      tags.length ? `標籤：${tags.join("、")}` : "",
    ].filter(Boolean).join(" · ");
    button.append(thumb, title, details);
    button.addEventListener("click", () => openVideo(video.id).catch((error) => notify(error.message)));
    const row = document.createElement("div");
    row.className = "library-video-row";
    if (!state.archived) {
      const selection = document.createElement("input");
      selection.type = "checkbox";
      selection.checked = state.selectedVideoIds.has(video.id);
      selection.disabled = state.libraryMutating;
      selection.setAttribute("aria-label", `選取影片：${shownTitle}`);
      selection.addEventListener("change", () => {
        if (selection.checked) state.selectedVideoIds.add(video.id);
        else state.selectedVideoIds.delete(video.id);
        renderLibraryActions();
      });
      row.append(selection);
    }
    row.append(button);
    if (state.currentFolderId && !state.archived && !libraryFilterActive()) {
      const controls = document.createElement("div");
      controls.className = "library-order-controls";
      [-1, 1].forEach((direction) => {
        const move = document.createElement("button");
        move.type = "button";
        move.textContent = direction < 0 ? "↑" : "↓";
        move.setAttribute("aria-label", `${direction < 0 ? "上移" : "下移"}影片：${shownTitle}`);
        move.disabled = state.libraryMutating || !videos[index + direction];
        if (direction < 0) move.dataset.reorderVideo = video.id;
        move.addEventListener("click", () => reorderFolderVideo(video.id, videos[index + direction]?.id));
        controls.append(move);
      });
      row.append(controls);
      row.draggable = !state.libraryMutating;
      row.addEventListener("dragstart", (event) => {
        if (!canReorderLibrary()) { event.preventDefault(); return; }
        state.draggedVideoId = video.id;
        event.dataTransfer.setData("text/plain", video.id);
        event.dataTransfer.effectAllowed = "move";
      });
      row.addEventListener("dragover", (event) => { if (canReorderLibrary() && state.draggedVideoId) event.preventDefault(); });
      row.addEventListener("drop", (event) => {
        event.preventDefault();
        const source = state.draggedVideoId;
        state.draggedVideoId = null;
        if (source) reorderFolderVideo(source, video.id);
      });
      row.addEventListener("dragend", () => { state.draggedVideoId = null; });
    }
    nav.append(row);
  });
  if (!videos.length) {
    const empty = document.createElement("p");
    empty.className = "library-empty-note";
    empty.textContent = libraryFilterActive() ? "沒有符合的影片" : "資料夾內沒有影片";
    nav.append(empty);
  }
}

function videoLocationHash(videoId) {
  return `#video=${videoId}`;
}

/** The address bar follows the click, not the network. */
function showVideoInAddressBar(videoId) {
  const hash = videoId ? videoLocationHash(videoId) : "";
  if (window.location.hash === hash) return;
  window.history.replaceState(null, "", hash || window.location.pathname + window.location.search);
}

/** Move the highlight without waiting for the sidebar to be re-rendered. */
function highlightLibraryVideo(videoId) {
  libraryVideoButtons.forEach((button, id) => button.classList.toggle("active", id === videoId));
}

/** Load the folder order in the background; it only re-sorts the sidebar. */
function refreshFolderOrderInBackground(folderId, token) {
  if (!folderId) return;
  void (async () => {
    try {
      const ordered = await request(`/api/folders/${encodeURIComponent(folderId)}/order`);
      if (token !== state.videoOpenToken || state.currentFolderId !== folderId) return;
      state.folderOrder = ordered.videos.map((video) => video.id);
      state.folderOrderRevision = ordered.revision;
      state.folderOrderFolderId = folderId;
      renderVideoNav();
    } catch (_) { /* the videos already rendered, in whatever order they arrived */ }
  })();
}

function loadVideoJobInBackground(videoId, token) {
  void (async () => {
    try {
      const jobPayload = await request(`/api/videos/${videoId}/job`);
      if (token !== state.videoOpenToken) return;
      state.currentJob = jobPayload.job;
      renderProcessingStatus(state.currentJob);
    } catch (_) { /* Video viewing remains available if job status cannot be loaded. */ }
  })();
}

async function openVideo(videoId) {
  // One token per deliberate switch: a slow, older response must never drag the
  // page back to a video the viewer already left.
  const token = ++state.videoOpenToken;
  const previousVideoId = state.video?.id || "";
  if (previousVideoId && previousVideoId !== videoId) persistPlaybackProgress();
  // Stopping generation clears the panel first; the cancel call must not delay
  // the switch itself.
  if (state.activeGenerationId && previousVideoId !== videoId) void stopGeneration();
  seekAcceleration.key = "";
  seekAcceleration.count = 0;
  // The address bar and the selected row react at once, so a click always has
  // immediate feedback even when the network is slow.
  showVideoInAddressBar(videoId);
  highlightLibraryVideo(videoId);
  let payload;
  try {
    payload = await request(`/api/videos/${videoId}`);
  } catch (error) {
    if (token === state.videoOpenToken) {
      showVideoInAddressBar(previousVideoId);
      highlightLibraryVideo(previousVideoId);
    }
    throw error;
  }
  if (token !== state.videoOpenToken) return;  // a newer click already won
  // A layout belongs to one video: a late load for the old one must not draw
  // its lines over the new subtitles, so the state starts empty here.
  state.subtitleLayoutRequestToken += 1;
  clearSubtitleLayoutState();
  state.video = payload.video;
  document.body.classList.remove("library-open");
  $("#mobileLibraryButton").setAttribute("aria-expanded", "false");
  $("#studyView").classList.add("assistant-collapsed");
  $("#askAiToggleButton").setAttribute("aria-expanded", "false");
  $("#askAiToggleButton").title = "開啟 Ask AI";
  $("#videoActionsMenu").hidden = true;
  $("#moreActionsButton").setAttribute("aria-expanded", "false");
  $("#exportMenu").hidden = true;
  $("#exportMenuButton").setAttribute("aria-expanded", "false");
  state.chatHistory = [];
  state.chatToken += 1;  // a late answer must never land in another video's panel
  state.currentJob = null;
  renderProcessingStatus(null);
  const folderId = state.video.folder_id;
  state.currentFolderId = folderId || state.currentFolderId;
  saveLibrarySelection();
  if (folderId && state.folderOrderFolderId !== folderId) {
    refreshFolderOrderInBackground(folderId, token);
  }
  state.editingSegmentId = null;
  state.editingTranslationCueId = null;
  state.splittingTranslationCueId = null;
  state.askSnapshot = null;  // a snapshot belongs to the video it was taken on
  state.askFixedTimeMs = null;  // and so does the moment it fixed
  state.askFixedTimeVideoId = "";
  $("#emptyState").hidden = true;
  $("#studyView").hidden = false;
  renderVideoTitle();
  $("#sourceLink").hidden = !state.video.source_url;
  $("#sourceLink").href = state.video.source_url || "#";
  renderVideoMeta();
  renderVideoTags();
  renderLanguageSelection();
  showVideoInAddressBar(state.video.id);
  $("#favoriteButton").textContent = state.video.favorite ? "★" : "☆";
  $("#favoriteButton").setAttribute("aria-pressed", String(state.video.favorite));
  $("#favoriteButton").title = state.video.favorite ? "移除我的最愛" : "加入我的最愛";
  $("#downloadVideoLink").href = `/api/videos/${state.video.id}/download`;
  $("#downloadVideoLink").hidden = !state.video.has_media;
  $("#downloadBundleLink").href = `/api/videos/${state.video.id}/bundle?kind=all`;
  $("#downloadTextBundleLink").href = `/api/videos/${state.video.id}/bundle?kind=text`;
  $("#downloadCaptionsBundleLink").href = `/api/videos/${state.video.id}/bundle?kind=captions`;
  $("#openSourceLink").hidden = !state.video.source_url;
  $("#openSourceLink").href = state.video.source_url || "#";
  $("#refetchVideoButton").disabled = !state.video.source_url;
  $("#refetchVideoButton").title = state.video.source_url ? "重新下載原始網址影片" : "只有網址匯入的影片可以重新取得";
  $("#embedCaptionsButton").disabled = !state.video.has_media || !state.video.segments.length;
  $("#moveVideoFolderSelect").value = state.video.folder_id || "";
  renderSession();
  renderFolderNav();
  renderVideoNav();
  renderTranscript();
  renderGlossary();
  applySettings();
  $("#transcriptSearch").value = "";
  $("#askFrameAttachment").hidden = true;
  state.promptIndex = -1;
  state.promptDraft = "";
  const searchStatus = state.config.search || {};
  const googleSearchAvailable = Boolean(state.config.google_search_available);
  $("#googleSearchInput").disabled = !googleSearchAvailable;
  $("#googleSearchInput").title = googleSearchAvailable
    ? `使用${searchStatus.label || "網路"}搜尋`
    : "目前未啟用網路搜尋";
  const googleSearchStatus = $("#googleSearchStatus");
  googleSearchStatus.hidden = googleSearchAvailable;
  googleSearchStatus.textContent = googleSearchAvailable
    ? ""
    : (searchStatus.notice || "網路搜尋未啟用。管理員需設定搜尋服務金鑰，然後重啟服務。");
  googleSearchStatus.title = googleSearchStatus.textContent;  // the row is one line; the full notice stays one hover away
  const vision = Boolean(state.config.vision_available);
  $("#includeFrameInput").disabled = !vision || !state.video.has_media;
  $("#includeFrameInput").title = vision ? "" : "目前設定的模型不支援畫面";
  if (!vision) $("#includeFrameInput").checked = false;
  $("#refreshFrameButton").disabled = !vision || !state.video.has_media;
  $("#refreshFrameButton").title = vision ? "" : "目前設定的模型不支援畫面";
  updateAskTimeBadge();
  const player = $("#videoPlayer");
  if (state.video.has_media) {
    const mediaKey = state.video.media_key;
    const source = `/media/${state.video.id}?v=${encodeURIComponent(mediaKey)}`;
    if (player.dataset.mediaKey !== mediaKey) {
      player.src = source;
      player.dataset.mediaKey = mediaKey;
      player.dataset.resumeApplied = "";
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
  // Everything below is optional detail: it loads beside the player instead of
  // holding the switch up.
  void loadSubtitleLayouts(videoId, state.subtitleLayoutRequestToken);
  void loadChatHistory(videoId);
  loadVideoJobInBackground(videoId, token);
  void autoSplitExistingSubtitles(videoId);
}

function subtitleLayoutFormPayload() {
  const value = (id, fallback) => {
    const input = $(id);
    return input?.value === "" ? fallback : input?.value;
  };
  const maxWidth = Number(value("#subtitleLayoutMaxWidth", 640));
  const maxLines = Number(value("#subtitleLayoutMaxLines", 2));
  const maxTotalLines = Number(value("#subtitleLayoutMaxTotalLines", 4));
  return {
    policy: {
      max_width: Number.isFinite(maxWidth) ? maxWidth : 640,
      max_lines: Number.isFinite(maxLines) ? maxLines : 2,
      max_total_lines: Number.isFinite(maxTotalLines) ? maxTotalLines : 4,
      keep_manual_breaks: Boolean($("#subtitleLayoutKeepManual")?.checked),
      protect_format_tags: Boolean($("#subtitleLayoutProtectTags")?.checked),
    },
    language_mode: $("#subtitleLayoutMode")?.value || "bilingual",
    ...subtitleLayoutBaseBody(),
  };
}

async function previewSubtitleLayout() {
  if (!state.video) return;
  const status = $("#subtitleLayoutStatus");
  try {
    if (status) status.textContent = "正在計算符合閱讀習慣的換行…";
    const payload = await request(`/api/videos/${state.video.id}/subtitle-layouts/preview`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(subtitleLayoutFormPayload()),
    });
    const normalised = normaliseSubtitleLayoutPayload(payload);
    state.subtitleLayoutPreview = payload;
    state.subtitleLayoutDraft = subtitleLayoutFormPayload();
    state.subtitleLayoutContentHash = normalised.contentHash || state.subtitleLayoutContentHash;
    state.subtitleLayoutBaseRevision = normalised.currentRevision ?? state.subtitleLayoutBaseRevision;
    renderSubtitleLayoutPreview(payload);
    if (status) status.textContent = "預覽完成；確認後按「套用排版」。";
  } catch (error) {
    if (status) status.textContent = error.message;
    notify(error.message);
  }
}

async function applySubtitleLayout(event) {
  event?.preventDefault();
  if (!state.video) return;
  if (!state.subtitleLayoutPreview) return notify("請先預覽字幕排版。");
  const status = $("#subtitleLayoutStatus");
  try {
    if (status) status.textContent = "正在套用排版…";
    const preview = state.subtitleLayoutPreview;
    const previewMeta = normaliseSubtitleLayoutPayload(preview);
    const body = { ...subtitleLayoutFormPayload(), layout: preview };
    if (previewMeta.currentRevision != null) body.base_subtitle_revision = previewMeta.currentRevision;
    if (previewMeta.contentHash) body.content_hash = previewMeta.contentHash;
    const payload = await request(`/api/videos/${state.video.id}/subtitle-layouts/apply`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    await refreshSubtitleLayoutsAfterMutation(state.video.id);
    renderSubtitleLayoutPreview(payload);
    if (status) status.textContent = "已套用；字幕文字與時間軸未變更。";
    notify("智慧換行已套用");
  } catch (error) {
    if (status) status.textContent = error.message;
    notify(error.message);
  }
}

function previousSubtitleLayout() {
  const activeRevision = Number(state.activeSubtitleLayout?.layout_revision);
  return state.subtitleLayoutHistory
    .filter((item) => item && subtitleLayoutIsCurrent(item)
      && Number.isFinite(Number(item.layout_revision))
      && (!Number.isFinite(activeRevision) || Number(item.layout_revision) < activeRevision))
    .sort((left, right) => Number(right.layout_revision) - Number(left.layout_revision))[0] || null;
}

async function restoreSubtitleLayout(layout = previousSubtitleLayout()) {
  if (!state.video || !layout) return notify("目前沒有可回復的字幕排版");
  const status = $("#subtitleLayoutStatus");
  try {
    if (status) status.textContent = "正在回復字幕排版…";
    const body = {
      ...subtitleLayoutBaseBody(),
      layout_id: layout.id,
      layout_revision: layout.layout_revision,
    };
    const payload = await request(`/api/videos/${state.video.id}/subtitle-layouts/restore`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    await refreshSubtitleLayoutsAfterMutation(state.video.id);
    renderSubtitleLayoutPreview(payload);
    if (status) status.textContent = "已建立回復排版的新版本。";
    notify("已回復上一個字幕排版版本");
  } catch (error) {
    if (status) status.textContent = error.message;
    notify(error.message);
  }
}

function openSubtitleLayoutDialog() {
  if (!state.video) return notify("請先選擇影片");
  state.subtitleLayoutDialogVideoId = state.video.id;
  clearSubtitleLayoutPreview();
  $("#subtitleLayoutStatus").textContent = "先按預覽，系統不會修改字幕原文或時間。";
  openDialogById("#subtitleLayoutDialog", $("#subtitleLayoutButton"));
}
async function reloadSubtitles() {
  if (!state.video) return;
  const videoId = state.video.id;
  try {
    const payload = await request(`/api/videos/${videoId}`);
    if (state.video?.id !== videoId) return;
    state.video = { ...state.video, ...payload.video };
    renderTranscript();
    renderVideoMeta();
    renderGlossary();
    applySettings();
    renderLanguageSelection();
    $("#favoriteButton").textContent = state.video.favorite ? "★" : "☆";
    $("#favoriteButton").setAttribute("aria-pressed", String(state.video.favorite));
    notify(`已重新載入字幕（修訂 r${state.video.current_subtitle_revision ?? 0}），播放與對話不會被重設`);
  } catch (error) {
    notify(error.message);
  }
}

async function createVideo(title, folderId = state.currentFolderId) {
  const result = await request("/api/videos", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ title, folder_id: folderId }),
  });
  return result.video;
}

async function uploadVideo(file) {
  if (!file) return;
  const maxBytes = Number(state.config.max_upload_bytes || 2 * 1024 ** 3);
  if (file.size > maxBytes) {
    $("#uploadStatus").hidden = false;
    $("#uploadStatus").textContent = `檔案超過上傳上限（${Math.floor(maxBytes / 1024 ** 3)} GB），請選擇較小的影片。`;
    $("#uploadVideoButton").disabled = true;
    return;
  }
  const button = $("#uploadVideoButton");
  const autoProcess = Boolean(state.config.ai_available && state.config.transcription_available);
  // Validate before the target video is created so a bad selection leaves no trace.
  const selection = autoProcess ? checkedLanguageSelection("import") : null;
  if (autoProcess && !selection) return;
  button.disabled = true;
  $("#cancelUrlImportButton").disabled = true;
  $("#closeAddVideoButton").disabled = true;
  $("#uploadStatus").hidden = false;
  $("#uploadStatus").textContent = "準備影片…";
  try {
    if (!state.uploadTargetId) {
      const title = file.name.replace(/\.[^.]+$/, "").trim() || file.name;
      const video = await createVideo(title, activeFolderId($("#uploadFolderSelect").value));
      state.uploadTargetId = video.id;
      await refreshVideos(video.id, { saveProgress: false });
    } else if (state.video?.id !== state.uploadTargetId) {
      await refreshVideos(state.uploadTargetId, { saveProgress: false });
    }
    const query = new URLSearchParams({ filename: file.name });
    if (autoProcess) {
      query.set("auto_process", "1");
      query.set("language_selection", JSON.stringify(selection));
    }
    const result = await uploadRequest(
      `/api/videos/${state.uploadTargetId}/media?${query.toString()}`,
      file,
      (progress) => {
        button.textContent = `正在上傳 ${progress}%…`;
        $("#uploadStatus").textContent = `影片上傳中：${progress}%`;
      },
    );
    $("#videoUrlDialog").close();
    state.uploadTargetId = null;
    notify(result.job ? "影片已上傳，背景轉錄／翻譯／摘要已開始" : "影片已上傳；目前只儲存影片，AI 處理尚未啟用");
    await refreshVideos(state.video.id, { saveProgress: false });
  } catch (error) {
    $("#uploadStatus").textContent = error.message;
    $("#uploadStatus").hidden = false;
  } finally {
    button.disabled = false;
    button.textContent = "上傳並開始處理";
    $("#cancelUrlImportButton").disabled = false;
    $("#closeAddVideoButton").disabled = false;
    renderProcessingStatus(state.currentJob);
  }
}

function switchAddVideoTab(tab) {
  const onUrl = tab === "url";
  $("#urlImportTab").setAttribute("aria-selected", String(onUrl));
  $("#fileUploadTab").setAttribute("aria-selected", String(!onUrl));
  $("#urlImportPanel").hidden = !onUrl;
  $("#fileUploadPanel").hidden = onUrl;
  if (onUrl) $("#videoUrlInput").focus();
  else $("#chooseUploadFileButton").focus();
}

function showUrlImportDialog(initialTab = "url", targetVideoId = null) {
  const dialog = $("#videoUrlDialog");
  state.uploadTargetId = targetVideoId;
  $("#videoUrlForm").reset();
  $("#fileUploadForm").reset();
  const destinationFolderId = activeFolderId(state.currentFolderId) || "";
  $("#urlImportFolderSelect").value = destinationFolderId;
  $("#uploadFolderSelect").value = destinationFolderId;
  $("#selectedFileName").textContent = "MP4、MOV、WebM 等格式";
  $("#uploadStatus").hidden = true;
  $("#uploadStatus").textContent = "";
  $("#uploadVideoButton").disabled = true;
  $("#videoUrlInput").value = "";
  $("#urlImportStatus").hidden = true;
  $("#urlImportStatus").textContent = "";
  $("#submitUrlImportButton").disabled = false;
  $("#submitUrlImportButton").textContent = "開始處理";
  $("#cancelUrlImportButton").disabled = false;
  $("#closeAddVideoButton").disabled = false;
  // A new import starts from automatic detection, not from the last video.
  state.importLanguage = { mode: "auto", ids: [] };
  renderLanguagePicker("import", state.importLanguage);
  dialog.showModal();
  switchAddVideoTab(initialTab);
}

async function importVideoFromUrl(url) {
  const submit = $("#submitUrlImportButton");
  const cancel = $("#cancelUrlImportButton");
  const status = $("#urlImportStatus");
  const selection = checkedLanguageSelection("import");
  if (!selection) return;
  submit.disabled = true;
  cancel.disabled = true;
  submit.textContent = "正在加入…";
  status.textContent = "已送出網址；下載與後續處理會在背景執行，播放清單會拆成個別影片。";
  status.hidden = false;
  try {
    const result = await request("/api/videos/import-url", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        url, folder_id: activeFolderId($("#urlImportFolderSelect").value),
        language_selection: selection,
      }),
    });
    $("#videoUrlDialog").close();
    const importedVideos = Array.isArray(result.videos) ? result.videos : [result.video].filter(Boolean);
    if (importedVideos.length) await refreshVideos(importedVideos[0].id);
    if (Array.isArray(result.videos)) {
      const count = Number(result.imported_count) || importedVideos.length;
      const skipped = Number(result.skipped_count) || 0;
      const message = [`播放清單已加入 ${count} 部影片，背景下載與處理已開始`];
      if (skipped) message.push(`略過 ${skipped} 個無法匯入或超出上限的項目`);
      notify(message.join("；"));
    } else {
      notify("影片已加入清單，背景下載與處理已開始");
    }
  } catch (error) {
    status.textContent = error.message;
    submit.disabled = false;
    cancel.disabled = false;
    submit.textContent = "重試匯入";
  }
}

async function importTranscript(file) {
  if (!state.video || !file) return;
  const videoId = state.video.id;
  try {
    const text = await file.text();
    const result = await request(`/api/videos/${videoId}/transcript`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text, format: file.name }),
    });
    notify(`已匯入 ${result.count} 個字幕片段`);
    clearAutoSplitHandled(videoId);
    await refreshVideos(videoId);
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

function subtitleCueMutation(path, body, message) {
  const videoId = state.video?.id;
  if (!videoId) return Promise.resolve();
  return request(path.replace(":videoId", encodeURIComponent(videoId)), {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  }).then((result) => {
    if (state.video?.id !== videoId) return;
    setTranslationCues(result.translation_cues || [], result.revision);
    notify(message);
  }).catch((error) => notify(error.message));
}

function translationSplitIndex(text) {
  const value = String(text || "");
  const middle = Math.floor(value.length / 2);
  const punctuation = /[，。！？；：、,.!?;:\s]/g;
  let nearest = -1;
  let distance = Infinity;
  for (const match of value.matchAll(punctuation)) {
    const index = match.index + 1;
    if (index <= 0 || index >= value.length) continue;
    const nextDistance = Math.abs(index - middle);
    if (nextDistance < distance) { nearest = index; distance = nextDistance; }
  }
  return nearest > 0 ? nearest : Math.max(1, Math.min(value.length - 1, middle));
}

function renderTranslationCues(query = "") {
  const section = $("#translationCuesSection");
  const list = $("#translationCueList");
  const cues = activeTranslationCues();
  const segments = activeSegments();
  const sourceById = new Map(segments.map((segment) => [String(segment.id), segment]));
  const needle = query.toLocaleLowerCase();
  const matches = cues.filter((cue) => {
    if (!needle) return true;
    const sourceText = (cue.source_segment_ids || []).map((id) => sourceById.get(String(id))?.source_text || "").join(" ");
    return `${cue.text} ${sourceText}`.toLocaleLowerCase().includes(needle);
  });
  section.hidden = cues.length === 0;
  $("#translationCueCount").textContent = cues.length;
  list.replaceChildren();
  matches.forEach((cue, cueIndex) => {
    const row = document.createElement("article");
    row.className = "translation-cue-row";
    const seek = document.createElement("button");
    seek.type = "button";
    seek.className = "translation-cue-time";
    seek.textContent = `${formatTime(cue.start_ms)}–${formatTime(cue.end_ms)}`;
    seek.title = "跳到譯文字幕起始時間";
    seek.addEventListener("click", () => seekTo(cue.start_ms));
    const copy = document.createElement("div");
    copy.className = "translation-cue-copy";
    appendHighlighted(copy, cue.text, query);

    const sources = document.createElement("div");
    sources.className = "translation-cue-sources";
    (cue.source_segment_ids || []).forEach((sourceId) => {
      const source = sourceById.get(String(sourceId));
      const link = document.createElement("button");
      link.type = "button";
      link.className = "translation-cue-source";
      const excerpt = source?.source_text || `原文片段 ${sourceId}`;
      const range = (cue.source_word_ranges || []).find((item) => String(item.segment_id) === String(sourceId));
      link.textContent = `${formatTime(source?.start_ms ?? cue.start_ms)} · ${excerpt.slice(0, 26)}${excerpt.length > 26 ? "…" : ""}${range ? `（詞 ${range.word_start + 1}–${range.word_end + 1}）` : ""}`;
      link.title = source?.source_text || "來源字幕已不存在";
      link.disabled = !source;
      if (source) link.addEventListener("click", () => seekTo(source.start_ms));
      sources.append(link);
    });
    if (!sources.childElementCount) {
      const unmapped = document.createElement("span");
      unmapped.textContent = "無來源映射";
      sources.append(unmapped);
    }
    copy.append(sources);

    const actions = document.createElement("div");
    actions.className = "translation-cue-actions";
    const addAction = (label, handler, disabled = false) => {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "text-button";
      button.textContent = label;
      button.disabled = disabled;
      button.addEventListener("click", handler);
      actions.append(button);
      return button;
    };
    const editing = state.editingTranslationCueId === cue.id;
    addAction(editing ? "取消編輯" : "編輯譯文／時間", () => {
      state.editingTranslationCueId = editing ? null : cue.id;
      state.splittingTranslationCueId = null;
      renderTranscript();
    });
    const previous = cueIndex > 0 ? matches[cueIndex - 1] : null;
    const following = cueIndex + 1 < matches.length ? matches[cueIndex + 1] : null;
    addAction("合併上一段", () => subtitleCueMutation(
      "/api/videos/:videoId/translation-cues/merge", { cue_ids: [previous.id, cue.id] }, "已合併譯文字幕",
    ), !previous || Boolean(query));
    addAction("合併下一段", () => subtitleCueMutation(
      "/api/videos/:videoId/translation-cues/merge", { cue_ids: [cue.id, following.id] }, "已合併譯文字幕",
    ), !following || Boolean(query));
    const canSplit = (cue.source_segment_ids || []).length === 1
      && String(cue.text || "").length >= 2 && cue.end_ms - cue.start_ms >= 2;
    const splitting = state.splittingTranslationCueId === cue.id;
    addAction(splitting ? "取消拆分" : "拆分譯文", () => {
      state.splittingTranslationCueId = splitting ? null : cue.id;
      state.editingTranslationCueId = null;
      renderTranscript();
    }, !canSplit || Boolean(query));
    copy.append(actions);

    if (editing) {
      const form = document.createElement("form");
      form.className = "translation-cue-editor";
      const timeInput = (labelText, value) => {
        const label = document.createElement("label");
        label.textContent = labelText;
        const input = document.createElement("input");
        input.type = "number";
        input.min = "0";
        input.step = "0.001";
        input.value = (Number(value) / 1000).toFixed(3);
        label.append(input);
        return { label, input };
      };
      const start = timeInput("開始時間（秒）", cue.start_ms);
      const end = timeInput("結束時間（秒）", cue.end_ms);
      const textLabel = document.createElement("label");
      textLabel.textContent = "譯文內容";
      const text = document.createElement("textarea");
      text.required = true;
      text.value = cue.text;
      textLabel.append(text);
      const formActions = document.createElement("div");
      formActions.className = "translation-cue-editor-actions";
      const save = document.createElement("button");
      save.type = "submit";
      save.className = "small-primary";
      save.textContent = "儲存譯文";
      formActions.append(save);
      form.append(start.label, end.label, textLabel, formActions);
      form.addEventListener("submit", async (event) => {
        event.preventDefault();
        const startMs = Math.round(Number(start.input.value) * 1000);
        const endMs = Math.round(Number(end.input.value) * 1000);
        if (!Number.isFinite(startMs) || !Number.isFinite(endMs) || endMs <= startMs) {
          notify("請輸入有效的譯文起訖時間（秒）。");
          return;
        }
        save.disabled = true;
        const videoId = state.video?.id;
        try {
          const result = await request(`/api/videos/${videoId}/translation-cues/${cue.id}`, {
            method: "PUT", headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ start_ms: startMs, end_ms: endMs, text: text.value }),
          });
          if (state.video?.id !== videoId) return;
          state.editingTranslationCueId = null;
          setTranslationCues(result.translation_cues || [], result.revision);
          notify("譯文字幕已儲存");
        } catch (error) { notify(error.message); save.disabled = false; }
      });
      copy.append(form);
    }

    if (splitting) {
      const form = document.createElement("form");
      form.className = "translation-cue-editor translation-cue-split-editor";
      const splitIndex = translationSplitIndex(cue.text);
      const first = document.createElement("textarea");
      first.required = true;
      first.setAttribute("aria-label", "拆分後第一段譯文");
      first.value = cue.text.slice(0, splitIndex);
      const second = document.createElement("textarea");
      second.required = true;
      second.setAttribute("aria-label", "拆分後第二段譯文");
      second.value = cue.text.slice(splitIndex);
      const boundary = document.createElement("input");
      boundary.type = "number";
      boundary.min = String((cue.start_ms + 1) / 1000);
      boundary.max = String((cue.end_ms - 1) / 1000);
      boundary.step = "0.001";
      boundary.value = ((cue.start_ms + cue.end_ms) / 2000).toFixed(3);
      boundary.setAttribute("aria-label", "兩段譯文的時間分界（秒）");
      const formActions = document.createElement("div");
      formActions.className = "translation-cue-editor-actions";
      const submit = document.createElement("button");
      submit.type = "submit";
      submit.className = "small-primary";
      submit.textContent = "確認拆分";
      formActions.append(submit);
      form.append(first, second, boundary, formActions);
      form.addEventListener("submit", (event) => {
        event.preventDefault();
        const splitAt = Math.round(Number(boundary.value) * 1000);
        if (!Number.isFinite(splitAt) || splitAt <= cue.start_ms || splitAt >= cue.end_ms) {
          notify("分割時間必須位於譯文片段的起訖時間之間。");
          return;
        }
        submit.disabled = true;
        subtitleCueMutation(`/api/videos/:videoId/translation-cues/${cue.id}/split`, {
          first_text: first.value, second_text: second.value, split_at_ms: splitAt,
        }, "已拆分譯文字幕").finally(() => { submit.disabled = false; });
        state.splittingTranslationCueId = null;
      });
      copy.append(form);
    }
    row.append(seek, copy);
    list.append(row);
  });
  return matches.length;
}

function renderTranscript() {
  const segments = activeSegments();
  const translationCues = activeTranslationCues();
  const query = $("#transcriptSearch").value.trim();
  const filtered = query
    ? segments.filter((item) => `${item.speaker || ""} ${item.source_text} ${translationCues.length ? "" : item.translated_text}`.toLocaleLowerCase().includes(query.toLocaleLowerCase()))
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
    if (segment.speaker) {
      const speaker = document.createElement("span");
      speaker.className = "speaker-badge";
      speaker.textContent = segment.speaker;
      speaker.title = `發言者 ${segment.speaker}`;
      speaker.setAttribute("aria-label", `發言者 ${segment.speaker}`);
      copy.append(speaker);
    }
    const original = document.createElement("p");
    appendHighlighted(original, segment.source_text, query);
    copy.append(original);
    const translationText = translationCues.length
      ? ""
      : segment.translated_text || (segment.source_text ? MISSING_TRANSLATION : "");
    if (translationText) {
      const translation = document.createElement("p");
      translation.className = segment.translated_text ? "translation" : "translation missing-translation";
      appendHighlighted(translation, translationText, query);
      copy.append(translation);
    }
    const edit = document.createElement("button");
    edit.type = "button";
    edit.className = "transcript-edit-button";
    edit.textContent = state.editingSegmentId === segment.id ? "取消校正" : "校正";
    edit.addEventListener("click", () => {
      state.editingSegmentId = state.editingSegmentId === segment.id ? null : segment.id;
      renderTranscript();
    });
    copy.append(edit);
    if (state.editingSegmentId === segment.id) {
      const editor = document.createElement("form");
      editor.className = "transcript-editor";
      const sourceInput = document.createElement("textarea");
      sourceInput.value = segment.source_text;
      sourceInput.setAttribute("aria-label", "原文字幕");
      const translationInput = translationCues.length ? null : document.createElement("textarea");
      if (translationInput) {
        translationInput.value = segment.translated_text;
        translationInput.setAttribute("aria-label", "繁體中文翻譯");
        translationInput.placeholder = "繁體中文翻譯（選填）";
      }
      const actions = document.createElement("div");
      actions.className = "transcript-editor-actions";
      const save = document.createElement("button");
      save.type = "submit";
      save.className = "small-primary";
      save.textContent = "儲存校正";
      actions.append(save);
      // Merging and deleting reuse the existing batch endpoint: the cue ids and
      // the source cue of a merge stay attached, and the edit creates one revision.
      const position = segments.findIndex((item) => item.id === segment.id);
      const previous = position > 0 ? segments[position - 1] : null;
      const following = position >= 0 && position + 1 < segments.length ? segments[position + 1] : null;
      const cueAction = (label, handler, enabled = true) => {
        const button = document.createElement("button");
        button.type = "button";
        button.className = "text-button";
        button.textContent = label;
        button.disabled = !enabled;
        button.addEventListener("click", handler);
        actions.append(button);
        return button;
      };
      cueAction("合併上一段", () => {
        if (!previous) return;
        applyCueOperations([{ type: "merge", ids: [previous.id, segment.id] }], "已合併上一段");
      }, Boolean(previous));
      cueAction("合併下一段", () => {
        if (!following) return;
        applyCueOperations([{ type: "merge", ids: [segment.id, following.id] }], "已合併下一段");
      }, Boolean(following));
      cueAction("刪除本段", () => {
        if (!window.confirm("刪除這一段字幕？會建立新修訂，舊版本仍保留。")) return;
        applyCueOperations([{ type: "delete", id: segment.id }], "已刪除本段");
      });
      editor.append(sourceInput);
      if (translationInput) editor.append(translationInput);
      editor.append(actions);
      editor.addEventListener("submit", async (event) => {
        event.preventDefault();
        save.disabled = true;
        const sourceWasEdited = sourceInput.value !== segment.source_text;
        const hadTranslation = Boolean(segment.translated_text)
          || translationCues.some((cue) => (cue.source_segment_ids || []).some((id) => String(id) === String(segment.id)));
        const body = { source_text: sourceInput.value };
        if (translationInput) body.translated_text = translationInput.value;
        const videoId = state.video.id;
        try {
          const result = await request(`/api/videos/${videoId}/transcript/${segment.id}`, {
            method: "PUT", headers: { "Content-Type": "application/json" },
            body: JSON.stringify(body),
          });
          if (state.video?.id !== videoId) return;
          const position = state.video.segments.findIndex((item) => item.id === segment.id);
          if (position >= 0) state.video.segments[position] = result.segment;
          if (Array.isArray(result.translation_cues)) state.video.translation_cues = result.translation_cues;
          if (typeof result.revision === "number") state.video.current_subtitle_revision = result.revision;
          state.editingSegmentId = null;
          renderTranscript();
          renderCurrentCaption();
          const translationCleared = hadTranslation && !result.segment.translated_text;
          notify(sourceWasEdited && translationCleared
            ? "字幕校正已儲存；原文已變更，舊譯文已清除，請重新翻譯"
            : "字幕校正已儲存");
        } catch (error) { notify(error.message); save.disabled = false; }
      });
      copy.append(editor);
    }
    row.append(seek, copy);
    list.append(row);
  });
  const matchingCueCount = renderTranslationCues(query);
  if (query && !filtered.length && !matchingCueCount) {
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

const CAPTION_STYLE_GROUP_LABELS = {
  text: "文字", colour: "顏色", outline: "描邊與陰影",
  placement: "位置與邊距", scale: "縮放與間距", advanced: "進階",
};
// The bounds the interface shows come from the server schema, so a value the
// page accepts is a value the server keeps (G07).
const FALLBACK_CAPTION_STYLE_SCHEMA = {
  groups: ["text", "colour", "outline", "placement", "scale", "advanced"],
  fields: [
    { group: "text", key: "font_family", type: "text", default: "Arial", max_length: 64, label: "字型" },
    { group: "text", key: "font_size", type: "int", default: 22, min: 12, max: 48, label: "字級" },
    { group: "text", key: "bold", type: "bool", default: false, label: "粗體" },
    { group: "colour", key: "font_color", type: "colour", default: "#ffffff", label: "主要顏色" },
    { group: "colour", key: "background_color", type: "colour", default: "#111827", label: "背景顏色" },
    { group: "colour", key: "background_opacity", type: "int", default: 78, min: 0, max: 100, label: "背景透明度", suffix: "%" },
    { group: "outline", key: "border_style", type: "choice", default: "box", choices: [["box", "背景方框"], ["outline", "文字描邊"]], label: "邊框樣式" },
    { group: "outline", key: "outline_width", type: "int", default: 1, min: 0, max: 6, label: "描邊寬度" },
    { group: "placement", key: "caption_alignment", type: "int", default: 2, min: 1, max: 9, label: "九宮格位置" },
    { group: "scale", key: "scale_x", type: "int", default: 100, min: 10, max: 200, label: "水平縮放", suffix: "%" },
    { group: "scale", key: "rotation", type: "int", default: 0, min: -180, max: 180, label: "旋轉" },
    { group: "advanced", key: "inline_font_scale", type: "bool", default: false, label: "允許文字內的 {\\fs} 覆寫字級" },
  ],
};

function captionStyleSchema() {
  const schema = state.config.caption_style;
  return schema?.fields?.length ? schema : FALLBACK_CAPTION_STYLE_SCHEMA;
}

// ASS names one font, so a Latin face would drop its CJK glyphs; the overlay
// keeps a CJK-safe fallback stack after the chosen family (G07).
const CAPTION_FALLBACK_FONTS = '"PingFang TC", "Noto Sans TC", "Microsoft JhengHei", sans-serif';
// The translation is the line the viewer reads; the original stays as a
// smaller reference above it.
const CAPTION_SOURCE_FONT_SCALE = 0.72;

function captionFontStack(family) {
  const chosen = String(family || "").trim().replace(/["',]/g, "");
  return chosen ? `"${chosen}", ${CAPTION_FALLBACK_FONTS}` : CAPTION_FALLBACK_FONTS;
}

function captionStyleControlId(key) {
  return `captionStyle_${key}`;
}

function captionStyleInput(key) {
  return $(`#${captionStyleControlId(key)}`);
}

/** Build the whole style panel from the schema; nothing here is hand-written. */
function renderCaptionStylePanel() {
  const panel = $("#captionStylePanel");
  if (!panel) return;
  const schema = captionStyleSchema();
  const existing = panel.children.length;
  if (existing) { /* rebuilt below on every config change */ }
  panel.replaceChildren();
  schema.groups.forEach((group) => {
    const fields = schema.fields.filter((field) => field.group === group);
    if (!fields.length) return;
    const section = document.createElement("div");
    section.className = "caption-style-group";
    const heading = document.createElement("div");
    heading.className = "caption-style-group-title";
    heading.textContent = CAPTION_STYLE_GROUP_LABELS[group] || group;
    section.append(heading);
    const grid = document.createElement("div");
    grid.className = "caption-style-grid";
    fields.forEach((field) => grid.append(captionStyleControl(field)));
    section.append(grid);
    panel.append(section);
  });
}

function captionStyleControl(field) {
  const label = document.createElement("label");
  label.className = `setting-label caption-style-field ${field.type}`;
  label.setAttribute("for", captionStyleControlId(field.key));
  const caption = document.createElement("span");
  caption.textContent = field.label;
  const value = document.createElement("span");
  value.className = "caption-style-value";
  value.id = `${captionStyleControlId(field.key)}Value`;
  label.append(caption, value);
  if (field.type === "bool") {
    const input = document.createElement("input");
    input.type = "checkbox";
    input.id = captionStyleControlId(field.key);
    label.append(input);
    return label;
  }
  if (field.type === "choice") {
    const select = document.createElement("select");
    select.id = captionStyleControlId(field.key);
    (field.choices || []).forEach(([optionValue, optionLabel]) => {
      const option = document.createElement("option");
      option.value = optionValue;
      option.textContent = optionLabel;
      select.append(option);
    });
    label.append(select);
    return label;
  }
  const input = document.createElement("input");
  input.id = captionStyleControlId(field.key);
  if (field.type === "colour") {
    input.type = "color";
  } else if (field.type === "int") {
    input.type = "range";
    input.min = String(field.min ?? 0);
    input.max = String(field.max ?? 100);
    input.step = "1";
  } else {
    input.type = "text";
    if (field.max_length) input.maxLength = field.max_length;
  }
  label.append(input);
  return label;
}

/** The size, colour and outline both playback and the exported files start from.
 *
 * Keeping one source means a change of style is not silently different between
 * what the viewer sees and what the ASS/VTT export contains (G06、G07).
 */
function captionStyle(settings = state.video?.settings || {}) {
  const schema = captionStyleSchema();
  // Every value runs through the schema, so the preview cannot show a number the
  // export would refuse (G07).
  const values = {};
  schema.fields.forEach((field) => {
    const raw = settings[field.key];
    if (field.type === "int") {
      const parsed = Number(raw);
      values[field.key] = Number.isFinite(parsed)
        ? Math.max(field.min ?? 0, Math.min(field.max ?? 100, Math.round(parsed)))
        : field.default;
    } else if (field.type === "bool") {
      values[field.key] = raw === undefined ? field.default : Boolean(raw);
    } else if (field.type === "choice") {
      const choices = (field.choices || []).map(([value]) => value);
      values[field.key] = choices.includes(raw) ? raw : field.default;
    } else {
      values[field.key] = String(raw ?? field.default);
    }
  });
  const alignment = values.caption_alignment || 2;
  return {
    values,
    fontSize: values.font_size,
    fontColor: values.font_color,
    background: hexToRgba(values.background_color, (values.background_opacity ?? 78) / 100),
    position: alignment >= 7 ? "top" : alignment >= 4 ? "middle" : "bottom",
    horizontal: (alignment - 1) % 3,
    alignment,
    borderStyle: values.border_style,
    outline: values.outline_width,
    shadow: values.shadow_depth,
    format: settings.caption_format === "ass" ? "ass" : "vtt",
  };
}

/** How the browser can present the chosen format, told honestly (G06). */
function captionPresentation() {
  const style = captionStyle();
  if (style.format === "ass") {
    return {
      format: "ass",
      approximate: true,
      note: "ASS 目前由 Vidora 樣式層近似呈現；複雜特效及部分進階欄位仍以輸出的 ASS 檔為準。",
    };
  }
  return { format: "vtt", approximate: false, note: "畫面使用原生 WebVTT 字幕軌；瀏覽器會依 cue 時間呈現字幕。" };
}

function nativeVttEscape(value) {
  return String(value ?? "").replace(/\0/g, "").replace(/&/g, "&amp;")
    .replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

function speakerText(value, speaker) {
  const label = String(speaker ?? "").replace(/\s+/g, " ").trim().slice(0, 40);
  const text = String(value ?? "");
  return label && text ? `${label}: ${text}` : text;
}

function commonSpeaker(labels) {
  const found = new Set(labels.map((label) => String(label ?? "").trim()).filter(Boolean));
  return found.size === 1 ? [...found][0] : "";
}

function cueSpeaker(cue, segments) {
  const ids = Array.isArray(cue?.source_segment_ids) ? cue.source_segment_ids : [];
  return commonSpeaker(ids.map((id) => {
    const source = segments.find((item) => String(item.id) === String(id));
    return source?.speaker || "";
  }));
}

function withSpeakerPrefix(lines, speaker) {
  const text = Array.isArray(lines) ? lines.join("\n") : String(lines ?? "");
  return text ? speakerText(text, speaker).split("\n") : [];
}

function nativeVttTime(milliseconds) {
  const value = Math.max(0, Number(milliseconds) || 0) / 1000;
  const hours = Math.floor(value / 3600);
  const minutes = Math.floor((value % 3600) / 60);
  const seconds = (value % 60).toFixed(3).padStart(6, "0");
  return `${String(hours).padStart(2, "0")}:${String(minutes).padStart(2, "0")}:${seconds}`;
}

function nativeVttCueSettings(style) {
  const alignment = style.alignment;
  const left = Math.max(0, Math.min(20, style.values.margin_l / 1920 * 100));
  const right = Math.max(0, Math.min(20, style.values.margin_r / 1920 * 100));
  const vertical = Math.max(0, Math.min(20, style.values.margin_v / 1080 * 100));
  const row = alignment >= 7 ? "top" : alignment >= 4 ? "middle" : "bottom";
  const column = (alignment - 1) % 3;
  const line = row === "top" ? vertical : row === "middle" ? 50 : 100 - vertical;
  const position = column === 0 ? left : column === 1 ? 50 : 100 - right;
  const align = column === 0 ? "start" : column === 1 ? "center" : "end";
  const size = Math.max(30, 100 - left - right);
  return `line:${line.toFixed(2)}% position:${position.toFixed(2)}% align:${align} size:${size.toFixed(2)}%`;
}

function nativeVttCaptionPayload(style) {
  const segments = activeSegments();
  const translationCues = activeTranslationCues();
  const mode = playerCaptionMode();
  if (!segments.length || mode === "none") return "WEBVTT\n\n";
  const boundaries = new Set();
  if (mode !== "translated") {
    segments.forEach((item) => { boundaries.add(Number(item.start_ms)); boundaries.add(Number(item.end_ms)); });
  }
  if (mode !== "original") {
    if (translationCues.length) {
      translationCues.forEach((item) => { boundaries.add(Number(item.start_ms)); boundaries.add(Number(item.end_ms)); });
    } else {
      segments.forEach((item) => { boundaries.add(Number(item.start_ms)); boundaries.add(Number(item.end_ms)); });
    }
  }
  const times = [...boundaries].filter(Number.isFinite).sort((left, right) => left - right);
  const cues = [];
  for (let index = 0; index + 1 < times.length; index += 1) {
    const start = times[index];
    const end = times[index + 1];
    if (end <= start) continue;
    const at = start + (end - start) / 2;
    const segmentIndex = segments.findIndex((item) => at >= item.start_ms && at < item.end_ms);
    const segment = segmentIndex < 0 ? null : segments[segmentIndex];
    const translationCue = translationCues.find((item) => at >= item.start_ms && at < item.end_ms);
    const translatedText = translationCue?.text || (!translationCues.length ? segment?.translated_text : "")
      || (segment?.source_text && mode !== "original" ? MISSING_TRANSLATION : "");
    const row = segment ? _subtitleLayoutRowForSegment(segment, segmentIndex) : null;
    const sourceSpeaker = mode === "translated" ? "" : segment?.speaker || "";
    const translationSpeaker = translationCue
      ? cueSpeaker(translationCue, segments)
      : segment?.speaker || "";
    const sourceLines = mode === "translated" ? [] : withSpeakerPrefix(
      _subtitleLayoutLines(row, "source", segment?.source_text || ""), sourceSpeaker,
    );
    const translationLines = mode === "original" ? [] : withSpeakerPrefix(translationCue
      ? [translationCue.text]
      : _subtitleLayoutLines(row, "translated", translatedText), translationSpeaker);
    const parts = [];
    if (translationLines.join("")) parts.push(`<c.translation>${nativeVttEscape(translationLines.join("\n"))}</c>`);
    if (sourceLines.join("")) parts.push(`<c.source>${nativeVttEscape(sourceLines.join("\n"))}</c>`);
    if (parts.length) cues.push({ start, end, text: parts.join("\n") });
  }
  const settings = nativeVttCueSettings(style);
  return `WEBVTT\n\n${cues.map((cue, index) => (
    `${index + 1}\n${nativeVttTime(cue.start)} --> ${nativeVttTime(cue.end)} ${settings}\n${cue.text}`
  )).join("\n\n")}\n`;
}

function ensureNativeCaptionStyle(style, player) {
  const element = $("#nativeCaptionStyle");
  if (!element) return;
  const rect = player.getBoundingClientRect?.() || {};
  const scale = player.videoWidth > 0 && rect.width > 0 ? rect.width / player.videoWidth : 1;
  const size = Math.max(12, style.fontSize * 1.9 * scale);
  const sourceSize = Math.max(9, size * CAPTION_SOURCE_FONT_SCALE);
  const primary = /^#[0-9a-f]{3,6}$/i.test(style.fontColor) ? style.fontColor : "#ffffff";
  const outline = /^#[0-9a-f]{3,6}$/i.test(style.values.outline_color) ? style.values.outline_color : "#000000";
  const fill = style.borderStyle === "outline" ? "transparent" : style.background;
  const stroke = Math.min(12, style.outline);
  const shadow = Math.min(12, style.shadow * 2);
  const effects = [];
  if (stroke) {
    for (const [x, y] of [[-1, -1], [0, -1], [1, -1], [-1, 0], [1, 0], [-1, 1], [0, 1], [1, 1]]) {
      effects.push(`${x * stroke}px ${y * stroke}px 0 ${outline}`);
    }
  }
  if (shadow) effects.push(`0 ${shadow}px ${shadow}px ${outline}`);
  element.textContent = `#videoPlayer::cue{font-family:${captionFontStack(style.values.font_family)};font-size:${size.toFixed(2)}px;font-weight:${style.values.bold ? 700 : 400};font-style:${style.values.italic ? "italic" : "normal"};color:${primary};background-color:${fill};text-shadow:${effects.join(",") || "none"};text-decoration:${[style.values.underline ? "underline" : "", style.values.strikeout ? "line-through" : ""].filter(Boolean).join(" ") || "none"};letter-spacing:${style.values.spacing}px}#videoPlayer::cue(.source){color:${primary};font-size:${sourceSize.toFixed(2)}px}#videoPlayer::cue(.translation){color:${primary};font-size:${size.toFixed(2)}px}`;
}

function clearNativeCaptionTrack() {
  const element = $("#nativeCaptionTrack");
  if (element?.track) element.track.mode = "disabled";
  if (element?.removeAttribute) element.removeAttribute("src");
  if (nativeCaptionTrackUrl && typeof URL !== "undefined" && URL.revokeObjectURL) {
    URL.revokeObjectURL(nativeCaptionTrackUrl);
  }
  nativeCaptionTrackUrl = "";
  nativeCaptionTrackSignature = "";
}

function syncNativeVttTrack() {
  const element = $("#nativeCaptionTrack");
  const player = $("#videoPlayer");
  const style = captionStyle();
  if (!element?.track || !state.video || player.hidden || style.format !== "vtt") {
    if (nativeCaptionTrackUrl) clearNativeCaptionTrack();
    return false;
  }
  if (typeof Blob === "undefined" || typeof URL === "undefined" || !URL.createObjectURL) return false;
  const signature = JSON.stringify({
    video: state.video.id, revision: state.video.current_subtitle_revision || 0,
    mode: playerCaptionMode(), settings: style.values,
    layout: state.activeSubtitleLayout?.id || state.subtitleLayoutActiveRevision || null,
    segments: activeSegments().length, translations: activeTranslationCues().length,
    player_size: [player.videoWidth, player.videoHeight, player.clientWidth, player.clientHeight],
  });
  if (signature === nativeCaptionTrackSignature) {
    element.track.mode = playerCaptionMode() === "none" ? "disabled" : "showing";
    return true;
  }
  ensureNativeCaptionStyle(style, player);
  const nextUrl = URL.createObjectURL(new Blob([nativeVttCaptionPayload(style)], { type: "text/vtt;charset=utf-8" }));
  const previousUrl = nativeCaptionTrackUrl;
  element.track.mode = "disabled";
  element.src = nextUrl;
  nativeCaptionTrackUrl = nextUrl;
  nativeCaptionTrackSignature = signature;
  element.track.mode = playerCaptionMode() === "none" ? "disabled" : "showing";
  if (previousUrl) window.setTimeout(() => URL.revokeObjectURL(previousUrl), 1500);
  return true;
}

function applySettings() {
  const settings = state.video?.settings || {};
  const style = captionStyle(settings);
  const presentation = captionPresentation();
  captionStyleSchema().fields.forEach((field) => {
    const input = captionStyleInput(field.key);
    if (!input) return;
    const value = style.values[field.key];
    if (field.type === "bool") input.checked = Boolean(value);
    else input.value = String(value);
    const readout = $(`#${captionStyleControlId(field.key)}Value`);
    if (readout) readout.textContent = captionStyleReadout(field, value);
  });
  $("#captionModeSelect").value = playerCaptionSelection();
  $("#captionFormatButton").textContent = style.format.toUpperCase();
  syncCaptionModeButtons();
  const overlay = $("#captionOverlay");
  overlay.classList.remove("position-top", "position-middle", "align-left", "align-right");
  if (style.position === "top") overlay.classList.add("position-top");
  if (style.position === "middle") overlay.classList.add("position-middle");
  if (style.horizontal === 0) overlay.classList.add("align-left");
  if (style.horizontal === 2) overlay.classList.add("align-right");
  // The chosen outline/box look is a CSS class, and the numbers the user picked
  // are applied inline so playback and the file agree (G07).
  overlay.classList.toggle("caption-outline", style.borderStyle === "outline");
  // Left and right margins shift the text column; ASS units are on a 1920-wide
  // canvas, so they map to a percentage of the player width (G07).
  const player = $("#videoPlayer");
  const playerRect = player.getBoundingClientRect?.() || {};
  const horizontalScale = player.videoWidth > 0 && playerRect.width > 0 ? playerRect.width / player.videoWidth : 1;
  const verticalScale = player.videoHeight > 0 && playerRect.height > 0 ? playerRect.height / player.videoHeight : 1;
  const displayedFontSize = style.fontSize * 1.9 * horizontalScale;
  const verticalMargin = style.values.margin_v * verticalScale;
  overlay.style.left = `${(style.values.margin_l / (player.videoWidth || 1920) * 100).toFixed(2)}%`;
  overlay.style.right = `${(style.values.margin_r / (player.videoWidth || 1920) * 100).toFixed(2)}%`;
  overlay.style.top = style.position === "top" ? `${verticalMargin}px` : style.position === "middle" ? "50%" : "auto";
  overlay.style.bottom = style.position === "bottom" ? `${verticalMargin}px` : "auto";
  overlay.style.transform = style.position === "middle" ? "translateY(-50%)" : "none";
  ["#captionSource", "#captionTranslation"].forEach((selector) => {
    const line = $(selector);
    line.style.fontSize = `${displayedFontSize}px`;
    line.style.fontFamily = captionFontStack(style.values.font_family);
    line.style.fontWeight = style.values.bold ? "700" : "400";
    line.style.fontStyle = style.values.italic ? "italic" : "normal";
    line.style.color = style.fontColor;
    line.style.backgroundColor = style.borderStyle === "outline" ? "transparent" : style.background;
    line.style.webkitTextStroke = style.outline && style.borderStyle === "outline"
      ? `${style.outline * horizontalScale}px ${style.values.outline_color}` : "0 transparent";
    line.style.textShadow = style.shadow
      ? `0 ${style.shadow * verticalScale}px ${Math.max(1, style.shadow * verticalScale)}px ${style.values.outline_color}`
      : "none";
    line.style.padding = style.borderStyle === "outline" ? "0" : "";
    line.style.letterSpacing = `${style.values.spacing}px`;
    // Scale and rotation are one transform, matching ScaleX/ScaleY/Angle.
    line.style.transform = `scale(${style.values.scale_x / 100}, ${style.values.scale_y / 100}) rotate(${style.values.rotation}deg)`;
    line.style.textDecoration = [
      style.values.underline ? "underline" : "",
      style.values.strikeout ? "line-through" : "",
    ].filter(Boolean).join(" ") || "none";
  });
  const formatNote = $("#captionFormatNote");
  if (formatNote) {
    formatNote.textContent = presentation.note;
    formatNote.hidden = false;
  }
  renderCurrentCaption();
}

function hexToRgba(hex, alpha) {
  const value = hex.replace("#", "");
  const full = value.length === 3 ? value.split("").map((part) => part + part).join("") : value;
  const number = Number.parseInt(full, 16);
  if (!Number.isFinite(number)) return `rgba(17,24,39,${alpha})`;
  return `rgba(${(number >> 16) & 255},${(number >> 8) & 255},${number & 255},${alpha})`;
}

function _subtitleLayoutRows() {
  return subtitleLayoutItems(state.activeSubtitleLayout);
}

function _subtitleLayoutRowForSegment(segment, index) {
  return subtitleLayoutCueFor(segment, index);
}

function _subtitleLayoutLines(row, language, fallback) {
  if (!row) return fallback ? [fallback] : [];
  const detail = row[language] || {};
  const lines = detail.raw_lines || detail.lines || row[`${language}_raw_lines`] || row[`${language}_lines`];
  return Array.isArray(lines) && lines.length ? lines.map((line) => String(line)) : (fallback ? [fallback] : []);
}

function _renderCaptionLines(element, lines, approved, displayText = null) {
  element.replaceChildren();
  element.classList.toggle("approved-layout-lines", approved);
  if (!approved) {
    appendAssCaptionText(element, displayText === null ? lines.join("\n") : displayText);
    return;
  }
  lines.forEach((line) => {
    const node = document.createElement("span");
    node.className = "caption-line";
    appendAssCaptionText(node, line);
    element.append(node);
  });
}

function _setCaptionSpeaker(element, speaker) {
  const label = String(speaker ?? "").replace(/\s+/g, " ").trim().slice(0, 40);
  if (label) {
    element.dataset.speaker = label;
    element.title = `發言者 ${label}`;
  } else {
    delete element.dataset.speaker;
    element.removeAttribute("title");
  }
}

function appendAssCaptionText(parent, text) {
  const raw = String(text ?? "");
  const style = captionStyle();
  const pattern = style.format === "ass" && style.values.inline_font_scale
    ? /\{\\fs(\d+(?:\.\d+)?)\}/g : null;
  if (!pattern) {
    parent.append(document.createTextNode(raw));
    return;
  }
  const player = $("#videoPlayer");
  const rect = player.getBoundingClientRect?.() || {};
  const scale = player.videoWidth > 0 && rect.width > 0 ? rect.width / player.videoWidth : 1;
  let cursor = 0;
  let size = null;
  for (const match of raw.matchAll(pattern)) {
    if (match.index > cursor) {
      if (size == null) parent.append(document.createTextNode(raw.slice(cursor, match.index)));
      else {
        const span = document.createElement("span");
        span.style.fontSize = `${Number(size) * 1.9 * scale}px`;
        span.textContent = raw.slice(cursor, match.index);
        parent.append(span);
      }
    }
    size = match[1];
    cursor = match.index + match[0].length;
  }
  if (cursor < raw.length) {
    if (size == null) parent.append(document.createTextNode(raw.slice(cursor)));
    else {
      const span = document.createElement("span");
      span.style.fontSize = `${Number(size) * 1.9 * scale}px`;
      span.textContent = raw.slice(cursor);
      parent.append(span);
    }
  }
}

const CAPTION_PAGE_LINES = 2;
const CAPTION_CJK = /[\u2e80-\u9fff\u3000-\u303f\uff00-\uffef\uac00-\ud7af]/;
const captionPaginationCache = new Map();

function captionCharWidth(character) {
  if (character === " " || character === "\t") return 0.3;
  if (CAPTION_CJK.test(character)) return 1;
  if (/[A-Z0-9]/.test(character)) return 0.62;
  return 0.6;
}

function captionMeasure(text) {
  let width = 0;
  for (const character of String(text ?? "").replace(/\{[^}]*\}/g, "")) {
    if (character !== "\n") width += captionCharWidth(character);
  }
  return width;
}

function captionTokens(text) {
  const raw = String(text ?? "").match(/\{[^}]*\}|[^\s{}]+|\s+/g) || [];
  const tokens = [];
  for (const token of raw) {
    if (/^\s+$/.test(token) || /^\{[^}]*\}$/.test(token)) {
      tokens.push(token);
      continue;
    }
    const parts = token.match(/[\u2e80-\u9fff\u3000-\u303f\uff00-\uffef\uac00-\ud7af]|[^\u2e80-\u9fff\u3000-\u303f\uff00-\uffef\uac00-\ud7af]+/g) || [token];
    for (const part of parts) {
      // Closing punctuation never starts a line; keep it with the word before it.
      if (tokens.length && /^[，。、；：！？）〕］｝〉》」』】….,!?;:)\]}%]$/.test(part)) {
        tokens[tokens.length - 1] += part;
      } else {
        tokens.push(part);
      }
    }
  }
  return tokens;
}

function captionWrapParagraph(paragraph, maxWidth) {
  const lines = [];
  let line = "";
  let width = 0;
  let pendingSpace = false;
  const pushLine = () => {
    lines.push(line.trimEnd());
    line = "";
    width = 0;
    pendingSpace = false;
  };
  for (const token of captionTokens(paragraph)) {
    if (/^\s+$/.test(token)) {
      pendingSpace = Boolean(line);
      continue;
    }
    if (/^\{[^}]*\}$/.test(token)) {
      line += token;
      continue;
    }
    const tokenWidth = captionMeasure(token);
    if (width > 0 && width + (pendingSpace ? 0.3 : 0) + tokenWidth > maxWidth) pushLine();
    if (tokenWidth > maxWidth) {
      for (const character of token) {
        const characterWidth = captionCharWidth(character);
        if (width > 0 && width + characterWidth > maxWidth) pushLine();
        line += character;
        width += characterWidth;
      }
      pendingSpace = false;
      continue;
    }
    if (pendingSpace && line) {
      line += " ";
      width += 0.3;
    }
    pendingSpace = false;
    line += token;
    width += tokenWidth;
  }
  if (line || !lines.length) lines.push(line.trimEnd());
  return lines;
}

/**
 * Native browser cues scroll a long WebVTT cue inside a bounded cue box. The ASS
 * approximation is plain HTML, so an imported 45-second paragraph would render
 * as one block over the whole player. Break it into pages measured in lines.
 */
function captionPages(text, element) {
  const raw = String(text ?? "");
  if (!raw) return [""];
  const player = $("#videoPlayer");
  const overlay = $("#captionOverlay");
  const playerRect = player?.getBoundingClientRect?.() || {};
  const overlayRect = overlay?.getBoundingClientRect?.() || {};
  const playerWidth = Number(playerRect.width) || Number(player?.clientWidth) || 0;
  const overlayWidth = Number(overlayRect.width) || Number(overlay?.clientWidth) || playerWidth * 0.82 || 600;
  const fontPx = Math.max(8, Number.parseFloat(element?.style?.fontSize) || 22);
  const playerHeight = Number(playerRect.height) || Number(player?.clientHeight) || 0;
  const maxLines = playerHeight > 0
    ? Math.max(1, Math.min(CAPTION_PAGE_LINES,
      Math.floor((playerHeight * 0.16 + 6) / (fontPx * 1.45 + 6))))
    : CAPTION_PAGE_LINES;
  const width = Math.max(120, overlayWidth * 0.9 - 18);
  const maxEm = Math.max(6, (width / fontPx) * 0.92);
  const key = `${maxEm.toFixed(2)}\u0000${maxLines}\u0000${raw}`;
  const cached = captionPaginationCache.get(key);
  if (cached) return cached;
  const pages = [];
  let pageLines = [];
  const flush = () => {
    if (pageLines.length) pages.push(pageLines.join("\n"));
    pageLines = [];
  };
  for (const paragraph of raw.replace(/\r\n?/g, "\n").split("\n")) {
    for (const line of captionWrapParagraph(paragraph, maxEm)) {
      if (pageLines.length >= maxLines) flush();
      pageLines.push(line);
    }
  }
  flush();
  const result = pages.length ? pages : [raw];
  if (captionPaginationCache.size >= 160) captionPaginationCache.clear();
  captionPaginationCache.set(key, result);
  return result;
}

function captionPageText(text, element, startMs, endMs, nowMs) {
  const raw = String(text ?? "");
  const start = Number(startMs);
  const end = Number(endMs);
  const now = Number(nowMs);
  if (!raw || !Number.isFinite(start) || !Number.isFinite(end) || end <= start || !Number.isFinite(now)) {
    return raw;
  }
  const pages = captionPages(raw, element);
  if (pages.length <= 1) return raw;
  const weights = pages.map((page) => Math.max(1, captionMeasure(page)));
  const total = weights.reduce((sum, weight) => sum + weight, 0);
  const progress = Math.max(0, Math.min(1, (now - start) / (end - start)));
  let remaining = progress * total;
  for (let index = 0; index < pages.length; index += 1) {
    if (remaining < weights[index]) return pages[index];
    remaining -= weights[index];
  }
  return pages[pages.length - 1];
}

/**
 * Keep the translation at the configured size and show the original smaller.
 * In translated-only mode the source element carries the translation, so it
 * keeps the large size.
 */
function applyCaptionFontSizes(source, translation, mode) {
  const translationSize = Math.max(8,
    Number.parseFloat(translation?.style?.fontSize)
    || Number.parseFloat(source?.style?.fontSize) || 22);
  if (translation) translation.style.fontSize = `${translationSize}px`;
  if (source) {
    const sourceSize = mode === "translated"
      ? translationSize
      : translationSize * CAPTION_SOURCE_FONT_SCALE;
    source.style.fontSize = `${sourceSize}px`;
  }
}

function renderCurrentCaption() {
  const player = $("#videoPlayer");
  const overlay = $("#captionOverlay");
  if (player.hidden || !state.video) {
    clearNativeCaptionTrack();
    overlay.hidden = true;
    return;
  }
  if (syncNativeVttTrack()) {
    overlay.hidden = true;
    return;
  }
  const milliseconds = player.currentTime * 1000;
  const segments = activeSegments();
  const segmentIndex = segments.findIndex((item) => milliseconds >= item.start_ms && milliseconds <= item.end_ms);
  const segment = segmentIndex < 0 ? null : segments[segmentIndex];
  const cues = activeTranslationCues();
  const translationCue = cues.find((cue) => milliseconds >= cue.start_ms && milliseconds < cue.end_ms)
    || (milliseconds === state.video.duration_ms ? cues.find((cue) => milliseconds === cue.end_ms) : null);
  const mode = playerCaptionMode();
  const legacyText = cues.length ? "" : segment?.translated_text || "";
  const translatedText = translationCue?.text || legacyText
    || (!cues.length && segment?.source_text ? MISSING_TRANSLATION : "");
  const sourceText = segment?.source_text || "";
  if (mode === "none" || (!sourceText && !translatedText)) {
    overlay.hidden = true;
    return;
  }
  const row = segment ? _subtitleLayoutRowForSegment(segment, segmentIndex) : null;
  const source = $("#captionSource");
  const translation = $("#captionTranslation");
  const translationSpeaker = translationCue ? cueSpeaker(translationCue, segments) : segment?.speaker || "";
  _setCaptionSpeaker(source, mode === "translated" ? translationSpeaker : segment?.speaker || "");
  _setCaptionSpeaker(translation, mode === "bilingual" ? "" : translationSpeaker);
  applyCaptionFontSizes(source, translation, mode);
  const sourceLines = mode === "translated"
    ? (translatedText ? [translatedText] : [])
    : _subtitleLayoutLines(row, "source", sourceText);
  const sourceApproved = mode !== "translated" && Boolean(row);
  const sourceTiming = mode === "translated" && translationCue ? translationCue : segment;
  const sourcePage = sourceApproved ? null : captionPageText(
    sourceLines.join("\n"), source, sourceTiming?.start_ms, sourceTiming?.end_ms, milliseconds,
  );
  _renderCaptionLines(source, sourceLines, sourceApproved, sourcePage);
  source.hidden = !sourceLines.join("");
  const translationLines = translationCue
    ? [translationCue.text]
    : _subtitleLayoutLines(row, "translated", translatedText);
  const translationApproved = !translationCue && Boolean(row);
  const translationPage = translationApproved || mode !== "bilingual" ? null : captionPageText(
    translationLines.join("\n"), translation,
    translationCue?.start_ms ?? segment?.start_ms, translationCue?.end_ms ?? segment?.end_ms, milliseconds,
  );
  _renderCaptionLines(translation, translationLines, translationApproved, translationPage);
  translation.hidden = mode !== "bilingual" || !translationLines.join("");
  overlay.hidden = source.hidden && translation.hidden;
}

function captionStyleReadout(field, value) {
  if (field.type === "bool") return value ? "開" : "關";
  if (field.type === "choice") {
    const match = (field.choices || []).find(([option]) => option === value);
    return match ? match[1] : "";
  }
  if (field.type === "text") return "";
  return `${value}${field.suffix || ""}`;
}

function settingsFromForm() {
  // Every control the schema produced is read back, so a new style field is
  // edited, saved and exported without another code path (G07).
  const values = {};
  captionStyleSchema().fields.forEach((field) => {
    const input = captionStyleInput(field.key);
    if (!input) return;
    values[field.key] = field.type === "bool" ? Boolean(input.checked)
      : field.type === "int" ? Number(input.value)
      : String(input.value);
  });
  return {
    ...values,
    caption_mode: $("#captionModeSelect").value,
    caption_format: state.video?.settings?.caption_format || "vtt",
  };
}

/** Back to the schema defaults without touching anything else (G07). */
async function resetCaptionStyle() {
  if (!state.video) return;
  if (!window.confirm("把字幕樣式重設為預設值？字幕文字不會改變。")) return;
  const defaults = {};
  captionStyleSchema().fields.forEach((field) => { defaults[field.key] = field.default; });
  await updateVideo({ settings: { ...state.video.settings, ...defaults } }, "字幕樣式已重設為預設值");
  applySettings();
}

function saveSettings() {
  if (!state.video) return;
  state.video.settings = { ...state.video.settings, ...settingsFromForm() };
  const videoId = state.video.id;
  const settings = { ...state.video.settings };
  applySettings();
  clearTimeout(state.saveTimer);
  state.saveTimer = setTimeout(async () => {
    try {
      await request(`/api/videos/${videoId}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ settings }),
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

/** Queue one background job through the shared job service (G09). */
async function startVideoJob(kind, body = {}, query = "") {
  const result = await request(`/api/videos/${state.video.id}/jobs?kind=${kind}${query}`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
  state.currentJob = result.job;
  renderProcessingStatus(state.currentJob);
  refreshJobBadge();
  return result.job;
}

async function runTranscription(button = $("#transcribeButton")) {
  if (!state.video?.has_media) return notify("請先上傳影片");
  if (!state.config.transcription_available) return notify(TRANSCRIPTION_KEY_HINT);
  const selection = checkedLanguageSelection("video");
  if (!selection) return;
  try {
    await startVideoJob("transcribe", { language_selection: selection });
    notify("已在背景開始轉錄；完成後字幕會自動更新，可關閉頁面稍後回來");
  } catch (error) {
    notify(error.message);
  }
}

async function runTranslation(opener = $("#translateButton")) {
  if (!state.video || !activeSegments().length) return;
  if (!state.config.ai_available) return notify(AI_KEY_HINT);
  try {
    await startVideoJob("translate_preview");
    state.translationPreviewOpener = opener;
    notify("已在背景產生候選翻譯；完成後可逐段比較，再選擇是否套用");
  } catch (error) {
    notify(error.message);
  }
}

function renderTranslationPreview(preview) {
  state.translationPreview = preview;
  const list = $("#translationPreviewList");
  list.replaceChildren();
  (preview.items || []).forEach((item) => {
    const row = document.createElement("div");
    row.className = "translation-preview-row";
    row.setAttribute("role", "listitem");
    const time = document.createElement("div");
    time.className = "translation-preview-time";
    time.textContent = `${formatTime(item.start_ms)} – ${formatTime(item.end_ms)}`;
    row.append(time);
    const columns = document.createElement("div");
    columns.className = "translation-preview-columns";
    [
      ["原文", item.source_text],
      ["目前譯文", item.current_text || "（目前沒有譯文）"],
      ["候選譯文", item.candidate_text],
    ].forEach(([label, text]) => {
      const column = document.createElement("div");
      column.className = "translation-preview-column";
      const heading = document.createElement("strong");
      heading.textContent = label;
      const content = document.createElement("p");
      content.textContent = text || "（空白）";
      column.append(heading, content);
      columns.append(column);
    });
    row.append(columns);
    list.append(row);
  });
  const status = $("#translationPreviewStatus");
  status.textContent = preview.stale
    ? `這份候選是根據字幕修訂 r${preview.base_revision} 產生；目前字幕已更新，為保護新修改，不能套用。`
    : `候選根據字幕修訂 r${preview.base_revision} 產生，共 ${preview.items?.length || 0} 段。檢視完成後可套用，套用會保留目前字幕版本。`;
  $("#applyTranslationPreviewButton").disabled = Boolean(preview.stale) || !(preview.items || []).length;
  openDialogById("#translationPreviewDialog", state.translationPreviewOpener || $("#translateButton"));
}

async function openTranslationPreview(videoId, previewId, force = false) {
  const key = `${videoId}:${previewId}`;
  if ((!force && state.openedTranslationPreviewIds.has(key)) || state.video?.id !== videoId) return;
  state.openedTranslationPreviewIds.add(key);
  try {
    const result = await request(`/api/videos/${videoId}/translation-previews/${previewId}`);
    if (state.video?.id !== videoId) return;
    renderTranslationPreview(result.preview);
  } catch (error) {
    state.openedTranslationPreviewIds.delete(key);
    notify(`候選翻譯無法載入：${error.message}`);
  }
}

async function applyTranslationPreview() {
  const preview = state.translationPreview;
  if (!preview || preview.stale || state.video?.id !== preview.video_id) return;
  const button = $("#applyTranslationPreviewButton");
  button.disabled = true;
  $("#translationPreviewStatus").textContent = "正在檢查字幕修訂並套用候選譯文…";
  try {
    await request(`/api/videos/${preview.video_id}/translation-previews/${preview.id}/apply`, { method: "POST" });
    closeDialogById("#translationPreviewDialog");
    state.translationPreview = null;
    await refreshVideos(preview.video_id, { saveProgress: false });
    notify("候選譯文已套用，原字幕已保留為可回復版本");
  } catch (error) {
    $("#translationPreviewStatus").textContent = error.message;
    try {
      const result = await request(`/api/videos/${preview.video_id}/translation-previews/${preview.id}`);
      renderTranslationPreview(result.preview);
    } catch (_) { /* Keep the actionable apply error in the open dialog. */ }
  } finally {
    if (state.translationPreview && !state.translationPreview.stale) button.disabled = false;
  }
}

/** What the model used for one answer, in the words of the interface. */
function chatUsageLine(metadata = {}) {
  const usage = metadata?.usage || {};
  const model = metadata?.model || {};
  const parts = [];
  if (model.model_id) parts.push(model.model_id);
  const input = usage.input_tokens;
  const output = usage.output_tokens;
  const total = usage.total_tokens;
  if (Number.isInteger(input) || Number.isInteger(output) || Number.isInteger(total)) {
    const tokens = [];
    if (Number.isInteger(input)) tokens.push(`輸入 ${input}`);
    if (Number.isInteger(output)) tokens.push(`輸出 ${output}`);
    if (Number.isInteger(total) && !Number.isInteger(input) && !Number.isInteger(output)) {
      tokens.push(`共 ${total}`);
    }
    parts.push(`${tokens.join("・")} token`);
  } else {
    // The provider did not report a count, so none is invented.
    parts.push("用量未提供");
  }
  return parts.join(" · ");
}

/** The context a question was asked in, so a saved turn stays traceable. */
function chatContextLine(context = {}) {
  const parts = [];
  if (Number.isInteger(context.snapshot_time_ms)) {
    parts.push(`擷取時間 ${formatTime(context.snapshot_time_ms)}`);
  }
  if (context.frame_attachment) parts.push("附上畫面");
  if (context.search_used) parts.push("使用網路搜尋");
  else if (context.search_requested) parts.push("搜尋未取得結果");
  if (Number.isInteger(context.subtitle_revision)) {
    parts.push(`字幕 r${context.subtitle_revision}`);
  }
  if (Number.isInteger(context.summary_revision) && context.summary_revision > 0) {
    parts.push(`摘要 r${context.summary_revision}`);
  }
  return parts.join(" · ");
}

/** Copy one answer, as plain text and as rich text when the browser allows it. */
async function copyChatMessage(message) {
  const source = message?.dataset?.markdown ?? "";
  const body = message?.querySelector(".chat-answer") || message;
  const plain = source || body?.textContent || "";
  const rich = htmlOf(body);
  try {
    if (rich && navigator.clipboard?.write && window.ClipboardItem) {
      await navigator.clipboard.write([
        new window.ClipboardItem({
          "text/plain": new Blob([plain], { type: "text/plain" }),
          "text/html": new Blob([rich], { type: "text/html" }),
        }),
      ]);
    } else if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(plain);
    } else {
      throw new Error("no clipboard");
    }
    const button = message?.querySelector(".chat-copy-button");
    if (button) {
      button.textContent = "已複製";
      setTimeout(() => { button.textContent = "複製"; }, 1500);
    }
    notify("已複製這則回答");
  } catch (_) {
    // A browser that refuses the clipboard, or a target without a rich text
    // editor, still gets the plain text.
    try {
      await navigator.clipboard.writeText(plain);
      notify("已複製這則回答（純文字）");
    } catch (__) {
      notify("瀏覽器未授權剪貼簿存取，請手動選取文字複製");
    }
  }
}

function updateAskPanelDensity() {
  // A long conversation needs the room more than the introduction does, so
  // the introduction and the suggestions step aside once there is a real
  // exchange to read.
  const hasExchange = Boolean($("#chatMessages").querySelector(".chat-message"));
  document.body.classList.toggle("ask-ai-compact", hasExchange);
}

function addChatMessage(role, content, options = {}) {
  const message = document.createElement("div");
  message.className = `chat-message ${role}`;
  if (role === "assistant") {
    // The answer keeps its Markdown, so a copy leaves with the same structure.
    message.dataset.markdown = String(content ?? "");
    const body = document.createElement("div");
    body.className = "chat-answer";
    renderReadingInto(body, content, true, { timestamps: true });
    message.append(body);
    const copy = document.createElement("button");
    copy.type = "button";
    copy.className = "chat-copy-button";
    copy.textContent = "複製";
    copy.setAttribute("aria-label", "複製這則回答");
    copy.addEventListener("click", () => copyChatMessage(message));
    message.append(copy);
  } else {
    message.textContent = content;
  }
  $("#chatMessages").append(message);
  const context = options.context || {};
  const contextText = chatContextLine(context);
  if (contextText) {
    const line = document.createElement("div");
    line.className = "chat-context";
    line.textContent = contextText;
    message.append(line);
    if (context.frame_thumbnail) {
      const thumb = document.createElement("img");
      thumb.className = "chat-frame-thumbnail";
      thumb.src = context.frame_thumbnail;
      thumb.alt = "提問當下的影片畫面";
      message.append(thumb);
    }
  }
  if (options.notice) {
    const notice = document.createElement("div");
    notice.className = "chat-notice";
    notice.textContent = options.notice;
    message.append(notice);
  }
  if (options.retry) {
    const retry = document.createElement("button");
    retry.type = "button";
    retry.className = "chat-retry-button";
    retry.textContent = "重試這個問題";
    retry.addEventListener("click", () => askQuestion(options.retry));
    message.append(retry);
  }
  if (options.sources?.length) {
    const sources = document.createElement("div");
    sources.className = "source-list";
    const label = document.createElement("span");
    label.textContent = "參考片段";
    label.className = "source-list-label";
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
  if (options.webSources?.length) {
    const sources = document.createElement("div");
    sources.className = "source-list web-source-list";
    const label = document.createElement("span");
    label.textContent = "外部搜尋資料";
    sources.append(label);
    options.webSources.forEach((source) => {
      const link = document.createElement("a");
      link.className = "source-link";
      link.href = source.url || source.link;
      link.target = "_blank";
      link.rel = "noopener noreferrer";
      link.textContent = source.title || source.url || source.link;
      sources.append(link);
    });
    message.append(sources);
  }
  const usageText = chatUsageLine(options.metadata);
  if (usageText) {
    const usage = document.createElement("div");
    usage.className = "chat-usage";
    usage.textContent = usageText;
    message.append(usage);
  }
  $("#chatMessages").scrollTop = $("#chatMessages").scrollHeight;
  updateAskPanelDensity();
  return message;
}

async function askQuestion(question) {
  const normalized = String(question ?? "").trim();
  if (!normalized || !state.video) return;
  // One generation per video at a time. A second question waits instead of
  // overwriting the running one, so two answers never race for the same slot.
  if (state.activeGenerationId) {
    notify("上一個問題還在生成中，請先等待或按「停止」。");
    return false;
  }
  const includeFrame = $("#includeFrameInput").checked && !$("#includeFrameInput").disabled;
  const googleSearch = $("#googleSearchInput").checked && !$("#googleSearchInput").disabled;
  if (!activeSegments().length && !includeFrame && !googleSearch) return notify("請先匯入字幕或完成語音轉錄");
  const videoId = state.video.id;
  const token = ++state.chatToken;
  const generationId = newGenerationId();
  state.activeGenerationId = generationId;
  setGenerating(true);
  const questionMessage = addChatMessage("user", normalized);
  const pending = addChatMessage("assistant", googleSearch ? "正在搜尋影片字幕與網路資料…" : "正在搜尋影片字幕…");
  pending.classList.add("pending");
  let frameDataUrl = "";
  try {
    if (includeFrame) {
      // Reuse the picture the viewer is looking at; only capture when there is
      // no snapshot yet, and then the badge moves with it (G10).
      const snapshot = currentAskSnapshot();
      if (snapshot) {
        frameDataUrl = snapshot.dataUrl;
      } else {
        try { frameDataUrl = captureFrame(); }
        catch (_) { notify("無法擷取目前畫面，這次提問會略過影格"); }
      }
    }
    const result = await request(`/api/videos/${videoId}/ask`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        question: normalized, frame_data_url: frameDataUrl, google_search: googleSearch,
        // The moment the context belongs to, not wherever playback reached.
        snapshot_time_ms: askSnapshotTimeMs(),
        history: state.chatHistory.slice(-10),
        generation_id: generationId,
      }),
    });
    pending.remove();
    if (token !== state.chatToken || state.video?.id !== videoId) return false;
    const answerMessage = addChatMessage("assistant", result.answer || "（沒有內容）", {
      notice: result.notice, sources: result.sources, webSources: result.web_sources,
      metadata: { model: result.model, usage: result.usage },
    });
    const saved = result.messages || [];
    if (saved.length) {
      (state.chatHistory || []).push(...saved);
    } else {
      (state.chatHistory || []).push(
        { role: "user", content: normalized, sources: [], web_sources: [] },
        { role: "assistant", content: result.answer, sources: result.sources || [], web_sources: result.web_sources || [] },
      );
    }
    return true;
  } catch (error) {
    pending.remove();
    if (token !== state.chatToken || state.video?.id !== videoId) return false;
    // The question stays on screen, so a failure can be tried again without
    // typing it a second time.
    addChatMessage("assistant", error.message, {
      notice: "這次詢問沒有完成，請再試一次。",
      retry: normalized,
    });
    return false;
  } finally {
    if (state.activeGenerationId === generationId) {
      state.activeGenerationId = null;
      setGenerating(false);
    }
  }
}

function promptHistory() {
  return (state.chatHistory || [])
    .filter((message) => message.role === "user" && message.content)
    .map((message) => message.content);
}

/** Whether an arrow key may walk through the question history.

 * A question that is several lines long keeps the arrow keys for the caret:
 * the history is only reached when the caret sits on the first or the last
 * line, which is where a walk through the questions belongs.
 */
function caretCanMove(input) {
  const text = String(input?.value ?? "");
  if (!text.includes("\n")) return true;
  const caret = Number.isInteger(input.selectionStart) ? input.selectionStart : text.length;
  const before = text.slice(0, caret);
  const lines = before.split("\n");
  if (lines.length <= 1) return true;
  return false;
}

function recallPrompt(direction) {
  const input = $("#questionInput");
  const history = promptHistory();
  if (!history.length) return;
  if (state.promptIndex === -1) state.promptDraft = input.value;
  let index = state.promptIndex === -1
    ? (direction < 0 ? history.length - 1 : history.length)
    : state.promptIndex + direction;
  if (index < 0) index = 0;
  if (index >= history.length) {
    state.promptIndex = -1;
    input.value = state.promptDraft;
    return;
  }
  state.promptIndex = index;
  input.value = history[index];
  if (input.setSelectionRange) input.setSelectionRange(input.value.length, input.value.length);
}

function newGenerationId() {
  try {
    if (window.crypto?.randomUUID) return window.crypto.randomUUID();
  } catch (_) { /* fall through to a manual identifier */ }
  const hex = () => Math.floor(Math.random() * 0x10000).toString(16).padStart(4, "0");
  return `${hex()}${hex()}-${hex()}-4${hex().slice(1)}-a${hex().slice(1)}-${hex()}${hex()}${hex()}`;
}

function setGenerating(active) {
  const button = $("#stopGenerationButton");
  if (button) button.hidden = !active;
  // The form, the enter key and the suggestion chips share one guard, so a
  // second question cannot be started while one is running.
  const input = $("#questionInput");
  if (input) input.disabled = Boolean(active);
  const submit = $("#askForm button[type=submit]");
  if (submit) submit.disabled = Boolean(active);
  document.querySelectorAll("[data-question]").forEach((chip) => {
    chip.disabled = Boolean(active);
  });
}

async function stopGeneration() {
  const generationId = state.activeGenerationId;
  if (!generationId) return;
  state.activeGenerationId = null;
  setGenerating(false);
  state.chatToken += 1;  // the running answer must not be rendered any more
  // The pending answer leaves the panel at once, so the panel is usable again
  // without waiting for the server.
  const pending = $("#chatMessages").querySelector(".chat-message.pending");
  if (pending) pending.remove();
  try {
    await request(`/api/chat/generations/${generationId}/cancel`, { method: "POST" });
    // The stop ends what this panel shows and saves; the provider may still be
    // working, so the note says so instead of claiming the cost was avoided.
    notify("已停止生成，這次的內容不會保存。供應商可能仍在處理這次請求。");
  } catch (error) {
    notify(error.message);
  }
}

function downloadExport(format) {
  if (!state.video) return;
  const link = document.createElement("a");
  const language = activeCaptionLanguageDefault();
  link.href = `/api/videos/${state.video.id}/captions?format=${encodeURIComponent(format)}&language=${language}`;
  link.download = `vidora-${language}.${format}`;
  document.body.append(link);
  link.click();
  link.remove();
}

const READING_KINDS = [
  "intro_original", "intro_zh", "summary_original", "summary_zh",
  "summary_full_original", "summary_full_zh", "transcript_original", "transcript_zh", "transcript_bilingual",
];
/* Only the model-written products carry Markdown; the transcript views keep
   their own line breaks so a cue never turns into a list item (G08). */
const MARKDOWN_READING_KINDS = new Set([
  "intro_original", "intro_zh", "summary_original", "summary_zh",
  "summary_full_original", "summary_full_zh",
]);

/** Only an absolute http(s) address becomes a link; anything else stays text. */
function safeLinkTarget(value) {
  const text = String(value ?? "").trim();
  return /^https?:\/\/[^\s]+$/i.test(text) ? text : null;
}

/* --- Ask AI answers ------------------------------------------------------- */

/* A moment in the answer text becomes a button that seeks the video. The
   pattern refuses a number that is part of a larger one, so "1.20" or a
   "12:34:56" inside a code block is never mistaken for a timestamp. */
const INLINE_TIMESTAMP = /(?<![\d:.])((?:\d{1,2}:)?\d{1,2}:\d{2})(?![\d:])/g;

/** Whether a moment is inside the video, so a button never seeks nowhere. */
function timestampWithinVideo(milliseconds) {
  const duration = Number(state.video?.duration_ms || 0);
  if (!duration) return true;
  return milliseconds >= 0 && milliseconds <= duration;
}

/** Turn "01:14" or "1:02:03" into the milliseconds it names. */
function parseTimestamp(text) {
  const parts = String(text ?? "").split(":").map((part) => Number(part));
  if (parts.some((part) => !Number.isInteger(part) || part < 0)) return null;
  if (parts.length === 2) return (parts[0] * 60 + parts[1]) * 1000;
  if (parts.length === 3) return (parts[0] * 3600 + parts[1] * 60 + parts[2]) * 1000;
  return null;
}

/** Add a seek button for a moment written in the text of an answer. */
function appendTimestampNode(parent, text) {
  const milliseconds = parseTimestamp(text);
  if (milliseconds === null || !timestampWithinVideo(milliseconds)) {
    parent.append(document.createTextNode(text));
    return;
  }
  const button = document.createElement("button");
  button.type = "button";
  button.className = "inline-timestamp";
  button.textContent = text;
  button.title = `跳到 ${formatTime(milliseconds)}`;
  button.setAttribute("aria-label", `跳到影片的 ${text}`);
  button.addEventListener("click", () => seekTo(milliseconds));
  parent.append(button);
}

/** Write text into a node, turning the moments in it into seek buttons. */
function appendTextWithTimestamps(parent, text) {
  const source = String(text ?? "");
  let index = 0;
  INLINE_TIMESTAMP.lastIndex = 0;
  let match = INLINE_TIMESTAMP.exec(source);
  while (match) {
    if (match.index > index) parent.append(document.createTextNode(source.slice(index, match.index)));
    appendTimestampNode(parent, match[1]);
    index = match.index + match[1].length;
    match = INLINE_TIMESTAMP.exec(source);
  }
  if (index < source.length) parent.append(document.createTextNode(source.slice(index)));
}

/** Render the plain text of an answer, with the moments in it turned into buttons. */
function appendPlainText(parent, text) {
  String(text ?? "").split("\n").forEach((line, position) => {
    if (position) parent.append(document.createElement("br"));
    if (line) appendTextWithTimestamps(parent, line);
  });
}

/** The plain text of an answer, used when it is copied somewhere else. */
function plainTextOf(markdown) {
  return String(markdown ?? "");
}

/** The HTML of an answer, for a rich text target.

 * The nodes are walked and written out by hand: the answer is never read back
 * as markup, so nothing the model wrote can become executable on the way to
 * the clipboard.
 */
function htmlOf(container) {
  if (!container) return "";
  const escape = (text) => String(text ?? "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  const walk = (node) => {
    if (!node) return "";
    if (node.nodeType === 3) return escape(node.textContent);
    const tag = String(node.tagName || "").toLowerCase();
    if (!tag) return escape(node.textContent);
    if (tag === "button") {
      // A seek button becomes a plain piece of text: the moment it names is
      // still readable, but it does not act like a control in the target.
      return escape(node.textContent);
    }
    const inner = (node.children || []).map(walk).join("");
    if (tag === "br") return "<br>";
    if (tag === "hr") return "<hr>";
    if (tag === "a") {
      const href = safeLinkTarget(node.getAttribute("href"));
      return href ? `<a href="${escape(href)}">${inner}</a>` : inner;
    }
    return `<${tag}>${inner}</${tag}>`;
  };
  return (container.children || []).map(walk).join("");
}

const INLINE_MARKDOWN = /(\*\*[^*\n]+\*\*|__[^_\n]+__|`[^`\n]+`|\*[^*\n]+\*|_[^_\n]+_|\[[^\]\n]+\]\([^)\s]+\))/g;

/** Render one line of inline Markdown as DOM nodes, never as markup. */
function appendInlineMarkdown(parent, text, options = {}) {
  const timestamps = Boolean(options.timestamps);
  String(text ?? "").split(INLINE_MARKDOWN).forEach((piece) => {
    if (!piece) return;
    const link = /^\[([^\]\n]+)\]\(([^)\s]+)\)$/.exec(piece);
    const wrapped = /^(\*\*|__|`|\*|_)([\s\S]+)\1$/.exec(piece);
    if (link) {
      const target = safeLinkTarget(link[2]);
      if (!target) {
        // A javascript: or data: address must never become a clickable link.
        parent.append(document.createTextNode(piece));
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
    if (wrapped) {
      const marker = wrapped[1];
      const element = document.createElement(
        marker === "`" ? "code" : marker.startsWith("*") || marker.startsWith("_") ? "strong" : "span",
      );
      if (marker === "*" || marker === "_") {
        // Single markers are emphasis, not strong emphasis.
        const node = document.createElement("em");
        node.textContent = wrapped[2];
        parent.append(node);
        return;
      }
      // Code keeps its text as it is: a timestamp inside code is not a moment.
      element.textContent = wrapped[2];
      parent.append(element);
      return;
    }
    // A single newline inside a paragraph is a line break, not a new paragraph.
    String(piece).split("\n").forEach((line, position) => {
      if (position) parent.append(document.createElement("br"));
      if (!line) return;
      if (timestamps) appendTextWithTimestamps(parent, line);
      else parent.append(document.createTextNode(line));
    });
  });
}

function appendParagraph(parent, lines, options = {}) {
  const paragraph = document.createElement("p");
  appendInlineMarkdown(paragraph, lines.join("\n"), { timestamps: Boolean(options.timestamps) });
  parent.append(paragraph);
  return paragraph;
}

const LIST_ITEM = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
const HEADING = /^(#{1,6})\s+(.*)$/;
const RULE = /^\s*((?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,})$/;
const FENCE = /^\s*```\s*([A-Za-z0-9_+-]*)\s*$/;

/** Build a controlled reading view. `markdown: false` keeps plain text lines. */
function renderReadingInto(parent, text, markdown = true, options = {}) {
  const timestamps = Boolean(options.timestamps);
  const inline = (target, value) => appendInlineMarkdown(target, value, { timestamps });
  const lines = String(text ?? "").replace(/\r\n?/g, "\n").split("\n");
  let index = 0;
  while (index < lines.length) {
    const line = lines[index];
    if (!line.trim()) {
      index += 1;
      continue;
    }
    const fence = markdown ? FENCE.exec(line) : null;
    if (fence) {
      const body = [];
      index += 1;
      while (index < lines.length && !/^\s*```\s*$/.test(lines[index])) {
        body.push(lines[index]);
        index += 1;
      }
      index += 1;  // the closing fence
      const pre = document.createElement("pre");
      const code = document.createElement("code");
      if (fence[1]) code.className = `language-${fence[1]}`;
      code.textContent = body.join("\n");
      pre.append(code);
      parent.append(pre);
      continue;
    }
    const heading = markdown ? HEADING.exec(line) : null;
    if (heading) {
      // The dialog already owns h2, so a level-1 title renders as h3 and below.
      const level = Math.min(6, heading[1].length + 2);
      const element = document.createElement(`h${level}`);
      inline(element, heading[2]);
      parent.append(element);
      index += 1;
      continue;
    }
    if (markdown && RULE.test(line)) {
      parent.append(document.createElement("hr"));
      index += 1;
      continue;
    }
    if (markdown && /^\s*>/.test(line)) {
      const body = [];
      while (index < lines.length && /^\s*>/.test(lines[index])) {
        body.push(lines[index].replace(/^\s*>\s?/, ""));
        index += 1;
      }
      const quote = document.createElement("blockquote");
      inline(quote, body.join("\n"));
      parent.append(quote);
      continue;
    }
    const item = markdown ? LIST_ITEM.exec(line) : null;
    if (item) {
      const ordered = item[2].endsWith(".") || item[2].endsWith(")");
      const list = document.createElement(ordered ? "ol" : "ul");
      while (index < lines.length) {
        const next = LIST_ITEM.exec(lines[index]);
        if (!next || (next[2].endsWith(".") || next[2].endsWith(")")) !== ordered) break;
        const entry = document.createElement("li");
        entry.style.setProperty("--list-indent", String(Math.min(3, Math.floor(next[1].length / 2))));
        inline(entry, next[3]);
        list.append(entry);
        index += 1;
      }
      parent.append(list);
      continue;
    }
    const paragraph = [];
    while (index < lines.length && lines[index].trim()) {
      const candidate = lines[index];
      if (markdown && (HEADING.test(candidate) || RULE.test(candidate) || FENCE.test(candidate)
        || /^\s*>/.test(candidate) || LIST_ITEM.test(candidate))) break;
      paragraph.push(candidate);
      index += 1;
    }
    if (!paragraph.length) {
      paragraph.push(lines[index]);
      index += 1;
    }
    appendParagraph(parent, paragraph, { timestamps });
  }
}

function renderReadingBody(parent, text, kind = state.activeReadingKind) {
  parent.replaceChildren();
  if (!String(text ?? "").trim()) {
    parent.textContent = "目前沒有可顯示的內容。請先匯入字幕，或使用「生成摘要」。";
    return;
  }
  renderReadingInto(parent, text, MARKDOWN_READING_KINDS.has(kind));
}

async function openReading() {
  if (!state.video) return;
  const videoId = state.video.id;
  $("#readingTitle").textContent = `${videoTitleText()}｜摘要與逐字稿`;
  $("#readingSubtitle").textContent = "九種閱讀內容，可複製或下載成套資料。";
  $("#readingContent").textContent = "載入中…";
  openDialogById("#readingDialog", $("#readingButton"));
  try {
    const result = await request(`/api/videos/${videoId}/reading`);
    state.readingDocuments = result.documents || [];
    state.readingStatus = {
      revision: result.revision ?? 0,
      needs_update: Boolean(result.needs_update),
      stale_kinds: result.stale_kinds || [],
      invalid_format_kinds: result.invalid_format_kinds || [],
    };
    state.readingVersions = [];
    request(`/api/videos/${videoId}/reading-versions`)
      .then((versions) => {
        if (state.video?.id !== videoId) return;
        state.readingVersions = versions.versions || [];
        renderReadingVersions();
      })
      .catch(() => { /* the kept copies are optional */ });
    renderReading();
  } catch (error) { $("#readingContent").textContent = error.message; }
}

function renderReadingVersions() {
  const box = $("#readingVersions");
  const list = $("#readingVersionList");
  if (!box || !list) return;
  const versions = state.readingVersions || [];
  const readableVersions = versions.filter((version) => !version.format_error);
  box.hidden = !readableVersions.length;
  list.replaceChildren();
  readableVersions.slice(0, 12).forEach((version) => {
    const chip = document.createElement("button");
    chip.type = "button";
    chip.className = "tag-chip";
    chip.textContent = `${version.kind} r${version.version}（${formatRelativeDate(version.created_at)}）`;
    chip.title = "載入這個保留版本，只供對照";
    chip.addEventListener("click", () => {
      const documentItem = state.readingDocuments.find((item) => item.kind === version.kind);
      state.activeReadingKind = version.kind;
      renderReading(version.body);
      notify(documentItem ? `已載入 r${version.version} 的舊版本內容` : "已載入舊版本內容");
    });
    list.append(chip);
  });
}

function renderReadingStatus() {
  const note = $("#readingStatus");
  if (!note) return;
  const status = state.readingStatus || {};
  const invalidKinds = status.invalid_format_kinds?.length
    ? status.invalid_format_kinds
    : (state.readingDocuments || []).filter((item) => item.format_error).map((item) => item.kind);
  if (!status.needs_update && !invalidKinds.length) {
    note.hidden = true;
    note.textContent = "";
    return;
  }
  const names = (status.stale_kinds || [])
    .map((kind) => state.readingDocuments.find((item) => item.kind === kind)?.title || kind);
  const invalidNames = invalidKinds
    .map((kind) => state.readingDocuments.find((item) => item.kind === kind)?.title || kind);
  const messages = [];
  if (status.needs_update) {
    messages.push(`目前字幕修訂 r${status.revision}，以下內容是在較舊字幕上產生的，建議重新生成：${names.join("、")}`);
  }
  if (invalidNames.length) {
    messages.push(`以下完整總結格式不正確，已從閱讀與匯出中排除；請重新生成：${invalidNames.join("、")}`);
  }
  note.hidden = false;
  note.textContent = messages.join(" ");
}

function renderReading(overrideBody = null) {
  const nav = $("#readingTabs");
  nav.replaceChildren();
  const documents = new Map(state.readingDocuments.map((item) => [item.kind, item]));
  if (!documents.get(state.activeReadingKind)?.available) {
    state.activeReadingKind = READING_KINDS.find((kind) => documents.get(kind)?.available) || "";
  }
  READING_KINDS.forEach((kind) => {
    const documentItem = documents.get(kind);
    if (!documentItem) return;
    const tab = document.createElement("button");
    tab.type = "button";
    tab.className = `reading-tab${state.activeReadingKind === kind ? " active" : ""}`;
    tab.textContent = documentItem.title;
    tab.setAttribute("role", "tab");
    tab.setAttribute("aria-selected", String(state.activeReadingKind === kind));
    tab.disabled = !documentItem.available;
    tab.addEventListener("click", () => { state.activeReadingKind = kind; renderReading(); });
    nav.append(tab);
  });
  const active = documents.get(state.activeReadingKind);
  const body = overrideBody ?? active?.body ?? "";
  // The rendered view is layout; the copy must round-trip the original text.
  state.activeReadingBody = body;
  renderReadingBody($("#readingContent"), body, state.activeReadingKind);
  $("#copyReadingButton").disabled = !active?.available && !overrideBody;
  $("#readingGenerateButton").disabled = !activeSegments().length || !state.config.ai_available;
  $("#readingGenerateButton").title = state.config.ai_available ? "依字幕生成六種簡介與摘要" : AI_KEY_HINT;
  renderReadingStatus();
  renderReadingVersions();
}

async function generateReading() {
  if (!state.video) return;
  if (!activeSegments().length) return notify("請先匯入或轉錄字幕");
  if (!state.config.ai_available) return notify(AI_KEY_HINT);
  try {
    await startVideoJob("summarize");
    notify("已在背景生成簡介與摘要；完成後「閱讀」會顯示最新內容");
  } catch (error) { notify(error.message); }
}

/** Capture one frame and remember the moment it came from (G10).
 *
 * The snapshot is what the preview, the time badge and the next question all
 * refer to, so playback keeps running without silently moving the context.
 */
function captureFrame() {
  const player = $("#videoPlayer");
  if (player.hidden || !player.videoWidth || player.readyState < 2) throw new Error("影片畫面尚未載入");
  const canvas = $("#askFramePreview");
  const scale = Math.min(1, 640 / player.videoWidth);
  canvas.width = Math.max(1, Math.round(player.videoWidth * scale));
  canvas.height = Math.max(1, Math.round(player.videoHeight * scale));
  canvas.getContext("2d").drawImage(player, 0, 0, canvas.width, canvas.height);
  const dataUrl = canvas.toDataURL("image/jpeg", 0.7);
  const timeMs = Math.max(0, Math.floor((player.currentTime || 0) * 1000));
  state.askSnapshot = {
    videoId: state.video?.id || "",
    timeMs,
    dataUrl,
  };
  // The moment the frame came from is fixed on its own. Removing the picture
  // later does not move the time, so the question still refers to what the
  // viewer was looking at.
  state.askFixedTimeMs = timeMs;
  state.askFixedTimeVideoId = state.video?.id || "";
  $("#askFrameAttachment").hidden = false;
  $("#includeFrameInput").checked = true;
  updateAskTimeBadge();
  return dataUrl;
}

/** Drop the snapshot and go back to following the playhead. */
function clearAskSnapshot() {
  state.askSnapshot = null;
  $("#askFrameAttachment").hidden = true;
  $("#includeFrameInput").checked = false;
  updateAskTimeBadge();
}

/** The snapshot that belongs to the video on screen, if there is one. */
function currentAskSnapshot() {
  const snapshot = state.askSnapshot;
  return snapshot && snapshot.videoId === state.video?.id ? snapshot : null;
}

/** The moment the question refers to, fixed or taken from the playhead. */
function askFixedTime() {
  const videoId = state.askFixedTimeVideoId;
  if (!videoId || videoId !== state.video?.id) return null;
  const timeMs = Number(state.askFixedTimeMs);
  return Number.isFinite(timeMs) && timeMs >= 0 ? timeMs : null;
}

/** Let the context follow the playhead again. */
function clearAskFixedTime() {
  state.askFixedTimeMs = null;
  state.askFixedTimeVideoId = "";
  updateAskTimeBadge();
}

function askSnapshotTimeMs() {
  const fixed = askFixedTime();
  if (fixed !== null) return fixed;
  return Math.max(0, Math.floor(($("#videoPlayer").currentTime || 0) * 1000));
}

function updateAskTimeBadge() {
  const fixed = askFixedTime();
  const timeMs = fixed !== null ? fixed : ($("#videoPlayer").currentTime || 0) * 1000;
  const badge = $("#askTimeBadge");
  badge.textContent = fixed !== null ? `固定 ${formatTime(timeMs)}` : formatTime(timeMs);
  badge.title = fixed !== null
    ? "點一下回到固定的時間"
    : "跟著目前播放時間；擷取畫面後會固定在該時間";
  badge.disabled = fixed === null;
  const reset = $("#askResetTimeButton");
  if (reset) reset.hidden = fixed === null;
}

async function updateVideo(values, successMessage = "已儲存") {
  if (!state.video) return;
  try {
    const result = await request(`/api/videos/${state.video.id}`, {
      method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(values),
    });
    state.video = { ...state.video, ...result.video };
    renderVideoNav();
    if (successMessage) notify(successMessage);
    return result.video;
  } catch (error) { notify(error.message); throw error; }
}

const LEXICON_SOURCE_LIMIT = 120;
const LIBRARY_SELECTION_KEY = "vidora:library-selection";

function readLibrarySelection() {
  try {
    const raw = window.localStorage.getItem(LIBRARY_SELECTION_KEY);
    const parsed = raw ? JSON.parse(raw) : null;
    if (!parsed || typeof parsed !== "object") return null;
    return {
      videoId: typeof parsed.videoId === "string" ? parsed.videoId : "",
      folderId: typeof parsed.folderId === "string" ? parsed.folderId : "",
      archived: Boolean(parsed.archived),
    };
  } catch (_) {
    return null;
  }
}

function saveLibrarySelection() {
  try {
    window.localStorage.setItem(LIBRARY_SELECTION_KEY, JSON.stringify({
      videoId: state.video?.id || "",
      folderId: state.currentFolderId || "",
      archived: Boolean(state.archived),
    }));
  } catch (_) { /* private mode must not break the library */ }
}

async function restoreLibrarySelection() {
  const saved = readLibrarySelection();
  if (!saved) return false;
  state.archived = saved.archived;
  state.currentFolderId = saved.folderId || null;
  try {
    await refreshVideos(saved.videoId || undefined);
    return true;
  } catch (_) {
    return false;
  }
}

const REVISION_KIND_LABELS = {
  legacy: "升級前字幕", archived: "被取代的字幕",
  manual_batch: "批次校正前", replace: "重新匯入前", retranslate: "重新翻譯前",
  edit: "手動修改前", "source-switch": "更換來源前",
  transcription_correction: "轉錄校正前", migration: "遷移時保留",
};

/** The reason is more specific than the kind, so it wins when both exist. */
function revisionLabel(revision) {
  return REVISION_KIND_LABELS[revision?.reason]
    || REVISION_KIND_LABELS[revision?.kind]
    || revision?.kind || revision?.revision || "字幕版本";
}

function batchOperations() {
  const operations = [];
  const find = $("#batchFind").value;
  const field = $("#batchField").value || "both";
  if (find || $("#batchRegex").checked) {
    operations.push({
      type: "replace",
      find,
      replace: $("#batchReplace").value,
      field,
      case_sensitive: $("#batchCaseSensitive").checked,
      regex: $("#batchRegex").checked,
    });
    const limit = Number($("#batchLimit").value || 0);
    if (limit > 0) operations[0].limit = limit;
  }
  if ($("#batchStripLineBreaks").checked) {
    // Some subtitle files keep the literal two-character "\N" instead of a line
    // break; removing it is a plain literal replacement, never a regex.
    operations.push({
      type: "replace", find: "\\N", replace: "", field, case_sensitive: true,
    });
  }
  return operations;
}

function batchStatus(message) {
  $("#batchEditStatus").textContent = message;
}

function renderBatchPreview(result, title) {
  const list = $("#batchPreviewList");
  list.replaceChildren();
  const heading = document.createElement("p");
  heading.className = "batch-preview-heading";
  heading.textContent = title;
  list.append(heading);
  (result?.segments || []).slice(0, 20).forEach((segment) => {
    const row = document.createElement("div");
    row.className = "batch-preview-row";
    const time = document.createElement("span");
    time.className = "batch-preview-time";
    time.textContent = formatTime(segment.start_ms);
    const text = document.createElement("span");
    text.className = "batch-preview-text";
    const preview = [segment.source_text, segment.translated_text].filter(Boolean).join(" / ") || "（空白字幕）";
    text.textContent = speakerText(preview, segment.speaker);
    row.append(time, text);
    list.append(row);
  });
  if (!(result?.segments || []).length) {
    const empty = document.createElement("p");
    empty.className = "job-center-empty";
    empty.textContent = "這個版本沒有字幕內容。";
    list.append(empty);
  }
}

function openSubtitleEditor(opener = $("#subtitleEditorButton")) {
  if (!state.video) return notify("請先開啟影片");
  state.editingSegmentId = null;
  state.editingTranslationCueId = null;
  state.splittingTranslationCueId = null;
  $("#transcriptSearch").value = "";
  renderTranscript();
  openDialogById("#subtitleEditorDialog", opener);
}

function openBatchEdit(opener = $("#batchEditButton")) {
  if (!state.video) return notify("請先開啟影片");
  $("#batchPreviewList").replaceChildren();
  batchStatus(`目前字幕修訂 r${state.video.current_subtitle_revision ?? 0}；套用後會保留舊版本。`);
  openDialogById("#batchEditDialog", opener);
  $("#batchFind").focus();
}

function batchRequired() {
  if (batchOperations().length) return true;
  batchStatus("請先輸入要搜尋的文字，或勾選「移除字面 \\N」。");
  return false;
}

async function previewBatchEdit() {
  if (!state.video) return;
  if (!batchRequired()) return;
  try {
    const result = await request(`/api/videos/${state.video.id}/subtitles/preview`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        operations: batchOperations(),
        base_revision: state.video.current_subtitle_revision ?? 0,
      }),
    });
    renderBatchPreview(result, result.summary || "沒有需要變更的內容。");
    batchStatus(result.conflict
      ? `字幕已被其他分頁更新（目前 r${result.revision}），套用前請重新載入。`
      : `預覽完成：${result.summary || "沒有需要變更的內容。"}`);
  } catch (error) {
    batchStatus(error.message);
  }
}

async function applyBatchEdit() {
  if (!state.video) return;
  if (!batchRequired()) return;
  try {
    const result = await request(`/api/videos/${state.video.id}/subtitles`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        operations: batchOperations(),
        base_revision: state.video.current_subtitle_revision ?? 0,
      }),
    });
    if (!result.applied) {
      batchStatus("沒有需要變更的內容。");
      return;
    }
    state.video = {
      ...state.video,
      segments: result.segments,
      translation_cues: Array.isArray(result.translation_cues)
        ? result.translation_cues : state.video.translation_cues,
      segment_count: result.segments.length,
      current_subtitle_revision: result.revision,
    };
    renderTranscript();
    renderCurrentCaption();
    renderVideoMeta();
    renderBatchPreview(result, `已套用：${result.summary}`);
    batchStatus(`已建立修訂 r${result.revision}，舊版本仍保留在「版本」清單。`);
    notify(`批次校正完成：${result.summary}`);
  } catch (error) {
    batchStatus(error.message);
  }
}

/** One cue edit (merge or delete) as its own subtitle revision. */
async function applyCueOperations(operations, description, targetVideoId = null) {
  if (!state.video) return null;
  const videoId = targetVideoId || state.video.id;
  if (state.video.id !== videoId) return null;
  try {
    const result = await request(`/api/videos/${videoId}/subtitles`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        operations, base_revision: state.video.current_subtitle_revision ?? 0,
      }),
    });
    if (!result.applied) {
      notify("沒有需要變更的內容");
      return result;
    }
    // A slow response must not overwrite the video the user opened meanwhile.
    if (state.video?.id !== videoId) return result;
    state.video = {
      ...state.video,
      segments: result.segments,
      translation_cues: Array.isArray(result.translation_cues)
        ? result.translation_cues : state.video.translation_cues,
      segment_count: result.segments.length,
      current_subtitle_revision: result.revision,
    };
    // The edited cue can be gone after a merge or a delete.
    state.editingSegmentId = null;
    renderTranscript();
    renderCurrentCaption();
    renderVideoMeta();
    notify(`${description}：${result.summary}（修訂 r${result.revision}，可從「版本」對照）`);
    return result;
  } catch (error) {
    notify(error.message);
    return null;
  }
}

const AUTO_SPLIT_MARKER_PREFIX = "vidora:auto-split:";
const AUTO_SPLIT_MAX_MS = 7000;
const AUTO_SPLIT_MAX_WIDTH = 68;
const autoSplitInFlight = new Set();

function autoSplitHandled(videoId) {
  try {
    return window.localStorage.getItem(AUTO_SPLIT_MARKER_PREFIX + videoId) === "1";
  } catch (_) {
    return false;
  }
}

function markAutoSplitHandled(videoId) {
  try {
    window.localStorage.setItem(AUTO_SPLIT_MARKER_PREFIX + videoId, "1");
  } catch (_) { /* private mode must not break subtitle rendering */ }
}

function clearAutoSplitHandled(videoId) {
  try {
    window.localStorage.removeItem(AUTO_SPLIT_MARKER_PREFIX + videoId);
  } catch (_) { /* private mode must not break subtitle import */ }
}

/** Approximate visible width so a CJK cue is not mistaken for a short one. */
function subtitleVisibleWidth(text) {
  let total = 0;
  for (const char of String(text ?? "")) {
    if (/\s/u.test(char)) continue;
    total += /[\u2e80-\u9fff\uf900-\ufaff\ufe30-\ufe4f\uff00-\uffef]|[\u{20000}-\u{3fffd}]/u.test(char) ? 2 : 1;
  }
  return total;
}

function hasSentenceBreak(text) {
  const value = String(text ?? "").trim();
  return /[。！？!?…；;](?=\s*\S)/u.test(value)
    || /[.!?](?=\s+["“'「『（(]?[A-Z0-9])/u.test(value)
    || /\n\s*\S/u.test(value);
}

function hasLongSubtitleCue(segments) {
  return (segments || []).some((segment) => {
    const duration = Number(segment.end_ms) - Number(segment.start_ms);
    return (Number.isFinite(duration) && duration > AUTO_SPLIT_MAX_MS)
      || subtitleVisibleWidth(segment.source_text) > AUTO_SPLIT_MAX_WIDTH
      || subtitleVisibleWidth(segment.translated_text) > AUTO_SPLIT_MAX_WIDTH
      || hasSentenceBreak(segment.source_text)
      || hasSentenceBreak(segment.translated_text);
  });
}

function subtitleJobActive() {
  return Boolean(state.currentJob && ["queued", "running"].includes(state.currentJob.status));
}

/** Split paragraph-length cues into sentence-sized ones as one revision. */
async function splitLongCues() {
  if (!state.video) return notify("請先開啟影片");
  const videoId = state.video.id;
  const operations = [{ type: "split_long" }];
  try {
    const preview = await request(`/api/videos/${videoId}/subtitles/preview`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        operations,
        base_revision: state.video.current_subtitle_revision ?? 0,
      }),
    });
    if (state.video?.id !== videoId) return;
    if (preview.conflict) {
      notify(`字幕已被其他分頁更新（目前 r${preview.revision}），請重新載入後再試`);
      return;
    }
    const change = (preview.changes || []).find((item) => item.type === "split_long");
    if (!change || !change.pieces) {
      markAutoSplitHandled(videoId);
      notify("目前字幕都已是短句");
      return;
    }
    const message = `要把 ${change.before} 段字幕切成 ${change.after} 段短句嗎？\n`
      + "會保留舊版本，可從「版本」對照或回復。";
    if (!window.confirm(message)) return;
    const result = await applyCueOperations(operations, "已切成短句", videoId);
    if (result?.applied) markAutoSplitHandled(videoId);
  } catch (error) {
    notify(error.message);
  }
}

/**
 * Existing videos may still carry paragraph-sized cues.  Split them on first
 * open, without repeating after the user merges cues deliberately.
 */
async function autoSplitExistingSubtitles(videoId) {
  if (!videoId || autoSplitHandled(videoId) || autoSplitInFlight.has(videoId)) return;
  if (state.video?.id !== videoId || !hasLongSubtitleCue(state.video.segments)) return;
  if (subtitleJobActive()) return;
  autoSplitInFlight.add(videoId);
  const operations = [{ type: "split_long" }];
  try {
    const preview = await request(`/api/videos/${videoId}/subtitles/preview`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        operations,
        base_revision: state.video.current_subtitle_revision ?? 0,
      }),
    });
    if (state.video?.id !== videoId) return;
    if (preview.conflict) return;
    const change = (preview.changes || []).find((item) => item.type === "split_long");
    if (!change || !change.pieces) {
      markAutoSplitHandled(videoId);
      return;
    }
    if (subtitleJobActive()) return;
    const result = await applyCueOperations(operations, "已自動切成短句", videoId);
    if (result?.applied) markAutoSplitHandled(videoId);
  } catch (_) {
    // A background convenience must never prevent a video from opening.
  } finally {
    autoSplitInFlight.delete(videoId);
  }
}

async function openRevisions(opener = $("#subtitleRevisionButton")) {
  if (!state.video) return notify("請先開啟影片");
  $("#revisionList").replaceChildren();
  $("#revisionCurrent").textContent = `目前修訂 r${state.video.current_subtitle_revision ?? 0}`;
  openDialogById("#revisionDialog", opener);
  try {
    const payload = await request(`/api/videos/${state.video.id}/subtitle-revisions`);
    state.subtitleRevisions = payload.revisions || [];
    $("#revisionCurrent").textContent = `目前修訂 r${payload.current_revision ?? 0}，共保留 ${state.subtitleRevisions.length} 個版本`;
    renderRevisions();
  } catch (error) {
    $("#revisionCurrent").textContent = error.message;
  }
}

function renderRevisions() {
  const list = $("#revisionList");
  list.replaceChildren();
  if (!state.subtitleRevisions.length) {
    const empty = document.createElement("p");
    empty.className = "job-center-empty";
    empty.textContent = "還沒有保留的字幕版本。";
    list.append(empty);
    return;
  }
  state.subtitleRevisions.forEach((revision) => {
    const row = document.createElement("article");
    row.className = "job-row";
    row.setAttribute("role", "listitem");
    const head = document.createElement("div");
    head.className = "job-row-head";
    const title = document.createElement("span");
    title.className = "job-row-title";
    title.textContent = `r${revision.revision} · ${revisionLabel(revision)}`;
    const meta = document.createElement("span");
    meta.className = "job-row-status";
    meta.textContent = `${revision.segment_count} 段 · ${formatRelativeDate(revision.created_at)}`;
    head.append(title, meta);
    const actions = document.createElement("div");
    actions.className = "job-row-actions";
    const view = document.createElement("button");
    view.type = "button";
    view.className = "text-button";
    view.textContent = "檢視內容";
    view.addEventListener("click", () => viewRevision(revision));
    actions.append(view);
    row.append(head, actions);
    list.append(row);
  });
}

async function viewRevision(revision) {
  try {
    const payload = await request(`/api/videos/${state.video.id}/subtitle-revisions/${revision.id}`);
    const version = payload.revision;
    if (!version) return notify("找不到這個字幕版本");
    closeDialogById("#revisionDialog");
    openBatchEdit();
    renderBatchPreview(
      { segments: version.segments, summary: "" },
      `r${version.revision} · ${revisionLabel(version)}（唯讀）`,
    );
    batchStatus("這是保留的舊版本內容，僅供對照；要回復請用批次校正重新套用。");
  } catch (error) {
    notify(error.message);
  }
}
const FALLBACK_LANGUAGES = [
  { id: "en", code: "en", label: "英文" },
  { id: "zh", code: "zh", label: "中文" },
  { id: "ja", code: "ja", label: "日文" },
  { id: "ko", code: "ko", label: "韓文" },
];

function languageCatalogue() {
  return state.languages.length ? state.languages : FALLBACK_LANGUAGES;
}

function languageEntry(languageId) {
  const wanted = String(languageId || "").toLocaleLowerCase();
  return languageCatalogue().find((entry) => entry.id.toLocaleLowerCase() === wanted) || null;
}

function languageLabel(languageId) {
  return languageEntry(languageId)?.label || String(languageId || "");
}

/* Two pickers share one catalogue and one `{mode, ids}` contract: the one in
   the add-video dialog (before a video exists) and the one in the video menu. */
const LANGUAGE_PICKERS = {
  import: {
    mode: "#importLanguageMode", select: "#transcriptionLanguageSelect",
    candidateRow: "#importLanguageCandidateRow", candidateList: "#importLanguageCandidateList",
    note: "#importLanguageNote",
    hint: "候選模式會請供應商自動偵測，再核對結果是否落在候選清單內。",
  },
  video: {
    mode: "#processingLanguageMode", select: "#processingLanguageSelect",
    candidateRow: "#languageCandidateRow", candidateList: "#languageCandidateList",
    note: "#languageDetectionNote", hint: "",
  },
};

function languagePicker(kind) {
  return LANGUAGE_PICKERS[kind] || LANGUAGE_PICKERS.video;
}

function renderLanguageOptions() {
  Object.values(LANGUAGE_PICKERS).forEach((picker) => {
    const select = $(picker.select);
    if (!select) return;
    const previous = select.value;
    select.replaceChildren();
    languageCatalogue().forEach((entry) => {
      const option = document.createElement("option");
      option.value = entry.id;
      option.textContent = entry.code === entry.id ? entry.label : `${entry.label} · ${entry.code}`;
      select.append(option);
    });
    if (previous && languageEntry(previous)) select.value = previous;
  });
}

function renderLanguagePicker(kind, selection = {}) {
  const picker = languagePicker(kind);
  const ids = Array.isArray(selection.ids) ? selection.ids : [];
  const mode = ["auto", "fixed", "candidates"].includes(selection.mode) ? selection.mode : "auto";
  const modeSelect = $(picker.mode);
  if (modeSelect) modeSelect.value = mode;
  const languageSelect = $(picker.select);
  if (languageSelect) {
    if (ids.length) languageSelect.value = ids[0];
    languageSelect.disabled = mode === "auto";
  }
  const candidateRow = $(picker.candidateRow);
  if (candidateRow) candidateRow.hidden = mode !== "candidates";
  const candidateList = $(picker.candidateList);
  if (candidateList) {
    candidateList.replaceChildren();
    ids.forEach((languageId) => {
      const chip = document.createElement("span");
      chip.className = "tag-chip";
      const label = document.createElement("span");
      label.textContent = languageLabel(languageId);
      const remove = document.createElement("button");
      remove.type = "button";
      remove.className = "tag-remove";
      remove.textContent = "×";
      remove.setAttribute("aria-label", `移除候選語言 ${languageLabel(languageId)}`);
      remove.addEventListener("click", () => chooseLanguageCandidate(kind, languageId));
      chip.append(label, remove);
      candidateList.append(chip);
    });
  }
  const note = $(picker.note);
  if (note) {
    const parts = [];
    if (selection.detected) parts.push(`上次偵測結果：${selection.detected_label || selection.detected}`);
    if (selection.mismatch) parts.push("偵測結果不在候選語言內，字幕以實際偵測結果為準。");
    if (mode === "candidates") parts.push(picker.hint);
    note.textContent = parts.filter(Boolean).join(" · ");
    note.hidden = !note.textContent;
  }
}

/** The current `{mode, ids}` value of one picker, ready for the API. */
function languageSelectionFrom(kind) {
  const picker = languagePicker(kind);
  const mode = $(picker.mode)?.value || "auto";
  if (mode === "fixed") {
    const chosen = $(picker.select)?.value;
    return { mode: "fixed", ids: chosen ? [chosen] : [] };
  }
  if (mode === "candidates") {
    const current = kind === "import" ? state.importLanguage : state.video?.language || {};
    return { mode: "candidates", ids: [...(current.ids || [])] };
  }
  return { mode: "auto", ids: [] };
}

function addImportLanguageCandidate() {
  const chosen = $("#transcriptionLanguageSelect")?.value;
  if (!chosen) return;
  const ids = state.importLanguage.ids || [];
  if (ids.includes(chosen)) return notify(`${languageLabel(chosen)}已在候選清單中`);
  if (ids.length >= (state.languageMaxCandidates || 4)) {
    return notify(`候選語言最多 ${state.languageMaxCandidates || 4} 種`);
  }
  state.importLanguage = { mode: "candidates", ids: [...ids, chosen] };
  $("#importLanguageMode").value = "candidates";
  renderLanguagePicker("import", state.importLanguage);
}

function chooseLanguageCandidate(kind, languageId) {
  if (kind === "import") {
    state.importLanguage = {
      mode: "candidates",
      ids: (state.importLanguage.ids || []).filter((item) => item !== languageId),
    };
    renderLanguagePicker(kind, state.importLanguage);
    return;
  }
  const ids = (state.video?.language?.ids || []).filter((item) => item !== languageId);
  saveLanguageSelection(ids.length ? ids : null);
}

function renderLanguageSelection() {
  renderLanguagePicker("video", state.video?.language || {});
}

/** The same rules the server applies, so a bad selection never leaves the page. */
function validateLanguageSelection(selection, maxCandidates = null) {
  const limit = maxCandidates || state.languageMaxCandidates || 4;
  if (selection.mode === "auto") return { mode: "auto", ids: [] };
  if (selection.mode === "fixed") {
    if (selection.ids.length !== 1) throw new Error("指定單一語言時必須選擇一種語言。");
    return selection;
  }
  if (selection.ids.length < 2) throw new Error("候選語言至少需要兩種。");
  if (selection.ids.length > limit) throw new Error(`候選語言最多 ${limit} 種。`);
  return selection;
}

/** A validated `{mode, ids}` for one picker, or null after telling the user why. */
function checkedLanguageSelection(kind) {
  try {
    return validateLanguageSelection(languageSelectionFrom(kind));
  } catch (error) {
    notify(error.message);
    return null;
  }
}

async function saveLanguageSelection(candidates = null) {
  if (!state.video) return;
  const mode = $("#processingLanguageMode")?.value || "auto";
  let ids = [];
  if (mode === "fixed") ids = [$("#processingLanguageSelect")?.value].filter(Boolean);
  else if (mode === "candidates") ids = candidates ?? (state.video.language?.ids || []);
  try {
    const payload = await request(`/api/videos/${state.video.id}/language`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mode, ids }),
    });
    state.video = { ...state.video, language: payload.video.language };
    renderLanguageSelection();
    notify(mode === "auto" ? "已改為自動偵測語言"
      : mode === "fixed" ? `已指定${languageLabel(ids[0])}`
      : `已設定 ${ids.length} 種候選語言`);
  } catch (error) {
    notify(error.message);
    renderLanguageSelection();
  }
}

function addLanguageCandidate() {
  const current = state.video?.language?.ids || [];
  const chosen = $("#processingLanguageSelect")?.value;
  if (!chosen) return;
  if (current.includes(chosen)) return notify(`${languageLabel(chosen)}已在候選清單中`);
  if (current.length >= (state.languageMaxCandidates || 4)) {
    return notify(`候選語言最多 ${state.languageMaxCandidates || 4} 種`);
  }
  saveLanguageSelection([...current, chosen]);
}
function lexiconEntries() {
  return state.lexicon.entries || [];
}

async function openLexicon() {
  openDialogById("#lexiconDialog", $("#openLexiconButton"));
  $("#lexiconStatus").textContent = "載入中…";
  try {
    state.lexicon = await request("/api/lexicon");
    renderLexicon("詞庫載入完成。");
  } catch (error) {
    $("#lexiconStatus").textContent = `無法載入詞庫：${error.message}`;
  }
}

function renderLexicon(message = "") {
  const list = $("#lexiconList");
  list.replaceChildren();
  lexiconEntries().forEach((entry, index) => {
    const row = document.createElement("div");
    row.className = "lexicon-row";
    row.setAttribute("role", "listitem");
    const source = document.createElement("span");
    source.className = "lexicon-source";
    source.textContent = entry.source;
    const target = document.createElement("span");
    target.className = "lexicon-target";
    target.textContent = entry.target;
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "tag-remove";
    remove.textContent = "×";
    remove.setAttribute("aria-label", `移除詞彙 ${entry.source}`);
    remove.addEventListener("click", () => {
      state.lexicon.entries.splice(index, 1);
      renderLexicon(`已移除「${entry.source}」，記得儲存。`);
    });
    row.append(source, target, remove);
    list.append(row);
  });
  if (!lexiconEntries().length) {
    const empty = document.createElement("p");
    empty.className = "job-center-empty";
    empty.textContent = "詞庫還是空的，新增術語後翻譯會優先採用。";
    list.append(empty);
  }
  const limit = state.lexicon.limit || 500;
  const sourceLimit = state.lexicon.max_source_length || LEXICON_SOURCE_LIMIT;
  $("#lexiconStatus").textContent = message || `共 ${lexiconEntries().length}／${limit} 筆，原文最多 ${sourceLimit} 個字元。`;
}

function addLexiconEntry() {
  const source = collapseSpaces($("#lexiconSource").value).slice(0, LEXICON_SOURCE_LIMIT);
  const target = collapseSpaces($("#lexiconTarget").value).slice(0, LEXICON_SOURCE_LIMIT);
  if (!source || !target) return notify("請輸入原文與對應譯名");
  const entries = lexiconEntries();
  if (entries.length >= (state.lexicon.limit || 500)) return notify("詞庫已達數量上限");
  const existing = entries.findIndex((entry) => entry.source.toLocaleLowerCase() === source.toLocaleLowerCase());
  if (existing >= 0) {
    // Keep the wording the account already uses and only change the translation.
    entries[existing] = { ...entries[existing], target };
  } else {
    entries.push({ source, target, note: "" });
  }
  entries.sort((left, right) => left.source.localeCompare(right.source, "zh-Hant"));
  $("#lexiconSource").value = "";
  $("#lexiconTarget").value = "";
  renderLexicon(existing >= 0 ? `已更新「${source}」，記得儲存。` : `已新增「${source}」，記得儲存。`);
}

async function saveLexicon() {
  try {
    state.lexicon = await request("/api/lexicon", {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ entries: lexiconEntries(), revision: state.lexicon.revision ?? 0 }),
    });
    renderLexicon(`詞庫已儲存，共 ${lexiconEntries().length} 筆。`);
    notify("翻譯術語已儲存");
  } catch (error) {
    notify(error.message);
    try {
      state.lexicon = await request("/api/lexicon");
      renderLexicon("詞庫已被其他分頁更新，已重新載入。");
    } catch (_) { /* keep the local copy visible */ }
  }
}

const CORRECTION_FIELD_LIMIT = 120;

function correctionRules() {
  return state.correctionLexicon.entries || [];
}

function sortCorrectionRules() {
  // The server orders the same way (SQLite binary collation), so a draft and a
  // reloaded copy always read in the same order.
  state.correctionLexicon.entries.sort((left, right) => (
    left.source < right.source ? -1 : left.source > right.source ? 1 : 0
  ));
}

async function openCorrectionLexicon() {
  openDialogById("#correctionLexiconDialog", $("#openCorrectionLexiconButton"));
  $("#discardCorrectionDraftButton").hidden = true;
  $("#correctionLexiconStatus").textContent = "載入中…";
  try {
    state.correctionLexicon = { ...(await request("/api/correction-lexicon")), dirty: false };
    renderCorrectionLexicon("詞庫載入完成。");
  } catch (error) {
    $("#correctionLexiconStatus").textContent = `無法載入轉錄校正詞庫：${error.message}`;
  }
}

function renderCorrectionLexicon(message = "") {
  const list = $("#correctionLexiconList");
  list.replaceChildren();
  correctionRules().forEach((rule, index) => {
    const row = document.createElement("div");
    row.className = "lexicon-row";
    row.setAttribute("role", "listitem");
    const source = document.createElement("button");
    source.type = "button";
    source.className = "lexicon-source correction-rule-edit";
    source.textContent = rule.source;
    source.title = "載入到上方欄位修改";
    source.addEventListener("click", () => {
      $("#correctionSource").value = rule.source;
      $("#correctionTarget").value = rule.target;
      $("#correctionSource").focus();
      setCorrectionStatus(`正在編輯「${rule.source}」，按「新增」會用新內容取代。`);
    });
    const arrow = document.createElement("span");
    arrow.className = "correction-rule-arrow";
    arrow.textContent = "→";
    const target = document.createElement("span");
    target.className = "lexicon-target";
    target.textContent = rule.target;
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "tag-remove";
    remove.textContent = "×";
    remove.setAttribute("aria-label", `移除規則 ${rule.source}`);
    remove.addEventListener("click", () => {
      state.correctionLexicon.entries.splice(index, 1);
      state.correctionLexicon.dirty = true;
      $("#discardCorrectionDraftButton").hidden = false;
      renderCorrectionLexicon(`已移除「${rule.source}」，記得儲存。`);
    });
    row.append(source, arrow, target, remove);
    list.append(row);
  });
  if (!correctionRules().length) {
    const empty = document.createElement("p");
    empty.className = "job-center-empty";
    empty.textContent = "還沒有校正規則；新增後只影響之後的轉錄工作。";
    list.append(empty);
  }
  const limit = state.correctionLexicon.limit || 200;
  const fieldLimit = state.correctionLexicon.max_field_length || CORRECTION_FIELD_LIMIT;
  setCorrectionStatus(message || `共 ${correctionRules().length}／${limit} 組，每個欄位最多 ${fieldLimit} 個字元。`
    + "比對分辨英文大小寫、英數底線需完整符合、長詞優先，且只替換一次不連鎖。");
}

function setCorrectionStatus(message) {
  $("#correctionLexiconStatus").textContent = message;
}

function addCorrectionRule() {
  const source = collapseSpaces($("#correctionSource").value).slice(0, CORRECTION_FIELD_LIMIT);
  const target = collapseSpaces($("#correctionTarget").value).slice(0, CORRECTION_FIELD_LIMIT);
  if (!source || !target) return notify("請輸入辨識原文與校正後的寫法");
  const rules = correctionRules();
  // Case matters, so only an identical source replaces an existing rule.
  const existing = rules.findIndex((rule) => rule.source === source);
  if (existing < 0 && rules.length >= (state.correctionLexicon.limit || 200)) {
    return notify("校正詞庫已達數量上限");
  }
  if (existing >= 0) {
    rules[existing] = { ...rules[existing], target };
  } else {
    rules.push({ source, target, note: "" });
  }
  sortCorrectionRules();
  state.correctionLexicon.dirty = true;
  $("#discardCorrectionDraftButton").hidden = false;
  $("#correctionSource").value = "";
  $("#correctionTarget").value = "";
  renderCorrectionLexicon(existing >= 0 ? `已更新「${source}」，記得儲存。` : `已新增「${source}」，記得儲存。`);
}

async function saveCorrectionLexicon() {
  try {
    const saved = await request("/api/correction-lexicon", {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        entries: correctionRules(), revision: state.correctionLexicon.revision ?? 0,
      }),
    });
    state.correctionLexicon = { ...saved, dirty: false };
    $("#discardCorrectionDraftButton").hidden = true;
    renderCorrectionLexicon(`規則已儲存，共 ${correctionRules().length} 組；之後開始的轉錄工作會使用這個版本。`);
    notify("轉錄校正詞庫已儲存");
  } catch (error) {
    // Keep the draft: the other tab's rules are readable, but nothing is lost.
    state.correctionLexicon.dirty = true;
    $("#discardCorrectionDraftButton").hidden = false;
    setCorrectionStatus(`儲存失敗：${error.message} 你的草稿仍保留在畫面上；可先「放棄未儲存的變更」重新載入遠端版本。`);
    notify(error.message);
  }
}

async function discardCorrectionDraft() {
  $("#correctionSource").value = "";
  $("#correctionTarget").value = "";
  try {
    state.correctionLexicon = { ...(await request("/api/correction-lexicon")), dirty: false };
    $("#discardCorrectionDraftButton").hidden = true;
    renderCorrectionLexicon("已重新載入遠端版本。");
  } catch (error) {
    setCorrectionStatus(`無法載入遠端版本：${error.message}`);
  }
}

function closeCorrectionLexicon() {
  if (state.correctionLexicon.dirty
    && !window.confirm("轉錄校正詞庫有未儲存的變更，要放棄嗎？")) return;
  state.correctionLexicon.dirty = false;
  closeDialogById("#correctionLexiconDialog");
}

const JOB_KIND_LABELS = {
  pipeline: "匯入與處理",
  transcribe: "轉錄",
  translate: "翻譯",
  translate_preview: "候選翻譯",
  summarize: "簡介與摘要",
  refetch: "重新取得影片",
  export: "輸出字幕影片",
  embed: "字幕副本影片",
};
const JOB_STATUS_LABELS = {
  queued: "排隊中",
  running: "處理中",
  completed: "已完成",
  failed: "失敗",
  cancelled: "已取消",
};

function jobKindLabel(kind) {
  return JOB_KIND_LABELS[kind] || kind || "工作";
}

function jobStatusLabel(status) {
  return JOB_STATUS_LABELS[status] || status || "未知";
}

/**
 * How long a job has been running (or took, once finished) as MM:SS.
 * Queued jobs count from when they were queued; running and finished jobs
 * count from the moment a worker first picked them up.
 */
function jobElapsedText(job, now = Date.now()) {
  if (!job) return "";
  const started = Date.parse(job.started_at || job.created_at || "");
  if (Number.isNaN(started)) return "";
  const terminal = ["completed", "failed", "cancelled"].includes(job.status);
  const finished = terminal ? Date.parse(job.finished_at || "") : Number.NaN;
  const end = Number.isNaN(finished) ? now : finished;
  const label = terminal
    ? "耗時"
    : job.status === "queued" && !job.started_at ? "已等待" : "已執行";
  return `${label} ${formatElapsed(Math.max(0, end - started))}`;
}

function elapsedLabelNode(job, className = "job-row-elapsed") {
  const node = document.createElement("span");
  node.className = `elapsed-label ${className}`;
  node.dataset.jobElapsed = job.id;
  node.textContent = jobElapsedText(job);
  return node;
}

/** Every rendered elapsed label, whether in the job list or under the player. */
function elapsedLabelNodes() {
  return [$("#jobCenterList"), $("#processingStep")]
    .filter((root) => root && typeof root.querySelectorAll === "function")
    .flatMap((root) => [...root.querySelectorAll(".elapsed-label")]);
}

/** Keep MM:SS labels moving without re-fetching the job list every second. */
function tickElapsedLabels() {
  if (!state.currentJob && !state.jobCenterTimer) return;
  const nodes = elapsedLabelNodes();
  nodes.forEach((node) => {
    const id = node.dataset.jobElapsed;
    // The notice above the player holds the freshest data for the open video.
    const job = state.currentJob?.id === id
      ? state.currentJob
      : state.jobs.find((item) => item.id === id) || null;
    const text = jobElapsedText(job);
    if (text && node.textContent !== text) node.textContent = text;
  });
}

async function openJobCenter() {
  openDialogById("#jobCenterDialog", $("#openJobCenterButton"));
  await refreshJobs();
  clearInterval(state.jobCenterTimer);
  state.jobCenterTimer = setInterval(refreshJobs, 3000);
}

function closeJobCenter() {
  clearInterval(state.jobCenterTimer);
  state.jobCenterTimer = null;
  closeDialogById("#jobCenterDialog");
}

async function refreshJobs() {
  try {
    const payload = await request("/api/jobs");
    state.jobs = payload.jobs || [];
  } catch (error) {
    $("#jobCenterNote").textContent = `無法載入工作：${error.message}`;
    return;
  }
  renderJobs();
  updateJobBadge();
}

async function refreshJobBadge() {
  try {
    const payload = await request("/api/jobs?active=1");
    updateJobBadge(payload.jobs || []);
  } catch (_) { /* the badge is optional */ }
}

function updateJobBadge(activeJobs = null) {
  const active = (activeJobs || state.jobs).filter((job) => ["queued", "running"].includes(job.status));
  const badge = $("#activeJobBadge");
  badge.hidden = !active.length;
  badge.textContent = active.length ? `${active.length} 進行中` : "";
}

function renderJobs() {
  const list = $("#jobCenterList");
  list.replaceChildren();
  const missing = [];
  if (!state.config.transcription_available) missing.push("轉錄");
  if (!state.config.ai_available) missing.push("翻譯與摘要");
  $("#jobCenterNote").textContent = missing.length
    ? `尚未設定 ${missing.join("、")}所需的服務金鑰，這些工作不會啟動；網址匯入仍可在背景下載。`
    : "工作會在頁面關閉後繼續執行；重新啟動服務後會從上一個完成的階段接續。";
  if (!state.jobs.length) {
    const empty = document.createElement("p");
    empty.className = "job-center-empty";
    empty.textContent = "目前沒有工作紀錄。";
    list.append(empty);
    return;
  }
  state.jobs.forEach((job) => {
    const row = document.createElement("article");
    row.className = `job-row ${job.status}`;
    row.setAttribute("role", "listitem");

    const head = document.createElement("div");
    head.className = "job-row-head";
    const title = document.createElement("span");
    title.className = "job-row-title";
    title.textContent = job.video_title || "（影片已刪除）";
    const status = document.createElement("span");
    status.className = "job-row-status";
    status.textContent = `${jobStatusLabel(job.status)} · ${jobKindLabel(job.kind)}`;
    head.append(title, status);

    const detail = document.createElement("p");
    detail.className = "job-row-detail";
    const progressParts = [
      job.step,
      `${job.progress}%`,
      job.attempt > 1 ? `第 ${job.attempt} 次執行` : "",
    ].filter(Boolean);
    detail.append(progressParts.join(" · "));
    const elapsed = elapsedLabelNode(job);
    if (elapsed.textContent) detail.append(detail.textContent ? " · " : "", elapsed);
    if (job.error) detail.append(detail.textContent ? " · " : "", job.error);

    const actions = document.createElement("div");
    actions.className = "job-row-actions";
    if (job.video_title) {
      const open = document.createElement("button");
      open.type = "button";
      open.className = "text-button";
      open.textContent = "開啟影片";
      open.addEventListener("click", () => {
        closeJobCenter();
        openVideo(job.video_id).catch((error) => notify(error.message));
      });
      actions.append(open);
    }
    if (job.result_asset_id && job.video_id) {
      const output = document.createElement("a");
      output.className = "text-button";
      output.href = `/api/videos/${job.video_id}/exports/${job.result_asset_id}`;
      output.textContent = "下載輸出檔";
      actions.append(output);
    }
    const copyId = job.checkpoint?.embed_video;
    if (job.kind === "embed" && copyId) {
      // A caption copy is a video of its own, so it is opened, not downloaded.
      const copy = document.createElement("button");
      copy.type = "button";
      copy.className = "text-button";
      copy.textContent = "開啟字幕副本";
      copy.addEventListener("click", () => {
        closeJobCenter();
        openVideo(copyId).catch((error) => notify(error.message));
      });
      actions.append(copy);
    }
    const previewId = job.kind === "translate_preview" ? job.checkpoint?.translation_preview_id : null;
    if (previewId && job.status === "completed") {
      const review = document.createElement("button");
      review.type = "button";
      review.className = "text-button";
      review.textContent = "檢視候選譯文";
      review.addEventListener("click", async () => {
        closeJobCenter();
        try {
          await openVideo(job.video_id);
          await openTranslationPreview(job.video_id, previewId, true);
        } catch (error) { notify(error.message); }
      });
      actions.append(review);
    }
    const log = document.createElement("a");
    log.className = "text-button";
    log.href = `/api/jobs/${job.id}/logs?download=1`;
    log.textContent = "下載日誌";
    actions.append(log);
    if (["queued", "running"].includes(job.status)) {
      const cancel = document.createElement("button");
      cancel.type = "button";
      cancel.className = "text-button";
      cancel.textContent = "取消";
      cancel.addEventListener("click", () => jobAction(job.id, "cancel"));
      actions.append(cancel);
    }
    if (["failed", "cancelled"].includes(job.status)) {
      const retry = document.createElement("button");
      retry.type = "button";
      retry.className = "text-button";
      retry.textContent = "重試";
      retry.addEventListener("click", () => jobAction(job.id, "retry"));
      actions.append(retry);
    }
    row.append(head, detail, actions);
    list.append(row);
  });
}

async function jobAction(jobId, action) {
  try {
    await request(`/api/jobs/${jobId}/${action}`, { method: "POST" });
    notify(action === "cancel" ? "已送出取消要求；工作會在下一個階段邊界停止" : "已重新排入工作");
    await refreshJobs();
    if (state.video) await refreshProcessingStatus();
  } catch (error) {
    notify(error.message);
  }
}

function renderProcessingStatus(job) {
  const notice = $("#processingNotice");
  const active = Boolean(job && ["queued", "running"].includes(job.status));
  notice.hidden = !job;
  notice.classList.toggle("failed", job?.status === "failed");
  notice.classList.toggle("completed", job?.status === "completed");
  notice.classList.toggle("cancelled", job?.status === "cancelled");
  const step = $("#processingStep");
  step.replaceChildren();
  if (job) {
    step.append(`${job.step} · ${job.progress}%`);
    const elapsed = elapsedLabelNode(job, "processing-elapsed");
    if (elapsed.textContent) step.append(" · ", elapsed);
  }
  $("#processingProgress").value = Number(job?.progress || 0);
  $("#processingError").textContent = job?.error || "";
  const aiUnavailable = !state.config.ai_available;
  const transcriptionUnavailable = !state.config.transcription_available;
  $("#processVideoButton").disabled = !state.video?.has_media || aiUnavailable || transcriptionUnavailable || active;
  $("#processVideoButton").title = transcriptionUnavailable
    ? TRANSCRIPTION_KEY_HINT
    : aiUnavailable
      ? AI_KEY_HINT
      : active ? "背景工作處理中" : "背景執行轉錄、翻譯與摘要，可離開頁面稍後查看";
  $("#transcribeFromMenuButton").disabled = !state.video?.has_media || active || transcriptionUnavailable;
  $("#transcribeButton").disabled = !state.video?.has_media || active || transcriptionUnavailable;
  $("#transcribeButton").title = transcriptionUnavailable ? TRANSCRIPTION_KEY_HINT : "需要 FFmpeg 與轉錄服務金鑰";
  $("#translateButton").disabled = !activeSegments().length || active || aiUnavailable;
  $("#translateButton").title = aiUnavailable ? AI_KEY_HINT : "";
  $("#translateMenuButton").disabled = !activeSegments().length || active || aiUnavailable;
  $("#translateMenuButton").title = aiUnavailable ? AI_KEY_HINT : "";
  $("#importTranscriptMenuButton").disabled = !state.video || active;
  $("#batchEditMenuButton").disabled = !activeSegments().length || active;
  $("#subtitleRevisionMenuButton").disabled = !state.video || active;
  $("#exportMenuButton").disabled = !state.video;
  $("#generateSummaryButton").disabled = !state.config.ai_available || !activeSegments().length;
  $("#refetchVideoButton").disabled = !state.video?.source_url || active;
  $("#embedCaptionsButton").disabled = !state.video?.has_media || !activeSegments().length || active;
  $("#deleteVideoButton").disabled = active;
}

async function refreshProcessingStatus() {
  const videoId = state.video?.id;
  if (!videoId || state.jobPolling) return;
  state.jobPolling = true;
  try {
    const payload = await request(`/api/videos/${videoId}/job`);
    if (state.video?.id !== videoId) return;
    const previous = state.currentJob;
    state.currentJob = payload.job;
    renderProcessingStatus(state.currentJob);
    const terminal = state.currentJob
      && ["completed", "failed", "cancelled"].includes(state.currentJob.status);
    const changedToTerminal = terminal && (
      previous?.id !== state.currentJob.id || ["queued", "running"].includes(previous?.status)
    );
    if (changedToTerminal && !state.refreshedJobIds.has(state.currentJob.id)) {
      state.refreshedJobIds.add(state.currentJob.id);
      await refreshVideos(videoId, { saveProgress: false });
      // An open reading dialog would otherwise keep showing the previous assets.
      if ($("#readingDialog").open && state.video?.id === videoId) await openReading();
      const previewId = state.currentJob.kind === "translate_preview"
        ? state.currentJob.checkpoint?.translation_preview_id : null;
      if (state.currentJob.status === "completed" && previewId) {
        await openTranslationPreview(videoId, previewId);
      }
    }
  } catch (_) { /* Polling errors should not interrupt playback. */ }
  finally { state.jobPolling = false; }
}

/** Which caption formats the current container can actually hold (G12). */
const CAPTION_FORMAT_LABELS = { srt: "SRT", vtt: "WebVTT", ass: "ASS" };
const CAPTION_LANGUAGE_LABELS = { original: "原文", translated: "中文", bilingual: "雙語" };
const CAPTION_CONTAINER_FORMATS = {
  ".mp4": ["srt"], ".m4v": ["srt"], ".mov": ["srt"], ".mkv": ["srt", "vtt", "ass"],
};
const CAPTION_OUTPUT_MODES = {
  embed: {
    title: "建立內嵌字幕副本",
    subtitle: "輸出成一部新的字幕影片，原影片不會被修改。",
    submit: "建立副本",
  },
  export: {
    title: "背景輸出字幕影片",
    subtitle: "把字幕寫進影片副本並在背景處理，成品可在「處理工作」下載。",
    submit: "開始輸出",
  },
};

function captionFormatSupport() {
  const extension = `.${(state.video?.filename || "").split(".").pop().toLowerCase()}`;
  return { extension, formats: CAPTION_CONTAINER_FORMATS[extension] || [] };
}

function captionLanguageDefault() {
  return activeCaptionLanguageDefault();
}

function openCaptionOutput(mode = "embed") {
  if (!state.video?.has_media) return notify("請先上傳影片");
  if (!activeSegments().length) return notify("請先匯入或轉錄字幕");
  state.captionOutputMode = CAPTION_OUTPUT_MODES[mode] ? mode : "embed";
  const config = CAPTION_OUTPUT_MODES[state.captionOutputMode];
  const support = captionFormatSupport();
  $("#captionOutputTitle").textContent = config.title;
  $("#captionOutputSubtitle").textContent = config.subtitle;
  $("#captionOutputSubmit").textContent = config.submit;
  $("#captionOutputLanguage").value = captionLanguageDefault();
  const formatSelect = $("#captionOutputFormat");
  formatSelect.replaceChildren();
  support.formats.forEach((value) => {
    const option = document.createElement("option");
    option.value = value;
    option.textContent = CAPTION_FORMAT_LABELS[value] || value;
    formatSelect.append(option);
  });
  const preferred = state.video.settings?.caption_format === "ass" ? "ass" : "srt";
  // Always land on a format the container can actually hold.
  formatSelect.value = support.formats.includes(preferred) ? preferred : (support.formats[0] || "");
  formatSelect.disabled = !support.formats.length;
  $("#captionOutputSubmit").disabled = !support.formats.length;
  renderCaptionOutputNote();
  openDialogById("#captionOutputDialog", state.captionOutputMode === "export" ? $("#exportCaptionsJobButton") : $("#embedCaptionsButton"));
}

function renderCaptionOutputNote() {
  const support = captionFormatSupport();
  const parts = [];
  if (!support.formats.length) {
    parts.push(`目前容器（${support.extension || "未知"}）不支援寫入字幕，支援 MP4、M4V、MOV 與 MKV。`);
  } else {
    parts.push("支援容器：MKV 可選 SRT、WebVTT、ASS；MP4、M4V 與 MOV 只支援 SRT。");
    const chosen = $("#captionOutputFormat").value;
    if (chosen && !support.formats.includes(chosen)) {
      parts.push(`${CAPTION_FORMAT_LABELS[chosen] || chosen} 不適用於這個容器，會改用 ${CAPTION_FORMAT_LABELS[support.formats[0]]}。`);
    } else if (support.formats.length === 1) {
      parts.push("這個容器只能輸出 SRT，ASS 樣式不會保留。");
    }
  }
  if (state.video?.settings?.caption_mode === "none") {
    parts.push("畫面字幕目前設為「無」，這裡的語言選擇只影響輸出檔。");
  }
  parts.push(state.captionOutputMode === "export"
    ? "影片本身不會被修改。"
    : "原影片會保留，副本是媒體庫中的另一部影片。");
  $("#captionOutputNote").textContent = parts.join(" ");
}

async function queueCaptionOutput(mode, format, language) {
  const support = captionFormatSupport();
  if (!support.formats.includes(format)) {
    notify(`這個影片容器只能輸出 ${support.formats.map((item) => CAPTION_FORMAT_LABELS[item]).join("、") || "不支援寫入字幕"}`);
    return null;
  }
  const label = CAPTION_LANGUAGE_LABELS[language] || language;
  try {
    const job = await startVideoJob(
      mode === "export" ? "export" : "embed", {},
      `&subtitle_format=${format}&language=${language}`,
    );
    notify(mode === "export"
      ? `已排入背景輸出（${label}${CAPTION_FORMAT_LABELS[format]}）；可在「處理工作」下載成品`
      : `已在背景建立${label}字幕副本；完成後可在「處理工作」開啟`);
    return job;
  } catch (error) {
    notify(error.message);
    return null;
  }
}

async function submitCaptionOutput() {
  const format = $("#captionOutputFormat").value;
  const language = $("#captionOutputLanguage").value;
  await queueCaptionOutput(state.captionOutputMode || "embed", format, language);
  closeDialogById("#captionOutputDialog");
}

async function startVideoProcessing() {
  if (!state.video?.has_media) return notify("請先上傳影片");
  if (!state.config.transcription_available) return notify(TRANSCRIPTION_KEY_HINT);
  if (!state.config.ai_available) return notify(AI_KEY_HINT);
  if (activeSegments().length && !window.confirm("重新處理會以新的轉錄取代現有字幕，再翻譯並產生摘要。要繼續嗎？")) return;
  const selection = checkedLanguageSelection("video");
  if (!selection) return;
  try {
    const result = await request(`/api/videos/${state.video.id}/process`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ language_selection: selection }),
    });
    state.currentJob = result.job;
    renderProcessingStatus(state.currentJob);
    notify("背景處理已開始；你可以離開頁面稍後回來查看");
  } catch (error) { notify(error.message); }
}

async function toggleFavorite() {
  if (!state.video) return;
  try {
    await updateVideo({ favorite: !state.video.favorite }, state.video.favorite ? "已從我的最愛移除" : "已加入我的最愛");
    $("#favoriteButton").textContent = state.video.favorite ? "★" : "☆";
    $("#favoriteButton").setAttribute("aria-pressed", String(state.video.favorite));
    $("#favoriteButton").title = state.video.favorite ? "移除我的最愛" : "加入我的最愛";
  } catch (_) { /* The shared updater reports the error. */ }
}

function schedulePlaybackProgress() {
  if (!state.video || $("#videoPlayer").hidden) return;
  clearTimeout(state.progressTimer);
  state.progressTimer = setTimeout(() => {
    persistPlaybackProgress();
  }, 1400);
}

function persistPlaybackProgress() {
  clearTimeout(state.progressTimer);
  const videoId = state.video?.id;
  const player = $("#videoPlayer");
  if (!videoId || player.hidden) return;
  const milliseconds = Math.max(0, Math.floor(player.currentTime * 1000));
  if (Math.abs(milliseconds - Number(state.video.last_played_ms || 0)) < 1000) return;
  state.video.last_played_ms = milliseconds;
  request(`/api/videos/${videoId}`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ last_played_ms: milliseconds }),
    }).then(() => renderVideoNav()).catch(() => {});
}

function cycleCaptionMode() {
  const modes = ["auto", "none", "original", "translated", "bilingual"];
  const select = $("#captionModeSelect");
  selectPlayerCaptionMode(modes[(modes.indexOf(select.value) + 1) % modes.length]);
}

function syncCaptionModeButtons() {
  document.querySelectorAll("[data-caption-mode]").forEach((button) => {
    const selected = button.dataset.captionMode === $("#captionModeSelect").value;
    button.setAttribute("aria-pressed", String(selected));
  });
}

/** The right dock hosts two tools; one at a time keeps the chat at full height. */
function selectDockTab(name) {
  const showStyle = name === "style";
  $("#assistantCard").hidden = showStyle;
  $("#settingsCard").hidden = !showStyle;
  [["#dockTabAsk", !showStyle], ["#dockTabStyle", showStyle]].forEach(([id, selected]) => {
    $(id).setAttribute("aria-selected", String(selected));
    $(id).tabIndex = selected ? 0 : -1;
  });
}

function toggleAskAiPanel(open = null, tab = "ask") {
  const studyView = $("#studyView");
  const shouldOpen = open === null ? studyView.classList.contains("assistant-collapsed") : Boolean(open);
  if (shouldOpen) {
    studyView.classList.remove("theater-mode");
    selectDockTab(tab);
  }
  studyView.classList.toggle("assistant-collapsed", !shouldOpen);
  document.body.classList.toggle("ask-ai-open", shouldOpen);
  $("#askAiToggleButton").setAttribute("aria-expanded", String(shouldOpen));
  $("#askAiToggleButton").title = shouldOpen ? "關閉 Ask AI" : "開啟 Ask AI";
  if (shouldOpen) {
    (tab === "style" ? $("#dockTabStyle") : $("#questionInput")).focus({ preventScroll: true });
  } else {
    // Closing the panel puts the focus back where the panel was opened, so a
    // keyboard user is never left in the middle of a hidden area.
    $("#askAiToggleButton").focus({ preventScroll: true });
  }
}

function toggleSidebar() {
  if (window.matchMedia("(max-width: 860px)").matches) {
    const expanded = document.body.classList.toggle("library-open");
    $("#mobileLibraryButton").setAttribute("aria-expanded", String(expanded));
    return;
  }
  const collapsed = document.body.classList.toggle("sidebar-collapsed");
  $("#sidebarToggleButton").setAttribute("aria-expanded", String(!collapsed));
  $("#sidebarToggleButton").setAttribute("aria-label", collapsed ? "展開媒體庫" : "收合媒體庫");
  $("#sidebarToggleButton").title = collapsed ? "展開媒體庫" : "收合媒體庫";
}

function renderChatPlaceholder(text, options = {}) {
  $("#chatMessages").replaceChildren();
  const welcome = document.createElement("div");
  welcome.className = "assistant-welcome";
  const icon = document.createElement("span");
  icon.textContent = "✳";
  const copy = document.createElement("p");
  copy.textContent = text;
  welcome.append(icon, copy);
  if (options.retry) {
    const retry = document.createElement("button");
    retry.type = "button";
    retry.className = "chat-retry-button";
    retry.textContent = "重新載入";
    retry.addEventListener("click", () => loadChatHistory(state.video?.id));
    welcome.append(retry);
  }
  $("#chatMessages").append(welcome);
  updateAskPanelDensity();
}

async function loadChatHistory(videoId) {
  let loaded = true;
  try {
    const payload = await request(`/api/videos/${videoId}/chat`);
    if (state.video?.id !== videoId) return;
    state.chatHistory = payload.messages || [];
  } catch (_) {
    // A failed load is not an empty conversation, and it must not look like one.
    loaded = false;
    state.chatHistory = [];
  }
  if (state.video?.id !== videoId) return;
  if (!loaded) {
    renderChatPlaceholder("這次對話載入失敗，請再試一次。", { retry: true });
    return;
  }
  if (!state.chatHistory.length) {
    renderChatPlaceholder(activeSegments().length
      ? "這部影片的字幕已就緒，試著問一個問題。"
      : "匯入字幕後，就可以開始詢問影片內容。");
    return;
  }
  $("#chatMessages").replaceChildren();
  state.chatHistory.forEach((message) => {
    addChatMessage(message.role, message.content, {
      sources: message.sources, webSources: message.web_sources,
      context: message.context, metadata: message.metadata,
    });
  });
}

async function clearChatHistory() {
  const videoId = state.video?.id;
  if (state.activeGenerationId) await stopGeneration();
  if (!videoId) return;
  // The server clears first. Only when it says so does the panel empty, so a
  // failed delete never looks like a conversation that is really gone.
  try {
    await request(`/api/videos/${videoId}/chat`, { method: "DELETE" });
  } catch (error) {
    notify(`清除失敗，這些對話仍然存在：${error.message}`);
    return;
  }
  state.chatHistory = [];
  state.chatToken += 1;
  renderChatPlaceholder(activeSegments().length
    ? "對話已清除。你可以重新詢問影片內容。"
    : "對話已清除。匯入字幕後，就可以開始詢問影片內容。");
  $("#questionInput").value = "";
}

function bindPanelResize(handle, onResize, reverseKeyboard = false) {
  let activePointer = null;
  handle.addEventListener("pointerdown", (event) => {
    if (event.button !== 0) return;
    event.preventDefault();
    activePointer = event.pointerId;
    handle.setPointerCapture(activePointer);
    document.body.classList.add("resizing-panel");
  });
  handle.addEventListener("pointermove", (event) => {
    if (event.pointerId === activePointer) onResize(event.clientX);
  });
  const finish = (event) => {
    if (event.pointerId !== activePointer) return;
    activePointer = null;
    document.body.classList.remove("resizing-panel");
  };
  handle.addEventListener("pointerup", finish);
  handle.addEventListener("pointercancel", finish);
  handle.addEventListener("keydown", (event) => {
    if (!["ArrowLeft", "ArrowRight"].includes(event.key)) return;
    event.preventDefault();
    const direction = event.key === "ArrowRight" ? 1 : -1;
    onResize(handle.getBoundingClientRect().left + direction * (reverseKeyboard ? -24 : 24));
  });
}

function changeVideoByOffset(offset) {
  const videos = visibleLibraryVideos();
  const index = videos.findIndex((video) => video.id === state.video?.id);
  const next = videos[index + offset];
  if (next) openVideo(next.id).catch((error) => notify(error.message));
}

const SEEK_STEPS = [5, 10, 20, 40];
const SEEK_ACCELERATION_MS = 1200;
const seekAcceleration = { key: "", count: 0, at: 0 };

function seekStep(key) {
  const now = Date.now();
  if (seekAcceleration.key !== key || now - seekAcceleration.at > SEEK_ACCELERATION_MS) {
    seekAcceleration.count = 0;
  }
  seekAcceleration.key = key;
  seekAcceleration.at = now;
  const step = SEEK_STEPS[Math.min(seekAcceleration.count, SEEK_STEPS.length - 1)];
  seekAcceleration.count += 1;
  return step;
}

function changePlaybackRate(delta) {
  const player = $("#videoPlayer");
  if (player.hidden) return;
  const rate = Math.min(3, Math.max(0.25, Math.round((player.playbackRate + delta) * 100) / 100));
  if (rate === player.playbackRate) return;
  player.playbackRate = rate;
  notify(`播放速度 ${rate}×`);
}

function handleShortcuts(event) {
  if (event.isComposing || event.defaultPrevented || $("#authGate").hidden === false) return;
  const target = event.target;
  const typing = target instanceof HTMLElement && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName));
  const key = event.key.toLowerCase();
  if ((event.metaKey || event.ctrlKey) && key === "b") {
    event.preventDefault(); toggleSidebar(); return;
  }
  if ((event.metaKey || event.ctrlKey) && key === "i") {
    event.preventDefault(); toggleAskAiPanel(); return;
  }
  if (typing) return;
  // A dialog owns the keyboard: it must not also play, seek or switch videos
  // behind the window the user is working in (G13).
  if (anyDialogOpen() && event.key !== "Escape") return;
  const player = $("#videoPlayer");
  if (event.code === "Space" && !player.hidden) { event.preventDefault(); player.paused ? player.play().catch(() => {}) : player.pause(); return; }
  if ((event.key === "ArrowLeft" || event.key === "ArrowRight") && !player.hidden) {
    event.preventDefault();
    const step = seekStep(event.key);
    const target = player.currentTime + (event.key === "ArrowRight" ? step : -step);
    const limit = Number.isFinite(player.duration) ? player.duration : target;
    player.currentTime = Math.min(limit, Math.max(0, target));
    return;
  }
  if (/^[0-9]$/.test(event.key) && !player.hidden && Number.isFinite(player.duration)) {
    player.currentTime = player.duration * Number(event.key) / 10; return;
  }
  if (event.key === "?" ) { openDialogById("#shortcutsDialog", $("#openShortcutsButton")); return; }
  if (key === "p") return changeVideoByOffset(-1);
  if (key === "n") return changeVideoByOffset(1);
  if (key === "c") return cycleCaptionMode();
  if (key === "r" && state.video) return reloadSubtitles();
  if (key === "m" && !player.hidden) { player.muted = !player.muted; return; }
  if (key === "f" && !player.hidden) {
    if (document.fullscreenElement) document.exitFullscreen?.(); else $("#playerWrap").requestFullscreen?.();
    return;
  }
  if (key === "t") { $("#studyView").classList.toggle("theater-mode"); return; }
  if (key === "<" || key === ",") { event.preventDefault(); changePlaybackRate(-0.25); return; }
  if (key === ">" || key === ".") { event.preventDefault(); changePlaybackRate(0.25); return; }
}

function wireEvents() {
  window.addEventListener("resize", () => {
    if (!state.video) return;
    nativeCaptionTrackSignature = "";
    applySettings();
  });
  // Caption size follows the player's own width, which also changes when the dock or the library opens or closes.
  if (typeof ResizeObserver === "function") {
    let pending = 0;
    new ResizeObserver(() => {
      cancelAnimationFrame(pending);
      pending = requestAnimationFrame(() => {
        if (!state.video || $("#studyView").hidden) return;
        nativeCaptionTrackSignature = "";
        applySettings();
      });
    }).observe($("#playerWrap"));
  }
  $("#newVideoButton").addEventListener("click", () => showUrlImportDialog());
  $("#emptyCreateButton").addEventListener("click", () => showUrlImportDialog());
  $("#emptyUrlImportButton").addEventListener("click", () => showUrlImportDialog());
  $("#urlImportTab").addEventListener("click", () => switchAddVideoTab("url"));
  $("#fileUploadTab").addEventListener("click", () => switchAddVideoTab("file"));
  $("#chooseUploadFileButton").addEventListener("click", () => $("#videoFileInput").click());
  $("#videoFileInput").addEventListener("change", (event) => {
    const file = event.target.files[0];
    $("#selectedFileName").textContent = file ? `${file.name} · ${formatFileSize(file.size)}` : "MP4、MOV、WebM 等格式";
    const maxBytes = Number(state.config.max_upload_bytes || 2 * 1024 ** 3);
    const tooLarge = file && file.size > maxBytes;
    $("#uploadVideoButton").disabled = !file || tooLarge;
    $("#uploadStatus").hidden = !tooLarge;
    $("#uploadStatus").textContent = tooLarge ? `檔案超過上傳上限（${Math.floor(maxBytes / 1024 ** 3)} GB），請選擇較小的影片。` : "";
  });
  $("#transcriptionLanguageSelect").addEventListener("change", () => {
    state.importLanguage = languageSelectionFrom("import");
  });
  $("#importLanguageMode").addEventListener("change", () => {
    state.importLanguage = languageSelectionFrom("import");
    renderLanguagePicker("import", state.importLanguage);
  });
  $("#addImportLanguageCandidateButton").addEventListener("click", addImportLanguageCandidate);
  $("#processingLanguageSelect").addEventListener("change", () => {
    if (state.video && $("#processingLanguageMode").value === "fixed") saveLanguageSelection();
  });
  $("#processingLanguageMode").addEventListener("change", (event) => {
    if (event.target.value === "candidates") {
      const current = state.video?.language?.ids || [];
      if (current.length < 2) {
        const fallback = [$("#processingLanguageSelect").value, "en"].filter(
          (value, index, list) => value && list.indexOf(value) === index,
        );
        return saveLanguageSelection(fallback.slice(0, 2));
      }
    }
    saveLanguageSelection();
  });
  $("#addLanguageCandidateButton").addEventListener("click", addLanguageCandidate);
  $("#fileUploadForm").addEventListener("submit", (event) => {
    event.preventDefault();
    uploadVideo($("#videoFileInput").files[0]);
  });
  $("#cancelUrlImportButton").addEventListener("click", () => {
    state.uploadTargetId = null;
    $("#videoUrlDialog").close();
  });
  $("#closeAddVideoButton").addEventListener("click", () => {
    state.uploadTargetId = null;
    $("#videoUrlDialog").close();
  });
  $("#videoUrlDialog").addEventListener("cancel", (event) => {
    if ($("#cancelUrlImportButton").disabled) event.preventDefault();
  });
  $("#videoUrlForm").addEventListener("submit", (event) => {
    event.preventDefault();
    importVideoFromUrl($("#videoUrlInput").value.trim());
  });
  $("#placeholderUploadButton").addEventListener("click", () => showUrlImportDialog("file", state.video?.id || null));
  $("#importTranscriptButton").addEventListener("click", () => $("#transcriptFileInput").click());
  $("#transcriptFileInput").addEventListener("change", (event) => importTranscript(event.target.files[0]));
  $("#transcribeButton").addEventListener("click", runTranscription);
  $("#transcribeFromMenuButton").addEventListener("click", (event) => runTranscription(event.currentTarget));
  $("#processVideoButton").addEventListener("click", startVideoProcessing);
  $("#translateButton").addEventListener("click", runTranslation);
  $("#transcriptSearch").addEventListener("input", renderTranscript);
  $("#videoPlayer").addEventListener("timeupdate", () => {
    renderCurrentCaption();
    updateAskTimeBadge();
    schedulePlaybackProgress();
  });
  $("#videoPlayer").addEventListener("pause", schedulePlaybackProgress);
  $("#videoPlayer").addEventListener("loadedmetadata", async (event) => {
    if (!state.video || !Number.isFinite(event.target.duration)) return;
    const durationMs = Math.round(event.target.duration * 1000);
    if (event.target.dataset.resumeApplied !== state.video.id) {
      event.target.dataset.resumeApplied = state.video.id;
      const resumeMs = Number(state.video.last_played_ms || 0);
      if (resumeMs > 0 && resumeMs < durationMs - 1000) event.target.currentTime = resumeMs / 1000;
    }
    updateAskTimeBadge();
    nativeCaptionTrackSignature = "";
    applySettings();
    if (Math.abs(durationMs - (state.video.duration_ms || 0)) < 100) return;
    state.video.duration_ms = durationMs;
    renderVideoMeta();
    try {
      await request(`/api/videos/${state.video.id}`, {
        method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ duration_ms: durationMs }),
      });
    } catch (_) { /* Playback should remain usable if metadata could not be saved. */ }
  });
  $("#captionSettingsButton").addEventListener("click", () => toggleAskAiPanel(true, "style"));
  $("#dockTabAsk").addEventListener("click", () => { selectDockTab("ask"); $("#questionInput").focus({ preventScroll: true }); });
  $("#dockTabStyle").addEventListener("click", () => selectDockTab("style"));
  // Two tabs with a roving tabindex: Left/Home selects the first, Right/End the last.
  ["#dockTabAsk", "#dockTabStyle"].forEach((id) => {
    $(id).addEventListener("keydown", (event) => {
      if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
      event.preventDefault();
      const next = event.key === "ArrowRight" || event.key === "End" ? "style" : "ask";
      selectDockTab(next);
      $(next === "style" ? "#dockTabStyle" : "#dockTabAsk").focus();
    });
  });
  $("#settingsToggle").addEventListener("click", (event) => {
    const button = event.currentTarget;
    const expanded = button.getAttribute("aria-expanded") === "true";
    button.setAttribute("aria-expanded", String(!expanded));
    $("#settingsBody").hidden = expanded;
  });
  // One delegated handler covers every control the schema creates, including
  // any field added later (G07).
  const stylePanel = $("#captionStylePanel");
  const reactToStyleInput = (event) => {
    const control = event.target;
    if (!control?.id?.startsWith("captionStyle_")) return;
    const key = control.id.slice("captionStyle_".length);
    const field = captionStyleSchema().fields.find((item) => item.key === key);
    if (field) {
      const readout = $(`#${control.id}Value`);
      if (readout) {
        readout.textContent = captionStyleReadout(
          field, field.type === "bool" ? control.checked
            : field.type === "int" ? Number(control.value) : control.value,
        );
      }
    }
    saveSettings();
  };
  stylePanel.addEventListener("input", reactToStyleInput);
  stylePanel.addEventListener("change", reactToStyleInput);
  $("#resetCaptionStyleButton").addEventListener("click", resetCaptionStyle);
  $("#captionModeSelect").addEventListener("change", () => selectPlayerCaptionMode($("#captionModeSelect").value));
  document.querySelectorAll("[data-caption-mode]").forEach((button) => button.addEventListener("click", () => {
    selectPlayerCaptionMode(button.dataset.captionMode);
  }));
  $("#captionFormatButton").addEventListener("click", () => {
    if (!state.video) return;
    // Presentation only: it must not download a file, touch the playhead, the
    // paused state or the volume (G06).
    const next = state.video.settings.caption_format === "ass" ? "vtt" : "ass";
    state.video.settings = { ...state.video.settings, caption_format: next };
    $("#captionFormatButton").textContent = next.toUpperCase();
    applySettings();
    saveSettings();
    notify(captionPresentation().note);
  });
  $("#favoriteButton").addEventListener("click", toggleFavorite);
  $("#askAiToggleButton").addEventListener("click", () => {
    const open = !$("#studyView").classList.contains("assistant-collapsed");
    if (open && $("#assistantCard").hidden) {
      selectDockTab("ask");
      $("#questionInput").focus({ preventScroll: true });
      return;
    }
    toggleAskAiPanel();
  });
  $("#closeAskAiButton").addEventListener("click", () => toggleAskAiPanel(false));
  $("#clearChatButton").addEventListener("click", clearChatHistory);
  $("#removeFrameButton").addEventListener("click", () => clearAskSnapshot());
  $("#askTimeBadge").addEventListener("click", () => {
    const fixed = askFixedTime();
    if (fixed !== null) seekTo(fixed);
  });
  $("#askResetTimeButton").addEventListener("click", () => clearAskFixedTime());
  $("#newFolderButton").addEventListener("click", createFolder);
  $("#activeFolderTab").addEventListener("click", async () => {
    if (!state.archived) return;
    state.archived = false; state.currentFolderId = null;
    try { await refreshVideos(); } catch (error) { notify(error.message); }
  });
  $("#archivedFolderTab").addEventListener("click", async () => {
    if (state.archived) return;
    state.archived = true; state.currentFolderId = null;
    try { await refreshVideos(); } catch (error) { notify(error.message); }
  });
  $("#librarySearch").addEventListener("input", (event) => {
    state.search = event.target.value;
    renderFolderNav(); renderVideoNav();
  });
  $("#bulkMoveButton").addEventListener("click", moveSelectedVideos);
  $("#clearVideoSelection").addEventListener("click", () => { state.selectedVideoIds.clear(); renderVideoNav(); });
  $("#refreshLibraryButton").addEventListener("click", () => refreshVideos().catch((error) => notify(error.message)));
  $("#mobileLibraryButton").addEventListener("click", () => {
    const expanded = document.body.classList.toggle("library-open");
    $("#mobileLibraryButton").setAttribute("aria-expanded", String(expanded));
  });
  $("#sidebarToggleButton").addEventListener("click", toggleSidebar);
  bindPanelResize($("#sidebarResizeHandle"), (clientX) => {
    if (document.body.classList.contains("sidebar-collapsed") || window.matchMedia("(max-width: 860px)").matches) return;
    const width = Math.max(250, Math.min(420, clientX));
    $("#appShell").style.setProperty("--sidebar-width", `${width}px`);
    $("#sidebarResizeHandle").setAttribute("aria-valuenow", String(Math.round(width)));
  });
  bindPanelResize($("#assistantResizeHandle"), (clientX) => {
    const maxWidth = Math.min(620, window.innerWidth * 0.48);
    const width = Math.max(320, Math.min(maxWidth, window.innerWidth - clientX));
    $("#appShell").style.setProperty("--assistant-width", `${width}px`);
    const handle = $("#assistantResizeHandle");
    // The separator says how far it may go, so a screen reader hears the
    // same limits the pointer does.
    handle.setAttribute("aria-valuemin", "320");
    handle.setAttribute("aria-valuemax", String(Math.round(maxWidth)));
    handle.setAttribute("aria-valuenow", String(Math.round(width)));
  }, true);
  $("#moreActionsButton").addEventListener("click", () => {
    const menu = $("#videoActionsMenu");
    menu.hidden = !menu.hidden;
    $("#moreActionsButton").setAttribute("aria-expanded", String(!menu.hidden));
  });
  const closeActionsMenu = (restoreFocus = false) => {
    $("#videoActionsMenu").hidden = true;
    $("#moreActionsButton").setAttribute("aria-expanded", "false");
    if (restoreFocus) $("#moreActionsButton").focus();
  };
  // Choosing an action closes the menu; the entries that work inside it (export formats, language candidates) stay open.
  $("#videoActionsMenu").addEventListener("click", (event) => {
    const item = event.target.closest?.("button, a");
    if (!item || item.disabled || item.id === "exportMenuButton" || item.closest("#languageCandidateRow")) return;
    closeActionsMenu();
  });
  [$("#videoActionsMenu"), $("#moreActionsButton")].forEach((node) => node.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || $("#videoActionsMenu").hidden) return;
    event.preventDefault();
    closeActionsMenu(true);
  }));
  // The dock floats over the page at narrow widths, so Esc dismisses it there (in the question field Esc keeps its own meaning).
  $("#assistantPanel").addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || event.target.id === "questionInput") return;
    if (window.matchMedia("(max-width: 1180px)").matches) { event.preventDefault(); toggleAskAiPanel(false); }
  });
  $("#renameVideoButton").addEventListener("click", async () => {
    if (!state.video) return;
    const title = window.prompt("影片名稱", state.video.title);
    if (!title?.trim() || title.trim() === state.video.title) return;
    try {
      await updateVideo({ title: title.trim() }, "影片名稱已更新");
      renderVideoTitle();
    } catch (_) { /* The shared updater reports the error. */ }
  });
  $("#moveVideoFolderSelect").addEventListener("change", async (event) => {
    if (!state.video || !event.target.value || event.target.value === state.video.folder_id) return;
    const videoId = state.video.id;
    try {
      await updateVideo({ folder_id: event.target.value }, "影片已移至新資料夾");
      state.currentFolderId = event.target.value;
      await refreshVideos(videoId);
    } catch (_) { event.target.value = state.video.folder_id; }
  });
  $("#refetchVideoButton").addEventListener("click", async () => {
    if (!state.video?.source_url || !window.confirm("重新下載原始網址的影片？既有字幕與摘要會被清除。")) return;
    try {
      const result = await request(`/api/videos/${state.video.id}/refetch`, { method: "POST" });
      await refreshVideos(result.video.id, { saveProgress: false });
      notify("影片已重新取得");
    } catch (error) { notify(error.message); }
  });
  $("#generateSummaryButton").addEventListener("click", () => openReading().then(generateReading));
  $("#editTranscriptButton").addEventListener("click", () => {
    if (!activeSegments().length) { $("#importTranscriptButton").click(); return; }
    openSubtitleEditor($("#editTranscriptButton"));
    state.editingSegmentId = activeSegments()[0].id;
    renderTranscript();
    $("#transcriptList").scrollIntoView({ behavior: "smooth", block: "start" });
  });
  $("#subtitleEditorButton").addEventListener("click", () => openSubtitleEditor($("#subtitleEditorButton")));
  $("#closeSubtitleEditorButton").addEventListener("click", () => closeDialogById("#subtitleEditorDialog"));
  $("#importTranscriptMenuButton").addEventListener("click", () => {
    if (!state.video) return notify("請先開啟影片");
    openSubtitleEditor($("#importTranscriptMenuButton"));
    $("#transcriptFileInput").click();
  });
  $("#translateMenuButton").addEventListener("click", () => runTranslation($("#translateMenuButton")));
  $("#batchEditMenuButton").addEventListener("click", () => openBatchEdit($("#batchEditMenuButton")));
  $("#subtitleRevisionMenuButton").addEventListener("click", () => openRevisions($("#subtitleRevisionMenuButton")));
  $("#exportMenuButton").addEventListener("click", (event) => {
    event.stopPropagation();
    const menu = $("#exportMenu");
    menu.hidden = !menu.hidden;
    $("#exportMenuButton").setAttribute("aria-expanded", String(!menu.hidden));
  });
  $("#embedCaptionsButton").addEventListener("click", () => openCaptionOutput("embed"));
  $("#librarySearch").addEventListener("input", (event) => {
    state.search = event.target.value;
    clearTimeout(state.searchTimer);
    state.searchTimer = setTimeout(() => {
      refreshVideos(undefined, { saveProgress: false }).catch((error) => notify(error.message));
    }, 220);
  });
  $("#librarySearch").addEventListener("search", () => {
    clearTimeout(state.searchTimer);
    refreshVideos(undefined, { saveProgress: false }).catch((error) => notify(error.message));
  });
  $("#clearTagFilterButton").addEventListener("click", () => {
    state.tags = [];
    refreshVideos(undefined, { saveProgress: false }).catch((error) => notify(error.message));
  });
  $("#tagInput").addEventListener("keydown", (event) => {
    if (event.isComposing) return;
    if (event.key === "Enter" || event.key === ",") {
      event.preventDefault();
      commitTagInput();
    } else if (event.key === "Backspace" && !event.target.value) {
      const tags = videoTags(state.video);
      if (tags.length) saveVideoTags(tags.slice(0, -1));
    }
  });
  $("#tagInput").addEventListener("blur", () => {
    if ($("#tagInput").value.trim()) commitTagInput();
  });
  document.querySelectorAll("[data-open-job-center]").forEach((button) => {
    button.addEventListener("click", () => openJobCenter());
  });
  $("#splitLongButton").addEventListener("click", splitLongCues);
  $("#batchEditButton").addEventListener("click", () => openBatchEdit());
  $("#subtitleRevisionButton").addEventListener("click", () => openRevisions());
  $("#subtitleLayoutButton").addEventListener("click", openSubtitleLayoutDialog);
  $("#closeSubtitleLayoutButton").addEventListener("click", () => closeDialogById("#subtitleLayoutDialog"));
  $("#previewSubtitleLayoutButton").addEventListener("click", previewSubtitleLayout);
  $("#restoreSubtitleLayoutButton").addEventListener("click", () => restoreSubtitleLayout());
  $("#subtitleLayoutForm").addEventListener("submit", applySubtitleLayout);
  $("#closeBatchEditButton").addEventListener("click", () => closeDialogById("#batchEditDialog"));
  $("#closeRevisionButton").addEventListener("click", () => closeDialogById("#revisionDialog"));
  $("#previewBatchEditButton").addEventListener("click", () => previewBatchEdit());
  $("#batchEditForm").addEventListener("submit", (event) => {
    event.preventDefault();
    applyBatchEdit();
  });
  $("#batchFind").addEventListener("keydown", (event) => {
    if (event.key === "Enter") {
      event.preventDefault();
      previewBatchEdit();
    }
  });
  $("#exportCaptionsJobButton").addEventListener("click", () => openCaptionOutput("export"));
  $("#closeTranslationPreviewButton").addEventListener("click", () => closeDialogById("#translationPreviewDialog"));
  $("#cancelTranslationPreviewButton").addEventListener("click", () => closeDialogById("#translationPreviewDialog"));
  $("#applyTranslationPreviewButton").addEventListener("click", applyTranslationPreview);
  $("#closeCaptionOutputButton").addEventListener("click", () => closeDialogById("#captionOutputDialog"));
  $("#cancelCaptionOutputButton").addEventListener("click", () => closeDialogById("#captionOutputDialog"));
  $("#captionOutputFormat").addEventListener("change", renderCaptionOutputNote);
  $("#captionOutputForm").addEventListener("submit", (event) => {
    event.preventDefault();
    submitCaptionOutput();
  });
  $("#openLexiconButton").addEventListener("click", () => openLexicon());
  $("#closeLexiconButton").addEventListener("click", () => closeDialogById("#lexiconDialog"));
  $("#addLexiconButton").addEventListener("click", addLexiconEntry);
  $("#lexiconTarget").addEventListener("keydown", (event) => {
    if (event.key === "Enter") {
      event.preventDefault();
      addLexiconEntry();
    }
  });
  $("#lexiconForm").addEventListener("submit", (event) => {
    event.preventDefault();
    saveLexicon();
  });
  $("#openCorrectionLexiconButton").addEventListener("click", () => openCorrectionLexicon());
  $("#closeCorrectionLexiconButton").addEventListener("click", closeCorrectionLexicon);
  $("#addCorrectionRuleButton").addEventListener("click", addCorrectionRule);
  $("#discardCorrectionDraftButton").addEventListener("click", discardCorrectionDraft);
  ["#correctionSource", "#correctionTarget"].forEach((selector) => {
    $(selector).addEventListener("keydown", (event) => {
      if (event.key === "Enter") {
        event.preventDefault();
        addCorrectionRule();
      }
    });
  });
  $("#correctionLexiconForm").addEventListener("submit", (event) => {
    event.preventDefault();
    saveCorrectionLexicon();
  });
  $("#correctionLexiconDialog").addEventListener("cancel", (event) => {
    if (state.correctionLexicon.dirty && !window.confirm("轉錄校正詞庫有未儲存的變更，要放棄嗎？")) {
      event.preventDefault();
    } else {
      state.correctionLexicon.dirty = false;
    }
  });
  $("#refreshJobsButton").addEventListener("click", () => refreshJobs());
  $("#closeJobCenterButton").addEventListener("click", closeJobCenter);
  $("#jobCenterDialog").addEventListener("close", () => {
    clearInterval(state.jobCenterTimer);
    state.jobCenterTimer = null;
  });
  $("#closeFolderDialogButton").addEventListener("click", () => closeDialogById("#folderDialog"));
  $("#folderForm").addEventListener("submit", (event) => {
    event.preventDefault();
    const folder = currentFolderDialogFolder();
    if (!folder) return folderDialogError("找不到這個資料夾。");
    const name = collapseSpaces($("#folderNameInput").value);
    if (!name) return folderDialogError("請輸入資料夾名稱。");
    if (name === folder.name) return $("#folderDialog").close();
    updateFolder(folder.id, { name }, "資料夾名稱已更新");
  });
  $("#folderArchiveButton").addEventListener("click", () => {
    const folder = currentFolderDialogFolder();
    if (!folder) return folderDialogError("找不到這個資料夾。");
    if (!window.confirm(`封存「${folder.name}」？資料夾中的影片會移到已封存清單。`)) return;
    updateFolder(folder.id, { archived: true }, "資料夾已封存", () => {
      state.archived = true;
      state.currentFolderId = null;
    });
  });
  $("#folderRestoreButton").addEventListener("click", () => {
    const folder = currentFolderDialogFolder();
    if (!folder) return folderDialogError("找不到這個資料夾。");
    updateFolder(folder.id, { archived: false }, "資料夾已還原", () => {
      state.archived = false;
      state.currentFolderId = folder.id;
      saveLibrarySelection();
    });
  });
  $("#folderDeleteButton").addEventListener("click", () => {
    const folder = currentFolderDialogFolder();
    if (folder) deleteFolder(folder);
  });
  $("#openShortcutsButton").addEventListener("click", () => openDialogById("#shortcutsDialog", $("#openShortcutsButton")));
  $("#readingButton").addEventListener("click", openReading);
  $("#readingButton").title = "閱讀摘要與逐字稿";
  $("#readingGenerateButton").addEventListener("click", generateReading);
  $("#closeReadingButton").addEventListener("click", () => closeDialogById("#readingDialog"));
  $("#closeShortcutsButton").addEventListener("click", () => closeDialogById("#shortcutsDialog"));
  $("#copyReadingButton").addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(state.activeReadingBody || $("#readingContent").textContent);
      notify("已複製原始內容");
    } catch (_) { notify("瀏覽器未授權剪貼簿存取"); }
  });
  $("#refreshFrameButton").addEventListener("click", () => {
    try { captureFrame(); notify(`已擷取 ${$("#askTimeBadge").textContent} 的畫面`); }
    catch (error) { notify(error.message); }
  });
  $("#questionInput").addEventListener("keydown", (event) => {
    const input = $("#questionInput");
    // While a Chinese input method is composing, every key belongs to it. The
    // arrow keys move the caret inside the composition, and the enter key
    // confirms the candidate, so none of them may reach the panel.
    if (event.isComposing || event.keyCode === 229) return;
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault(); $("#askForm").requestSubmit();
      return;
    }
    if (event.key === "Escape") {
      event.preventDefault();
      if (state.activeGenerationId) stopGeneration();
      else { $("#questionInput").value = ""; state.promptIndex = -1; }
      return;
    }
    // The arrow keys walk back through earlier questions, but only when the
    // caret is not moving through a multi-line text of its own.
    if (event.key === "ArrowUp" && !event.shiftKey && !event.altKey && !event.ctrlKey
      && !event.metaKey && caretCanMove(input)) {
      event.preventDefault();
      recallPrompt(-1);
      return;
    }
    if (event.key === "ArrowDown" && !event.shiftKey && !event.altKey && !event.ctrlKey
      && !event.metaKey && caretCanMove(input)) {
      event.preventDefault();
      recallPrompt(1);
    }
  });
  $("#questionInput").addEventListener("input", () => {
    if (state.promptIndex !== -1) state.promptIndex = -1;
  });
  $("#stopGenerationButton").addEventListener("click", () => stopGeneration());
  $("#logoutButton").addEventListener("click", () => signOut(false));
  $("#securityButton").addEventListener("click", (event) => {
    openSecurityDialog(event.currentTarget).catch((error) => notify(error.message));
  });
  $("#closeSecurityButton").addEventListener("click", () => closeDialogById("#securityDialog"));
  $("#revokeOtherSessionsButton").addEventListener("click", () => revokeOtherSessions());
  $("#userSessionsList").addEventListener("click", (event) => {
    const button = event.target.closest("[data-revoke-session]");
    if (button) revokeUserSession(button.dataset.revokeSession);
  });
  $("#logoutEverywhereButton").addEventListener("click", () => {
    if (window.confirm("登出所有裝置？目前在其他瀏覽器開啟的 Vidora 也需要重新登入。")) signOut(true);
  });
  document.addEventListener("keydown", handleShortcuts);
  document.addEventListener("click", (event) => {
    if (document.body.classList.contains("ask-ai-open")
      && window.matchMedia("(max-width: 1180px)").matches
      && !event.target.closest(".assistant-column, #askAiToggleButton")) {
      toggleAskAiPanel(false);
    }
    if (document.body.classList.contains("library-open") && !event.target.closest(".sidebar, #mobileLibraryButton")) {
      document.body.classList.remove("library-open");
      $("#mobileLibraryButton").setAttribute("aria-expanded", "false");
    }
    if (!event.target.closest(".actions-menu-wrap, .video-actions-menu")) {
      $("#videoActionsMenu").hidden = true;
      $("#moreActionsButton").setAttribute("aria-expanded", "false");
    }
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
  $("#exportMenu").querySelectorAll("[data-format]").forEach((link) => {
    link.addEventListener("click", (event) => {
      event.preventDefault();
      $("#exportMenu").hidden = true;
      $("#exportMenuButton").setAttribute("aria-expanded", "false");
      $("#videoActionsMenu").hidden = true;
      $("#moreActionsButton").setAttribute("aria-expanded", "false");
      downloadExport(link.dataset.format);
    });
  });
  document.addEventListener("click", (event) => {
    if (!event.target.closest(".export-menu-wrap")) {
      $("#exportMenu").hidden = true;
      $("#exportMenuButton").setAttribute("aria-expanded", "false");
    }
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

function deviceSummary(device) {
  const browser = device?.browser || "未知瀏覽器";
  const version = device?.version ? ` ${device.version}` : "";
  const platform = device?.os || "未知系統";
  return `${browser}${version} · ${platform}`;
}

function sessionMetaLine(item) {
  const location = item.location?.label || "位置未知";
  const address = item.ip_address || "IP 未記錄";
  return `${address} · ${location}`;
}

function sessionListItem(item) {
  const row = document.createElement("li");
  row.className = "security-item";
  const main = document.createElement("div");
  main.className = "security-item-main";
  const title = document.createElement("strong");
  title.textContent = deviceSummary(item.device);
  if (item.current) {
    const badge = document.createElement("span");
    badge.className = "security-badge";
    badge.textContent = "目前裝置";
    title.append(" ", badge);
  }
  const meta = document.createElement("span");
  meta.textContent = sessionMetaLine(item);
  const activity = document.createElement("span");
  const seen = formatRelativeDate(item.last_active_at);
  activity.textContent = `最近活動：${seen || "未知"} · 登入時間：${new Date(item.created_at).toLocaleString()}`;
  main.append(title, meta, activity);
  row.append(main);
  if (!item.current) {
    const revoke = document.createElement("button");
    revoke.type = "button";
    revoke.className = "text-button";
    revoke.dataset.revokeSession = item.jti;
    revoke.textContent = "登出";
    row.append(revoke);
  }
  return row;
}

const LOGIN_ACTIVITY_FLAGS = {
  new_device: "新裝置",
  new_network: "新來源網段",
  impossible_travel: "地理位置異常",
  many_ips: "多個來源 IP",
  repeated_failures: "連續登入失敗",
};
const LOGIN_ACTIVITY_REASONS = {
  not_allowed: "帳號未獲授權",
  unverified_email: "電子郵件未驗證",
};

function loginActivityItem(item) {
  const row = document.createElement("li");
  row.className = "security-item";
  if (item.risk === "high") row.classList.add("security-risk-high");
  else if (item.risk === "warning") row.classList.add("security-risk-warning");
  const main = document.createElement("div");
  main.className = "security-item-main";
  const title = document.createElement("strong");
  title.textContent = item.status === "success" ? "登入成功" : "登入失敗";
  if (item.risk !== "normal") {
    const badge = document.createElement("span");
    badge.className = `security-badge security-risk-badge ${item.risk === "high" ? "is-high" : "is-warning"}`;
    badge.textContent = item.risk === "high" ? "高風險" : "請留意";
    title.append(" ", badge);
  }
  const device = document.createElement("span");
  device.textContent = `${deviceSummary(item.device)} · ${item.ip_address || "IP 未記錄"} · ${item.location?.label || "位置未知"}`;
  const when = document.createElement("span");
  when.textContent = new Date(item.created_at).toLocaleString();
  const flags = Array.isArray(item.flags) ? item.flags.filter((flag) => LOGIN_ACTIVITY_FLAGS[flag]) : [];
  if (item.status === "failed" && item.reason) {
    const reason = document.createElement("span");
    reason.textContent = `原因：${LOGIN_ACTIVITY_REASONS[item.reason] || item.reason}`;
    main.append(title, device, when, reason);
  } else {
    main.append(title, device, when);
  }
  if (flags.length) {
    const tags = document.createElement("span");
    tags.className = "security-flags";
    flags.forEach((flag) => {
      const tag = document.createElement("span");
      tag.className = "security-flag";
      tag.textContent = LOGIN_ACTIVITY_FLAGS[flag];
      tags.append(tag);
    });
    main.append(tags);
  }
  row.append(main);
  return row;
}

function renderLoginActivity(events) {
  const list = $("#loginActivityList");
  list.replaceChildren();
  if (!events.length) {
    const empty = document.createElement("li");
    empty.className = "security-empty";
    empty.textContent = "最近 30 天沒有登入紀錄。";
    list.append(empty);
  } else {
    events.forEach((item) => list.append(loginActivityItem(item)));
  }
}

async function loadLoginActivity() {
  const list = $("#loginActivityList");
  list.setAttribute("aria-busy", "true");
  $("#loginActivityStatus").textContent = "正在載入登入活動…";
  try {
    const payload = await request("/api/user/login-activity");
    renderLoginActivity(payload.events || []);
    $("#loginActivityStatus").textContent = "";
  } catch (error) {
    $("#loginActivityStatus").textContent = error.message;
  } finally {
    list.setAttribute("aria-busy", "false");
  }
}

function renderUserSessions(sessions) {
  const list = $("#userSessionsList");
  list.replaceChildren();
  if (!sessions.length) {
    const empty = document.createElement("li");
    empty.className = "security-empty";
    empty.textContent = "目前沒有其他已登入的裝置。";
    list.append(empty);
  } else {
    sessions.forEach((item) => list.append(sessionListItem(item)));
  }
  $("#revokeOtherSessionsButton").disabled = sessions.filter((item) => !item.current).length === 0;
}

async function loadUserSessions() {
  const list = $("#userSessionsList");
  list.setAttribute("aria-busy", "true");
  $("#securityStatus").textContent = "正在載入已登入的裝置…";
  try {
    const payload = await request("/api/user/sessions");
    renderUserSessions(payload.sessions || []);
    $("#securityStatus").textContent = "";
  } catch (error) {
    $("#securityStatus").textContent = error.message;
  } finally {
    list.setAttribute("aria-busy", "false");
  }
}

async function openSecurityDialog(opener) {
  openDialogById("#securityDialog", opener);
  await Promise.all([loadUserSessions(), loadLoginActivity()]);
}

async function revokeOtherSessions() {
  if (!window.confirm("登出其他裝置？其他瀏覽器開啟的 Vidora 需要重新登入。")) return;
  const button = $("#revokeOtherSessionsButton");
  button.disabled = true;
  try {
    const payload = await request("/api/user/sessions/revoke-others", { method: "POST" });
    notify(payload.revoked ? `已登出 ${payload.revoked} 個其他裝置` : "沒有其他需要登出的裝置");
    await loadUserSessions();
  } catch (error) {
    notify(error.message);
    button.disabled = false;
  }
}

async function revokeUserSession(jti) {
  if (!window.confirm("登出這個裝置？該裝置需要重新登入才能繼續使用。")) return;
  try {
    await request(`/api/user/sessions/${encodeURIComponent(jti)}`, { method: "DELETE" });
    notify("裝置已登出");
    await loadUserSessions();
  } catch (error) {
    notify(error.message);
  }
}

async function signOut(everywhere) {
  try {
    await request(`/auth/logout${everywhere ? "?all=1" : ""}`, { method: "POST" });
    window.location.reload();
  } catch (error) {
    notify(error.message);
  }
}

async function openVideoFromHash() {
  const match = /^#video=([0-9a-fA-F-]{36})$/.exec(window.location.hash);
  if (!match) return false;
  try {
    const payload = await request(`/api/videos/${match[1]}`);
    const video = payload.video;
    state.archived = Boolean(video.folder_archived);
    state.currentFolderId = video.folder_id || null;
    await refreshVideos(video.id);
    return true;
  } catch (_) {
    // Unknown, deleted or someone else's video: say nothing about which one it is.
    notify("找不到連結中的影片，可能已被刪除或不在你的媒體庫");
    window.history.replaceState(null, "", window.location.pathname + window.location.search);
    return false;
  }
}

window.addEventListener("hashchange", () => {
  const match = /^#video=([0-9a-fA-F-]{36})$/.exec(window.location.hash);
  if (!match || match[1] === state.video?.id) return;
  openVideo(match[1]).catch((error) => notify(error.message));
});

window.VidoraSharing?.init({
  request, getVideo: () => state.video, openDialog, closeDialog, dialog: $("#shareManagerDialog"),
  getFolder: () => state.archived ? null : state.activeFolders.find((folder) => folder.id === state.currentFolderId),
});
wireEvents();
/** Keep the page, the service information and the running build in agreement (G01). */
function renderBuildInfo() {
  const version = state.config.version || "";
  const commit = state.config.build_commit || "";
  const footer = $(".app-version");
  if (footer && version) {
    footer.textContent = `v${version}`;
    footer.setAttribute("aria-label", `Vidora 版本 ${version}${commit ? `，建置 ${commit}` : ""}`);
  }
  if (footer) footer.title = commit ? `建置 ${commit}` : "未提供建置 commit";
}

async function bootstrap() {
  try {
    state.session = await request("/api/session");
    $("#adminNavLink").hidden = !state.session.authenticated || !state.session.admin_role;
    if (!state.session.authenticated) {
      $("#authGate").hidden = false;
      $("#appShell").hidden = true;
      return;
    }
    state.config = await request("/api/config");
    try {
      const catalogue = await request("/api/languages");
      state.languages = catalogue.languages || [];
      state.languageMaxCandidates = catalogue.max_candidates || 4;
    } catch (_) { /* the built-in short list keeps the pickers usable */ }
    renderLanguageOptions();
    renderLanguagePicker("import", state.importLanguage);
    // The style controls come from the schema the server just sent (G07).
    renderCaptionStylePanel();
    renderBuildInfo();
    $("#appShell").hidden = false;
    $("#authGate").hidden = true;
    renderSession();
    const authError = new URLSearchParams(window.location.search).get("auth_error");
    if (authError) notify(authError === "cancelled" ? "已取消 Google 登入" : "Google 登入未完成");
    if (!await openVideoFromHash() && !await restoreLibrarySelection()) await refreshVideos();
    clearInterval(state.processingTimer);
    state.processingTimer = setInterval(refreshProcessingStatus, 2500);
    refreshProcessingStatus();
    clearInterval(state.jobBadgeTimer);
    state.jobBadgeTimer = setInterval(refreshJobBadge, 10000);
    refreshJobBadge();
    clearInterval(state.elapsedTimer);
    state.elapsedTimer = setInterval(tickElapsedLabels, 1000);
  } catch (error) {
    $("#authGate").hidden = false;
    $("#appShell").hidden = true;
    $("#authMessage").textContent = `Vidora 無法連線：${error.message}`;
  }
}
bootstrap();
