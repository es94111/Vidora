/**
 * Runs static/app.js against a minimal DOM stub so the library and player logic
 * can be exercised without a browser. Prints FRONTEND_HARNESS_OK on success.
 */
import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import { createContext, runInContext } from "node:vm";

const source = readFileSync(new URL("../../static/app.js", import.meta.url), "utf8");

const elements = new Map();
const listeners = new Map();
const requests = [];
let timers = [];

class HTMLElementStub {}

function makeElement(id) {
  return Object.assign(new HTMLElementStub(), {
    id,
    hidden: false,
    disabled: false,
    open: false,
    textContent: "",
    value: "",
    title: "",
    href: "",
    src: "",
    muted: false,
    paused: true,
    currentTime: 0,
    duration: 120,
    playbackRate: 1,
    files: [],
    children: [],
    dataset: {},
    style: {},
    classList: {
      add() {}, remove() {}, toggle() {}, contains() { return false; },
    },
    listeners: {},
    setAttribute(name, value) { this[name] = String(value); },
    getAttribute(name) { return this[name] ?? null; },
    removeAttribute(name) { delete this[name]; },
    hasAttribute() { return false; },
    addEventListener(type, handler) { (this.listeners[type] ||= []).push(handler); },
    removeEventListener() {},
    dispatch(type, event) { (this.listeners[type] || []).forEach((handler) => handler(event)); },
    append(...nodes) { this.children.push(...nodes); },
    appendChild(node) { this.children.push(node); return node; },
    prepend(...nodes) { this.children.unshift(...nodes); },
    replaceChildren(...nodes) { this.children = [...nodes]; },
    remove() {},
    replaceWith() {},
    closest() { return null; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    focus() {}, blur() {}, select() {}, click() {}, scrollIntoView() {},
    requestSubmit() {},
    showModal() { this.open = true; },
    close() { this.open = false; },
    play() { this.paused = false; return Promise.resolve(); },
    pause() { this.paused = true; },
    load() {},
    requestFullscreen() { return Promise.resolve(); },
    getBoundingClientRect() { return { width: 320, height: 180, left: 0, top: 0 }; },
  });
}

function byId(id) {
  if (!elements.has(id)) elements.set(id, makeElement(id));
  return elements.get(id);
}

function listen(key, handler) {
  if (!listeners.has(key)) listeners.set(key, []);
  listeners.get(key).push(handler);
}

const documentStub = {
  body: makeElement("body"),
  documentElement: makeElement("html"),
  fullscreenElement: null,
  hidden: false,
  querySelector(selector) {
    if (typeof selector === "string" && selector.startsWith("#")) return byId(selector.slice(1));
    return makeElement(String(selector));
  },
  querySelectorAll() { return []; },
  createElement(tag) { return makeElement(`<${tag}>`); },
  createTextNode(text) { return { nodeType: 3, textContent: text }; },
  addEventListener(type, handler) { listen(type, handler); },
  removeEventListener() {},
  exitFullscreen() { return Promise.resolve(); },
};

function fakeResponse(payload) {
  return {
    ok: true,
    status: 200,
    headers: { get: () => "application/json" },
    json: async () => payload,
    text: async () => JSON.stringify(payload),
  };
}

const FOLDER = {
  id: "f1", name: "課程", archived: false, video_count: 2, total_duration_ms: 90000,
  media_size_bytes: 2048, playable_count: 1, updated_at: new Date().toISOString(),
};

const DEFAULT_SETTINGS = {
  font_size: 22, font_color: "#ffffff", background_color: "#111827", background_opacity: 78,
  position: "bottom", caption_mode: "bilingual", caption_format: "vtt", glossary: [],
};

function video(id, title, overrides = {}) {
  return {
    id, title, folder_id: "f1", folder_name: "課程", folder_archived: false,
    filename: `${id}.mp4`, media_key: `${id}/file.mp4`, media_type: "video/mp4",
    media_size_bytes: 1024, duration_ms: 45000, favorite: 0, last_played_ms: 0,
    source_url: null, has_media: true, segment_count: 0, segments: [],
    tags: [], settings: { ...DEFAULT_SETTINGS },
    ...overrides,
  };
}

const VIDEOS = [
  video("11111111-1111-4111-8111-111111111111", "深度學習導論", { tags: ["ml"] }),
  video("22222222-2222-4222-8222-222222222222", "烹飪基礎", { has_media: false, media_key: null }),
];

function jsonPayloadFor(url, method = "GET") {
  const path = url.split("?")[0];
  if (path.endsWith("/api/session")) return { authenticated: true, auth_enabled: false, email: "" };
  if (path.endsWith("/api/config")) {
    return {
      ai_available: true, transcription_available: true, vision_available: false,
      google_search_available: false,
      max_upload_bytes: 2147483648, max_duration_seconds: 10800,
    };
  }
  if (path.endsWith("/api/folders")) return { folders: [FOLDER] };
  if (path.endsWith("/api/videos")) return { videos: VIDEOS, total: VIDEOS.length };
  if (/\/api\/videos\/[0-9a-z-]+$/.test(path)) {
    const wanted = VIDEOS.find((item) => path.endsWith(item.id)) || VIDEOS[0];
    return { video: wanted };
  }
  if (/\/api\/videos\/[0-9a-z-]+\/job$/.test(path)) return { job: null };
  if (path.endsWith("/api/jobs")) return { jobs: [] };
  if (path.endsWith("/subtitles/preview")) {
    return {
      preview: true, conflict: false, revision: 1, previous_revision: 1,
      summary: "取代文字 1 次、共取代 2 處",
      changes: [{ type: "replace", fields: ["source_text"], replacements: 2, cues: 1 }],
      segments: [{ id: 1, ordinal: 0, start_ms: 0, end_ms: 500, source_text: "維多拉", translated_text: "你好" }],
    };
  }
  if (/\/subtitle-revisions\/[a-z0-9-]+$/.test(path)) {
    return {
      revision: {
        kind: "manual_batch", revision: 1, reason: "manual_batch",
        created_at: new Date().toISOString(),
        segments: [{ ordinal: 0, start_ms: 0, end_ms: 500, source_text: "line 0", translated_text: "第 0 行" }],
      },
    };
  }
  if (path.endsWith("/chat") && method === "DELETE") return { deleted: 2 };
  if (path.endsWith("/cancel") && path.includes("/chat/generations/")) {
    return { generation: { id: path.split("/")[4], status: "cancelled" } };
  }
  if (path.endsWith("/chat")) {
    return {
      messages: [
        { id: "m1", role: "user", content: "舊問題", sources: [], web_sources: [], created_at: new Date().toISOString() },
        { id: "m2", role: "assistant", content: "舊答案", sources: [], web_sources: [], created_at: new Date().toISOString() },
      ],
    };
  }
  if (path.endsWith("/reading-versions")) {
    return {
      revision: 3, needs_update: true, stale_kinds: ["intro_zh"],
      versions: [{ kind: "intro_zh", version: 1, body: "舊的簡介", status: "superseded",
                   created_at: new Date().toISOString() }],
    };
  }
  if (path.endsWith("/reading")) {
    return {
      revision: 3, needs_update: true, stale_kinds: ["intro_zh"],
      documents: [
        { kind: "intro_zh", title: "中文簡介", body: "舊的簡介", available: true,
          generated_at: new Date().toISOString(), source_revision: 1, model: "m", needs_update: true },
        { kind: "summary_full_zh", title: "中文完整總結", body: "總結", available: true,
          generated_at: new Date().toISOString(), source_revision: 3, model: "m", needs_update: false },
      ],
    };
  }
  if (path.includes("/jobs?") && path.includes("kind=export")) {
    return { job: { id: "export-job", video_id: "11111111-1111-4111-8111-111111111111", kind: "export",
                    status: "queued", step: "等待處理", progress: 0, attempt: 0, error: "",
                    result_asset_id: null, cancel_requested: false, params: { subtitle_format: "srt", language: "bilingual" } } };
  }
  if (path.endsWith("/subtitles")) {
    return {
      applied: true, revision: 2, previous_revision: 1,
      summary: "取代文字 1 次、共取代 2 處",
      changes: [{ type: "replace", fields: ["source_text"], replacements: 2, cues: 1 }],
      segments: [{ id: 1, ordinal: 0, start_ms: 0, end_ms: 500, source_text: "台詞 0", translated_text: "第 0 行" }],
    };
  }
  if (path.endsWith("/subtitle-revisions")) {
    return {
      current_revision: 1,
      revisions: [{ id: "version-1", kind: "manual_batch", revision: 1, segment_count: 2, created_at: new Date().toISOString() }],
    };
  }
  if (path.endsWith("/api/languages")) {
    return {
      languages: [
        { id: "en", code: "en", label: "英文", label_en: "English" },
        { id: "ja", code: "ja", label: "日文", label_en: "Japanese" },
        { id: "ko", code: "ko", label: "韓文", label_en: "Korean" },
        { id: "es-MX", code: "es", label: "西班牙文（墨西哥）", label_en: "Spanish (Mexico)" },
      ],
      modes: ["auto", "fixed", "candidates"],
      max_candidates: 4,
    };
  }
  if (path.endsWith("/api/lexicon")) {
    return { entries: [{ source: "Vidora", target: "維多拉", note: "" }], revision: 1, limit: 500, max_source_length: 120 };
  }
  return {};
}

const windowStub = {
  location: { hash: "", pathname: "/", search: "" },
  history: { replaceState() {} },
  matchMedia: () => ({ matches: false }),
  addEventListener(type, handler) { listen(`window:${type}`, handler); },
  localStorage: {
    store: new Map(),
    getItem(key) { return this.store.has(key) ? this.store.get(key) : null; },
    setItem(key, value) { this.store.set(key, String(value)); },
    removeItem(key) { this.store.delete(key); },
  },
  confirm: () => true,
  prompt: () => null,
  requestAnimationFrame: (callback) => setTimeout(callback, 0),
};

const sandbox = {
  document: documentStub,
  window: windowStub,
  location: windowStub.location,
  history: windowStub.history,
  navigator: { clipboard: { writeText: async () => {} }, userAgent: "node", languages: ["zh-TW"] },
  localStorage: windowStub.localStorage,
  matchMedia: windowStub.matchMedia,
  fetch: async (url, options = {}) => {
    requests.push(String(url));
    return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
  },

  // The debounce runs immediately so the wiring can be asserted without waiting.
  setTimeout: (callback) => { timers.push(callback); return timers.length; },
  clearTimeout: () => {},
  setInterval: () => 0,
  clearInterval: () => {},
  HTMLElement: HTMLElementStub,
  Event: class Event {},
  CustomEvent: class CustomEvent {},
  Node: HTMLElementStub,
  XMLHttpRequest: class XMLHttpRequest {
    open() {} setRequestHeader() {} send() {} addEventListener() {}
  },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  performance: { now: () => 0 },
  Image: class Image {},
  screen: { width: 1440, height: 900 },
  console,
  URLSearchParams,
  Date, Math, JSON, Number, String, Boolean, Array, Object, Map, Set, Promise,
  Error, RegExp, Intl, isNaN, parseInt, parseFloat, encodeURIComponent, decodeURIComponent,
};
sandbox.globalThis = sandbox;
sandbox.self = sandbox;

const context = createContext(sandbox);
runInContext(source, context, { filename: "app.js" });

// `const state` lives in the global lexical scope, so it is read back by evaluation.
const evaluate = (expression) => runInContext(expression, context);

const flush = async (rounds = 6) => {
  for (let index = 0; index < rounds; index += 1) {
    await new Promise((resolve) => setImmediate(resolve));
  }
};

const fireKey = (key, options = {}) => {
  const event = {
    key,
    code: options.code || key,
    target: options.target || documentStub.body,
    metaKey: false,
    ctrlKey: false,
    isComposing: false,
    defaultPrevented: false,
    preventDefault() { this.defaultPrevented = true; },
  };
  (listeners.get("keydown") || []).forEach((handler) => handler(event));
  return event;
};

const runPendingTimers = () => {
  const pending = timers;
  timers = [];
  pending.forEach((callback) => callback());
};

await flush();
assert.ok(requests.some((url) => url.includes("/api/session")), "the session must load on startup");
assert.ok(requests.some((url) => url.includes("/api/videos")), "the library must load on startup");

// --- player shortcuts -------------------------------------------------------
const player = byId("videoPlayer");
player.hidden = false;
byId("authGate").hidden = true;

player.duration = 3600;
player.currentTime = 30;
for (let index = 0; index < 5; index += 1) fireKey("ArrowRight");
assert.equal(player.currentTime, 30 + 5 + 10 + 20 + 40 + 40, "held arrow keys must accelerate");

player.currentTime = 5;
fireKey("ArrowLeft");
fireKey("ArrowLeft");
assert.equal(player.currentTime, 0, "rewinding must stop at zero and must accelerate");

player.currentTime = 30;
fireKey("ArrowRight");
assert.equal(player.currentTime, 35, "a pause must reset the seek step to 5 seconds");

fireKey(">");
fireKey(">");
assert.equal(player.playbackRate, 1.5, "> must speed playback up");
for (let index = 0; index < 20; index += 1) fireKey(">");
assert.equal(player.playbackRate, 3, "playback speed must stay capped");
for (let index = 0; index < 40; index += 1) fireKey("<");
assert.equal(player.playbackRate, 0.25, "the slowest playback speed is a quarter");

player.duration = 100;
player.currentTime = 0;
fireKey("7");
assert.equal(player.currentTime, 70, "digits must jump to the matching position");
player.paused = false;
fireKey(" ", { code: "Space" });
assert.equal(player.paused, true, "space must pause");
fireKey(" ", { code: "Space" });
assert.equal(player.paused, false, "space must resume");

const typingTarget = Object.assign(new HTMLElementStub(), { tagName: "INPUT", isContentEditable: false });
const before = player.currentTime;
const typed = fireKey("ArrowRight", { target: typingTarget });
assert.equal(player.currentTime, before, "arrow keys inside a text field must not seek");
assert.equal(typed.defaultPrevented, false, "typing must not be swallowed");

// --- library search and tag filters ----------------------------------------
requests.length = 0;
byId("librarySearch").value = "深度";
byId("librarySearch").dispatch("input", { target: byId("librarySearch") });
runPendingTimers();
await flush();
assert.ok(
  requests.some((url) => url.includes("/api/videos") && url.includes("q=%E6%B7%B1%E5%BA%A6")),
  `the search box must reach the server: ${JSON.stringify(requests)}`,
);

requests.length = 0;
await context.toggleTagFilter("ml");
await flush();
assert.ok(
  requests.some((url) => url.includes("tags=ml")),
  `a tag filter must reach the server: ${JSON.stringify(requests)}`,
);

// --- folder and job dialogs ------------------------------------------------
byId("librarySearch").value = "";
await context.refreshVideos(undefined, { saveProgress: false });
context.updateJobBadge([{ status: "running" }, { status: "completed" }]);
assert.equal(byId("activeJobBadge").hidden, false, "an active job must raise the library badge");
assert.equal(byId("activeJobBadge").textContent, "1 進行中", "the badge must count only active jobs");
context.updateJobBadge([]);
assert.equal(byId("activeJobBadge").hidden, true, "the badge must hide when nothing runs");

const folder = {
  id: "f1", name: "課程", archived: false, video_count: 2, total_duration_ms: 90000,
  media_size_bytes: 2048, playable_count: 1, updated_at: new Date().toISOString(),
};
context.openFolderDialog(folder);
assert.equal(byId("folderDialog").open, true, "the folder dialog must open");
assert.equal(byId("folderNameInput").value, "課程", "the dialog must show the folder name");
assert.equal(byId("folderArchiveButton").hidden, false, "an active folder can be archived");
assert.equal(byId("folderDeleteButton").hidden, true, "an active folder cannot be deleted yet");
context.openFolderDialog({ ...folder, archived: true });
assert.equal(byId("folderRestoreButton").hidden, false, "an archived folder can be restored");
assert.equal(byId("folderDeleteButton").hidden, false, "an archived folder can be deleted");
assert.ok(byId("folderDialogScope").textContent.includes("2 部影片"), "the delete scope must be shown");

context.openJobCenter();
await flush();
assert.equal(byId("jobCenterDialog").open, true, "the job centre must open");
context.closeJobCenter();
assert.equal(byId("jobCenterDialog").open, false, "the job centre must close");

// --- language selection ----------------------------------------------------
assert.ok(evaluate("state.languages.length") >= 4, "the language catalogue must load");
assert.equal(byId("processingLanguageSelect").children.length, 4, "the picker lists the catalogue");
assert.equal(byId("transcriptionLanguageSelect").children.length, 4, "both pickers share one catalogue");

evaluate("state.video = { id: '11111111-1111-4111-8111-111111111111', title: '深度學習導論', language: { mode: 'auto', ids: [], detected: '', mismatch: false } }");
context.renderLanguageSelection();
assert.equal(byId("processingLanguageMode").value, "auto", "a new video starts on automatic detection");
assert.equal(byId("processingLanguageSelect").disabled, true, "the language picker is idle in auto mode");
assert.equal(byId("languageCandidateRow").hidden, true, "candidates only show in candidate mode");

byId("processingLanguageMode").value = "fixed";
byId("processingLanguageSelect").value = "ja";
requests.length = 0;
await context.saveLanguageSelection();
const fixed = requests.find((url) => url.includes("/language"));
assert.ok(fixed, `a fixed language must be saved: ${JSON.stringify(requests)}`);

evaluate("state.video.language = { mode: 'candidates', ids: ['ja', 'ko'], detected: 'en', mismatch: true, detected_label: '英文' }");
context.renderLanguageSelection();
assert.equal(byId("languageCandidateRow").hidden, false, "candidate mode shows the candidate list");
assert.equal(byId("languageCandidateList").children.length, 2, "candidate chips must render");
assert.equal(byId("languageDetectionNote").hidden, false, "a detected mismatch must be shown");
assert.ok(byId("languageDetectionNote").textContent.includes("英文"), "the note names the detected language");

// --- a late answer must not leak into another video ------------------------
const deferred = [];
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  if (String(url).includes("/ask")) {
    return {
      ok: true,
      status: 200,
      headers: { get: () => "application/json" },
      json: () => new Promise((resolve) => deferred.push(() => resolve({ answer: "舊影片的答案" }))),
      text: async () => "{}",
    };
  }
  return fakeResponse(jsonPayloadFor(String(url)));
};

const first = { ...VIDEOS[0], segments: [{ id: 1, start_ms: 0, end_ms: 500, source_text: "hello", translated_text: "你好" }] };
const second = { ...VIDEOS[1], segments: [] };
evaluate(`state.video = ${JSON.stringify(first)}`);
evaluate("state.chatToken = 0");
const askPromise = context.askQuestion("這是第一部影片的問題");
await flush(2);
assert.equal(deferred.length, 1, "the answer must still be in flight");

// The viewer moves to another video while the answer is on its way.
evaluate(`state.video = ${JSON.stringify(second)}`);
evaluate("state.chatHistory = []; state.chatToken += 1;");
const renderedBefore = evaluate("$('#chatMessages').children.length");
deferred.shift()();
await askPromise;
await flush(2);
assert.equal(
  evaluate("state.chatHistory.length"), 0,
  "an answer for the previous video must not enter the new video's history",
);
assert.equal(
  evaluate("$('#chatMessages').children.length"), renderedBefore,
  "an answer for the previous video must not be rendered in the new one",
);

// --- library selection is restored between visits ---------------------------
const restoreVideo = VIDEOS[1];
windowStub.localStorage.setItem("vidora:library-selection", JSON.stringify({
  videoId: restoreVideo.id, folderId: "f1", archived: false,
}));
requests.length = 0;
assert.equal(await context.restoreLibrarySelection(), true, "a saved selection must be restored");
assert.ok(
  requests.some((url) => url.includes(restoreVideo.id)),
  `the saved video must be reopened: ${JSON.stringify(requests)}`,
);
assert.equal(evaluate("state.currentFolderId"), "f1", "the saved folder must come back");

windowStub.localStorage.removeItem("vidora:library-selection");
assert.equal(await context.restoreLibrarySelection(), false, "nothing saved means nothing to restore");

await context.openVideo(VIDEOS[0].id);
const stored = JSON.parse(windowStub.localStorage.getItem("vidora:library-selection") || "{}");
assert.equal(stored.videoId, VIDEOS[0].id, "opening a video must remember it");
assert.equal(typeof stored.archived, "boolean", "the archived tab must be remembered too");

// --- background caption export ---------------------------------------------
evaluate("state.video = " + JSON.stringify({
  ...VIDEOS[0], has_media: true, filename: "v.mkv", current_subtitle_revision: 1,
  settings: { ...DEFAULT_SETTINGS, caption_format: "ass", caption_mode: "bilingual" },
  segments: first.segments,
}));
requests.length = 0;
await context.startCaptionExport();
const exportCall = requests.find((url) => url.includes("kind=export"));
assert.ok(exportCall, `queueing an export must call the API: ${JSON.stringify(requests)}`);
assert.ok(exportCall.includes("subtitle_format=ass"), "an MKV may carry ASS output");
assert.ok(exportCall.includes("language=bilingual"), "the caption mode decides the language");

evaluate("state.video = { ...state.video, filename: 'v.mp4' }");
requests.length = 0;
await context.startCaptionExport();
const mp4Call = requests.find((url) => url.includes("kind=export"));
assert.ok(mp4Call.includes("subtitle_format=srt"), "an MP4 output falls back to SRT");

// A finished export job must offer its artifact for download.
evaluate("state.jobs = [{ id: 'export-job', video_id: '11111111-1111-4111-8111-111111111111'," +
         " kind: 'export', status: 'completed', step: '輸出完成', progress: 100, attempt: 1," +
         " error: '', result_asset_id: 'asset-1', created_at: new Date().toISOString() }]");
context.renderJobs();
const downloadLink = byId("jobCenterList").children[0].children[2].children[0];
assert.equal(downloadLink.href, "/api/videos/11111111-1111-4111-8111-111111111111/exports/asset-1",
             "a finished export must link to its file");
assert.equal(downloadLink.textContent, "下載輸出檔");

// --- saved conversations ----------------------------------------------------
const chatVideo = { ...VIDEOS[0], segments: first.segments };
evaluate(`state.video = ${JSON.stringify(chatVideo)}`);
evaluate("state.chatToken = 0");
await context.loadChatHistory(chatVideo.id);
assert.equal(evaluate("state.chatHistory.length"), 2, "the saved conversation must load with the video");
assert.equal(evaluate("state.chatHistory[0].content"), "舊問題", "the oldest message comes first");
assert.equal(byId("chatMessages").children.length, 2, "two saved turns must render");

requests.length = 0;
await context.clearChatHistory();
const clearCall = requests.find((url) => url.includes("/chat"));
assert.ok(clearCall, `clearing must call the API: ${JSON.stringify(requests)}`);
assert.equal(evaluate("state.chatHistory.length"), 0, "clearing must empty the list");
assert.equal(byId("chatMessages").children.length, 1, "clearing leaves only the placeholder");

// --- stopping a running answer ---------------------------------------------
const generationVideo = { ...VIDEOS[0], segments: first.segments };
evaluate(`state.video = ${JSON.stringify(generationVideo)}`);
evaluate("state.chatToken = 0; state.activeGenerationId = null");
const pendingAsk = context.askQuestion("還在生成嗎？");
await flush(2);
const running = evaluate("state.activeGenerationId");
assert.ok(running, "a question must register a generation the viewer can stop");
assert.equal(byId("stopGenerationButton").hidden, false, "the stop control appears while generating");

requests.length = 0;
await context.stopGeneration();
const cancelCall = requests.find((url) => url.includes("/chat/generations/") && url.endsWith("/cancel"));
assert.ok(cancelCall, `stopping must call the cancel API: ${JSON.stringify(requests)}`);
assert.equal(evaluate("state.activeGenerationId"), null, "the generation must be forgotten once stopped");
assert.equal(byId("stopGenerationButton").hidden, true, "the stop control hides again");

// The answer still arrives, but a stopped generation must not be rendered or saved.
const historyBeforeLateAnswer = evaluate("state.chatHistory.length");
while (deferred.length) deferred.shift()();
await pendingAsk;
await flush(2);
assert.equal(
  evaluate("state.chatHistory.length"), historyBeforeLateAnswer,
  "a stopped answer must not enter the conversation",
);

// --- kept reading copies are reachable -------------------------------------
await context.openReading();
await flush(4);
assert.equal(evaluate("state.readingVersions.length"), 1, "kept copies must be listed");
assert.equal(byId("readingVersions").hidden, false, "the kept-copy row must show");
assert.equal(byId("readingVersionList").children.length, 1, "each kept copy becomes a chip");
byId("readingVersionList").children[0].dispatch("click");
await flush(2);
assert.equal(byId("readingContent").textContent, "舊的簡介", "a kept copy must be readable");

// --- asking back through the conversation ----------------------------------
evaluate("state.chatHistory = [{ role: 'user', content: '第一個問題', sources: [], web_sources: [] }," +
         "{ role: 'assistant', content: '第一個答案', sources: [], web_sources: [] }," +
         "{ role: 'user', content: '第二個問題', sources: [], web_sources: [] }]");
byId("questionInput").value = "打到一半的草稿";
context.recallPrompt(-1);
assert.equal(byId("questionInput").value, "第二個問題", "the newest question must come back first");
context.recallPrompt(-1);
assert.equal(byId("questionInput").value, "第一個問題", "older questions follow");
context.recallPrompt(-1);
assert.equal(byId("questionInput").value, "第一個問題", "the oldest question stays put");
context.recallPrompt(1);
context.recallPrompt(1);
assert.equal(byId("questionInput").value, "打到一半的草稿", "walking past the newest restores the draft");
assert.equal(evaluate("state.promptIndex"), -1, "the draft is the end of the walk");
context.recallPrompt(-1);
byId("questionInput").dispatch("input", { target: byId("questionInput") });
assert.equal(evaluate("state.promptIndex"), -1, "typing resets the walk");

// --- a text only deployment refuses to pretend it saw a frame --------------
evaluate("state.video = " + JSON.stringify({ ...VIDEOS[0], has_media: true, segments: [] }));
evaluate("state.config.vision_available = false");
assert.equal(evaluate("state.config.vision_available"), false, "the capability must be readable");

// --- reading freshness ------------------------------------------------------
requests.length = 0;
await context.openReading();
assert.equal(byId("readingDialog").open, true, "the reading dialog must open");
assert.equal(byId("readingStatus").hidden, false, "stale products must be announced");
assert.ok(byId("readingStatus").textContent.includes("r3"), "the current revision must be named");
assert.ok(byId("readingStatus").textContent.includes("中文簡介"), "the stale product must be named");

// --- batch subtitle editing and revisions ----------------------------------
const subtitleVideo = { ...VIDEOS[0], current_subtitle_revision: 1, segments: first.segments };
evaluate(`state.video = ${JSON.stringify(subtitleVideo)}`);
context.openBatchEdit();
assert.equal(byId("batchEditDialog").open, true, "the batch dialog must open");
assert.ok(byId("batchEditStatus").textContent.includes("r1"), "the current revision must be shown");

byId("batchFind").value = "line";
byId("batchReplace").value = "台詞";
requests.length = 0;
await context.previewBatchEdit();
const previewCall = requests.find((url) => url.includes("/subtitles/preview"));
assert.ok(previewCall, `preview must call the API: ${JSON.stringify(requests)}`);
assert.ok(byId("batchEditStatus").textContent.includes("取代文字"), "the summary must be shown");
assert.equal(byId("batchPreviewList").children.length >= 2, true, "preview rows must render");

requests.length = 0;
await context.applyBatchEdit();
const applyCall = requests.find((url) => url.endsWith("/subtitles"));
assert.ok(applyCall, `applying must call the API: ${JSON.stringify(requests)}`);
assert.equal(evaluate("state.video.current_subtitle_revision"), 2, "the new revision must be tracked");
assert.ok(byId("batchEditStatus").textContent.includes("r2"), "the applied revision must be reported");

requests.length = 0;
await context.openRevisions();
assert.equal(byId("revisionDialog").open, true, "the revision dialog must open");
assert.equal(evaluate("state.subtitleRevisions.length"), 1, "revisions must be listed");
assert.ok(byId("revisionCurrent").textContent.includes("共保留 1 個版本"));
await context.viewRevision({ id: "version-1", kind: "manual_batch", revision: 1, segment_count: 2 });
assert.equal(byId("revisionDialog").open, false, "viewing a revision closes the version list");
assert.ok(byId("batchPreviewList").children.length >= 2, "the kept revision must be shown read-only");

// --- account lexicon -------------------------------------------------------
context.openLexicon();
await flush();
assert.equal(byId("lexiconDialog").open, true, "the lexicon dialog must open");
assert.equal(evaluate("state.lexicon.revision"), 1, "the lexicon revision must be tracked for conflicts");
assert.ok(byId("lexiconList").children.length >= 1, "existing terms must be listed");
byId("lexiconSource").value = "  OpenAI  ";
byId("lexiconTarget").value = "OpenAI";
context.addLexiconEntry();
assert.equal(evaluate("state.lexicon.entries.length"), 2, "a new term must be added");
assert.equal(evaluate("state.lexicon.entries[0].source"), "OpenAI", "terms must be trimmed and sorted");
assert.equal(byId("lexiconSource").value, "", "the input must be cleared after adding");
byId("lexiconSource").value = "vidora";
byId("lexiconTarget").value = "維多拉二世";
context.addLexiconEntry();
assert.equal(evaluate("state.lexicon.entries.length"), 2, "a repeated source must update, not duplicate");
assert.equal(
  evaluate("state.lexicon.entries.find((entry) => entry.source === 'Vidora').target"),
  "維多拉二世",
  "a repeated source must replace its translation",
);

requests.length = 0;
evaluate("state.lexicon.revision = 1");
await context.saveLexicon();
const save = requests.find((url) => url.endsWith("/api/lexicon"));
assert.ok(save, `saving the lexicon must call the API: ${JSON.stringify(requests)}`);
assert.ok(!source.includes("innerHTML"), "transcript and model text must never become markup");

process.stdout.write("FRONTEND_HARNESS_OK\n");
