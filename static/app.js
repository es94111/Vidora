const $ = (selector) => document.querySelector(selector);
const state = {
  videos: [], folders: [], activeFolders: [], archivedFolders: [], video: null, currentFolderId: null, archived: false, search: "",
  config: {}, session: {}, toastTimer: null, saveTimer: null, progressTimer: null,
  currentJob: null, jobPolling: false, refreshedJobIds: new Set(),
  chatHistory: [],
  readingDocuments: [], activeReadingKind: "", editingSegmentId: null, uploadTargetId: null,
};

async function request(path, options = {}) {
  const response = await fetch(path, options);
  const type = response.headers.get("content-type") || "";
  const payload = type.includes("application/json") ? await response.json() : {};
  if (!response.ok) throw new Error(payload.error || `Request failed (${response.status})`);
  return payload;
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

function formatFileSize(bytes) {
  const value = Number(bytes || 0);
  if (value <= 0) return "大小未提供";
  if (value >= 1024 ** 3) return `${(value / 1024 ** 3).toFixed(2)} GB`;
  if (value >= 1024 ** 2) return `${(value / 1024 ** 2).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(value / 1024))} KB`;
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

async function refreshVideos(preferredId = state.video?.id, options = {}) {
  if (options.saveProgress !== false) persistPlaybackProgress();
  const archived = state.archived ? "1" : "0";
  const [activeFolderPayload, archivedFolderPayload, videoPayload] = await Promise.all([
    request("/api/folders?archived=0"),
    request("/api/folders?archived=1"),
    request(`/api/videos?archived=${archived}`),
  ]);
  state.activeFolders = activeFolderPayload.folders || [];
  state.archivedFolders = archivedFolderPayload.folders || [];
  state.folders = state.archived ? state.archivedFolders : state.activeFolders;
  state.videos = videoPayload.videos || [];
  populateFolderSelect();
  if (!state.folders.some((folder) => folder.id === state.currentFolderId)) {
    state.currentFolderId = state.folders[0]?.id || null;
  }
  renderFolderNav();
  renderVideoNav();
  const visibleVideos = visibleLibraryVideos();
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

async function manageFolder(folder) {
  if (state.archived) {
    if (!window.confirm(`還原「${folder.name}」及其中的影片？`)) return;
    try {
      await request(`/api/folders/${folder.id}`, {
        method: "PUT", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ archived: false }),
      });
      state.archived = false;
      state.currentFolderId = folder.id;
      await refreshVideos();
      notify("資料夾已還原");
    } catch (error) { notify(error.message); }
    return;
  }
  const action = window.prompt(`管理「${folder.name}」：輸入新名稱，或輸入「封存」`, folder.name);
  if (action === null || !action.trim()) return;
  try {
    if (action.trim() === "封存") {
      if (!window.confirm(`封存「${folder.name}」？資料夾中的影片會移至已封存清單。`)) return;
      await request(`/api/folders/${folder.id}`, {
        method: "PUT", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ archived: true }),
      });
      state.currentFolderId = null;
      await refreshVideos();
      notify("資料夾已封存");
      return;
    }
    await request(`/api/folders/${folder.id}`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name: action.trim() }),
    });
    await refreshVideos();
    notify("資料夾名稱已更新");
  } catch (error) { notify(error.message); }
}

function visibleLibraryVideos() {
  const query = state.search.trim().toLocaleLowerCase();
  return state.videos.filter((video) => {
    if (query) return `${video.title} ${video.filename || ""} ${video.folder_name || ""}`.toLocaleLowerCase().includes(query);
    return !state.currentFolderId || video.folder_id === state.currentFolderId;
  });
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
    select.append(name, count);
    select.addEventListener("click", () => {
      state.currentFolderId = folder.id;
      renderFolderNav();
      renderVideoNav();
      const next = visibleLibraryVideos()[0];
      if (next) openVideo(next.id).catch((error) => notify(error.message));
      else {
        state.video = null;
        $("#studyView").hidden = true;
        $("#emptyState").hidden = false;
        $("#videoCount").textContent = "0";
      }
    });
    const actions = document.createElement("button");
    actions.type = "button";
    actions.className = "folder-actions";
    actions.textContent = "⋯";
    actions.setAttribute("aria-label", `管理資料夾：${folder.name}`);
    actions.title = state.archived ? "還原資料夾" : "重新命名或封存資料夾";
    actions.addEventListener("click", (event) => {
      event.stopPropagation();
      manageFolder(folder);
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
  const videos = visibleLibraryVideos();
  $("#videoCount").textContent = videos.length;
  videos.forEach((video) => {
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
    const details = document.createElement("span");
    details.className = "nav-video-details";
    const extension = video.filename?.includes(".") ? video.filename.split(".").pop().toUpperCase() : "";
    const lastPlayed = video.last_played_ms > 0 ? `上次 ${formatTime(video.last_played_ms)}` : formatFileSize(video.media_size_bytes);
    details.textContent = `${video.favorite ? "★ · " : ""}${lastPlayed}${extension ? ` · ${extension}` : ""}`;
    details.title = [formatDuration(video.duration_ms), formatFileSize(video.media_size_bytes), video.last_played_ms > 0 ? `上次播放 ${formatTime(video.last_played_ms)}` : ""].filter(Boolean).join(" · ");
    button.append(thumb, title, details);
    button.addEventListener("click", () => openVideo(video.id));
    nav.append(button);
  });
  if (!videos.length) {
    const empty = document.createElement("p");
    empty.className = "library-empty-note";
    empty.textContent = state.search ? "沒有符合的影片" : "資料夾內沒有影片";
    nav.append(empty);
  }
}

async function openVideo(videoId) {
  if (state.video && state.video.id !== videoId) persistPlaybackProgress();
  const payload = await request(`/api/videos/${videoId}`);
  state.video = payload.video;
  document.body.classList.remove("library-open");
  $("#mobileLibraryButton").setAttribute("aria-expanded", "false");
  $("#studyView").classList.add("assistant-collapsed");
  $("#askAiToggleButton").setAttribute("aria-expanded", "false");
  $("#askAiToggleButton").title = "開啟 Ask AI";
  $("#videoActionsMenu").hidden = true;
  $("#moreActionsButton").setAttribute("aria-expanded", "false");
  state.chatHistory = [];
  state.currentJob = null;
  renderProcessingStatus(null);
  state.currentFolderId = state.video.folder_id || state.currentFolderId;
  state.editingSegmentId = null;
  $("#emptyState").hidden = true;
  $("#studyView").hidden = false;
  $("#breadcrumbTitle").textContent = state.video.title;
  $("#videoTitle").textContent = state.video.title;
  $("#sourceLink").hidden = !state.video.source_url;
  $("#sourceLink").href = state.video.source_url || "#";
  renderVideoMeta();
  $("#favoriteButton").textContent = state.video.favorite ? "★" : "☆";
  $("#favoriteButton").setAttribute("aria-pressed", String(state.video.favorite));
  $("#favoriteButton").title = state.video.favorite ? "移除我的最愛" : "加入我的最愛";
  $("#downloadVideoLink").href = `/api/videos/${state.video.id}/download`;
  $("#downloadVideoLink").hidden = !state.video.has_media;
  $("#downloadBundleLink").href = `/api/videos/${state.video.id}/bundle`;
  $("#openSourceLink").hidden = !state.video.source_url;
  $("#openSourceLink").href = state.video.source_url || "#";
  $("#refetchVideoButton").disabled = !state.video.source_url;
  $("#refetchVideoButton").title = state.video.source_url ? "重新下載原始網址影片" : "只有網址匯入的影片可以重新取得";
  $("#embedCaptionsButton").disabled = !state.video.has_media || !state.video.segments.length;
  $("#moveVideoFolderSelect").value = state.video.folder_id || "";
  $("#sessionEmail").textContent = state.session.email || "";
  $("#globalSession").hidden = !state.session.auth_enabled;
  $("#appShell").classList.toggle("authenticated", Boolean(state.session.auth_enabled));
  renderFolderNav();
  renderVideoNav();
  renderTranscript();
  renderGlossary();
  applySettings();
  $("#transcriptSearch").value = "";
  $("#askFrameAttachment").hidden = true;
  $("#googleSearchInput").disabled = !state.config.google_search_available;
  $("#googleSearchInput").title = state.config.google_search_available ? "" : "請先設定 Google Custom Search API";
  $("#includeFrameInput").disabled = !state.config.ai_available || !state.video.has_media;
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
  $("#chatMessages").replaceChildren();
  const welcome = document.createElement("div");
  welcome.className = "assistant-welcome";
  const icon = document.createElement("span");
  icon.textContent = "✳";
  const copy = document.createElement("p");
  copy.textContent = activeSegments().length ? "這部影片的字幕已就緒，試著問一個問題。" : "匯入字幕後，就可以開始詢問影片內容。";
  welcome.append(icon, copy);
  $("#chatMessages").append(welcome);
  try {
    const jobPayload = await request(`/api/videos/${videoId}/job`);
    if (state.video?.id === videoId) {
      state.currentJob = jobPayload.job;
      renderProcessingStatus(state.currentJob);
    }
  } catch (_) { /* Video viewing remains available if job status cannot be loaded. */ }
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
    if (state.config.ai_available) {
      query.set("auto_process", "1");
      query.set("language", $("#transcriptionLanguageSelect").value);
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
  dialog.showModal();
  switchAddVideoTab(initialTab);
}

async function importVideoFromUrl(url) {
  const submit = $("#submitUrlImportButton");
  const cancel = $("#cancelUrlImportButton");
  const status = $("#urlImportStatus");
  submit.disabled = true;
  cancel.disabled = true;
  submit.textContent = "下載中…";
  status.textContent = "已送出影片網址；下載與後續處理會在背景執行，可以關閉此頁稍後查看。";
  status.hidden = false;
  try {
    const result = await request("/api/videos/import-url", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        url, folder_id: activeFolderId($("#urlImportFolderSelect").value),
        language: $("#transcriptionLanguageSelect").value,
      }),
    });
    $("#videoUrlDialog").close();
    await refreshVideos(result.video.id);
    notify("影片已加入清單，背景下載與處理已開始");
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
      const translationInput = document.createElement("textarea");
      translationInput.value = segment.translated_text;
      translationInput.setAttribute("aria-label", "繁體中文翻譯");
      translationInput.placeholder = "繁體中文翻譯（選填）";
      const actions = document.createElement("div");
      actions.className = "transcript-editor-actions";
      const save = document.createElement("button");
      save.type = "submit";
      save.className = "small-primary";
      save.textContent = "儲存校正";
      actions.append(save);
      editor.append(sourceInput, translationInput, actions);
      editor.addEventListener("submit", async (event) => {
        event.preventDefault();
        save.disabled = true;
        try {
          const result = await request(`/api/videos/${state.video.id}/transcript/${segment.id}`, {
            method: "PUT", headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ source_text: sourceInput.value, translated_text: translationInput.value }),
          });
          const position = state.video.segments.findIndex((item) => item.id === segment.id);
          if (position >= 0) state.video.segments[position] = result.segment;
          state.editingSegmentId = null;
          renderTranscript();
          notify("字幕校正已儲存");
        } catch (error) { notify(error.message); save.disabled = false; }
      });
      copy.append(editor);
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
  $("#captionModeSelect").value = settings.caption_mode || "bilingual";
  $("#captionFormatButton").textContent = (settings.caption_format || "vtt").toUpperCase();
  syncCaptionModeButtons();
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
  const mode = state.video.settings?.caption_mode || "bilingual";
  if (mode === "none" || !segment || (!segment.source_text && !segment.translated_text)) {
    overlay.hidden = true;
    return;
  }
  const source = $("#captionSource");
  source.textContent = mode === "translated" ? (segment.translated_text || segment.source_text) : segment.source_text;
  source.hidden = !source.textContent;
  $("#captionTranslation").textContent = segment.translated_text;
  $("#captionTranslation").hidden = mode !== "bilingual" || !segment.translated_text || !segment.source_text;
  overlay.hidden = false;
}

function settingsFromForm() {
  return {
    font_size: Number($("#fontSizeInput").value),
    font_color: $("#fontColorInput").value,
    background_color: $("#backgroundColorInput").value,
    background_opacity: Number($("#opacityInput").value),
    position: $("#positionInput").value,
    caption_mode: $("#captionModeSelect").value,
    caption_format: state.video?.settings?.caption_format || "vtt",
  };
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

async function runTranscription(button = $("#transcribeButton")) {
  if (!state.video?.has_media) return notify("請先上傳影片");
  if (button) { button.disabled = true; button.textContent = "分析語音中…"; }
  try {
    const language = $("#transcriptionLanguageSelect").value;
    const result = await request(`/api/videos/${state.video.id}/transcribe${language ? `?language=${encodeURIComponent(language)}` : ""}`, { method: "POST" });
    notify(`轉錄完成，共 ${result.count} 個語音片段`);
    await refreshVideos(state.video.id);
  } catch (error) {
    notify(error.message);
  } finally {
    if (button) {
      button.disabled = false;
      button.innerHTML = button.id === "transcribeFromMenuButton" ? "重新轉錄語音" : "自動轉錄 <span>✳</span>";
    }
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
    label.textContent = "Google 搜尋資料";
    sources.append(label);
    options.webSources.forEach((source) => {
      const link = document.createElement("a");
      link.className = "source-link";
      link.href = source.link;
      link.target = "_blank";
      link.rel = "noopener noreferrer";
      link.textContent = source.title || source.link;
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
  const includeFrame = $("#includeFrameInput").checked && !$("#includeFrameInput").disabled;
  const googleSearch = $("#googleSearchInput").checked && !$("#googleSearchInput").disabled;
  if (!activeSegments().length && !includeFrame && !googleSearch) return notify("請先匯入字幕或完成語音轉錄");
  addChatMessage("user", normalized);
  const pending = addChatMessage("assistant", googleSearch ? "正在搜尋影片字幕與網路資料…" : "正在搜尋影片字幕…");
  try {
    let frameDataUrl = "";
    if (includeFrame) {
      try { frameDataUrl = captureFrame(); }
      catch (_) { notify("無法擷取目前畫面，這次提問會略過影格"); }
    }
    const result = await request(`/api/videos/${state.video.id}/ask`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        question: normalized, frame_data_url: frameDataUrl, google_search: googleSearch,
        current_time_ms: Math.max(0, Math.floor($("#videoPlayer").currentTime * 1000)),
        history: state.chatHistory.slice(-10),
      }),
    });
    pending.remove();
    addChatMessage("assistant", result.answer, { notice: result.notice, sources: result.sources, webSources: result.web_sources });
    state.chatHistory.push({ role: "user", content: normalized }, { role: "assistant", content: result.answer });
    state.chatHistory = state.chatHistory.slice(-10);
  } catch (error) {
    pending.remove();
    addChatMessage("assistant", error.message);
  }
}

function downloadExport(format) {
  if (!state.video) return;
  const link = document.createElement("a");
  const mode = state.video.settings?.caption_mode || "bilingual";
  const language = mode === "none" ? "bilingual" : mode === "translated" ? "translated" : "bilingual";
  link.href = `/api/videos/${state.video.id}/captions?format=${encodeURIComponent(format)}&language=${language}`;
  link.download = `vidora-bilingual.${format}`;
  document.body.append(link);
  link.click();
  link.remove();
}

const READING_KINDS = [
  "intro_original", "intro_zh", "summary_original", "summary_zh",
  "summary_full_original", "summary_full_zh", "transcript_original", "transcript_zh", "transcript_bilingual",
];

async function openReading() {
  if (!state.video) return;
  $("#readingTitle").textContent = `${state.video.title}｜摘要與逐字稿`;
  $("#readingSubtitle").textContent = "九種閱讀內容，可複製或下載成套資料。";
  $("#readingContent").textContent = "載入中…";
  $("#readingDialog").showModal();
  try {
    const result = await request(`/api/videos/${state.video.id}/reading`);
    state.readingDocuments = result.documents || [];
    renderReading();
  } catch (error) { $("#readingContent").textContent = error.message; }
}

function renderReading() {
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
  $("#readingContent").textContent = active?.body || "目前沒有可顯示的內容。請先匯入字幕，或使用「生成摘要」。";
  $("#copyReadingButton").disabled = !active?.available;
  $("#readingGenerateButton").disabled = !activeSegments().length || !state.config.ai_available;
  $("#readingGenerateButton").title = state.config.ai_available ? "依字幕生成六種簡介與摘要" : "請先設定 OPENAI_API_KEY";
}

async function generateReading() {
  if (!state.video) return;
  const button = $("#readingGenerateButton");
  button.disabled = true;
  button.textContent = "正在生成…";
  try {
    const result = await request(`/api/videos/${state.video.id}/reading`, { method: "POST" });
    state.readingDocuments = result.documents || [];
    state.activeReadingKind = "summary_full_zh";
    renderReading();
    notify("簡介與摘要已更新");
  } catch (error) { notify(error.message); }
  finally { button.textContent = "生成摘要"; renderReading(); }
}

function captureFrame() {
  const player = $("#videoPlayer");
  if (player.hidden || !player.videoWidth || player.readyState < 2) throw new Error("影片畫面尚未載入");
  const canvas = $("#askFramePreview");
  const scale = Math.min(1, 640 / player.videoWidth);
  canvas.width = Math.max(1, Math.round(player.videoWidth * scale));
  canvas.height = Math.max(1, Math.round(player.videoHeight * scale));
  canvas.getContext("2d").drawImage(player, 0, 0, canvas.width, canvas.height);
  $("#askFrameAttachment").hidden = false;
  return canvas.toDataURL("image/jpeg", 0.7);
}

function updateAskTimeBadge() {
  const player = $("#videoPlayer");
  $("#askTimeBadge").textContent = formatTime((player.currentTime || 0) * 1000);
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

function renderProcessingStatus(job) {
  const notice = $("#processingNotice");
  const active = Boolean(job && ["queued", "running"].includes(job.status));
  notice.hidden = !job;
  notice.classList.toggle("failed", job?.status === "failed");
  notice.classList.toggle("completed", job?.status === "completed");
  notice.classList.toggle("cancelled", job?.status === "cancelled");
  $("#processingStep").textContent = job ? `${job.step} · ${job.progress}%` : "";
  $("#processingProgress").value = Number(job?.progress || 0);
  $("#processingError").textContent = job?.error || "";
  $("#processVideoButton").disabled = !state.video?.has_media || !state.config.ai_available || active;
  $("#processVideoButton").title = !state.config.ai_available
    ? "請先設定 OPENAI_API_KEY"
    : active ? "背景工作處理中" : "背景執行轉錄、翻譯與摘要，可離開頁面稍後查看";
  const aiUnavailable = !state.config.ai_available;
  $("#transcribeFromMenuButton").disabled = !state.video?.has_media || active || aiUnavailable;
  $("#transcribeButton").disabled = !state.video?.has_media || active || aiUnavailable;
  $("#transcribeButton").title = aiUnavailable ? "請先設定 OPENAI_API_KEY" : "需要 FFmpeg 與 AI API 金鑰";
  $("#translateButton").disabled = !activeSegments().length || active || aiUnavailable;
  $("#translateButton").title = aiUnavailable ? "請先設定 OPENAI_API_KEY" : "";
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
    }
  } catch (_) { /* Polling errors should not interrupt playback. */ }
  finally { state.jobPolling = false; }
}

async function startVideoProcessing() {
  if (!state.video?.has_media) return notify("請先上傳影片");
  if (!state.config.ai_available) return notify("請先設定 OPENAI_API_KEY");
  if (activeSegments().length && !window.confirm("重新處理會以新的轉錄取代現有字幕，再翻譯並產生摘要。要繼續嗎？")) return;
  try {
    const result = await request(`/api/videos/${state.video.id}/process`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ language: $("#transcriptionLanguageSelect").value }),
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
  const modes = ["none", "translated", "bilingual"];
  const select = $("#captionModeSelect");
  select.value = modes[(modes.indexOf(select.value) + 1) % modes.length];
  saveSettings();
}

function syncCaptionModeButtons() {
  document.querySelectorAll("[data-caption-mode]").forEach((button) => {
    const selected = button.dataset.captionMode === $("#captionModeSelect").value;
    button.setAttribute("aria-pressed", String(selected));
  });
}

function toggleAskAiPanel(open = null) {
  const studyView = $("#studyView");
  const shouldOpen = open === null ? studyView.classList.contains("assistant-collapsed") : Boolean(open);
  if (shouldOpen) studyView.classList.remove("theater-mode");
  studyView.classList.toggle("assistant-collapsed", !shouldOpen);
  document.body.classList.toggle("ask-ai-open", shouldOpen);
  $("#askAiToggleButton").setAttribute("aria-expanded", String(shouldOpen));
  $("#askAiToggleButton").title = shouldOpen ? "關閉 Ask AI" : "開啟 Ask AI";
  if (shouldOpen) $("#questionInput").focus({ preventScroll: true });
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

function clearChatHistory() {
  state.chatHistory = [];
  const messages = $("#chatMessages");
  messages.replaceChildren();
  const welcome = document.createElement("div");
  welcome.className = "assistant-welcome";
  const icon = document.createElement("span");
  icon.textContent = "✳";
  const copy = document.createElement("p");
  copy.textContent = activeSegments().length ? "對話已清除。你可以重新詢問影片內容。" : "對話已清除。匯入字幕後，就可以開始詢問影片內容。";
  welcome.append(icon, copy);
  messages.append(welcome);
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
  const player = $("#videoPlayer");
  if (event.code === "Space" && !player.hidden) { event.preventDefault(); player.paused ? player.play().catch(() => {}) : player.pause(); return; }
  if ((event.key === "ArrowLeft" || event.key === "ArrowRight") && !player.hidden) {
    event.preventDefault(); player.currentTime = Math.max(0, player.currentTime + (event.key === "ArrowRight" ? 5 : -5)); return;
  }
  if (/^[0-9]$/.test(event.key) && !player.hidden && Number.isFinite(player.duration)) {
    player.currentTime = player.duration * Number(event.key) / 10; return;
  }
  if (event.key === "?" ) { $("#shortcutsDialog").showModal(); return; }
  if (key === "p") return changeVideoByOffset(-1);
  if (key === "n") return changeVideoByOffset(1);
  if (key === "c") return cycleCaptionMode();
  if (key === "r" && state.video) return openVideo(state.video.id).catch((error) => notify(error.message));
  if (key === "m" && !player.hidden) { player.muted = !player.muted; return; }
  if (key === "f" && !player.hidden) {
    if (document.fullscreenElement) document.exitFullscreen?.(); else $("#playerWrap").requestFullscreen?.();
    return;
  }
  if (key === "t") { $("#studyView").classList.toggle("theater-mode"); return; }
  if (key === "<" || key === ",") player.playbackRate = Math.max(0.25, player.playbackRate - 0.25);
  if (key === ">" || key === ".") player.playbackRate = Math.min(3, player.playbackRate + 0.25);
}

function wireEvents() {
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
  $("#transcriptionLanguageSelect").addEventListener("change", (event) => {
    $("#processingLanguageSelect").value = event.target.value;
  });
  $("#processingLanguageSelect").addEventListener("change", (event) => {
    $("#transcriptionLanguageSelect").value = event.target.value;
  });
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
    if (Math.abs(durationMs - (state.video.duration_ms || 0)) < 100) return;
    state.video.duration_ms = durationMs;
    renderVideoMeta();
    try {
      await request(`/api/videos/${state.video.id}`, {
        method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ duration_ms: durationMs }),
      });
    } catch (_) { /* Playback should remain usable if metadata could not be saved. */ }
  });
  $("#captionSettingsButton").addEventListener("click", () => {
    toggleAskAiPanel(true);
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
  $("#captionModeSelect").addEventListener("change", () => { saveSettings(); syncCaptionModeButtons(); });
  document.querySelectorAll("[data-caption-mode]").forEach((button) => button.addEventListener("click", () => {
    $("#captionModeSelect").value = button.dataset.captionMode;
    saveSettings();
  }));
  $("#captionFormatButton").addEventListener("click", () => {
    if (!state.video) return;
    const next = state.video.settings.caption_format === "ass" ? "vtt" : "ass";
    state.video.settings = { ...state.video.settings, caption_format: next };
    $("#captionFormatButton").textContent = next.toUpperCase();
    saveSettings();
    downloadExport(next);
  });
  $("#favoriteButton").addEventListener("click", toggleFavorite);
  $("#askAiToggleButton").addEventListener("click", () => toggleAskAiPanel());
  $("#closeAskAiButton").addEventListener("click", () => toggleAskAiPanel(false));
  $("#clearChatButton").addEventListener("click", clearChatHistory);
  $("#removeFrameButton").addEventListener("click", () => {
    $("#includeFrameInput").checked = false;
    $("#askFrameAttachment").hidden = true;
  });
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
    $("#assistantResizeHandle").setAttribute("aria-valuenow", String(Math.round(width)));
  }, true);
  $("#moreActionsButton").addEventListener("click", () => {
    const menu = $("#videoActionsMenu");
    menu.hidden = !menu.hidden;
    $("#moreActionsButton").setAttribute("aria-expanded", String(!menu.hidden));
  });
  $("#renameVideoButton").addEventListener("click", async () => {
    if (!state.video) return;
    const title = window.prompt("影片名稱", state.video.title);
    if (!title?.trim() || title.trim() === state.video.title) return;
    try {
      await updateVideo({ title: title.trim() }, "影片名稱已更新");
      $("#videoTitle").textContent = state.video.title;
      $("#breadcrumbTitle").textContent = state.video.title;
      $("#readingTitle").textContent = `${state.video.title}｜摘要與逐字稿`;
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
    state.editingSegmentId = activeSegments()[0].id;
    renderTranscript();
    $("#transcriptList").scrollIntoView({ behavior: "smooth", block: "start" });
  });
  $("#embedCaptionsButton").addEventListener("click", async () => {
    if (!state.video || !window.confirm("建立一部含雙語字幕的影片副本？需要 FFmpeg，原影片會保留。")) return;
    try {
      const result = await request(`/api/videos/${state.video.id}/embed-captions`, { method: "POST" });
      await refreshVideos(result.video.id);
      notify("已建立內嵌字幕副本");
    } catch (error) { notify(error.message); }
  });
  $("#openShortcutsButton").addEventListener("click", () => $("#shortcutsDialog").showModal());
  $("#readingButton").addEventListener("click", openReading);
  $("#readingButton").title = "閱讀摘要與逐字稿";
  $("#readingGenerateButton").addEventListener("click", generateReading);
  $("#closeReadingButton").addEventListener("click", () => $("#readingDialog").close());
  $("#closeShortcutsButton").addEventListener("click", () => $("#shortcutsDialog").close());
  $("#copyReadingButton").addEventListener("click", async () => {
    try { await navigator.clipboard.writeText($("#readingContent").textContent); notify("內容已複製"); }
    catch (_) { notify("瀏覽器未授權剪貼簿存取"); }
  });
  $("#refreshFrameButton").addEventListener("click", () => {
    try { captureFrame(); notify(`已擷取 ${$("#askTimeBadge").textContent} 的畫面`); }
    catch (error) { notify(error.message); }
  });
  $("#questionInput").addEventListener("keydown", (event) => {
    if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
      event.preventDefault(); $("#askForm").requestSubmit();
    }
  });
  $("#logoutButton").addEventListener("click", async () => {
    try { await request("/auth/logout", { method: "POST" }); window.location.reload(); }
    catch (error) { notify(error.message); }
  });
  document.addEventListener("keydown", handleShortcuts);
  document.addEventListener("click", (event) => {
    if (document.body.classList.contains("ask-ai-open")
      && window.matchMedia("(max-width: 960px)").matches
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
async function bootstrap() {
  try {
    state.session = await request("/api/session");
    if (!state.session.authenticated) {
      $("#authGate").hidden = false;
      $("#appShell").hidden = true;
      return;
    }
    state.config = await request("/api/config");
    $("#appShell").hidden = false;
    $("#authGate").hidden = true;
    $("#appShell").classList.toggle("authenticated", Boolean(state.session.auth_enabled));
    $("#globalSession").hidden = !state.session.auth_enabled;
    $("#sessionEmail").textContent = state.session.email || "";
    const authError = new URLSearchParams(window.location.search).get("auth_error");
    if (authError) notify(authError === "cancelled" ? "已取消 Google 登入" : "Google 登入未完成");
    await refreshVideos();
    clearInterval(state.processingTimer);
    state.processingTimer = setInterval(refreshProcessingStatus, 2500);
    refreshProcessingStatus();
  } catch (error) {
    $("#authGate").hidden = false;
    $("#appShell").hidden = true;
    $("#authMessage").textContent = `Vidora 無法連線：${error.message}`;
  }
}
bootstrap();
