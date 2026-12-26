/**
 * Runs static/app.js against a minimal DOM stub so the library and player logic
 * can be exercised without a browser. Prints FRONTEND_HARNESS_OK on success.
 */
import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import { createContext, runInContext } from "node:vm";

const CAPTION_STYLE_SCHEMA = JSON.parse(readFileSync(new URL("./fixtures/captions-schema.json", import.meta.url), "utf8"));

/** One text node as the document stub creates it. */
interface HarnessTextNodeStub {
  nodeType: number;
  textContent: string;
}

/** A node under a stub element: an element, a text node or bare text. */
type HarnessNodeStub = HarnessElement | HarnessTextNodeStub | string;

/** The class-list shim every stub element carries. */
interface HarnessClassListStub {
  add(...values: string[]): void;
  remove(...values: string[]): void;
  toggle(value: string, force?: boolean): boolean;
  contains(value: string): boolean;
  values(): string[];
}

/** The inline-style shim: assignments land beside the recorded `values`. */
interface HarnessStyleStub {
  values: Record<string, string>;
  fontSize: string;
  webkitTextStroke: string;
  transform: string;
  letterSpacing: string;
  setProperty(name: string, value: string): void;
  getPropertyValue(name: string): string;
  removeProperty(name: string): void;
}

/** One synthetic event handed to a stub listener. */
interface HarnessEventStub {
  type?: string;
  key?: string;
  code?: string;
  metaKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
  isComposing?: boolean;
  defaultPrevented?: boolean;
  lengthComputable?: boolean;
  loaded?: number;
  total?: number;
  target?: HarnessEventTargetStub;
  dataTransfer?: HarnessDataTransferStub;
  composedPath?(): HarnessElement[];
  preventDefault?(): void;
}

/** What a synthetic event may point at. */
type HarnessEventTargetStub = HarnessElement | HarnessOpenerStub | HarnessTypingTargetStub;

/** The text-field stand-in that must swallow no keyboard shortcuts. */
interface HarnessTypingTargetStub {
  tagName: string;
  isContentEditable: boolean;
}

/** One actions-menu row or dialog opener: only what the focus logic reads. */
interface HarnessOpenerStub {
  id?: string;
  disabled?: boolean;
  closest(selector: string): object | null;
  focus?(): void;
}

/** The drag payload stand-in used by the reorder tests. */
interface HarnessDataTransferStub {
  setData?(format: string, data: string): void;
}

/** One stub listener as the tested scripts register them. */
type HarnessListenerStub = (event: HarnessEventStub) => unknown;

/** One zero-argument callback: a timer, a deferred reply or a plain task. */
type HarnessTimerStub = () => void;

/** A promise resolver the tests capture and call with a response. */
type HarnessResolveStub = (value: HarnessResponseStub | PromiseLike<HarnessResponseStub>) => void;

/** A promise resolver the tests capture and call without a value. */
type HarnessVoidResolveStub = (value?: HarnessResponseStub) => void;

/** A promise rejecter the tests capture. */
type HarnessRejectStub = (reason?: Error) => void;

/** The 2-D canvas shim returned by getContext. */
interface HarnessCanvasStub {
  drawImage(source: HarnessElement, ...dimensions: number[]): void;
}

/** The bounding box returned by getBoundingClientRect. */
interface HarnessRectStub {
  width: number;
  height: number;
  left: number;
  top: number;
}

/** The native text track recorded on a stub track element. */
interface HarnessTextTrackStub {
  mode: string;
}

/** The media error assigned to the stub player. */
interface HarnessMediaErrorStub {
  code: number;
}

/** One file staged on a stub file input. */
interface HarnessFileStub {
  name: string;
  size: number;
  type: string;
}

/** One blob handed to the stub XMLHttpRequest. */
interface HarnessBlobStub {
  size: number;
}

/** One DOM stub element: the members the harness and the tested scripts touch. */
interface HarnessElement {
  [key: string]: unknown;
  id: string;
  className: string;
  hidden: boolean;
  disabled: boolean;
  checked: boolean;
  open: boolean;
  value: string;
  title: string;
  href: string;
  src: string;
  muted: boolean;
  paused: boolean;
  seeking: boolean;
  preload: string;
  currentTime: number;
  duration: number;
  playbackRate: number;
  readyState: number;
  videoWidth: number;
  videoHeight: number;
  width: number;
  height: number;
  files: HarnessFileStub[];
  children: HarnessElement[];
  parentElement: HarnessElement | null;
  dataset: Record<string, string | undefined>;
  style: HarnessStyleStub;
  classList: HarnessClassListStub;
  listeners: Record<string, HarnessListenerStub[]>;
  error: HarnessMediaErrorStub | null;
  track: HarnessTextTrackStub | null;
  textContent: string;
  focusCount: number;
  playCount: number;
  setAttribute(name: string, value: string): void;
  getAttribute(name: string): unknown;
  removeAttribute(name: string): void;
  hasAttribute(): boolean;
  addEventListener(type: string, handler: HarnessListenerStub): void;
  removeEventListener(type: string, handler: HarnessListenerStub): void;
  dispatch(type: string, event?: HarnessEventStub): void;
  append(...nodes: HarnessElement[]): void;
  appendChild(node: HarnessElement): HarnessElement;
  prepend(...nodes: HarnessElement[]): void;
  replaceChildren(...nodes: HarnessElement[]): void;
  remove(): void;
  replaceWith(): void;
  closest(selector?: string): HarnessElement | null;
  querySelector(selector: string): HarnessElement | null;
  querySelectorAll(selector: string): HarnessElement[];
  focus(): void;
  blur(): void;
  select(): void;
  click(): void;
  scrollIntoView(): void;
  requestSubmit(): void;
  reset(): void;
  showModal(): void;
  close(): void;
  play(): Promise<void>;
  pause(): void;
  load(): void;
  requestFullscreen(): Promise<void>;
  getContext(): HarnessCanvasStub;
  toDataURL(): string;
  getBoundingClientRect(): HarnessRectStub;
}

/** The style object of one generated caption CSS rule. */
interface HarnessCaptionRuleStyleStub {
  fontSize: string;
  fontFamily: string;
}

/** One generated caption CSS rule as the sheet stores it. */
interface HarnessCaptionRuleStub {
  selectorText: string;
  style: HarnessCaptionRuleStyleStub;
}

/** The replaceState side of the window stub. */
interface HarnessHistoryStub {
  calls: string[];
  replaceState(this: HarnessHistoryStub, data: object | null, title: string | null, url?: string | null): void;
}

/** One stub XMLHttpRequest handler. */
type HarnessXhrHandlerStub = (event?: HarnessEventStub) => void;

/** The upload shim on the stub XMLHttpRequest. */
interface HarnessXhrUploadStub {
  addEventListener(type: string, handler: HarnessXhrHandlerStub): void;
}

/** The clipboard shim on the window stub. */
interface HarnessClipboardStub {
  writeText(text: string): Promise<void>;
  write?: (() => Promise<void>) | null;
}

/** One decoded JSON value at a stub or vm boundary. */
interface HarnessJsonPayloadStub {
  [key: string]: unknown;
}

/** One request as the harness issues it. */
interface HarnessRequestOptionsStub {
  method?: string;
  body?: string;
  headers?: Record<string, string>;
}

/** The response headers the tested scripts read. */
interface HarnessHeadersStub {
  get(name: string): string;
}

/** The fetch response shape the tested scripts consume. */
interface HarnessResponseStub {
  ok: boolean;
  status: number;
  headers: HarnessHeadersStub;
  json(): Promise<HarnessJsonPayloadStub>;
  text?(): Promise<string>;
}

/** The caption engine handle exported by captions.js for the tests. */
interface HarnessCaptionEngineStub {
  nativePayload(): string;
  syncNativeTrack(): boolean;
  clear(): void;
  pages(text: string, container: HarnessElement): string[];
}

/** The layout helpers exposed as window.VidoraCaptions. */
interface HarnessCaptionsApiStub {
  layoutItems(layout: HarnessJsonPayloadStub | null): HarnessJsonPayloadStub[];
}

/** One subtitle cue as the fixture builder assembles it. */
interface HarnessSegmentStub {
  id?: number;
  ordinal?: number;
  start_ms: number;
  end_ms?: number;
  source_text: string;
  translated_text?: string;
  speaker?: string;
}

/** The caption settings object stored on a video row. */
interface HarnessCaptionSettingsStub {
  font_size: number;
  font_color: string;
  background_color: string;
  background_opacity: number;
  position: string;
  caption_mode: string;
  caption_format: string;
  glossary: string[];
  caption_language_override?: string | null;
}

/** One library video row as the fixture builder assembles it. */
interface HarnessVideoStub {
  id: string;
  title: string;
  folder_id: string;
  folder_name: string;
  folder_archived: boolean;
  filename: string;
  media_key: string | null;
  media_type: string;
  media_size_bytes: number;
  duration_ms: number;
  favorite: number;
  last_played_ms: number;
  source_url: null;
  has_media: boolean;
  segment_count: number;
  segments: HarnessSegmentStub[];
  tags: string[];
  settings: HarnessCaptionSettingsStub;
  current_subtitle_revision?: number;
}

/** The per-video overrides the fixture builder spreads over the base row. */
interface HarnessVideoPatchStub {
  tags?: string[];
  has_media?: boolean;
  media_key?: string | null;
  filename?: string;
  duration_ms?: number;
  segments?: HarnessSegmentStub[];
  current_subtitle_revision?: number;
}

/** One folder row as the dialog test builds it. */
interface HarnessFolderStub {
  id: string;
  name: string;
  archived: boolean;
  video_count: number;
  total_duration_ms: number;
  media_size_bytes: number;
  playable_count: number;
  updated_at: string;
}

/** One job row as the job-centre tests build it. */
interface HarnessJobStub {
  id: string;
  video_id: string;
  kind: string;
  status: string;
  step: string;
  progress: number;
  attempt: number;
  error: string;
  created_at: string;
  started_at: string;
  finished_at?: string;
}

/** The job fields the badge counts. */
interface HarnessJobSummaryStub {
  status: string;
}

/** One cue key as the layout lookup receives it. */
interface HarnessCueKeyStub {
  id: number;
  ordinal: number;
}

/** One batch-edit preview as the dialog renders it. */
interface HarnessBatchPreviewStub {
  segments: HarnessSegmentStub[];
}

/** One translation candidate row. */
interface HarnessTranslationItemStub {
  id: number;
  start_ms: number;
  end_ms: number;
  source_text: string;
  current_text: string;
  candidate_text: string;
}

/** One completed translation candidate review. */
interface HarnessTranslationPreviewStub {
  id: string;
  video_id: string;
  base_revision: number;
  stale: boolean;
  items: HarnessTranslationItemStub[];
}

/** One saved subtitle revision as the list supplies it. */
interface HarnessRevisionStub {
  id: string;
  kind: string;
  revision: number;
  segment_count: number;
}

/** One language selection as the pickers exchange it. */
interface HarnessLanguageSelectionStub {
  mode: string;
  ids: string[];
}

/** One chat turn's optional extras as the harness supplies them. */
interface HarnessChatOptionsStub {
  metadata?: HarnessChatMetadataStub;
  context?: HarnessChatContextStub;
}

/** The model and usage metadata recorded on a chat turn. */
interface HarnessChatMetadataStub {
  model?: { provider?: string; model_id: string };
  usage?: HarnessChatUsageStub;
  suggestions?: HarnessSuggestionStub;
}

/** The token usage recorded on a chat turn. */
interface HarnessChatUsageStub {
  input_tokens?: number;
  output_tokens?: number;
  total_tokens?: number;
  cached_tokens?: number;
}

/** The follow-up suggestion lists a saved answer may carry. */
interface HarnessSuggestionStub {
  similar: string[];
  related: string[];
}

/** The per-turn context metadata recorded alongside a chat message. */
interface HarnessChatContextStub {
  snapshot_time_ms?: number;
  frame_attachment?: boolean;
  frame_status?: string;
  search_used?: boolean;
  subtitle_revision?: number;
  summary_revision?: number;
  frame_thumbnail?: string;
}

/** One saved chat message as the history endpoint returns it. */
interface HarnessSavedMessageStub {
  role: string;
  content: string;
  context?: HarnessChatContextStub;
}

/** One /ask request body as the tests inspect it. */
interface HarnessAskBodyStub {
  question: string;
  snapshot_time_ms: number;
  frame_data_url: string;
  current_time_ms?: number;
}

/** One playlist preview row as the import dialog builds it. */
interface HarnessPlaylistRowStub {
  selectable: boolean;
  node: HarnessElement;
  checkbox: HarnessElement;
}

/** One import request body as the playlist tests inspect it. */
interface HarnessImportRequestBodyStub {
  download_resolution?: string;
  import_mode?: string;
  auto_process?: boolean;
  preview_id?: string;
}

/** One recorded playlist request. */
interface HarnessPlaylistRequestStub {
  path: string;
  body: HarnessImportRequestBodyStub | null;
}

/** One request body captured from a fetch call. */
interface HarnessCapturedBodyStub {
  url: string;
  body: string;
}

/** One playlist preview reply as the tests swap it in. */
type HarnessPreviewReply = (body: HarnessImportRequestBodyStub | null) => Promise<HarnessResponseStub>;

/** One playlist confirmation reply as the tests swap it in. */
type HarnessConfirmReply = (body: HarnessImportRequestBodyStub | null) => Promise<HarnessResponseStub>;

/** One recorded timeline chapter request. */
interface HarnessTimelineRequestStub {
  url: string;
  method: string;
}

/** One recorded owner-folder order call. */
interface HarnessOwnerCallStub {
  path: string;
  method: string | undefined;
  payload: HarnessJsonPayloadStub | null;
}

/** One recorded subtitle-layout restore request. */
interface HarnessRestoreRequestStub {
  url: string;
  body: HarnessJsonPayloadStub;
}

/** One uploaded chunk as the stub XMLHttpRequest records it. */
interface HarnessChunkUploadStub {
  url: string;
  start: number;
  size: number;
}

/** One page of the library as the pagination tests receive it. */
interface HarnessLibraryPageStub {
  videos: HarnessVideoIdStub[];
  total: number;
}

/** The id field of one paginated library row. */
interface HarnessVideoIdStub {
  id: string;
}

/** The saved library selection as the restore test reads it. */
interface HarnessLibrarySelectionStub {
  videoId?: string;
  folderId?: string;
  archived?: boolean;
}

/** One pending video switch gate as the race tests hold it. */
interface HarnessGateStub {
  videoId?: string;
  waiting: HarnessVoidResolveStub[];
  released: boolean;
}

/** The validated style schema the panel renders from. */
interface HarnessStyleSchemaStub {
  groups: string[];
  fields: { key: string }[];
}

/** An error carrying an HTTP status, as the request helper throws it. */
interface HarnessStatusErrorStub extends Error {
  status: number;
}

/** One file handed to the chunked uploader. */
interface HarnessUploadFileStub {
  name: string;
  size: number;
  type: string;
  lastModified: number;
  slice(start: number, end: number): HarnessBlobStub;
}

/** The document stub as the chat panel reads it back. */
interface HarnessDocumentStub {
  body: HarnessElement;
}

/** The library, player and chat functions the tested scripts expose. */
interface HarnessContext {
  document: HarnessDocumentStub;
  VidoraCaptions: HarnessCaptionsApiStub;
  request(path: string, options?: HarnessRequestOptionsStub): Promise<HarnessJsonPayloadStub>;
  bootstrap(): Promise<void>;
  restoreLibrarySelection(): Promise<boolean>;
  refreshVideos(preferredVideoId?: string | null, options?: { saveProgress?: boolean }): Promise<void>;
  fetchLibraryVideos(params: URLSearchParams): Promise<HarnessLibraryPageStub>;
  openVideo(videoId: string): Promise<void>;
  openVideoFromHash(): Promise<boolean>;
  toggleTagFilter(tag: string): Promise<void>;
  reorderFolderVideo(videoId: string, beforeVideoId: string): Promise<void>;
  moveSelectedVideos(): Promise<void>;
  undoLibraryMove(undoId: string): Promise<void>;
  renderMoveUndos(): void;
  renderVideoNav(): void;
  renderChatPlaceholder(content: string, options: HarnessChatOptionsStub): void;
  updateJobBadge(jobs: HarnessJobSummaryStub[]): void;
  renderJobs(): void;
  jobElapsedText(job: HarnessJobStub, nowMs: number): string;
  formatElapsed(milliseconds: number): string;
  tickElapsedLabels(): void;
  refreshProcessingStatus(): Promise<void>;
  openFolderDialog(folder: HarnessFolderStub): void;
  openJobCenter(): void;
  closeJobCenter(): void;
  renderLanguageSelection(): void;
  saveLanguageSelection(): Promise<void>;
  renderLanguagePicker(target: string, selection: HarnessLanguageSelectionStub): void;
  addImportLanguageCandidate(): void;
  validateLanguageSelection(selection: HarnessLanguageSelectionStub): HarnessLanguageSelectionStub;
  applySettings(): void;
  playerCaptionMode(): string;
  selectPlayerCaptionMode(mode: string): void;
  activeCaptionLanguageDefault(): string;
  cycleCaptionMode(): void;
  renderCaptionStylePanel(): void;
  renderCurrentCaption(): void;
  subtitleLayoutCueFor(cue: HarnessCueKeyStub, index: number): HarnessJsonPayloadStub | null;
  openCaptionOutput(kind: string): void;
  submitCaptionOutput(): Promise<void>;
  renderBatchPreview(preview: HarnessBatchPreviewStub, title: string): void;
  openBatchEdit(): void;
  previewBatchEdit(): Promise<void>;
  applyBatchEdit(): Promise<void>;
  openRevisions(): Promise<void>;
  viewRevision(revision: HarnessRevisionStub): Promise<void>;
  renderTranscript(): void;
  openSubtitleEditor(): void;
  openLexicon(): void;
  addLexiconEntry(): void;
  saveLexicon(): Promise<void>;
  openCorrectionLexicon(): Promise<void>;
  addCorrectionRule(): void;
  saveCorrectionLexicon(): Promise<void>;
  discardCorrectionDraft(): Promise<void>;
  renderBuildInfo(): void;
  showUrlImportDialog(): void;
  importVideoFromUrl(url: string): Promise<void>;
  populateFolderSelect(): void;
  importSelectedPlaylistVideos(): Promise<void>;
  discardPlaylistImportPreview(): void;
  runTranscription(): Promise<void>;
  runTranslation(): Promise<void>;
  renderTranslationPreview(preview: HarnessTranslationPreviewStub): void;
  generateReading(): Promise<void>;
  openReading(): Promise<void>;
  renderReading(): void;
  renderReadingBody(container: HarnessElement, body: string, kind: string): void;
  askQuestion(question: string): Promise<boolean>;
  stopGeneration(): Promise<void>;
  loadChatHistory(videoId: string): Promise<void>;
  clearChatHistory(): Promise<void>;
  addChatMessage(role: string, content: string, options: HarnessChatOptionsStub): HarnessElement;
  updateChatContext(message: HarnessElement, turnContext: HarnessChatContextStub): void;
  recallPrompt(direction: number): void;
  captureFrame(): void;
  clearAskSnapshot(): void;
  clearAskFixedTime(): void;
  updateAskTimeBadge(): void;
  updateAskPanelDensity(): void;
  toggleAskAiPanel(open: boolean, tab?: string): void;
  handleShortcuts(event: HarnessEventStub): void;
  openDialogById(selector: string, opener?: HarnessOpenerStub): void;
  closeDialogById(selector: string): void;
  openDialog(dialog: HarnessElement, opener: HarnessOpenerStub): void;
  closeDialog(dialog: HarnessElement): void;
  uploadVideo(file: HarnessUploadFileStub): Promise<void>;
}

const source = readFileSync(new URL("../../static/app.js", import.meta.url), "utf8");
const captionSource = readFileSync(new URL("../../static/captions.js", import.meta.url), "utf8");
const captionSheet = {
  cssRules: [] as HarnessCaptionRuleStub[],
  insertRule(selector: string, index: number) {
    const rule = { selectorText: selector.replace(/\s*\{\}$/, ""), style: {} as HarnessCaptionRuleStyleStub };
    this.cssRules.splice(index, 0, rule);
    return index;
  },
  deleteRule(index: number) { this.cssRules.splice(index, 1); },
};

const elements = new Map<string, HarnessElement>();
const listeners = new Map<string, HarnessListenerStub[]>();
const requests: string[] = [];
const chunkUploads: HarnessChunkUploadStub[] = [];
let chunkConflicts: number[] = [];
let timers: HarnessTimerStub[] = [];

/** The text of one node; an element already sums up its own children. */
const nodeText = (node: HarnessNodeStub) => {
  if (typeof node === "string") return node;
  if (!node || typeof node !== "object") return "";
  return typeof node.textContent === "string" ? node.textContent : "";
};

class HTMLElementStub {}

/** The nodes under one element that match a class or an id selector. */
function queryWithin(root: HarnessElement, selector: string) {
  const wanted = String(selector || "").replace(/^\./, "");
  const isClass = Boolean(selector) && selector.startsWith(".");
  const found: HarnessElement[] = [];
  const walk = (node: HarnessElement) => {
    (node?.children || []).forEach((child: HarnessElement) => {
      const classes = [...String(child.className || "").split(/\s+/), ...(child.classList?.values() || [])];
      const matches = selector === "[data-question]" ? typeof child.dataset?.question === "string"
        : selector === "[data-resolution]" ? typeof child.dataset?.resolution === "string"
        : isClass ? wanted.split(".").every((name) => classes.includes(name))
        : child.id === wanted || child.id === `<${wanted}>`;
      if (matches) found.push(child);
      walk(child);
    });
  };
  walk(root);
  return found;
}

function makeElement(id: string): HarnessElement {
  let ownText = "";
  const element = Object.assign(new HTMLElementStub(), {
    id,
    hidden: false,
    disabled: false,
    open: false,
    value: "",
    title: "",
    href: "",
    src: "",
    muted: false,
    paused: true,
    currentTime: 0,
    duration: 120,
    playbackRate: 1,
    readyState: 4,
    videoWidth: 640,
    videoHeight: 360,
    width: 0,
    height: 0,
    files: [] as HarnessFileStub[],
    children: [] as HarnessElement[],
    dataset: {} as Record<string, string | undefined>,
    style: {
      values: {} as Record<string, string>,
      setProperty(this: HarnessStyleStub, name: string, value: string) { this.values[name] = String(value); },
      getPropertyValue(this: HarnessStyleStub, name: string) { return this.values[name] || ""; },
      removeProperty(this: HarnessStyleStub, name: string) { delete this.values[name]; },
    },
    classList: (() => {
      const names = new Set<string>();
      return {
        add(...values: string[]) { values.forEach((value) => names.add(value)); },
        remove(...values: string[]) { values.forEach((value) => names.delete(value)); },
        toggle(value: string, force?: boolean) {
          const on = force === undefined ? !names.has(value) : Boolean(force);
          if (on) names.add(value); else names.delete(value);
          return on;
        },
        contains(value: string) { return names.has(value); },
        values() { return [...names]; },
      };
    })(),
    listeners: {},
    setAttribute(this: HarnessElement, name: string, value: string) { this[name] = String(value); },
    getAttribute(this: HarnessElement, name: string): unknown { return this[name] ?? null; },
    removeAttribute(this: HarnessElement, name: string) { delete this[name]; },
    hasAttribute() { return false; },
    addEventListener(this: HarnessElement, type: string, handler: HarnessListenerStub) { (this.listeners[type] ||= []).push(handler); },
    removeEventListener(this: HarnessElement, type: string, handler: HarnessListenerStub) { this.listeners[type] = (this.listeners[type] || []).filter((item: HarnessListenerStub) => item !== handler); },
    dispatch(this: HarnessElement, type: string, event: HarnessEventStub = {}) { (this.listeners[type] || []).forEach((handler: HarnessListenerStub) => handler(event)); },
    append(this: HarnessElement, ...nodes: HarnessElement[]) {
      for (const node of nodes) {
        if (node && typeof node === "object") {
          node.remove?.();
          node.parentElement = this;
          if (node.id && !node.id.startsWith("<")) elements.set(node.id, node);
        }
        this.children.push(node);
      }
    },
    appendChild(this: HarnessElement, node: HarnessElement) { this.append(node); return node; },
    prepend(this: HarnessElement, ...nodes: HarnessElement[]) {
      nodes.forEach((node) => { node.remove?.(); node.parentElement = this; });
      this.children.unshift(...nodes);
    },
    replaceChildren(this: HarnessElement, ...nodes: HarnessElement[]) {
      this.children.forEach((node: HarnessElement) => { if (node && typeof node === "object") node.parentElement = null; });
      this.children = []; ownText = ""; this.append(...nodes);
    },
    remove(this: HarnessElement) {
      if (this.parentElement) {
        this.parentElement.children = this.parentElement.children.filter((node: HarnessElement) => node !== this);
        this.parentElement = null;
      }
    },
    replaceWith() {},
    closest(): HarnessElement | null { return null; },
    querySelector(selector: string) { return queryWithin(element as HarnessElement, selector)[0] || null; },
    querySelectorAll(selector: string) { return queryWithin(element as HarnessElement, selector); },
    focusCount: 0,
    focus(this: HarnessElement) { this.focusCount += 1; }, blur() {}, select() {}, click() {}, scrollIntoView() {},
    requestSubmit() {},
    reset() {},
    showModal(this: HarnessElement) { this.open = true; },
    close(this: HarnessElement) { this.open = false; },
    playCount: 0,
    play(this: HarnessElement) { this.playCount += 1; this.paused = false; return Promise.resolve(); },
    pause(this: HarnessElement) { this.paused = true; },
    load() {},
    requestFullscreen() { return Promise.resolve(); },
    // Enough of a canvas for the frame snapshot to be captured and previewed.
    getContext(): HarnessCanvasStub { return { drawImage() {} }; },
    toDataURL() { return "data:image/jpeg;base64,AAAA"; },
    getBoundingClientRect() { return { width: 320, height: 180, left: 0, top: 0 }; },
  });
  // Reading textContent back must reflect what was rendered, so a test can
  // assert on a node tree the same way a browser would show it.
  Object.defineProperty(element, "textContent", {
    get() { return ownText + element.children.map(nodeText).join(""); },
    set(value) { ownText = String(value ?? ""); element.children = []; },
    configurable: true,
  });
  return element as HarnessElement;
}

function byId(id: string): HarnessElement {
  if (!elements.has(id)) elements.set(id, makeElement(id));
  return elements.get(id)!;
}

function listen(key: string, handler: HarnessListenerStub) {
  if (!listeners.has(key)) listeners.set(key, []);
  listeners.get(key)!.push(handler);
}

const selectorElements = new Map<string, HarnessElement>();

const documentStub = {
  body: makeElement("body"),
  documentElement: makeElement("html"),
  fullscreenElement: null,
  hidden: false,
  querySelector(selector: string) {
    if (selector === 'link[data-vidora-captions]') return { sheet: captionSheet };
    if (typeof selector === "string" && selector.startsWith("#")) return byId(selector.slice(1));
    // Enough attribute support for the "is a dialog open?" check.
    if (selector === "dialog[open]") {
      for (const element of elements.values()) if (element.open) return element;
      return null;
    }
    // Class selectors are cached so a test can read back what the page wrote.
    if (typeof selector === "string") {
      if (!selectorElements.has(selector)) selectorElements.set(selector, makeElement(selector));
      return selectorElements.get(selector)!;
    }
    return makeElement(String(selector));
  },
  querySelectorAll(selector: string) {
    return [...new Set([...elements.values()].flatMap((root) => queryWithin(root, selector)))];
  },
  createElement(tag: string) { return makeElement(`<${tag}>`); },
  createElementNS(_namespace: string, tag: string) { return makeElement(`<${tag}>`); },
  createTextNode(text: string) { return { nodeType: 3, textContent: text }; },
  addEventListener(type: string, handler: HarnessListenerStub) { listen(type, handler); },
  removeEventListener(type: string, handler: HarnessListenerStub) { listeners.set(type, (listeners.get(type) || []).filter((item: HarnessListenerStub) => item !== handler)); },
  exitFullscreen() { return Promise.resolve(); },
};

function fakeResponse(payload: HarnessJsonPayloadStub) {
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

// Two-line caption pages: the workspace checks below show approved two-line
// layouts whole; the one-line default budget is covered by the caption
// engine harnesses.
const DEFAULT_SETTINGS = {
  font_size: 22, font_color: "#ffffff", background_color: "#111827", background_opacity: 78,
  position: "bottom", caption_mode: "bilingual", caption_format: "vtt", glossary: [],
  max_lines: 2, secondary_max_lines: 2,
};

function video(id: string, title: string, overrides: HarnessVideoPatchStub = {}): HarnessVideoStub {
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

function jsonPayloadFor(url: string, method = "GET", body = ""): HarnessJsonPayloadStub {
  const path = url.split("?")[0];
  if (path.endsWith("/subtitles/preview") && String(body).includes('"split_long"')) {
    return {
      preview: true, conflict: false, revision: 2, previous_revision: 1,
      summary: "切成短句：2 段→4 段",
      changes: [{ type: "split_long", cues: 2, pieces: 2, before: 2, after: 4 }],
      segments: [
        { id: 1, ordinal: 0, start_ms: 0, end_ms: 3000, source_text: "First sentence.", translated_text: "第一句。" },
        { id: null, ordinal: 1, start_ms: 3000, end_ms: 5500, source_text: "Second sentence.", translated_text: "第二句。" },
      ],
    };
  }
  if (path.endsWith("/api/session")) return { authenticated: true, auth_enabled: false, email: "" };
  if (path.endsWith("/api/videos") && method === "POST") {
    return { video: video("33333333-3333-4333-8333-333333333333", "上傳影片") };
  }
  if (/\/api\/videos\/[^/]+\/uploads$/.test(path) && method === "POST") {
    return { upload: { upload_id: "u".repeat(32), offset: 0, chunk_size: 2, size: 5 } };
  }
  if (/\/api\/videos\/[^/]+\/uploads\/[^/]+\/complete$/.test(path) && method === "POST") {
    return { video: video("33333333-3333-4333-8333-333333333333", "上傳影片"), job: { id: "upload-job" } };
  }
  if (path.endsWith("/api/config")) {
    return {
      version: "9.9.9", build_commit: "abc1234",
      caption_style: CAPTION_STYLE_SCHEMA,
      ai_available: true, transcription_available: true, vision_available: false,
      web_search_available: false,
      max_upload_bytes: 2147483648, upload_chunk_bytes: 4194304,
      max_duration_seconds: 0,
    };
  }
  if (path.endsWith("/api/videos/move-undos")) return { undos: [] };
  if (/\/api\/folders\/[^/]+\/order$/.test(path)) return { videos: VIDEOS, revision: 1 };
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
      translation_cues: [{ id: "cue-updated", start_ms: 0, end_ms: 500, text: "最新譯文",
        source_segment_ids: [1], source_word_ranges: [] }],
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
  if (path.endsWith("/api/correction-lexicon")) {
    return {
      entries: [{ source: "Vidora", target: "維多拉", note: "" }],
      revision: 3, limit: 200, max_field_length: 120,
    };
  }
  return {};
}

const windowStub = {
  location: { hash: "", pathname: "/workspace", search: "", reload() {} },
  history: {
    calls: [],
    replaceState(this: HarnessHistoryStub, _data: object | null, _title: string | null, url?: string | null) {
      const target = String(url ?? "");
      this.calls.push(target);
      const hashIndex = target.indexOf("#");
      windowStub.location.hash = hashIndex < 0 ? "" : target.slice(hashIndex);
    },
  },
  matchMedia: () => ({ matches: false }),
  addEventListener(type: string, handler: HarnessListenerStub) { listen(`window:${type}`, handler); },
  removeEventListener(type: string, handler: HarnessListenerStub) { listeners.set(`window:${type}`, (listeners.get(`window:${type}`) || []).filter((item: HarnessListenerStub) => item !== handler)); },
  localStorage: {
    store: new Map<string, string>(),
    getItem(key: string) { return this.store.has(key) ? this.store.get(key) : null; },
    setItem(key: string, value: string) { this.store.set(key, String(value)); },
    removeItem(key: string) { this.store.delete(key); },
  },
  confirm: () => { throw new Error("workspace must use an in-page confirmation"); },
  prompt: () => { throw new Error("workspace must use an in-page name form"); },
  requestAnimationFrame: (callback: HarnessTimerStub) => setTimeout(callback, 0),
};

const sandbox = {
  document: documentStub,
  window: windowStub,
  location: windowStub.location,
  history: windowStub.history,
  navigator: { clipboard: { writeText: async () => {} }, userAgent: "node", languages: ["zh-TW"] },
  localStorage: windowStub.localStorage,
  matchMedia: windowStub.matchMedia,
  fetch: async (url: string, options: HarnessRequestOptionsStub = {}): Promise<HarnessResponseStub> => {
    requests.push(String(url));
    return fakeResponse(jsonPayloadFor(String(url), options.method || "GET", options.body || ""));
  },

  // The debounce runs immediately so the wiring can be asserted without waiting.
  setTimeout: (callback: HarnessTimerStub) => { timers.push(callback); return timers.length; },
  clearTimeout: () => {},
  setInterval: () => 0,
  clearInterval: () => {},
  AbortController,
  HTMLElement: HTMLElementStub,
  Event: class Event {},
  CustomEvent: class CustomEvent {},
  Node: HTMLElementStub,
  XMLHttpRequest: class XMLHttpRequest {
    declare listeners: Record<string, HarnessXhrHandlerStub>;
    declare uploadListeners: Record<string, HarnessXhrHandlerStub>;
    declare upload: HarnessXhrUploadStub;
    declare method: string;
    declare url: string;
    declare status: number;
    declare responseText: string;
    constructor() {
      this.listeners = {};
      this.uploadListeners = {};
      this.upload = {
        addEventListener: (type: string, handler: HarnessXhrHandlerStub) => { this.uploadListeners[type] = handler; },
      };
    }
    open(method: string, url: string) { this.method = method; this.url = url; }
    setRequestHeader() {}
    addEventListener(type: string, handler: HarnessXhrHandlerStub) { this.listeners[type] = handler; }
    send(blob: HarnessBlobStub) {
      const start = Number((this.url.match(/[?&]offset=(\d+)/) || [])[1] || 0);
      chunkUploads.push({ url: this.url, start, size: blob.size });
      queueMicrotask(() => {
        const conflict = chunkConflicts.shift();
        if (conflict !== undefined) {
          this.status = 409;
          this.responseText = JSON.stringify({ error: "上傳位置已變更，請從目前位置續傳。", offset: conflict });
          this.listeners.load?.();
          return;
        }
        this.uploadListeners.progress?.({ lengthComputable: true, loaded: blob.size, total: blob.size });
        this.status = 200;
        this.responseText = JSON.stringify({
          upload: { offset: start + blob.size, chunk_size: 2, size: 5 },
        });
        this.listeners.load?.();
      });
    }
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
(sandbox as Record<string, unknown>).globalThis = sandbox;
(sandbox as Record<string, unknown>).self = sandbox;

const initialQuestionButtons = [...readFileSync(new URL("../../static/index.html", import.meta.url), "utf8")
  .matchAll(/<button[^>]*data-question="([^"]+)"[^>]*>([^<]+)<\/button>/g)]
  .map(([, question, label]) => {
    const button = documentStub.createElement("button");
    button.dataset.question = question;
    button.textContent = label;
    byId("assistantCard").append(button);
    return button;
  });
assert.equal(initialQuestionButtons.length, 4);

const context = createContext(sandbox) as HarnessContext;
runInContext(readFileSync(new URL("../../static/timezone.js", import.meta.url), "utf8"), context, { filename: "timezone.js" });
runInContext(captionSource, context, { filename: "captions.js" });
runInContext(readFileSync(new URL("../../static/chapters.js", import.meta.url), "utf8"), context, { filename: "chapters.js" });
runInContext(readFileSync(new URL("../../static/player-controls.js", import.meta.url), "utf8"), context, { filename: "player-controls.js" });
runInContext(readFileSync(new URL("../../static/watch-activity.js", import.meta.url), "utf8"), context, { filename: "watch-activity.js" });
runInContext(readFileSync(new URL("../../static/playback-progress.js", import.meta.url), "utf8"), context, { filename: "playback-progress.js" });
runInContext(source, context, { filename: "app.js" });

// `const state` lives in the global lexical scope, so it is read back by evaluation.
const evaluate = <T = unknown>(expression: string): T => runInContext(expression, context) as T;
const captionEngine = evaluate<HarnessCaptionEngineStub>("captionEngine");

const flush = async (rounds = 6) => {
  for (let index = 0; index < rounds; index += 1) {
    await new Promise((resolve) => setImmediate(resolve));
  }
};

const fireKey = (key: string, options: HarnessEventStub = {}) => {
  const event = {
    key,
    code: options.code || key,
    target: options.target || documentStub.body,
    metaKey: Boolean(options.metaKey),
    ctrlKey: Boolean(options.ctrlKey),
    altKey: Boolean(options.altKey),
    isComposing: Boolean(options.isComposing),
    defaultPrevented: Boolean(options.defaultPrevented),
    preventDefault() { this.defaultPrevented = true; },
  };
  (listeners.get("keydown") || []).forEach((handler: HarnessListenerStub) => handler(event));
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
assert.equal(evaluate("state.video"), null, "startup must wait for an explicit video choice");
assert.equal(byId("emptyState").hidden, false, "startup must show the welcome screen");
assert.equal(byId("studyView").hidden, true, "startup must hide the video workspace");
assert.equal(byId("videoPlayer").src || "", "", "startup must not load media");
assert.equal(byId("videoPlayer").playCount, 0, "startup must not start playback");
assert.ok(!requests.some((url) => /^\/api\/videos\/[0-9a-f-]{36}(?:\/|$)/i.test(url)),
  "startup must not request any video details, captions or playback conversions");
await context.refreshVideos();
assert.equal(evaluate("state.video"), null, "refreshing an unselected library must not select its first video");
await context.openVideo(VIDEOS[0].id);
assert.equal(evaluate("state.video.id"), VIDEOS[0].id, "a deliberate video choice must still work");
assert.equal(byId("videoPlayer").playCount, 0, "choosing a video must not autoplay it");

// --- the page and the service information agree on the build (G01) ----------
assert.equal(evaluate("state.config.version"), "9.9.9", "the service information must carry the version");
assert.equal(evaluate("state.config.build_commit"), "abc1234", "the build commit must be readable");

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

// J/K/L mirror the video-service conventions and share the arrow acceleration.
player.currentTime = 30;
fireKey("j");
assert.equal(player.currentTime, 25, "J must rewind like ←");
fireKey("l");
assert.equal(player.currentTime, 30, "L must seek forward like →");
player.paused = false;
fireKey("k");
assert.equal(player.paused, true, "K must pause like space");
fireKey("k");
assert.equal(player.paused, false, "K must resume");

// Browser-owned chords (⌘R reload, ⌘P print, Alt+…) must never fall through
// to the single-key shortcuts.
player.muted = false;
fireKey("m", { metaKey: true });
assert.equal(player.muted, false, "⌘M must stay with the browser");
fireKey("m", { altKey: true });
assert.equal(player.muted, false, "Alt+M must stay with the browser");

// "/" is the universal "jump to search" key.
let searchFocused = false;
byId("librarySearch").focus = () => { searchFocused = true; };
fireKey("/");
assert.ok(searchFocused, "/ must focus the library search");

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
assert.ok(evaluate<number>("state.languages.length") >= 4, "the language catalogue must load");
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
const deferred: HarnessTimerStub[] = [];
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
const renderedBefore = evaluate("$('#chatMessages').children.filter((child) => !child.classList.contains('pending')).length");
deferred.shift()!();
await askPromise;
await flush(2);
assert.equal(
  evaluate("state.chatHistory.length"), 0,
  "an answer for the previous video must not enter the new video's history",
);
assert.equal(
  evaluate("$('#chatMessages').children.filter((child) => !child.classList.contains('pending')).length"), renderedBefore,
  "an answer for the previous video must not be rendered in the new one",
);

// --- a slow switch must not undo a newer click or its captions --------------
const switchBaseFetch = sandbox.fetch;
const switchVideos = new Map<string, HarnessVideoStub>([
  ["33333333-3333-4333-8333-333333333333", video("33333333-3333-4333-8333-333333333333", "慢速影片", {
    segments: [{ id: 31, ordinal: 0, start_ms: 0, end_ms: 500, source_text: "慢速原文", translated_text: "慢速譯文" }],
  })],
  ["44444444-4444-4444-8444-444444444444", video("44444444-4444-4444-8444-444444444444", "快速影片", {
    segments: [{ id: 41, ordinal: 0, start_ms: 0, end_ms: 500, source_text: "快速原文", translated_text: "快速譯文" }],
  })],
]);
const slowVideo = switchVideos.get("33333333-3333-4333-8333-333333333333")!;
const fastVideo = switchVideos.get("44444444-4444-4444-8444-444444444444")!;
/** Hold one video's detail answer until the test decides when it may land. */
const holdVideo = (videoId: string): HarnessGateStub => ({ videoId, waiting: [], released: false });
const switchGates = [holdVideo(slowVideo.id), holdVideo(fastVideo.id)];
const releaseVideo = (gate: HarnessGateStub) => {
  gate.released = true;
  gate.waiting.splice(0).forEach((resolve: HarnessVoidResolveStub) => resolve());
};
/** Hold the library list, the way a slow poll can. */
const libraryGate: HarnessGateStub = { waiting: [], released: false };
const releaseLibrary = () => {
  libraryGate.released = true;
  libraryGate.waiting.splice(0).forEach((resolve: HarnessVoidResolveStub) => resolve());
};
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  const href = String(url);
  const path = href.split("?")[0];
  const videoId = path.split("/").pop()!;
  if (switchVideos.has(videoId) && path === `/api/videos/${videoId}`) {
    const gate = switchGates.find((entry) => entry.videoId === videoId);
    if (gate && !gate.released) await new Promise((resolve) => gate.waiting.push(resolve));
    return fakeResponse({ video: switchVideos.get(videoId) });
  }
  if (path === "/api/videos" && href.includes("?")) {
    if (!libraryGate.released) await new Promise((resolve) => libraryGate.waiting.push(resolve));
    const videos = [...VIDEOS, slowVideo, fastVideo];
    return fakeResponse({ videos, total: videos.length });
  }
  return switchBaseFetch(url, options);
};

// The video on screen uses an approved layout, so stale layout state is visible.
evaluate(`state.video = ${JSON.stringify(slowVideo)}`);
evaluate("state.activeSubtitleLayout = { id: 'stale-layout', layout_revision: 1, language_mode: 'bilingual', "
  + "layouts: [{ cue_id: 31, ordinal: 0, source_lines: ['舊排版原文'], translated_lines: ['舊排版譯文'] }] };");
byId("videoPlayer").hidden = false;
windowStub.history.calls.length = 0;

// The viewer clicks the first video; the answer is still on its way.
const slowSwitch = context.openVideo(slowVideo.id);
assert.equal(
  windowStub.location.hash, `#video=${slowVideo.id}`,
  "the address bar must follow the click, not the network",
);

// A second click arrives before the first answer. It must win.
const fastSwitch = context.openVideo(fastVideo.id);
assert.equal(
  windowStub.location.hash, `#video=${fastVideo.id}`,
  "a second click must update the address bar at once",
);
releaseVideo(switchGates[1]);
await fastSwitch;
assert.equal(evaluate("state.video.id"), fastVideo.id, "the newer click must open its video");
assert.equal(evaluate("state.activeSubtitleLayout"), null, "a layout must not survive a switch");
byId("videoPlayer").currentTime = 0.2;
context.renderCurrentCaption();
const switchedCaption = byId("captionSource").textContent;
assert.ok(
  switchedCaption.includes("快速原文"),
  `the captions must follow the switch: ${JSON.stringify(switchedCaption)}`,
);
assert.ok(
  !switchedCaption.includes("舊排版原文"),
  `the previous video's layout must not be drawn: ${JSON.stringify(switchedCaption)}`,
);

// The first answer finally lands, late. It must not take the page back.
releaseVideo(switchGates[0]);
await slowSwitch;
assert.equal(evaluate("state.video.id"), fastVideo.id, "a slow answer must not reopen the old video");
assert.equal(windowStub.location.hash, `#video=${fastVideo.id}`, "a slow answer must not rewrite the address bar");
assert.ok(
  !byId("captionSource").textContent.includes("慢速原文"),
  "a slow answer must not replace the new video's captions",
);

// A library refresh started before the click must not reopen the old video.
evaluate("state.archived = false; state.search = ''; state.tags = [];");
const backgroundRefresh = context.refreshVideos(slowVideo.id);
await flush(2);
releaseVideo(switchGates[0]);
await context.openVideo(fastVideo.id);
releaseLibrary();
await backgroundRefresh;
assert.equal(
  evaluate("state.video.id"), fastVideo.id,
  "a background refresh must not reopen the video the viewer already left",
);
assert.equal(windowStub.location.hash, `#video=${fastVideo.id}`, "a refresh must not rewrite the address bar");

await context.refreshVideos(null);
libraryGate.released = false;
switchGates[0].released = false;
const unselectedRefresh = context.refreshVideos(null);
await flush(2);
const pendingChoice = context.openVideo(slowVideo.id);
releaseLibrary();
await unselectedRefresh;
releaseVideo(switchGates[0]);
await pendingChoice;
assert.equal(evaluate("state.video.id"), slowVideo.id,
  "an older unselected refresh must not cancel a newer video choice that is still loading");
assert.equal(windowStub.location.hash, `#video=${slowVideo.id}`);

switchGates[0].released = false;
const abandonedChoice = context.openVideo(slowVideo.id);
await context.refreshVideos(null);
releaseVideo(switchGates[0]);
await abandonedChoice;
assert.equal(evaluate("state.video"), null, "leaving the library view must invalidate older pending video loads");
assert.equal(byId("videoPlayer").src || "", "", "an abandoned video load must not restore media");
assert.equal(windowStub.location.hash, "", "an abandoned video load must not restore its deep link");

sandbox.fetch = switchBaseFetch;
windowStub.history.calls.length = 0;
windowStub.location.hash = "";
await context.refreshVideos();


// --- only the folder and archived tab are restored between visits -----------
const restoreVideo = VIDEOS[0];
windowStub.localStorage.setItem("vidora:library-selection", JSON.stringify({
  videoId: restoreVideo.id, folderId: "f1", archived: false,
}));
requests.length = 0;
await context.bootstrap();
assert.equal(evaluate("state.video"), null, "a reload must ignore previously saved video IDs");
assert.ok(!requests.some((url) => /^\/api\/videos\/[0-9a-f-]{36}(?:\/|$)/i.test(url)),
  `restoring the library must not request a video: ${JSON.stringify(requests)}`);
assert.equal(evaluate("state.currentFolderId"), "f1", "the saved folder must come back");
assert.equal(byId("videoPlayer").src || "", "", "restoring the library must not load media");

windowStub.localStorage.setItem("vidora:library-selection", JSON.stringify({
  videoId: restoreVideo.id, folderId: "f1", archived: true,
}));
assert.equal(await context.restoreLibrarySelection(), true);
assert.equal(evaluate("state.archived"), true, "the archived tab must be restored");
assert.equal(evaluate("state.video"), null, "the archived tab must not auto-select a video either");
evaluate("state.archived = false");
windowStub.localStorage.removeItem("vidora:library-selection");
assert.equal(await context.restoreLibrarySelection(), false, "nothing saved means nothing to restore");
windowStub.localStorage.setItem("vidora:library-selection", "invalid json");
assert.equal(await context.restoreLibrarySelection(), false, "invalid storage must not prevent startup");
windowStub.localStorage.removeItem("vidora:library-selection");

await context.openVideo(VIDEOS[0].id);
const stored = JSON.parse(windowStub.localStorage.getItem("vidora:library-selection") || "{}") as HarnessLibrarySelectionStub;
assert.equal(stored.videoId, undefined, "opening a video must only remember the library context");
assert.equal(stored.folderId, "f1", "opening a video must remember its folder");
assert.equal(stored.archived, false, "the archived tab must be remembered too");

byId("videoPlayer").paused = false;
await context.refreshVideos(null);
assert.equal(evaluate("state.video"), null, "changing the library view must wait for a new choice");
assert.equal(byId("videoPlayer").paused, true, "leaving a video must stop playback");
assert.equal(byId("videoPlayer").src || "", "", "leaving a video must release its media source");
assert.equal(byId("videoPlayer").dataset.mediaKey, undefined, "leaving a video must clear the source identity");
assert.equal(byId("videoPlayer").hidden, true, "leaving a video must hide the player");
assert.equal(byId("studyView").hidden, true);
assert.equal(byId("emptyState").hidden, false);
assert.equal(windowStub.location.hash, "", "an unselected workspace must not retain a video link");

windowStub.location.hash = `#video=${VIDEOS[0].id}`;
assert.equal(await context.openVideoFromHash(), true, "explicit deep links must still open their video");
assert.equal(evaluate("state.video.id"), VIDEOS[0].id);
assert.equal(byId("videoPlayer").paused, true, "deep links must not autoplay");
windowStub.location.hash = "#features";
assert.equal(await context.openVideoFromHash(), false, "ordinary anchors must not select a video");
await context.refreshVideos(null);
await context.refreshVideos("missing-video-id");
assert.equal(evaluate("state.video"), null, "a missing preferred video must not fall back to the first one");
const populatedLibraryFetch = sandbox.fetch;
sandbox.fetch = async (url, options = {}) => String(url).startsWith("/api/videos?")
  ? fakeResponse({ videos: [], total: 0 })
  : populatedLibraryFetch(url, options);
await context.refreshVideos();
assert.equal(evaluate("state.video"), null, "an empty library must show the welcome screen");
assert.equal(byId("emptyState").hidden, false);
sandbox.fetch = populatedLibraryFetch;
await context.refreshVideos();

// --- player language defaults and explicit overrides ------------------------
evaluate("state.video = " + JSON.stringify({
  ...VIDEOS[0], settings: { ...DEFAULT_SETTINGS },
  segments: [{ id: 9, ordinal: 0, start_ms: 0, end_ms: 1000,
    source_text: "source phrase", translated_text: "譯文測試", speaker: "A" }],
}));
byId("videoPlayer").hidden = false;
byId("videoPlayer").currentTime = 0.5;
for (const mode of ["bilingual", "original", "translated"]) {
  evaluate("state.video.settings = " + JSON.stringify({ ...DEFAULT_SETTINGS, caption_language_override: null }));
  evaluate(`state.activeSubtitleLayout = ${JSON.stringify({ language_mode: mode, layouts: [{
    cue_id: 9, source_lines: mode === "translated" ? [] : ["source", " phrase"],
    translated_lines: mode === "original" ? [] : ["譯文", "測試"],
  }] })}`);
  context.applySettings();
  const expected = mode === "original" ? "bilingual" : mode;
  assert.equal(context.playerCaptionMode(), expected);
  assert.equal(byId("captionModeSelect").value, expected, "the selector shows the effective supported mode");
  assert.equal(byId("captionSource").textContent, mode === "translated" ? "譯文測試" : "source phrase");
  assert.equal(byId("captionSource").dataset.speaker, undefined, "the overlay does not expose speaker metadata");
  assert.equal(byId("captionTranslation").hidden, expected !== "bilingual");
  const sourceFont = Number.parseFloat(byId("captionSource").style.fontSize);
  const translationFont = Number.parseFloat(byId("captionTranslation").style.fontSize);
  assert.ok(sourceFont > 0 && translationFont > 0, `${mode}: both caption roles keep a size`);
  if (mode === "translated") {
    assert.equal(sourceFont, translationFont, "translated-only mode keeps the translation at full size");
  } else {
    const [primaryStyleFont, secondaryStyleFont] = JSON.parse(evaluate(
      "JSON.stringify([captionEngine.style().fontSize, captionEngine.style(undefined, true).fontSize])"));
    assert.ok(secondaryStyleFont < primaryStyleFont,
      `${mode}: the English role uses its smaller independent default even when the compact player clamps both rendered sizes`);
  }
  for (const override of ["none", "translated", "bilingual"]) {
    context.selectPlayerCaptionMode(override);
    assert.equal(context.playerCaptionMode(), override);
    assert.equal(byId("captionModeSelect").value, override);
    assert.equal(evaluate("state.video.settings.caption_mode"), override, "the selected mode is saved");
    assert.equal(byId("captionOverlay").hidden, override === "none");
    if (override !== "none") assert.ok(byId("captionSource").textContent);
    assert.equal(context.activeCaptionLanguageDefault(), mode, "player override never changes output default");
  }
  for (const removed of ["auto", "original"]) {
    context.selectPlayerCaptionMode(removed);
    assert.equal(context.playerCaptionMode(), "bilingual", "removed choices cannot be selected");
  }
  const playback = [byId("videoPlayer").src, byId("videoPlayer").currentTime, byId("videoPlayer").paused];
  for (const next of ["none", "translated", "bilingual", "none", "translated", "bilingual"]) {
    context.cycleCaptionMode();
    assert.equal(byId("captionModeSelect").value, next, "keyboard cycling uses only the three choices");
    assert.equal(context.playerCaptionMode(), next);
  }
  assert.deepEqual([byId("videoPlayer").src, byId("videoPlayer").currentTime, byId("videoPlayer").paused], playback);
  evaluate("state.video.settings.caption_mode = 'original'; state.video.settings.caption_language_override = 'original'");
  context.applySettings();
  assert.equal(context.playerCaptionMode(), "bilingual", "saved original preferences fall back to bilingual");
  assert.equal(byId("captionModeSelect").value, "bilingual");
  assert.equal(byId("captionSource").textContent, "source phrase");
  assert.equal(byId("captionTranslation").hidden, false);
}
evaluate("state.activeSubtitleLayout = null");
evaluate("state.video = " + JSON.stringify({ ...VIDEOS[0], translation_cues: [], settings: { ...DEFAULT_SETTINGS,
  caption_format: "ass", caption_language_override: "bilingual" }, segments: [{ id: 91, start_ms: 0, end_ms: 1000,
  source_text: "A: hi", translated_text: "B: bye", speaker: "C" }] }));
byId("videoPlayer").currentTime = 0.5;
context.renderCurrentCaption();
assert.equal(byId("captionSource").textContent, "A: hi",
  "literal speaker-like source text stays untouched");
assert.equal(byId("captionTranslation").textContent, "B: bye",
  "literal speaker-like translation text stays untouched");
assert.equal(context.playerCaptionMode(), "bilingual");
// WebVTT playback serializes independent translation cue boundaries into a
// native track and keeps the configured playback position untouched.
const nativeTrack = byId("nativeCaptionTrack");
nativeTrack.track = { mode: "disabled" };
(sandbox as Record<string, unknown>).Blob = Blob;
(sandbox as Record<string, unknown>).URL = URL;
evaluate("state.video = " + JSON.stringify({ ...VIDEOS[0], current_subtitle_revision: 7,
  segments: [
    { id: 31, ordinal: 0, start_ms: 0, end_ms: 1000, source_text: "First source.", translated_text: "完整譯文", speaker: "A" },
    { id: 32, ordinal: 1, start_ms: 1000, end_ms: 2000, source_text: "Second source.", translated_text: "第二句", speaker: "B" },
  ],
  translation_cues: [{ id: 41, start_ms: 250, end_ms: 750, text: "第一段譯文", source_segment_ids: [31] }],
  settings: { ...DEFAULT_SETTINGS, caption_format: "vtt", caption_language_override: "bilingual",
    font_family: "Arial", secondary_font_family: "serif" },
}));
const nativePayload = captionEngine.nativePayload();
assert.ok(nativePayload.startsWith("WEBVTT\n"), "the VTT mode builds a proper WebVTT resource");
assert.ok(nativePayload.includes("00:00:00.250 --> 00:00:00.750"), "translation timing boundaries are retained");
assert.ok(nativePayload.includes("<c.source>First source.</c>"), "source text is placed in a VTT cue class");
assert.ok(nativePayload.includes("<c.translation>第一段譯文</c>"), "independent translation cues stay separately timed");
const nativeCues = nativePayload.split("\n\n").filter((block: string) => block.includes("<c."));
const translationCue = nativeCues.find((block: string) => block.includes("<c.translation>第一段譯文</c>"));
const sourceCue = nativeCues.find((block: string) => block.includes("<c.source>First source.</c>"));
assert.ok(translationCue, "the translation cue keeps its independent VTT styling and timing");
assert.ok(sourceCue, "the source cue keeps its independent VTT styling and timing");
assert.notEqual(translationCue, sourceCue, "independently styled languages use separate native VTT cues");
assert.ok(nativePayload.includes("尚未翻譯"), "a missing independent translation is not filled with stale text");
assert.ok(!nativePayload.includes("A: First source") && !nativePayload.includes("B: Second source"),
  "native VTT playback keeps diarized labels out of visible captions");
byId("videoPlayer").currentTime = 2.5;
byId("videoPlayer").paused = false;
assert.equal(captionEngine.syncNativeTrack(), true, "WebVTT mode attaches a native browser track");
assert.equal(nativeTrack.track!.mode, "showing", "the native cue track is enabled");
assert.match(nativeTrack.src, /^blob:/, "track content stays local in a generated Blob URL");
const nativeCueFamily = (role: string) => captionSheet.cssRules.find(
  (rule: HarnessCaptionRuleStub) => rule.selectorText.endsWith(`::cue(.${role})`))!.style.fontFamily;
assert.match(nativeCueFamily("source"), /serif/);
assert.match(nativeCueFamily("translation"), /Arial/);
assert.notEqual(nativeCueFamily("source"), nativeCueFamily("translation"),
  "native VTT cues retain their independently configured font families even when the player clamps font sizes");
assert.equal(byId("videoPlayer").currentTime, 2.5, "changing to native cues does not seek");
assert.equal(byId("videoPlayer").paused, false, "changing to native cues does not pause playback");
byId("videoPlayer").paused = true;
evaluate("state.video.settings.caption_format = 'ass'");
assert.equal(captionEngine.syncNativeTrack(), false, "ASS inline playback uses the DOM renderer");
assert.equal(nativeTrack.track!.mode, "hidden", "ASS prepares a loaded native fallback before fullscreen");
byId("videoPlayer").dispatch("webkitbeginfullscreen");
assert.equal(nativeTrack.track!.mode, "showing", "native VIDEO fullscreen shows the prepared ASS fallback");
assert.equal(byId("captionOverlay").hidden, true, "native fullscreen must not duplicate the DOM caption");
byId("videoPlayer").dispatch("webkitendfullscreen");
assert.equal(nativeTrack.track!.mode, "hidden", "exiting native fullscreen restores the ASS overlay path");
captionEngine.clear();
runPendingTimers();
nativeTrack.track = null;
delete (sandbox as Record<string, unknown>).Blob;
delete (sandbox as Record<string, unknown>).URL;
byId("videoPlayer").currentTime = 0.5;
byId("videoPlayer").paused = true;
evaluate("state.activeSubtitleLayout = { layouts: [{ cue_id: 10, source_lines: ['another cue'] }] }");
assert.equal(context.subtitleLayoutCueFor({ id: 9, ordinal: 0 }, 0), null,
  "a keyed subset layout must not be applied by position to another cue");
evaluate("state.activeSubtitleLayout = null");

// A cue missing one language must never show the other as if it were that language.
for (const sourceOnly of [false, true]) {
  const segment = { id: 9, ordinal: 0, start_ms: 0, end_ms: 1000,
    source_text: sourceOnly ? "ABCD" : "", translated_text: sourceOnly ? "" : "甲乙丙丁" };
  for (const approved of [false, true]) {
    for (const mode of ["none", "translated", "bilingual"]) {
      evaluate("state.video = " + JSON.stringify({ ...VIDEOS[0], segments: [segment],
        settings: { ...DEFAULT_SETTINGS, caption_mode: mode === "none" ? "none" : "bilingual",
          caption_language_override: mode === "none" ? null : mode } }));
      evaluate("state.activeSubtitleLayout = " + JSON.stringify(approved ? {
        language_mode: mode === "none" ? "bilingual" : mode,
        layouts: [{ cue_id: 9, source: { raw_lines: sourceOnly ? ["AB", "CD"] : [] },
          translated: { raw_lines: sourceOnly ? [] : ["甲乙", "丙丁"] } }],
      } : null));
      context.renderCurrentCaption();
      const label = `incomplete cue: sourceOnly=${sourceOnly}, approved=${approved}, mode=${mode}`;
      const visible = sourceOnly ? mode !== "none" : mode === "bilingual" || mode === "translated";
      assert.equal(byId("captionOverlay").hidden, !visible, label);
      if (!visible) continue;
      if (sourceOnly) {
        assert.equal(byId("captionSource").hidden, false, label);
        if (mode === "translated") {
          assert.equal(byId("captionSource").textContent, "（尚未翻譯）",
            `${label}: translated mode must mark the missing translation, never show the source`);
          assert.ok(!byId("captionSource").textContent.includes("ABCD"), label);
        } else {
          assert.equal(byId("captionSource").textContent, "ABCD", label);
        }
        if (mode === "bilingual") {
          assert.equal(byId("captionTranslation").hidden, false, label);
          assert.equal(byId("captionTranslation").textContent, "（尚未翻譯）",
            `${label}: the bilingual translation line must mark the gap`);
        } else {
          assert.equal(byId("captionTranslation").hidden, true, label);
        }
      } else if (mode === "bilingual") {
        assert.equal(byId("captionSource").hidden, true, label);
        assert.equal(byId("captionTranslation").hidden, false, label);
        assert.equal(byId("captionTranslation").textContent, "甲乙丙丁", label);
      } else {
        assert.equal(byId("captionSource").hidden, false, label);
        assert.equal(byId("captionSource").textContent, "甲乙丙丁", label);
        assert.equal(byId("captionTranslation").hidden, true, label);
      }
    }
  }
}

// Imported transcripts may hold a whole 45-second paragraph in one cue. Native
// WebVTT scrolls such a cue, so the ASS overlay must page it instead of
// painting every line over the player at once.
const longSource = "Imagine that you live in a small country named Beta Brook, nestled somewhere in the "
  + "mountains of your favorite continent. This country is very small, and its economy is based on "
  + "the export of a single product. The product is a type of cheese that is famous all over the "
  + "world. The cheese is made from the milk of a special breed of goat that lives only in this "
  + "country. The goats are very difficult to raise, and they require a lot of attention.";
const longTranslation = "想像你住在一個名為 Beta Brook 的小國家，它坐落在你最喜歡的大陸的某處山腰上。"
  + "這個國家很小，經濟以出口單一產品為主。這種產品是一種世界聞名的起司，由一種只生活在這個國家的"
  + "特殊山羊品種的奶製成。這些山羊很難飼養，需要大量照顧。起司非常昂貴，以小批量賣給富裕的客戶。"
  + "這個國家因此變得非常富有。然而，政府擔心未來。這些山羊很容易生病，一次疫情就可能摧毀整個產業。";
evaluate("state.video = " + JSON.stringify({
  ...VIDEOS[0], duration_ms: 45000,
  segments: [{ id: 77, ordinal: 0, start_ms: 0, end_ms: 45000,
    source_text: longSource, translated_text: longTranslation }],
  translation_cues: [{ id: 88, start_ms: 0, end_ms: 45000, text: longTranslation }],
  settings: { ...DEFAULT_SETTINGS, caption_format: "ass", caption_language_override: "bilingual" },
}));
evaluate("state.activeSubtitleLayout = null");
byId("captionSource").style.fontSize = "20px";
byId("captionTranslation").style.fontSize = "20px";
const longSourcePages = captionEngine.pages(longSource, byId("captionSource"));
const longTranslationPages = captionEngine.pages(longTranslation, byId("captionTranslation"));
assert.ok(longSourcePages.length > 1, "a long imported source cue must be split into pages");
assert.ok(longTranslationPages.length > 1, "a long imported translation cue must be split into pages");
assert.equal(
  longSourcePages.map((page: string) => page.replace(/\s+/g, "")).join(""),
  longSource.replace(/\s+/g, ""),
  "pagination must keep every source character",
);
// A Chinese line drops only its final comma or period.
const translatedWords = (text: string) => text.replace(/[\s，、。；．]+/g, "");
assert.equal(
  longTranslationPages.map(translatedWords).join(""),
  translatedWords(longTranslation),
  "pagination must keep every translation character",
);
const pageTextAt = (seconds: number) => {
  byId("videoPlayer").currentTime = seconds;
  context.renderCurrentCaption();
  return {
    source: byId("captionSource").textContent,
    translation: byId("captionTranslation").textContent,
  };
};
const firstPage = pageTextAt(1);
const middlePage = pageTextAt(22);
const lastPage = pageTextAt(44.9);
assert.ok(firstPage.source, "the ASS overlay still shows the active source cue");
assert.ok(firstPage.source.length < longSource.length,
  "a long source cue must not paint the whole paragraph at once");
assert.ok(firstPage.translation.length < longTranslation.length,
  "a long translation cue must not paint the whole paragraph at once");
assert.notEqual(middlePage.source, firstPage.source, "the source page must advance with playback");
assert.notEqual(middlePage.translation, firstPage.translation, "the translation page must advance with playback");
assert.notEqual(lastPage.source, middlePage.source, "the last source page must be reachable");
assert.ok(lastPage.source.length < longSource.length, "the last source page stays bounded");
for (const page of [firstPage, middlePage, lastPage]) {
  assert.ok(longSource.replace(/\s+/g, "").includes(page.source.replace(/\s+/g, "")),
    "each source page is a contiguous slice of the cue");
  assert.ok(longTranslation.replace(/\s+/g, "").includes(page.translation.replace(/\s+/g, "")),
    "each translation page is a contiguous slice of the cue");
}

// Saved standalone results and collection aliases share cue-aware matching.
const approvedCue = { cue_id: 9, ordinal: 0, source_text: "ABCD", translated_text: "甲乙丙丁",
  start_ms: 0, end_ms: 1000, source: { raw_lines: ["AB", "CD"], lines: ["ABCD"] },
  translated: { raw_lines: ["甲乙", "丙丁"] } };
const playerSegments = [
  { id: 9, ordinal: 0, start_ms: 0, end_ms: 1000, source_text: "ABCD", translated_text: "甲乙丙丁" },
  { id: 10, ordinal: 1, start_ms: 1001, end_ms: 2000, source_text: "unrelated", translated_text: "其他" },
];
evaluate("state.video = " + JSON.stringify({ ...VIDEOS[0], segments: playerSegments }));
for (const wrapper of [null, "layout_json", "layout"]) {
  for (const key of [null, "layouts", "layout_results", "results", "cues", "segments", "items"]) {
    const layout = key ? { [key]: [approvedCue] } : approvedCue;
    evaluate("state.activeSubtitleLayout = " + JSON.stringify(wrapper
      ? { id: "saved-history-uuid", layout_revision: 3, [wrapper]: layout } : layout));
    byId("videoPlayer").currentTime = 0.5;
    context.renderCurrentCaption();
    assert.equal(byId("captionSource").classList.contains("approved-layout-lines"), true);
    assert.deepEqual(byId("captionSource").children.map((node: HarnessElement) => node.textContent), ["AB", "CD"],
      `approved raw lines survive ${wrapper || "direct"}/${key || "standalone"}`);
    assert.equal(context.VidoraCaptions.layoutItems(evaluate<HarnessJsonPayloadStub | null>("state.activeSubtitleLayout")).length, 1);
    byId("videoPlayer").currentTime = 1.5;
    context.renderCurrentCaption();
    assert.equal(byId("captionSource").textContent, "unrelated");
    assert.equal(byId("captionSource").classList.contains("approved-layout-lines"), false,
      "a keyed subset cannot supply approved lines to an unrelated cue");
  }
}
// Canonical cues and collections cannot be shadowed by sibling layout aliases.
const forgedCue = { cue_id: 9, ordinal: 0, source_lines: ["FORGED source"],
  translated_lines: ["FORGED translation"] };
for (const canonical of [approvedCue, { ...approvedCue, cue_id: undefined, id: 9, layout_revision: 3 },
  ...["layouts", "layout_results", "results", "cues", "segments", "items"]
  .map((key) => ({ [key]: [approvedCue] }))]) {
  for (const alias of ["layout", "layout_json"]) {
    const mixed = { ...canonical, [alias]: forgedCue };
    for (const layout of [mixed, { id: "history-uuid", layout_revision: 2,
      source_lines: [], translated_lines: [], layout_json: mixed }]) {
      evaluate("state.activeSubtitleLayout = " + JSON.stringify(layout));
      byId("videoPlayer").currentTime = 0.5;
      context.renderCurrentCaption();
      assert.deepEqual(byId("captionSource").children.map((node: HarnessElement) => node.textContent), ["AB", "CD"],
        `canonical ${canonical.cue_id ? "cue" : "collection"} takes precedence over ${alias}`);
      byId("videoPlayer").currentTime = 1.5;
      context.renderCurrentCaption();
      assert.equal(byId("captionSource").textContent, "unrelated");
      assert.equal(byId("captionSource").classList.contains("approved-layout-lines"), false);
    }
  }
}
evaluate("state.activeSubtitleLayout = " + JSON.stringify({ layouts: [], layout: forgedCue }));
byId("videoPlayer").currentTime = 0.5;
context.renderCurrentCaption();
assert.equal(byId("captionSource").textContent, "ABCD");
assert.equal(byId("captionSource").classList.contains("approved-layout-lines"), false,
  "an empty canonical collection never falls through to an unvalidated alias");
// Python persistence tests supply actual save/apply/restore results, not hand-built player rows.
if (process.argv.includes("--subtitle-layout-fixtures")) {
  for (const fixture of JSON.parse(readFileSync(0, "utf8"))) {
    evaluate("state.video = " + JSON.stringify({ ...VIDEOS[0], segments: fixture.segments }));
    evaluate("state.activeSubtitleLayout = " + JSON.stringify(fixture.layout));
    byId("videoPlayer").currentTime = 0.5;
    context.renderCurrentCaption();
    assert.deepEqual(byId("captionSource").children.map((node: HarnessElement) => node.textContent), fixture.source_lines,
      `${fixture.label}: public persistence results must render only approved source lines`);
    assert.deepEqual(byId("captionTranslation").children.map((node: HarnessElement) => node.textContent), fixture.translated_lines,
      `${fixture.label}: public persistence results must render only approved translated lines`);
    byId("videoPlayer").currentTime = 1.5;
    context.renderCurrentCaption();
    assert.equal(byId("captionSource").textContent, "unrelated");
    assert.equal(byId("captionSource").classList.contains("approved-layout-lines"), false,
      `${fixture.label}: a saved subset must not match an unrelated live cue`);
  }
  evaluate("state.video = " + JSON.stringify({ ...VIDEOS[0], segments: playerSegments }));
}
// Cue identity takes precedence over matching ordinal or full-collection position.
for (const layout of [
  { id: 10, layout_json: { ...approvedCue, cue_id: 99 } },
  { id: 10, layout: { ...approvedCue, cue_id: 99 } },
  { layouts: [{ ...approvedCue, cue_id: 99 }, { ...approvedCue, cue_id: 98, ordinal: 1 }] },
  { id: 9, layout_json: {} },
]) {
  evaluate("state.activeSubtitleLayout = " + JSON.stringify(layout));
  byId("videoPlayer").currentTime = 0.5;
  context.renderCurrentCaption();
  assert.equal(byId("captionSource").classList.contains("approved-layout-lines"), false,
    "neither a mismatched cue ID nor a saved history UUID identifies the live cue");
  assert.equal(byId("captionSource").textContent, "ABCD");
}
for (const cue of [{ ordinal: 0, source_lines: ["AB", "CD"] }, { source_lines: ["AB", "CD"] }]) {
  evaluate("state.activeSubtitleLayout = " + JSON.stringify({ layouts: [cue] }));
  context.renderCurrentCaption();
  assert.deepEqual(byId("captionSource").children.map((node: HarnessElement) => node.textContent), ["AB", "CD"],
    "ordinal-only and unkeyed collection layouts remain supported");
}
byId("videoPlayer").currentTime = 0.5;
evaluate("state.activeSubtitleLayout = null");

// Exercise the real restore listener with a click Event, not a direct function call.
const restoreHistory = [
  { id: "old", layout_revision: 1 },
  { id: "future", layout_revision: 5 },
  { id: "previous", layout_revision: 3 },
  { id: "stale", layout_revision: 99, base_subtitle_revision: 6 },
  { id: "wrong-hash", layout_revision: 98, content_hash: "stale-hash" },
  { id: "active", layout_revision: 4 },
].map((item) => ({ base_subtitle_revision: 7, content_hash: "current-hash", ...item }));
evaluate("state.video.current_subtitle_revision = 7; state.subtitleLayoutBaseRevision = 7; "
  + "state.subtitleLayoutContentHash = 'current-hash'; state.subtitleLayoutHistory = "
  + JSON.stringify(restoreHistory) + "; state.activeSubtitleLayout = state.subtitleLayoutHistory[5]");
const restoreRequests: HarnessRestoreRequestStub[] = [];
const previousFetch = sandbox.fetch;
sandbox.fetch = async (url, options = {}) => {
  if (String(url).includes("/subtitle-layouts")) {
    if (options.method === "POST") restoreRequests.push({ url: String(url), body: JSON.parse(options.body!) as HarnessJsonPayloadStub });
    return fakeResponse({ current_revision: 7, content_hash: "current-hash", layouts: restoreHistory,
      active: restoreHistory[2] });
  }
  return previousFetch(url, options);
};
try {
  const clickHandlers = byId("restoreSubtitleLayoutButton").listeners.click;
  assert.equal(clickHandlers.length, 1, "the actual restore click handler must be registered once");
  await clickHandlers[0]({ type: "click", target: byId("restoreSubtitleLayoutButton") });
  assert.equal(restoreRequests.length, 1);
  assert.ok(restoreRequests[0].url.endsWith("/subtitle-layouts/restore"));
  assert.deepEqual(restoreRequests[0].body, {
    base_subtitle_revision: 7, content_hash: "current-hash", layout_id: "previous", layout_revision: 3,
  }, "restore posts the immediately preceding current history row, not the click event");
} finally {
  sandbox.fetch = previousFetch;
  evaluate("state.activeSubtitleLayout = null; state.subtitleLayoutHistory = []");
}

// --- background caption export ---------------------------------------------
evaluate("state.video = " + JSON.stringify({
  ...VIDEOS[0], has_media: true, filename: "v.mkv", current_subtitle_revision: 1,
  settings: { ...DEFAULT_SETTINGS, caption_format: "ass", caption_mode: "none" },
  segments: first.segments,
}));
evaluate("state.activeSubtitleLayout = { language_mode: 'original' }");
context.openCaptionOutput("export");
assert.equal(byId("captionOutputDialog").open, true, "choosing an output opens the dialog");
assert.equal(
  byId("captionOutputFormat").children.length, 3,
  "an MKV can carry every caption format the exporter supports",
);
assert.equal(byId("captionOutputFormat").value, "ass", "the requested presentation is preselected");
assert.equal(byId("captionOutputLanguage").value, "original", "the active layout seeds the output language");
requests.length = 0;
await context.submitCaptionOutput();
const exportCall = requests.find((url) => url.includes("kind=export"));
assert.ok(exportCall, `queueing an export must call the API: ${JSON.stringify(requests)}`);
assert.ok(exportCall.includes("subtitle_format=ass"), "an MKV may carry ASS output");
assert.ok(exportCall.includes("language=original"), "the active layout language is used");
assert.equal(byId("captionOutputDialog").open, false, "the dialog closes once the job is queued");

// An MP4 cannot hold anything but SRT, and the dialog says so before queueing.
evaluate("state.video = { ...state.video, filename: 'v.mp4', settings: { ...state.video.settings, caption_format: 'ass' } }");
context.openCaptionOutput("export");
assert.equal(byId("captionOutputFormat").children.length, 1, "only SRT is offered for an MP4");
assert.ok(byId("captionOutputFormat").disabled === false, "the remaining choice is still selectable");
assert.ok(byId("captionOutputNote").textContent.includes("不支援寫入字幕") === false,
  "a supported container must not be reported as unsupported");
assert.ok(byId("captionOutputNote").textContent.includes("只能輸出 SRT"),
  `the ASS downgrade is stated before the job starts: ${byId("captionOutputNote").textContent}`);
requests.length = 0;
await context.submitCaptionOutput();
const mp4Call = requests.find((url) => url.includes("kind=export"));
assert.ok(mp4Call!.includes("subtitle_format=srt"), "an MP4 output falls back to SRT");

// A container that cannot carry captions at all is refused up front.
evaluate("state.video = { ...state.video, filename: 'v.webm' }");
context.openCaptionOutput("embed");
assert.equal(byId("captionOutputFormat").children.length, 0, "no format is offered for an unsupported container");
assert.equal(byId("captionOutputSubmit").disabled, true, "an impossible output cannot be submitted");
assert.ok(byId("captionOutputNote").textContent.includes("不支援寫入字幕"),
  "the unsupported container is named");
byId("captionOutputDialog").close();

// Player caption mode "none" only hides the overlay; output keeps the active layout default.
evaluate("state.video = { ...state.video, filename: 'v.mkv', settings: { ...state.video.settings, caption_mode: 'none' } }");
context.openCaptionOutput("embed");
assert.equal(byId("captionOutputLanguage").value, "original", "player none does not alter the active output language");
assert.ok(byId("captionOutputNote").textContent.includes("只影響輸出檔"),
  "the dialog explains that the display setting is separate");
byId("captionOutputDialog").close();

evaluate("state.activeSubtitleLayout = { layout_context: { language_mode: 'translated' } }");
context.openCaptionOutput("embed");
assert.equal(byId("captionOutputLanguage").value, "translated", "nested active layout mode is supported");
byId("captionOutputDialog").close();
evaluate("state.activeSubtitleLayout = null");
context.openCaptionOutput("embed");
assert.equal(byId("captionOutputLanguage").value, "bilingual", "no active layout falls back to bilingual");
byId("captionOutputDialog").close();

// A finished export job must offer its artifact for download.
evaluate("state.jobs = [{ id: 'export-job', video_id: '11111111-1111-4111-8111-111111111111'," +
         " kind: 'export', status: 'completed', step: '輸出完成', progress: 100, attempt: 1," +
         " error: '', result_asset_id: 'asset-1', created_at: new Date().toISOString() }]");
context.renderJobs();
const downloadLink = byId("jobCenterList").children[0].children[2].children[0];
assert.equal(downloadLink.href, "/api/videos/11111111-1111-4111-8111-111111111111/exports/asset-1",
             "a finished export must link to its file");
assert.equal(downloadLink.textContent, "下載輸出檔");

// A running job must show how long it has actually been running, as MM:SS.
const runningJob = {
  id: "running-job",
  video_id: "11111111-1111-4111-8111-111111111111",
  kind: "transcribe", status: "running", step: "轉錄語音", progress: 40, attempt: 1,
  error: "", created_at: "2024-01-01T00:00:00Z", started_at: "2024-01-01T00:00:00Z",
};
assert.equal(context.jobElapsedText(runningJob, Date.parse("2024-01-01T00:01:23Z")), "已執行 01:23",
              "a running job reports elapsed time as MM:SS");
assert.equal(context.jobElapsedText({ ...runningJob, status: "queued", started_at: "" },
                                    Date.parse("2024-01-01T00:01:23Z")), "已等待 01:23",
              "a job still waiting for a worker reports waiting time");
assert.equal(context.jobElapsedText({
  ...runningJob, status: "completed", finished_at: "2024-01-01T00:02:30Z",
}, Date.parse("2024-01-01T09:00:00Z")), "耗時 02:30",
              "a finished job freezes at its total run time");
assert.equal(context.formatElapsed(90 * 60 * 1000), "90:00", "long jobs keep counting past 59 minutes");

evaluate("state.jobs = [{ id: 'running-job', video_id: '11111111-1111-4111-8111-111111111111'," +
         " kind: 'transcribe', status: 'running', step: '轉錄語音', progress: 40, attempt: 1," +
         " error: '', created_at: new Date(Date.now() - 120000).toISOString()," +
         " started_at: new Date(Date.now() - 83000).toISOString() }]");
context.renderJobs();
const runningDetail = byId("jobCenterList").children[0].children[1].textContent;
assert.match(runningDetail, /已執行 01:2\d/,
             `a running job must show elapsed MM:SS from its start: ${runningDetail}`);
assert.ok(!runningDetail.includes("分鐘前"), "elapsed time must replace the relative 'minutes ago' label");

// The one-second ticker keeps the job-centre elapsed labels moving.
evaluate("state.currentJob = { ...state.jobs[0] }");
context.tickElapsedLabels();
assert.match(byId("jobCenterList").children[0].children[1].textContent, /已執行 01:2\d/,
             "the one-second ticker must keep the elapsed label in MM:SS");
evaluate("state.currentJob = null; state.session = { auth_enabled: false, email: '' }");

// Processing status lives in the job centre only: the workspace shows no AI
// transcription or chapter status line above the player any more.
const workspaceMarkup = readFileSync(new URL("../../static/index.html", import.meta.url), "utf8");
assert.ok(!workspaceMarkup.includes('id="processingNotice"'),
          "the player area must not carry a processing notice");
assert.ok(!source.includes("processingStep") && !source.includes("dismissProcessingNotice"),
          "the script no longer renders a processing notice");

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
assert.equal(byId("chatMessages").children.length, 0, "clearing leaves an empty conversation without a repeated welcome");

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
while (deferred.length) deferred.shift()!();
await pendingAsk;
await flush(2);
assert.equal(
  evaluate("state.chatHistory.length"), historyBeforeLateAnswer,
  "a stopped answer must not enter the conversation",
);

// --- kept reading copies stay server-side ----------------------------------
// The reading dialog no longer lists the retained old versions (product
// decision); openReading must not even ask for them.
requests.length = 0;
await context.openReading();
await flush(4);
assert.ok(!requests.some((url: string) => url.includes("reading-versions")),
  "the dialog must not request kept versions");
assert.equal(evaluate("state.readingVersions"), undefined, "the dialog keeps no version state");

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
byId("videoPlayer").hidden = false;
byId("videoPlayer").currentTime = 0.25;
context.selectPlayerCaptionMode("bilingual");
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
assert.equal(evaluate("state.video.translation_cues[0].text"), "最新譯文",
  "the returned translation cues must replace the stale list");
assert.equal(byId("captionTranslation").textContent, "最新譯文",
  "the live player caption must use the updated translation cue");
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

// --- the transcription correction rule book (G05) ---------------------------
requests.length = 0;
byId("correctionLexiconDialog").open = false;
context.renderBuildInfo();
const footer = documentStub.querySelector(".app-version") as HarnessElement;
assert.equal(footer.textContent, "v9.9.9", "the footer version must come from the service");
assert.ok(footer.title.includes("abc1234"), "the footer must expose the build commit");
assert.equal(footer["aria-label"], "Vidora 版本 9.9.9，建置 abc1234", "the footer must name both version and build");
await context.openCorrectionLexicon();
assert.equal(byId("correctionLexiconDialog").open, true, "the rule book dialog must open");
const ruleCall = requests.find((url) => url.endsWith("/api/correction-lexicon"));
assert.ok(ruleCall, `the rule book must load from its own endpoint: ${JSON.stringify(requests)}`);
assert.equal(evaluate("state.correctionLexicon.entries.length"), 1, "stored rules must come back");
assert.equal(byId("correctionLexiconList").children.length, 1, "each rule becomes one row");
assert.equal(evaluate("state.correctionLexicon.dirty"), false, "a freshly loaded rule book is not dirty");

byId("correctionSource").value = "  OpenAI  ";
byId("correctionTarget").value = " OpenAI 公司 ";
context.addCorrectionRule();
assert.equal(evaluate("state.correctionLexicon.entries.length"), 2, "a new rule must be added");
assert.equal(evaluate("state.correctionLexicon.dirty"), true, "an unsaved rule marks the draft dirty");
assert.equal(byId("discardCorrectionDraftButton").hidden, false, "an unsaved draft can be discarded");
assert.equal(byId("correctionSource").value, "", "the input must be cleared after adding");

byId("correctionSource").value = "vidora";
byId("correctionTarget").value = "維多拉二世";
context.addCorrectionRule();
assert.equal(
  evaluate("state.correctionLexicon.entries.length"), 3,
  "a different case is a different rule, so it is added instead of replacing",
);
assert.equal(
  evaluate("state.correctionLexicon.entries.find((rule) => rule.source === 'Vidora').target"),
  "維多拉",
  "the original rule keeps its own value",
);
byId("correctionSource").value = "  OpenAI  ";
byId("correctionTarget").value = "OpenAI 研究院";
context.addCorrectionRule();
assert.equal(
  evaluate("state.correctionLexicon.entries.length"), 3,
  "an identical source replaces the rule instead of duplicating it",
);
assert.equal(
  evaluate("state.correctionLexicon.entries.find((rule) => rule.source === 'OpenAI').target"),
  "OpenAI 研究院",
  "a repeated source updates the target",
);

requests.length = 0;
evaluate("state.correctionLexicon.revision = 3");
await context.saveCorrectionLexicon();
const ruleSave = requests.find((url) => url.endsWith("/api/correction-lexicon"));
assert.ok(ruleSave, `saving the rules must call the API: ${JSON.stringify(requests)}`);
assert.equal(evaluate("state.correctionLexicon.dirty"), false, "a saved rule book is clean again");

// A failed save keeps the local draft instead of silently dropping it.
requests.length = 0;
const realFetch = sandbox.fetch;
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  if (String(url).endsWith("/api/correction-lexicon") && (options.method || "GET") === "PUT") {
    return {
      ok: false, status: 409,
      headers: { get: () => "application/json" },
      json: async () => ({ error: "校正詞庫已在其他分頁更新，請重新載入後再儲存。" }),
      text: async () => "{}",
    };
  }
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};
byId("correctionSource").value = "草稿規則";
byId("correctionTarget").value = "草稿內容";
context.addCorrectionRule();
const draftCount = evaluate("state.correctionLexicon.entries.length");
await context.saveCorrectionLexicon();
assert.equal(evaluate("state.correctionLexicon.dirty"), true, "a refused save must keep the draft");
assert.equal(evaluate("state.correctionLexicon.entries.length"), draftCount, "the draft must not be dropped");
assert.ok(byId("correctionLexiconStatus").textContent.includes("草稿仍保留"), "the user must be told the draft is kept");
sandbox.fetch = realFetch;
await context.discardCorrectionDraft();
assert.equal(evaluate("state.correctionLexicon.dirty"), false, "discarding reloads the remote rules");
assert.equal(evaluate("state.correctionLexicon.entries.length"), 1, "discarding drops the local draft");

// --- per-cue merge and delete, and stripping a literal \N (G04) --------------
evaluate(`state.video = ${JSON.stringify({
  ...VIDEOS[0], has_media: true, current_subtitle_revision: 2,
  segments: [
    { id: 11, ordinal: 0, start_ms: 0, end_ms: 500, source_text: "第一段", translated_text: "", speaker: "A" },
    { id: 12, ordinal: 1, start_ms: 500, end_ms: 900, source_text: "第二段\\N續", translated_text: "", speaker: "B" },
  ],
})}`);
evaluate("state.editingSegmentId = 12");
context.renderTranscript();
const firstCopy = byId("transcriptList").children[0].children[1];
assert.ok(!firstCopy.children.some((child: HarnessElement) => child.className === "speaker-badge"),
  "the transcript keeps speaker IDs out of its visible text");
const marked = firstCopy.children.find((child: HarnessElement) => child.className === "translation missing-translation");
assert.ok(marked, "a cue without a translation must be marked in the transcript");
assert.equal(marked.textContent, "（尚未翻譯）", "the transcript must never present the source as the translation");
assert.ok(!marked.textContent.includes("第一段"), "the missing-translation marker replaces the source");
const editorActions = byId("transcriptList").children[1].children[1]
  .children.find((child: HarnessElement) => child.className === "transcript-editor")!.children[2];
const mergePrevious = editorActions.children.find((child: HarnessElement) => child.textContent === "合併上一段");
const mergeNext = editorActions.children.find((child: HarnessElement) => child.textContent === "合併下一段");
const deleteCue = editorActions.children.find((child: HarnessElement) => child.textContent === "刪除本段");
assert.ok(mergePrevious && mergeNext && deleteCue, "a cue editor must offer merge and delete");

windowStub.location.hash = `#video=${VIDEOS[0].id}`;
requests.length = 0;
deleteCue.dispatch("click");
assert.equal(byId("workspaceConfirmDialog").open, true);
evaluate("state.video.current_subtitle_revision = 3");
byId("workspaceConfirmProceed").dispatch("click");
await flush(10);
assert.equal(requests.some((url) => url.endsWith("/subtitles")), false,
  "a cue deletion confirmation must not apply to a newer subtitle revision");
evaluate("state.video.current_subtitle_revision = 2");

requests.length = 0;
mergePrevious.dispatch("click");
await flush(3);
assert.ok(
  requests.some((url) => url.endsWith("/subtitles")),
  `merging must use the subtitle batch endpoint: ${JSON.stringify(requests)}`,
);
// The response the API returns must replace the cue list, drop the editor and
// keep the new revision — the stub answers with one merged cue.
assert.equal(evaluate("state.video.segments.length"), 1, "the merged cue list must be adopted");
assert.equal(evaluate("state.video.segment_count"), 1, "the count follows the cue list");
assert.equal(
  evaluate("state.video.current_subtitle_revision"), 2,
  "the revision the API reported is kept",
);
assert.equal(evaluate("state.video.translation_cues[0].text"), "最新譯文",
  "a cue operation must adopt the updated translation cues");
assert.equal(byId("captionTranslation").textContent, "最新譯文",
  "the player must refresh after a cue operation");
assert.equal(evaluate("state.editingSegmentId"), null, "the editor must close after a merge");
assert.ok(
  byId("toast").textContent.includes("已合併上一段"),
  `the user must be told what happened: ${byId("toast").textContent}`,
);

// --- the cue editor lives in its own dialog, not on the page (M3) -----------
const editorPage = readFileSync(new URL("../../static/index.html", import.meta.url), "utf8");
assert.ok(
  !/<section[^>]*class="[^"]*transcript-card/.test(editorPage),
  "the transcript card must no longer sit on the page",
);
assert.ok(
  editorPage.includes('id="subtitleEditorDialog"'),
  "the subtitle editor must be a dialog",
);
for (const hook of [
  "transcriptSearch", "transcriptList", "transcriptEmpty", "transcriptFooter",
  "transcriptFileInput", "importTranscriptButton", "transcribeButton", "translateButton",
  "segmentCount", "translationCuesSection", "translationCueCount", "translationCueList",
  "batchEditButton", "subtitleRevisionButton", "exportMenu",
  "subtitleEditorButton", "importTranscriptMenuButton", "translateMenuButton",
  "batchEditMenuButton", "subtitleRevisionMenuButton", "exportMenuButton",
]) {
  assert.ok(editorPage.includes(`id="${hook}"`), `the page must keep the ${hook} control`);
}
assert.ok(
  !editorPage.includes('id="transcript-card"'),
  "the removed card must not leave a stray element behind",
);

context.openSubtitleEditor();
assert.equal(byId("subtitleEditorDialog").open, true, "the subtitle editor must open");
assert.equal(byId("transcriptSearch").value, "", "opening the editor clears the search");
assert.equal(evaluate("state.editingSegmentId"), null, "opening the editor clears the cue being edited");
assert.ok(byId("transcriptList").children.length >= 1, "the editor must list the cues");
assert.equal(byId("segmentCount").textContent, "1", "the editor shows the cue count");
context.closeDialogById("#subtitleEditorDialog");
assert.equal(byId("subtitleEditorDialog").open, false, "the subtitle editor must close");

byId("batchStripLineBreaks").checked = true;
byId("batchFind").value = "";
byId("batchRegex").checked = false;
const stripOps = evaluate("JSON.stringify(batchOperations())");
assert.equal(
  stripOps,
  JSON.stringify([{ type: "replace", find: "\\N", replace: "", field: "both", case_sensitive: true }]),
  "stripping a literal backslash-N must be a plain literal replacement",
);
byId("batchStripLineBreaks").checked = false;

// --- one language contract for import, upload and re-transcription (G03) ----
const legacyResolutionDialog = byId("importResolutionDialog");
const legacyResolutionChoices = byId("importResolutionOptions");
function clickLegacyResolution(resolution: string) {
  const button = legacyResolutionChoices.children.find((child) => child.dataset.resolution === resolution);
  assert.ok(button, `the resolution picker must show ${resolution}`);
  button.dispatch("click", {});
}
context.showUrlImportDialog();
evaluate("state.importLanguage = { mode: 'auto', ids: [] }");
byId("importLanguageMode").value = "candidates";
context.renderLanguagePicker("import", { mode: "candidates", ids: [] });
assert.equal(byId("importLanguageCandidateRow").hidden, false, "candidate mode shows the candidate list");
assert.ok(
  byId("importLanguageNote").textContent.includes("供應商自動偵測"),
  "candidate mode must explain that the provider still detects",
);
byId("transcriptionLanguageSelect").value = "ja";
context.addImportLanguageCandidate();
byId("transcriptionLanguageSelect").value = "ko";
context.addImportLanguageCandidate();
assert.equal(evaluate("state.importLanguage.ids.length"), 2, "the import picker collects its candidates");
assert.equal(byId("importLanguageCandidateList").children.length, 2, "each candidate becomes a chip");

let refused: string | null = null;
try { context.validateLanguageSelection({ mode: "candidates", ids: ["ja"] }); }
catch (error: unknown) { refused = (error as Error).message; }
assert.ok(refused && refused.includes("至少需要兩種"), `one candidate must be refused: ${refused}`);
assert.equal(
  JSON.stringify(context.validateLanguageSelection({ mode: "auto", ids: ["ja"] })),
  JSON.stringify({ mode: "auto", ids: [] }),
  "automatic detection never carries a language",
);

requests.length = 0;
const bodies: HarnessCapturedBodyStub[] = [];
const captureFetch = sandbox.fetch;
sandbox.fetch = async () => ({
  ...fakeResponse({ error: "YouTube 要求人機驗證。", code: "youtube_verification_required" }),
  ok: false, status: 422,
});
await context.importVideoFromUrl("https://youtu.be/abcdefghijk");
assert.equal(byId("useImportFileButton").hidden, false);
assert.equal(legacyResolutionDialog.open, false);
byId("urlImportFolderSelect").value = "f1";
byId("useImportFileButton").dispatch("click", {});
assert.equal(byId("fileUploadPanel").hidden, false);
assert.equal(byId("uploadFolderSelect").value, "f1");
byId("urlImportTab").dispatch("click", {});
byId("videoUrlInput").dispatch("input", {});
assert.equal(byId("useImportFileButton").hidden, true);
assert.equal(byId("urlImportStatus").hidden, true);
byId("videoUrlInput").value = "https://youtu.be/abcdefghijk";
byId("videoUrlInput").dispatch("input", {});
assert.equal(byId("localYouTubeButton").hidden, false);
const localImport = evaluate<Promise<void>>(`importLocalYouTube(async () => ({
  localResolutions: async () => [1080, 360],
  localDownload: async (url, edge) => ({ name: edge + ".mp4", size: 32 }),
}))`);
await flush(10);
assert.equal(legacyResolutionDialog.open, true);
assert.equal(byId("importResolutionCountdown").hidden, true);
clickLegacyResolution("1080p");
await localImport;
assert.equal(byId("fileUploadPanel").hidden, false);
assert.match(byId("selectedFileName").textContent, /1080[.]mp4/);
assert.equal(byId("processLocalYouTube").checked, false);
assert.equal(byId("uploadVideoButton").textContent, "只上傳影片");
assert.equal(requests.length, 0);
byId("urlImportTab").dispatch("click", {});
byId("videoUrlInput").value = "";
byId("videoUrlInput").dispatch("input", {});
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  if (options.body) bodies.push({ url: String(url), body: String(options.body) });
  if (String(url).endsWith("/import-url/resolutions")) return fakeResponse({ resolutions: [1080, 720, 640] });
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};
const firstURLImport = context.importVideoFromUrl("https://example.test/v.mp4");
assert.equal(byId("urlImportStatus").textContent, "正在讀取可下載的解析度…");
await flush(10);
assert.equal(legacyResolutionDialog.open, true);
assert.ok(!bodies.some((item) => item.url.endsWith("/api/videos/import-url")));
assert.deepEqual(legacyResolutionChoices.children.map((child) => child.textContent), ["1080p", "720p", "640p"]);
clickLegacyResolution("720p");
await firstURLImport;
const importBody = bodies.find((item) => item.url.endsWith("/api/videos/import-url"));
assert.ok(importBody, `importing must reach the API: ${JSON.stringify(requests)}`);
assert.equal(JSON.parse(importBody.body).download_short_edge, 720);
assert.ok(
  importBody.body.includes('"language_selection":{"mode":"candidates","ids":["ja","ko"]}'),
  `the import must send the shared selection: ${importBody.body}`,
);
evaluate("state.importLanguage = { mode: 'auto', ids: [] }");
byId("importLanguageMode").value = "auto";

// --- selectable playlist previews: metadata, filters, options and races ----
(sandbox as Record<string, unknown>).URL = URL;
const playlistUrl = "https://www.youtube.com/playlist?list=PL123";
const mixedPlaylistUrl = "https://www.youtube.com/watch?v=abcdefghijk&list=PL123";
const playlistFixture = {
  preview_id: "preview-1", playlist_title: "課程播放清單", total_count: 3, skipped_count: 1,
  expires_at: "2030-01-01T00:30:00+00:00", truncated: false,
  entries: [
    { id: "abcdefghijk", title: "第一課 <img src=x>", position: 1, duration_ms: 12500,
      thumbnail_url: "https://i.ytimg.com/vi/abcdefghijk/default.jpg" },
    { id: "lmnopqrstuv", title: "第二課", position: 3, duration_ms: null,
      thumbnail_url: "https://i.ytimg.com/vi/lmnopqrstuv/hqdefault.jpg" },
  ],
  skipped_entries: [{ position: 2, title: "私人影片", reason: "需要授權，已略過。" }],
};
const playlistRequests: HarnessPlaylistRequestStub[] = [];
const languageCaptureFetch = sandbox.fetch;
let previewReply: HarnessPreviewReply = async () => fakeResponse(playlistFixture);
let confirmReply: HarnessConfirmReply = async () => fakeResponse({ videos: [VIDEOS[0]], jobs: [], imported_count: 1 });
sandbox.fetch = async (url, options = {}) => {
  const path = String(url);
  const body = options.body ? JSON.parse(options.body) as HarnessImportRequestBodyStub : null;
  playlistRequests.push({ path, body });
  if (path.endsWith("/api/videos/import-url/resolutions")) return fakeResponse({ resolutions: [720] });
  if (path.endsWith("/api/videos/import-url")) return previewReply(body);
  if (path.endsWith("/api/videos/import-url/confirm")) return confirmReply(body);
  if (path.endsWith("/api/videos/import-url/cancel")) return fakeResponse({ cancelled: true });
  return fakeResponse(jsonPayloadFor(path, options.method || "GET", options.body || ""));
};
context.showUrlImportDialog();
byId("videoUrlInput").value = mixedPlaylistUrl;
byId("videoUrlInput").dispatch("input", {});
assert.equal(byId("urlImportModeChoice").hidden, false, "a watch+list URL offers both import modes");
byId("urlImportModeSelect").value = "single";
byId("urlImportModeSelect").dispatch("change", {});
assert.equal(byId("submitUrlImportButton").textContent, "選擇畫質並下載到影片庫");
previewReply = async () => fakeResponse({ video: VIDEOS[0], job: { id: "single" } });
const mixedURLImport = context.importVideoFromUrl(mixedPlaylistUrl);
await flush(10);
clickLegacyResolution("720p");
await mixedURLImport;
await flush(20);
assert.equal(playlistRequests.find((item) => item.path.endsWith("/api/videos/import-url"))!.body!.import_mode,
  "single", "the current-video choice must be explicit in the request");
assert.equal(playlistRequests.find((item) => item.path.endsWith("/resolutions"))!.body!.import_mode, "single");
assert.equal(playlistRequests.find((item) => item.path.endsWith("/api/videos/import-url"))!.body!.auto_process, false);

context.showUrlImportDialog();
byId("videoUrlInput").value = playlistUrl;
byId("videoUrlInput").dispatch("input", {});
assert.equal(byId("urlImportModeChoice").hidden, true, "a playlist-only URL needs no single-video choice");
previewReply = async () => fakeResponse(playlistFixture);
playlistRequests.length = 0;
await context.importVideoFromUrl(playlistUrl);
assert.equal(playlistRequests.length, 1, "previewing cannot schedule any selected jobs");
assert.equal(playlistRequests[0].body!.import_mode, "playlist");
assert.equal(byId("playlistImportPreview").hidden, false);
assert.equal(evaluate("state.playlistSelectedIds.size"), 0, "previewing never preselects entries");
const playlistRows = evaluate<HarnessPlaylistRowStub[]>("state.playlistEntryNodes");
assert.deepEqual(Array.from(playlistRows, (row: HarnessPlaylistRowStub) => row.selectable), [true, false, true]);
assert.ok(playlistRows[0].node.textContent.includes("第一課 <img src=x>"), "titles remain literal text");
assert.ok(playlistRows[0].node.textContent.includes("#1") && playlistRows[0].node.textContent.includes("00:12"));
assert.equal(playlistRows[0].node.children[1].src, playlistFixture.entries[0].thumbnail_url);
assert.ok(playlistRows[2].node.textContent.includes("#3") && playlistRows[2].node.textContent.includes("片長未提供"));
assert.ok(playlistRows[1].checkbox.disabled && playlistRows[1].node.textContent.includes("需要授權"));
assert.equal(byId("urlImportFolderSelect").disabled, false, "destination remains editable until confirmation");
assert.equal(byId("importLanguageMode").disabled, false, "language remains editable until confirmation");
playlistRows[0].checkbox.checked = true;
playlistRows[0].checkbox.dispatch("change", {});
byId("playlistSearchInput").value = "第二課";
byId("playlistSearchInput").dispatch("input", {});
assert.equal(playlistRows[0].node.hidden, true);
assert.equal(evaluate("state.playlistSelectedIds.has('abcdefghijk')"), true, "filtering preserves hidden selections");
byId("selectAllPlaylistEntriesButton").dispatch("click", {});
assert.equal(evaluate("state.playlistSelectedIds.size"), 2);
assert.equal(playlistRows[1].checkbox.checked || false, false, "unavailable rows can never be selected");
byId("deselectAllPlaylistEntriesButton").dispatch("click", {});
assert.equal(evaluate("state.playlistSelectedIds.size"), 0, "clear also removes hidden selections");
byId("selectAllPlaylistEntriesButton").dispatch("click", {});
assert.equal(evaluate("JSON.stringify([...state.playlistSelectedIds])"), '["lmnopqrstuv"]',
  "select-all selects only current filtered results");
assert.ok(byId("playlistSelectionCount").textContent.includes("已選 1 部")
  && byId("playlistSelectionCount").textContent.includes("共 2 部"));
evaluate(`state.activeFolders = [${JSON.stringify(FOLDER)}, { id: "f2", name: "指定目的地", archived: false }]`);
context.populateFolderSelect();
byId("urlImportFolderSelect").value = "f2";
byId("urlImportFolderSelect").dispatch("change", {});
byId("importLanguageMode").value = "fixed";
byId("importLanguageMode").dispatch("change", {});
byId("transcriptionLanguageSelect").value = "ja";
byId("transcriptionLanguageSelect").dispatch("change", {});
assert.ok(byId("playlistConfirmationOptions").textContent.includes("指定目的地")
  && byId("playlistConfirmationOptions").textContent.includes("日文"));
let failConfirmation: HarnessRejectStub | undefined;
confirmReply = () => new Promise((_resolve, reject) => { failConfirmation = reject; });
const firstConfirmation = context.importSelectedPlaylistVideos();
await context.importSelectedPlaylistVideos();
assert.equal(playlistRequests.filter((item) => item.path.endsWith("/confirm")).length, 0);
clickLegacyResolution("720p");
await flush(20);
assert.equal(playlistRequests.filter((item) => item.path.endsWith("/confirm")).length, 1,
  "double confirmation clicks share a single pending request");
const confirmationBody = playlistRequests.find((item) => item.path.endsWith("/confirm"))!.body;
assert.deepEqual(confirmationBody, {
  preview_id: "preview-1", selected_ids: ["lmnopqrstuv"], folder_id: "f2",
  language_selection: { mode: "fixed", ids: ["ja"] }, download_resolution: "720p", review_rounds: 2,
}, "confirmation sends snapshot IDs and explicit options, never source URLs");
for (const id of ["videoUrlInput", "urlImportModeSelect", "urlImportFolderSelect", "importLanguageMode",
  "transcriptionLanguageSelect", "playlistSearchInput", "selectAllPlaylistEntriesButton",
  "deselectAllPlaylistEntriesButton", "cancelPlaylistPreviewButton", "cancelUrlImportButton",
  "closeAddVideoButton", "urlImportTab", "fileUploadTab", "importSelectedPlaylistButton"]) {
  assert.equal(byId(id).disabled, true, `${id} must be locked while confirmation is pending`);
}
assert.ok(playlistRows.every((row: HarnessPlaylistRowStub) => row.checkbox.disabled));
let preventedConfirmationClose = false;
byId("videoUrlDialog").dispatch("cancel", { preventDefault() { preventedConfirmationClose = true; } });
assert.equal(preventedConfirmationClose, true, "Escape cannot dismiss an in-flight confirmation");
failConfirmation!(new Error("連線中斷，請重試"));
await firstConfirmation;
assert.equal(evaluate("state.playlistImportSubmitting"), false);
assert.equal(byId("importSelectedPlaylistButton").disabled, false);
assert.ok(byId("urlImportStatus").textContent.includes("連線中斷"));
confirmReply = async () => fakeResponse({ videos: [null] });
await context.importSelectedPlaylistVideos();
assert.equal(byId("videoUrlDialog").open, true, "an invalid confirmation response keeps the original attempt available");
assert.ok(byId("urlImportStatus").textContent.includes("保留這次選擇的解析度"));
confirmReply = async () => fakeResponse({ videos: [VIDEOS[0]], jobs: [], imported_count: 1 });
await context.importSelectedPlaylistVideos();
assert.deepEqual(playlistRequests.filter((item) => item.path.endsWith("/confirm")).at(-1)?.body, confirmationBody);
assert.equal(byId("videoUrlDialog").open, false);
assert.equal(evaluate("state.playlistImportPreview"), null);

context.showUrlImportDialog();
byId("videoUrlInput").value = playlistUrl;
byId("videoUrlInput").dispatch("input", {});
await context.importVideoFromUrl(playlistUrl);
byId("cancelPlaylistPreviewButton").dispatch("click", {});
assert.equal(byId("playlistImportPreview").hidden, true);
assert.equal(evaluate("state.playlistImportPreview"), null);
assert.ok(playlistRequests.some((item) => item.path.endsWith("/cancel") && item.body!.preview_id === "preview-1"));

for (const change of ["url", "close", "newer", "mode"]) {
  context.showUrlImportDialog();
  byId("videoUrlInput").value = mixedPlaylistUrl;
  byId("videoUrlInput").dispatch("input", {});
  let finishOldPreview: HarnessResolveStub | undefined;
  previewReply = () => new Promise((resolve) => { finishOldPreview = resolve; });
  const pendingPreview = context.importVideoFromUrl(mixedPlaylistUrl);
  if (change === "url" || change === "newer") {
    byId("videoUrlInput").value = `${playlistUrl}different`;
    byId("videoUrlInput").dispatch("input", {});
    if (change === "newer") {
      previewReply = async () => fakeResponse({ ...playlistFixture, preview_id: "new-preview" });
      await context.importVideoFromUrl(byId("videoUrlInput").value);
    }
  } else if (change === "close") {
    byId("videoUrlDialog").close();
    byId("videoUrlDialog").dispatch("close", {});
  } else {
    byId("urlImportModeSelect").value = "single";
    byId("urlImportModeSelect").dispatch("change", {});
  }
  finishOldPreview!(fakeResponse({ ...playlistFixture, preview_id: `stale-${change}` }));
  await pendingPreview;
  assert.equal(evaluate("state.playlistImportPreview?.preview_id || null"),
    change === "newer" ? "new-preview" : null, `${change}: stale results never replace current UI`);
  assert.ok(playlistRequests.some((item) => item.path.endsWith("/cancel") && item.body!.preview_id === `stale-${change}`),
    `${change}: discarded snapshots must be cancelled`);
}
context.discardPlaylistImportPreview();
byId("videoUrlDialog").close();
sandbox.fetch = languageCaptureFetch;
delete (sandbox as Record<string, unknown>).URL;

// --- long operations go through the shared job service (G09) ----------------
evaluate(`state.video = ${JSON.stringify({
  ...VIDEOS[0], has_media: true, current_subtitle_revision: 1,
  language: { mode: "auto", ids: [] },
  segments: [{ id: 1, start_ms: 0, end_ms: 500, source_text: "hello", translated_text: "你好" }],
})}`);
requests.length = 0;
bodies.length = 0;
await context.runTranscription();
assert.ok(
  requests.some((url) => url.includes("/api/videos/") && url.includes("kind=transcribe")),
  `transcribing must queue a job: ${JSON.stringify(requests)}`,
);
assert.ok(
  bodies.some((item) => item.body.includes('"language_selection":{"mode":"auto","ids":[]}')),
  "a transcription job must pin the language selection it was started with",
);
requests.length = 0;
await context.runTranslation();
assert.ok(
  requests.some((url) => url.includes("kind=translate_preview")),
  `retranslation must queue a non-destructive candidate job: ${JSON.stringify(requests)}`,
);
context.renderBatchPreview({ segments: [{
  start_ms: 0, source_text: "原文", translated_text: "譯文", speaker: "A",
}] }, "批次預覽");
assert.equal(byId("batchPreviewList").children[1].children[1].textContent, "原文 / 譯文",
  "the batch preview does not prefix text with its stored speaker");

const candidatePreview = {
  id: "candidate-1", video_id: VIDEOS[0].id, base_revision: 4, stale: false,
  items: [{ id: 1, start_ms: 12000, end_ms: 14500, source_text: "The source line.",
    current_text: "目前譯文", candidate_text: "候選譯文" }],
};
context.renderTranslationPreview(candidatePreview);
assert.equal(byId("translationPreviewDialog").open, true, "a completed candidate opens a protected review dialog");
assert.equal(byId("translationPreviewList").children.length, 1, "every candidate cue becomes a comparison row");
assert.ok(byId("translationPreviewList").textContent.includes("目前譯文"), "the current translation is shown beside the candidate");
assert.ok(byId("translationPreviewList").textContent.includes("候選譯文"), "candidate content is rendered as text");
assert.equal(byId("applyTranslationPreviewButton").disabled, false, "a current candidate may be applied");
context.renderTranslationPreview({ ...candidatePreview, stale: true });
assert.equal(byId("applyTranslationPreviewButton").disabled, true, "a stale candidate cannot overwrite newer subtitles");
context.closeDialogById("#translationPreviewDialog");
requests.length = 0;
byId("jobReviewRounds").value = "1";
byId("readingReviewRounds").value = "2";
bodies.length = 0;
await context.generateReading();
assert.ok(bodies.some((item) => item.body.includes('"review_rounds":2')),
  "the visible reading dialog selection overrides the video menu");
byId("readingReviewRounds").value = "0";
byId("jobReviewRounds").value = "0";
assert.ok(
  requests.some((url) => url.includes("kind=summarize")),
  `generating reading assets must queue a job: ${JSON.stringify(requests)}`,
);
sandbox.fetch = captureFetch;

// --- R refreshes subtitles without resetting the workspace (G11) ------------
evaluate(`state.video = ${JSON.stringify({
  ...VIDEOS[0], has_media: true, current_subtitle_revision: 4,
  settings: { ...DEFAULT_SETTINGS },
  segments: [{ id: 7, ordinal: 0, start_ms: 0, end_ms: 500, source_text: "舊字幕", translated_text: "" }],
})}`);
evaluate("state.chatHistory = [{ role: 'user', content: '還沒送出的問題', sources: [] }]");
evaluate("state.chatToken = 5");
byId("questionInput").value = "打到一半的草稿";
byId("transcriptSearch").value = "舊";
byId("chatMessages").children = [{ placeholder: true }] as unknown as HarnessElement[];
// A dialog owns the keyboard: nothing behind it may play, seek or switch videos.
for (const element of elements.values()) if (element.open) element.open = false;
context.openDialogById("#videoUrlDialog");
const stuckAt = evaluate("state.video.id");
fireKey("n");
fireKey(" ");
assert.equal(evaluate("state.video.id"), stuckAt, "a dialog must block video switching");
assert.equal(byId("videoPlayer").paused, true, "a dialog must block playback keys");
context.closeDialogById("#videoUrlDialog");
assert.equal(documentStub.querySelector("dialog[open]"), null, "closing empties the open-dialog state");

// Closing returns focus to the control that opened the dialog.
const opener = byId("shortcutsDialogOpenProbe");
context.openDialogById("#shortcutsDialog", opener);
context.closeDialogById("#shortcutsDialog");
assert.ok(opener.focusCount >= 1, "focus must come back to the opener");

requests.length = 0;
fireKey("r");
await flush(3);
assert.ok(
  requests.some((url) => /\/api\/videos\/[0-9a-z-]+$/.test(url.split("?")[0])),
  `R must re-read the video: ${JSON.stringify(requests)}`,
);
assert.ok(
  !requests.some((url) => url.endsWith("/chat")),
  `R must not reload the conversation: ${JSON.stringify(requests)}`,
);
assert.equal(byId("questionInput").value, "打到一半的草稿", "R must keep the unsent draft");
assert.equal(evaluate("state.chatHistory.length"), 1, "R must keep the conversation");
assert.equal(byId("transcriptSearch").value, "舊", "R must keep the transcript search");
assert.ok(byId("transcriptList").children.length >= 1, "R must still render the transcript");

// --- a caption copy is a background job too (G09) ---------------------------
evaluate(`state.video = ${JSON.stringify({
  ...VIDEOS[0], has_media: true, filename: "v.mp4", current_subtitle_revision: 2,
  settings: { ...DEFAULT_SETTINGS, caption_format: "ass", caption_mode: "translated" },
  segments: [{ id: 1, start_ms: 0, end_ms: 500, source_text: "hello", translated_text: "你好" }],
})}`);
context.openCaptionOutput("embed");
assert.equal(
  byId("captionOutputSubtitle").textContent.includes("原影片不會被修改"), true,
  "the copy dialog explains what it produces",
);
requests.length = 0;
await context.submitCaptionOutput();
const embedCall = requests.find((url) => url.includes("kind=embed"));
assert.ok(embedCall, `a caption copy must queue a job: ${JSON.stringify(requests)}`);
assert.ok(embedCall.includes("subtitle_format=srt"), "an MP4 copy falls back to SRT");
assert.ok(embedCall.includes("language=bilingual"), "player caption mode does not seed the output language");

requests.length = 0;
evaluate("state.jobs = [{ id: 'embed-job', video_id: '11111111-1111-4111-8111-111111111111'," +
         " kind: 'embed', status: 'completed', step: '輸出完成', progress: 100, attempt: 1," +
         " error: '', result_asset_id: null, checkpoint: { embed_video: 'copy-1' }," +
         " created_at: new Date().toISOString() }]");
context.renderJobs();
const copyActions = byId("jobCenterList").children[0].children[2];
const openCopy = copyActions.children.find((child: HarnessElement) => child.textContent === "開啟字幕副本");
assert.ok(openCopy, "a finished caption copy must be reachable from the job centre");
openCopy.dispatch("click");
await flush(3);
assert.ok(
  requests.some((url) => url.includes("/api/videos/copy-1")),
  `opening the copy must load it: ${JSON.stringify(requests)}`,
);

// --- Markdown reading views (G08) -------------------------------------------
/** Every element tag in a rendered node tree, for structure assertions. */
const tagsOf = (node: HarnessElement): string[] => {
  if (!node || typeof node !== "object") return [];
  // Elements are made with their tag as the id, so the tag reads back as "<p>".
  const tag = String(node.id || "");
  const children = Array.isArray(node.children) ? node.children : [];
  return [tag, ...children.flatMap(tagsOf)].filter(Boolean);
};

const markdownSource = [
  "# 完整總結",
  "",
  "第一段**重點**與 `code`。",
  "",
  "- 項目一",
  "- 項目二",
  "",
  "1. 第一步",
  "2. 第二步",
  "",
  "> 引用重點",
  "",
  "```python",
  "print('hi')",
  "```",
  "",
  "[安全連結](https://example.test/a) 與 [危險連結](javascript:alert(1))",
].join("\n");
context.renderReadingBody(byId("readingContent"), markdownSource, "summary_full_zh");
const reading = byId("readingContent");
assert.equal(reading.children[0].id, "<h3>", "a level-1 title becomes an h3 inside the dialog");
assert.equal(reading.children[0].textContent, "完整總結", "the heading text must render");
const paragraph = reading.children[1];
assert.equal(paragraph.id, "<p>", "body text becomes a paragraph");
const emphasis = paragraph.children.find((child: HarnessElement) => child.textContent === "重點");
assert.ok(
  ["<em>", "<strong>"].includes(emphasis!.id),
  `emphasis must become an inline element: ${emphasis && emphasis.id}`,
);
assert.equal(
  paragraph.children.find((child: HarnessElement) => child.textContent === "code")!.id, "<code>",
  "backticks render as inline code",
);
const lists = reading.children.filter((child: HarnessElement) => ["<ul>", "<ol>"].includes(child.id));
assert.equal(lists.length, 2, "both list kinds must render as lists");
assert.equal(lists[0].children.length, 2, "each bullet becomes an item");
assert.equal(lists[1].id, "<ol>", "an ordered list stays ordered");
const quote = reading.children.find((child: HarnessElement) => child.id === "<blockquote>");
assert.ok(quote, "a quote must render as a blockquote");
assert.equal(quote.textContent, "引用重點", "the quote keeps its text");
const pre = reading.children.find((child: HarnessElement) => child.id === "<pre>");
assert.ok(pre, "a fenced block must render as pre");
assert.equal(pre.textContent, "print('hi')", "the code block keeps its body");
assert.equal(
  tagsOf(reading).filter((tag) => tag === "<a>").length, 1,
  "only an absolute http(s) address becomes a link",
);
assert.ok(
  reading.textContent.includes("javascript:alert(1)"),
  "a dangerous address stays visible as text",
);

// Copy must round-trip the original text, not the rendered layout.
evaluate("state.readingDocuments = [{ kind: 'summary_full_zh', title: '中文完整總結', body: " +
  JSON.stringify(markdownSource) + ", available: true }]");
evaluate("state.activeReadingKind = 'summary_full_zh'");
context.renderReading();
assert.equal(evaluate("state.activeReadingBody"), markdownSource, "copy keeps the raw Markdown");
assert.ok(reading.textContent.includes("第一段"), "the rendered view still shows the content");

// A transcript view keeps its own line breaks and never becomes a list.
context.renderReadingBody(
  byId("readingContent"),
  "[00:00] 第一句\n第一句翻譯\n\n[00:05] - 這不是清單",
  "transcript_bilingual",
);
assert.equal(
  tagsOf(reading).filter((tag) => tag === "<ul>").length, 0,
  "a transcript line starting with a dash must not become a list",
);
assert.equal(
  tagsOf(reading).filter((tag) => tag === "<br>").length, 1,
  "a line break inside one cue must survive",
);
assert.equal(
  tagsOf(reading).filter((tag) => tag === "<p>").length, 2,
  "each transcript entry stays its own paragraph",
);
assert.ok(reading.textContent.includes("- 這不是清單"), "the transcript text stays as written");

// An empty product keeps its own message instead of rendering nothing.
context.renderReadingBody(byId("readingContent"), "   ", "summary_zh");
assert.ok(reading.textContent.includes("沒有可顯示的內容"), "an empty product must say so");

// --- the Ask AI context stays on the moment it was captured (G10) -----------
const askBodies: HarnessAskBodyStub[] = [];
const lastQuestionBubble = () => byId("chatMessages").querySelectorAll(".chat-message.user").at(-1)!;
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  if (String(url).includes("/ask") && options.body) {
    const body = JSON.parse(String(options.body)) as HarnessAskBodyStub;
    askBodies.push(body);
    const question = lastQuestionBubble();
    const thumbnail = question.querySelector(".chat-frame-thumbnail");
    if (body.frame_data_url) {
      assert.equal(thumbnail?.src, body.frame_data_url, "the question previews the exact frame before the API responds");
      assert.ok(!question.textContent.includes("提問時間"), "the frame arrives as the image alone, no meta text");
    } else {
      assert.equal(thumbnail, null, "a request without an image must not show a stale thumbnail");
    }
    return fakeResponse({
      answer: "回答", sources: [], web_sources: [], messages: [],
      context: {
        snapshot_time_ms: body.snapshot_time_ms,
        frame_attachment: Boolean(body.frame_data_url),
        frame_status: body.frame_data_url ? "sent" : "",
      },
    });
  }
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};
evaluate(`state.video = ${JSON.stringify({
  ...VIDEOS[0], has_media: true, current_subtitle_revision: 2,
  segments: [{ id: 1, start_ms: 0, end_ms: 500, source_text: "hello", translated_text: "你好" }],
})}`);
const askPlayer = byId("videoPlayer");
askPlayer.hidden = false;
askPlayer.currentTime = 30;
evaluate("state.chatToken = 0; state.askSnapshot = null; state.askFixedTimeMs = null; state.askFixedTimeVideoId = ''");
byId("includeFrameInput").checked = true;
byId("includeFrameInput").disabled = false;
context.updateAskTimeBadge();
assert.equal(byId("askTimeBadge").textContent, "00:00:30", "with no snapshot the badge follows playback");
assert.equal(byId("askTimeBadge").disabled, true, "there is nothing to jump back to yet");

context.captureFrame();
assert.equal(evaluate("state.askSnapshot.timeMs"), 30000, "the snapshot keeps the moment it was taken");
assert.equal(byId("askTimeBadge").textContent, "固定 00:00:30", "the badge shows the fixed moment");
assert.equal(byId("askTimeBadge").disabled, false, "a fixed moment can be jumped back to");
assert.equal(byId("askFrameAttachment").hidden, false, "the captured frame is previewed");

// Playback moves on, but the context must not.
askPlayer.currentTime = 45;
context.updateAskTimeBadge();
assert.equal(byId("askTimeBadge").textContent, "固定 00:00:30", "playback must not move a fixed moment");
byId("askTimeBadge").dispatch("click");
assert.equal(askPlayer.currentTime, 30, "the badge jumps back to the fixed moment");
askPlayer.currentTime = 45;

askBodies.length = 0;
await context.askQuestion("這一段在說什麼？");
assert.equal(askBodies.length, 1, "the question must reach the API");
assert.equal(askBodies[0].snapshot_time_ms, 30000, "the question uses the snapshot time, not the playhead");
assert.equal(askBodies[0].frame_data_url, "data:image/jpeg;base64,AAAA", "the snapshot image is what gets sent");
assert.ok(!("current_time_ms" in askBodies[0]), "the live playhead must not be sent as the context time");
assert.equal(lastQuestionBubble().querySelector(".chat-frame-thumbnail")?.src, askBodies[0].frame_data_url);
assert.ok(!lastQuestionBubble().textContent.includes("提問時間"), "the confirmed context shows only the frame, no meta text");
assert.equal(lastQuestionBubble().querySelectorAll(".chat-context-content").length, 1, "confirmation updates, rather than duplicates, the frame preview");
assert.equal(evaluate("state.chatHistory.at(-2).context.frame_thumbnail"), askBodies[0].frame_data_url,
  "unpersisted responses also keep their frame in this page's history");

// Removing the picture drops the image, but the fixed moment stays: the two
// are separate states, and losing the picture must not silently move the
// context to somewhere else.
context.clearAskSnapshot();
assert.equal(evaluate("state.askSnapshot"), null, "removing the frame drops the snapshot");
assert.equal(byId("askFrameAttachment").hidden, true, "the preview hides again");
assert.equal(byId("includeFrameInput").checked, false, "removing the frame unchecks the attachment");
assert.equal(byId("askTimeBadge").textContent, "固定 00:00:30", "the fixed moment survives the frame");
assert.equal(byId("askTimeBadge").disabled, false, "the fixed moment can still be jumped back to");
assert.equal(byId("askResetTimeButton").hidden, false, "the fixed moment can be released");
askBodies.length = 0;
await context.askQuestion("不看畫面，只問字幕？");
assert.equal(askBodies[0].frame_data_url, "", "no picture means no image is sent");
assert.equal(askBodies[0].snapshot_time_ms, 30000, "the fixed moment is still the context");

// Releasing the fixed moment returns the context to the playhead.
askPlayer.currentTime = 45;
context.clearAskFixedTime();
assert.equal(byId("askTimeBadge").textContent, "00:00:45", "without a fixed moment the badge follows playback");
assert.equal(byId("askTimeBadge").disabled, true, "there is nothing to jump back to any more");
assert.equal(byId("askResetTimeButton").hidden, true, "the release button hides again");
await context.askQuestion("回到目前時間？");
assert.equal(askBodies.at(-1)!.snapshot_time_ms, 45000, "the next question uses the live playhead again");

const capturedAskTimes: number[] = [];
const createAskElement = sandbox.document.createElement;
const encodedAskFrame = (timeMs: number) => `data:image/jpeg;base64,${Buffer.from(`frame:${timeMs}`).toString("base64")}`;
sandbox.document.createElement = function (tag) {
  const element = createAskElement.call(this, tag);
  if (tag === "canvas") {
    let capturedTimeMs: number;
    element.getContext = () => ({ drawImage(player: HarnessElement) {
      capturedTimeMs = Math.floor(player.currentTime * 1000);
      capturedAskTimes.push(capturedTimeMs);
    } });
    element.toDataURL = () => encodedAskFrame(capturedTimeMs);
  }
  return element;
};

byId("includeFrameInput").checked = true;
byId("includeFrameInput").dispatch("change");

// Bind and click the real initial suggestions, rather than calling askQuestion
// directly. The first frame may not be decoded until after the click.
const readinessListeners = () => ["loadeddata", "canplay", "seeked", "resize", "error", "emptied"]
  .map((event) => (askPlayer.listeners[event] || []).length);
for (const [index, button] of initialQuestionButtons.entries()) {
  byId("chatMessages").replaceChildren();
  evaluate("state.chatHistory = []");
  context.updateAskPanelDensity();
  assert.equal(documentStub.body.classList.contains("ask-ai-compact"), false);
  const requestCount = askBodies.length;
  const listenerCounts = readinessListeners();
  const timeMs = 42000 + index * 1000;
  askPlayer.currentTime = timeMs / 1000;
  askPlayer.preload = "metadata";
  askPlayer.seeking = index === 1;
  askPlayer.readyState = index === 0 ? 1 : 4;
  askPlayer.videoWidth = index === 0 ? 0 : 640;
  askPlayer.videoHeight = index === 0 ? 0 : 360;
  button.dispatch("click");
  if (index < 2) {
    await flush();
    assert.equal(askBodies.length, requestCount, "an initial question must not be sent without its selected frame");
    assert.ok(initialQuestionButtons.every((chip) => chip.disabled), "suggestions are locked while capturing");
    assert.equal(lastQuestionBubble().textContent, button.dataset.question, "the staged question stays plain while the frame is captured");
    assert.equal(askPlayer.preload, "auto", "metadata-only loading is promoted so a first frame can decode");
    if (index === 0) {
      askPlayer.dispatch("emptied");
      await flush();
      assert.ok(!byId("chatMessages").textContent.includes("問題尚未送出"), "the normal emptied event at initial load is not a media failure");
    }
    askPlayer.dispatch("loadeddata");
    await flush();
    assert.equal(askBodies.length, requestCount, "readiness events must still check dimensions and seeking state");
    askPlayer.seeking = false;
    askPlayer.readyState = 2;
    askPlayer.videoWidth = 640;
    askPlayer.videoHeight = 360;
    askPlayer.dispatch(index === 0 ? "canplay" : "seeked");
  }
  await flush();
  assert.equal(askBodies.length, requestCount + 1, "each initial question is submitted exactly once");
  assert.equal(askBodies.at(-1)!.question, button.dataset.question);
  assert.equal(askBodies.at(-1)!.frame_data_url, encodedAskFrame(timeMs));
  assert.equal(askBodies.at(-1)!.snapshot_time_ms, timeMs);
  assert.equal(lastQuestionBubble().querySelector(".chat-frame-thumbnail")?.src, encodedAskFrame(timeMs));
  assert.ok(!lastQuestionBubble().textContent.includes("提問時間"), "the confirmed frame stays image-only, without meta text");
  assert.equal(evaluate("state.askSnapshot"), null, "initial suggestions do not pin the automatic frame");
  assert.equal(askPlayer.preload, "metadata", "capture restores the original preload policy");
  assert.deepEqual(readinessListeners(), listenerCounts, "capture removes its temporary media listeners");
  assert.ok(initialQuestionButtons.every((chip) => !chip.disabled));
}
assert.deepEqual(capturedAskTimes, [42000, 43000, 44000, 45000]);

const initialHistoryFetch = sandbox.fetch;
for (const failedLoad of [false, true]) {
  let completeHistory: HarnessTimerStub | undefined;
  sandbox.fetch = (url, options = {}) => {
    if (String(url).endsWith("/chat")) {
      return new Promise((resolve, reject) => {
        completeHistory = () => failedLoad ? reject(new Error("舊對話載入失敗"))
          : resolve(fakeResponse({ messages: [{ role: "user", content: "過期的舊問題" }] }));
      });
    }
    return initialHistoryFetch(url, options);
  };
  byId("chatMessages").replaceChildren();
  evaluate("state.chatHistory = []");
  context.updateAskPanelDensity();
  const loadingHistory = context.loadChatHistory(evaluate<string>("state.video.id"));
  initialQuestionButtons[0].dispatch("click");
  await flush();
  const questionBubble = lastQuestionBubble();
  const currentHistory = evaluate("JSON.stringify(state.chatHistory)");
  assert.equal(questionBubble.querySelector(".chat-frame-thumbnail")?.src, encodedAskFrame(45000));
  completeHistory!();
  await loadingHistory;
  assert.equal(lastQuestionBubble(), questionBubble, "late initial history loads cannot replace the new question or its frame");
  assert.equal(evaluate("JSON.stringify(state.chatHistory)"), currentHistory, "late history success or failure cannot reset an active conversation");
  assert.doesNotMatch(byId("chatMessages").textContent, /過期的舊問題|對話載入失敗/);
}
sandbox.fetch = initialHistoryFetch;
capturedAskTimes.length = 0;

byId("includeFrameInput").checked = false;
askPlayer.seeking = true;
const initialTextOnlyCount = askBodies.length;
initialQuestionButtons[0].dispatch("click");
await flush();
assert.equal(askBodies.length, initialTextOnlyCount + 1, "opting out sends an initial question without waiting for a frame");
assert.equal(askBodies.at(-1)!.frame_data_url, "");
assert.deepEqual(capturedAskTimes, []);

byId("includeFrameInput").checked = true;
const stoppedCaptureCount = askBodies.length;
const stoppedListenerCounts = readinessListeners();
initialQuestionButtons[1].dispatch("click");
await flush();
const stoppedCaptureBubble = lastQuestionBubble();
assert.equal(stoppedCaptureBubble.textContent, initialQuestionButtons[1].dataset.question, "the staged question stays plain while its frame is captured");
const beforeCaptureStopRequests = requests.length;
await context.stopGeneration();
await flush();
assert.equal(requests.length, beforeCaptureStopRequests, "capture cancellation never calls the server for a generation that has not started");
assert.equal(stoppedCaptureBubble.textContent, initialQuestionButtons[1].dataset.question, "a cancelled capture leaves the plain question, with no frame");
assert.equal(stoppedCaptureBubble.querySelector(".chat-frame-thumbnail"), null, "cancellation shows no frame");
assert.deepEqual(readinessListeners(), stoppedListenerCounts, "Stop releases the pending capture immediately");
assert.equal(askPlayer.preload, "metadata");
assert.equal(evaluate("state.activeGenerationId"), null);
assert.equal(byId("questionInput").disabled, false);
askPlayer.seeking = false;
askPlayer.dispatch("seeked");
await flush();
assert.equal(askBodies.length, stoppedCaptureCount, "a late ready frame cannot submit a stopped initial question");

for (const timeMs of [45000, 61000]) {
  askPlayer.currentTime = timeMs / 1000;
  await context.askQuestion(`自動擷取 ${timeMs}？`);
  assert.equal(askBodies.at(-1)!.snapshot_time_ms, timeMs);
  assert.equal(askBodies.at(-1)!.frame_data_url, encodedAskFrame(timeMs), "each request gets a fresh frame at its own time");
  assert.equal(lastQuestionBubble().querySelector(".chat-frame-thumbnail")?.src, encodedAskFrame(timeMs),
    "each question keeps its own automatic capture after the answer arrives");
  assert.ok(!lastQuestionBubble().textContent.includes("提問時間"), "the confirmed frame stays image-only, without meta text");
  assert.equal(evaluate("state.askSnapshot"), null, "automatic captures never become pinned snapshots");
  assert.equal(evaluate("state.askFixedTimeMs"), null);
  assert.equal(byId("askFrameAttachment").hidden, true, "automatic captures do not open the manual preview");
}
assert.deepEqual(capturedAskTimes, [45000, 61000]);
context.updateAskTimeBadge();
assert.equal(byId("askTimeBadge").textContent, "00:01:01");

byId("includeFrameInput").checked = false;
byId("includeFrameInput").dispatch("change");
askPlayer.currentTime = 70;
await context.askQuestion("只用逐字稿與時間？");
assert.equal(askBodies.at(-1)!.frame_data_url, "");
assert.equal(askBodies.at(-1)!.snapshot_time_ms, 70000);
byId("includeFrameInput").checked = true;
byId("includeFrameInput").disabled = true;
await context.askQuestion("文字模型不附圖？");
assert.equal(askBodies.at(-1)!.frame_data_url, "");
assert.deepEqual(capturedAskTimes, [45000, 61000], "opting out or lacking vision performs no capture");

byId("includeFrameInput").disabled = false;
askPlayer.currentTime = 75;
askPlayer.seeking = true;
const captureFailureCount = askBodies.length;
const timeoutListenerCounts = readinessListeners();
const timedOutCapture = context.askQuestion("等待畫面逾時後再試？");
const captureTimeout = timers.at(-1)!;
await flush();
assert.equal(askBodies.length, captureFailureCount);
captureTimeout!();
assert.equal(await timedOutCapture, false);
assert.equal(askBodies.length, captureFailureCount, "capture timeout never silently downgrades an image question to text");
assert.equal(lastQuestionBubble().textContent, "等待畫面逾時後再試？", "a failed capture leaves the plain question on screen");
assert.equal(lastQuestionBubble().querySelector(".chat-frame-thumbnail"), null);
assert.match(byId("chatMessages").textContent, /問題尚未送出/);
assert.equal(byId("includeFrameInput").checked, true, "a failed capture preserves the attachment choice for retry");
assert.equal(evaluate("state.activeGenerationId"), null);
assert.equal(byId("questionInput").disabled, false);
assert.equal(askPlayer.preload, "metadata");
assert.deepEqual(readinessListeners(), timeoutListenerCounts);
askPlayer.seeking = false;
byId("chatMessages").querySelectorAll(".chat-retry-button").at(-1)!.dispatch("click");
await flush();
assert.equal(askBodies.length, captureFailureCount + 1, "the failed question can be retried once the frame is ready");
assert.equal(askBodies.at(-1)!.question, "等待畫面逾時後再試？");
assert.equal(askBodies.at(-1)!.frame_data_url, encodedAskFrame(75000));
assert.equal(askBodies.at(-1)!.snapshot_time_ms, 75000);

const unavailableFrameCount = askBodies.length;
askPlayer.error = { code: 3 };
initialQuestionButtons[2].dispatch("click");
await flush();
assert.equal(askBodies.length, unavailableFrameCount, "an unreadable initial frame does not submit a text-only question");
assert.equal(lastQuestionBubble().textContent, initialQuestionButtons[2].dataset.question, "an unreadable frame leaves the plain question on screen");
assert.deepEqual(readinessListeners(), timeoutListenerCounts);
askPlayer.error = null;

const automaticCaptureElement = sandbox.document.createElement;
for (const serialization of [() => { throw new Error("Canvas is unavailable"); }, () => "data:,"]) {
  sandbox.document.createElement = function (tag) {
    const element = automaticCaptureElement.call(this, tag);
    if (tag === "canvas") element.toDataURL = serialization;
    return element;
  };
  initialQuestionButtons[0].dispatch("click");
  await flush();
  assert.equal(askBodies.length, unavailableFrameCount, "failed canvas serialization cannot submit an initial question without a valid image");
  assert.equal(lastQuestionBubble().textContent, initialQuestionButtons[0].dataset.question, "failed canvas serialization leaves the plain question on screen");
  assert.equal(evaluate("state.activeGenerationId"), null);
}
sandbox.document.createElement = automaticCaptureElement;

askPlayer.currentTime = 80;
context.captureFrame();
askPlayer.currentTime = 90;
await context.askQuestion("手動固定之後？");
assert.equal(askBodies.at(-1)!.snapshot_time_ms, 80000);
assert.equal(askBodies.at(-1)!.frame_data_url, "data:image/jpeg;base64,AAAA");
context.clearAskFixedTime();
assert.equal(evaluate("state.askSnapshot"), null, "releasing a pinned time also drops the old picture");
await context.askQuestion("解除固定之後？");
assert.equal(askBodies.at(-1)!.snapshot_time_ms, 90000);
assert.equal(askBodies.at(-1)!.frame_data_url, encodedAskFrame(90000));

askPlayer.currentTime = 95;
context.captureFrame();
context.clearAskSnapshot();
assert.equal(evaluate("askFixedTime()"), 95000);
askPlayer.currentTime = 100;
byId("includeFrameInput").checked = true;
byId("includeFrameInput").dispatch("change");
assert.equal(evaluate("askFixedTime()"), null, "re-enabling automatic frames releases an old image-less fixed time");
await context.askQuestion("重新附圖使用目前畫面？");
assert.equal(askBodies.at(-1)!.snapshot_time_ms, 100000);
assert.equal(askBodies.at(-1)!.frame_data_url, encodedAskFrame(100000));

const automaticAskFetch = sandbox.fetch;
for (const status of ["sent", "unavailable", "failed"]) {
  let savedFrameMessages: HarnessSavedMessageStub[];
  sandbox.fetch = async (url, options = {}) => {
    if (String(url).endsWith("/ask")) {
      const body = JSON.parse(options.body!) as HarnessAskBodyStub;
      const turnContext = {
        snapshot_time_ms: body.snapshot_time_ms, frame_attachment: status !== "unavailable", frame_status: status,
      };
      savedFrameMessages = [
        { role: "user", content: body.question, context: { ...turnContext, frame_thumbnail: body.frame_data_url } },
        { role: "assistant", content: "已回答", context: turnContext },
      ];
      return fakeResponse({ answer: "已回答", messages: savedFrameMessages, context: turnContext });
    }
    if (String(url).endsWith("/chat")) return fakeResponse({ messages: savedFrameMessages });
    return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
  };
  await context.askQuestion(`確認畫面狀態 ${status}`);
  const question = lastQuestionBubble();
  assert.ok(!question.textContent.includes("提問時間"), `the server-confirmed outcome never renders as meta text: ${status}`);
  assert.equal(question.querySelector(".chat-frame-thumbnail")?.src, encodedAskFrame(100000));
  assert.equal(question.querySelectorAll(".chat-frame-thumbnail").length, 1);
  assert.ok(!question.textContent.includes("傳送中"));
  await context.loadChatHistory(evaluate<string>("state.video.id"));
  assert.equal(lastQuestionBubble().textContent, question.textContent, "reloading preserves the confirmed frame status");
  assert.equal(lastQuestionBubble().querySelector(".chat-frame-thumbnail")?.src, encodedAskFrame(100000));
}
sandbox.fetch = async () => { throw new Error("連線中斷"); };
await context.askQuestion("圖片是否送達還不確定？");
assert.ok(!lastQuestionBubble().textContent.includes("提問時間"), "an unconfirmed frame stays image-only, no meta text");
assert.equal(lastQuestionBubble().querySelector(".chat-frame-thumbnail")?.src, encodedAskFrame(100000));
assert.ok(!lastQuestionBubble().textContent.includes("已送交模型"));
sandbox.fetch = async () => fakeResponse({ cancelled: true });
await context.askQuestion("伺服器取消畫面分析？");
assert.ok(!lastQuestionBubble().textContent.includes("已送交模型"), "a cancelled confirmation must not claim the frame was sent");
sandbox.fetch = automaticAskFetch;
sandbox.document.createElement = createAskElement;

// A snapshot belongs to one video, so switching videos must not carry it over.
byId("includeFrameInput").checked = true;
context.captureFrame();
assert.ok(evaluate("state.askSnapshot"), "a fresh snapshot exists");
await context.openVideo(VIDEOS[1].id);
assert.equal(evaluate("state.askSnapshot"), null, "switching videos clears the old snapshot");
assert.equal(byId("askFrameAttachment").hidden, true, "the old preview must not linger");
assert.equal(byId("includeFrameInput").checked, false, "unavailable media does not request a frame");
evaluate("state.config.vision_available = true");
await context.openVideo(VIDEOS[1].id);
assert.equal(byId("includeFrameInput").disabled, true, "vision support still requires playable media");
assert.equal(byId("includeFrameInput").checked, false);
await context.openVideo(VIDEOS[0].id);
assert.equal(byId("includeFrameInput").disabled, false);
assert.equal(byId("includeFrameInput").checked, true, "opening a playable video restores the default automatic attachment");
const switchedCaptureCount = askBodies.length;
askPlayer.seeking = true;
initialQuestionButtons[0].dispatch("click");
await flush();
assert.equal(lastQuestionBubble().querySelector(".chat-frame-thumbnail"), null, "the staged question waits for its frame before anything is sent");
await context.openVideo(VIDEOS[1].id);
askPlayer.seeking = false;
askPlayer.dispatch("seeked");
await flush();
assert.equal(askBodies.length, switchedCaptureCount, "switching videos cannot send a pending question with another video's frame");
assert.equal(evaluate("state.activeGenerationId"), null);
assert.equal(evaluate("state.activeFramePreview"), null);
assert.equal((askPlayer.listeners.loadeddata || []).length, 0, "switching videos removes the pending capture listener");
evaluate("state.config.vision_available = false");
await context.openVideo(VIDEOS[1].id);
sandbox.fetch = captureFetch;

// --- the playback format is not the download format (G06) -------------------
evaluate(`state.video = ${JSON.stringify({
  ...VIDEOS[0], has_media: true, settings: { ...DEFAULT_SETTINGS },
  segments: [{ id: 1, start_ms: 0, end_ms: 90000, source_text: "hello", translated_text: "你好" }],
})}`);
const formatPlayer = byId("videoPlayer");
formatPlayer.hidden = false;
formatPlayer.currentTime = 12;
formatPlayer.paused = false;
formatPlayer.muted = false;
formatPlayer.playbackRate = 1.25;
context.applySettings();
requests.length = 0;
byId("captionFormatButton").dispatch("click");
await flush(3);
assert.equal(byId("captionFormatButton").textContent, "ASS", "the button switches the presentation");
assert.equal(formatPlayer.currentTime, 12, "switching must not move the playhead");
assert.equal(formatPlayer.paused, false, "switching must not pause playback");
assert.equal(formatPlayer.muted, false, "switching must not change the volume");
assert.equal(formatPlayer.playbackRate, 1.25, "switching must not change the speed");
assert.ok(
  !requests.some((url) => url.includes("/captions")),
  `switching the presentation must not download anything: ${JSON.stringify(requests)}`,
);
assert.equal(
  evaluate("state.video.settings.caption_format"), "ass", "the presentation choice is remembered",
);
const overlay = byId("captionOverlay");
assert.equal(byId("captionFormatNote").textContent, "", "inline ASS playback has no approximation note");
byId("captionFormatButton").dispatch("click");
await flush(3);
assert.equal(byId("captionFormatButton").textContent, "VTT", "the button switches back");
assert.equal(byId("captionFormatNote").textContent, "", "standard VTT playback needs no technical explanation");
assert.equal(byId("captionFormatNote").hidden, true, "an empty caption note must not occupy space");

// --- one validated style schema drives playback and the export (G07) --------
const styleSchema = evaluate<HarnessStyleSchemaStub>("captionStyleSchema()");
assert.ok(styleSchema.fields.length >= 20, "the server schema must reach the page");
context.renderCaptionStylePanel();
const panel = byId("captionStylePanel");
assert.equal(panel.children.length, styleSchema.groups.length, "every group gets a section");
const control = (key: string) => byId(`captionStyle_${key}`);
assert.ok(control("font_family") && control("caption_alignment") && control("encoding"),
  "fields from every group exist as controls");

evaluate(`state.video.settings = { ...state.video.settings, border_style: 'outline', outline_width: 3,
  shadow_depth: 2, caption_alignment: 7, scale_x: 120, rotation: 15, spacing: 2, bold: true }`);
context.applySettings();
assert.equal(overlay.classList.contains("caption-outline"), true, "outline mode marks the overlay");
assert.equal(overlay.classList.contains("position-top"), true, "the nine-grid row sets the vertical place");
assert.equal(overlay.classList.contains("position-middle"), false, "only one vertical class is set");
assert.equal(control("outline_width").value, "3", "the outline width comes back to the panel");
assert.equal(control("shadow_depth").value, "2", "the shadow depth comes back to the panel");
assert.equal(control("caption_alignment").value, "7", "the nine-grid value comes back");
assert.equal(control("bold").checked, true, "a boolean style comes back");
assert.equal(byId("captionTranslation").style.webkitTextStroke, "0.5px #000000",
  "the primary outline scales from the 1920×1080 style canvas to the 320×180 picture");
assert.ok(byId("captionTranslation").style.transform.includes("rotate(15deg)"), "rotation reaches the primary overlay line");
assert.ok(byId("captionTranslation").style.letterSpacing === "2px", "spacing reaches the primary overlay line");

control("outline_width").value = "5";
control("shadow_depth").value = "1";
control("border_style").value = "box";
control("font_family").value = "Noto Sans TC";
control("encoding").value = "134";
control("inline_font_scale").checked = true;
const payload = evaluate<string>("JSON.stringify(settingsFromForm())");
for (const expected of ['"outline_width":5', '"shadow_depth":1', '"border_style":"box"',
  '"font_family":"Noto Sans TC"', '"encoding":134', '"inline_font_scale":true']) {
  assert.ok(payload.includes(expected), `${expected} must be saved: ${payload}`);
}

// A value outside the schema bounds is clamped before it is previewed.
evaluate("state.video.settings = { ...state.video.settings, scale_x: 900, rotation: -400 }");
context.applySettings();
assert.equal(control("scale_x").value, "200", "the schema upper bound is enforced in the page");
assert.equal(control("rotation").value, "-180", "the schema lower bound is enforced in the page");
control("font_size").value = "33";
panel.dispatch("input", { target: control("font_size") });
assert.equal(evaluate("state.video.settings.font_size"), 33,
  "the shared generated control calls the main save/preview path");
assert.equal(byId("captionStyle_font_sizeValue").textContent, "33");
control("bold").checked = false;
panel.dispatch("change", { target: control("bold") });
assert.equal(evaluate("state.video.settings.bold"), false, "shared checkbox changes preserve main persistence");

requests.length = 0;
byId("resetCaptionStyleButton").dispatch("click");
await flush(3);
const resetCall = requests.find((url) => /\/api\/videos\/[0-9a-z-]+$/.test(url.split("?")[0]));
assert.ok(resetCall, `resetting the style must save it: ${JSON.stringify(requests)}`);
assert.ok(byId("toast").textContent.includes("字幕樣式已重設為預設值"),
  "the one-click reset reports itself without a confirmation step");

// --- an answer is structured, and its moments jump to the video -------------
const answerVideo = { ...VIDEOS[0], has_media: true, duration_ms: 600000 };
evaluate(`state.video = ${JSON.stringify(answerVideo)}`);
evaluate("state.chatToken = 0; state.activeGenerationId = null");
const answerBox = byId("chatMessages");
answerBox.replaceChildren();

const markdownAnswer = [
  "## 重點",
  "",
  "**重要**的一段說明。",
  "",
  "- 第一項",
  "- 第二項",
  "",
  "這個概念在 01:14 出現，程式碼是 `if (x == 1) return;`。",
  "",
  "---",
  "",
  "[外部連結](https://example.com/page)",
].join("\n");
const answerNode = context.addChatMessage("assistant", markdownAnswer, {
  metadata: { model: { provider: "測試服務", model_id: "test-model-1" },
               usage: { input_tokens: 14019, output_tokens: 1089, total_tokens: 15108, cached_tokens: 8000 } },
});
assert.equal(answerNode.className, "chat-message assistant", "the answer is an assistant turn");
const answerText = answerNode.textContent;
assert.ok(answerText.includes("重點"), "the heading keeps its text");
assert.ok(!answerText.includes("**"), "the bold markers are not shown as text");
assert.ok(!answerText.includes("##"), "the heading markers are not shown as text");
assert.ok(answerText.includes("第一項"), "the list items keep their text");
assert.ok(answerText.includes("if (x == 1) return;"), "the inline code keeps its text");
assert.ok(answerText.includes("外部連結"), "the link keeps its text");

// A moment in the text becomes a button, a moment inside code does not.
const stampButtons = answerNode.querySelectorAll(".inline-timestamp");
assert.equal(stampButtons.length, 1, `only a real moment becomes a button: ${answerNode.querySelectorAll(".inline-timestamp").length}`);
assert.equal(stampButtons[0].textContent, "01:14", "the button names the moment");
stampButtons[0].dispatch("click");
assert.equal(byId("videoPlayer").currentTime, 74, "the button seeks to the moment it names");

// A moment beyond the length of the video is not a button.
const longAnswer = context.addChatMessage("assistant", "在 99:99 這個時間點。", {});
assert.equal(longAnswer.querySelectorAll(".inline-timestamp").length, 0,
             "a moment outside the video must not become a button");

// The answer can be copied, and the copy keeps the Markdown.
const clipboardWrites: string[] = [];
(sandbox.navigator.clipboard as HarnessClipboardStub).writeText = async (text: string) => { clipboardWrites.push(text); };
(sandbox.navigator.clipboard as HarnessClipboardStub).write = null;
(sandbox.window as Record<string, unknown>).ClipboardItem = undefined;
answerNode.querySelector(".chat-copy-button")!.dispatch("click");
await flush(2);
assert.equal(clipboardWrites.length, 1, "the copy button writes to the clipboard");
assert.ok(clipboardWrites[0].includes("**重要**"), "the copy keeps the original Markdown");

// Keep the model name without exposing token counts or missing-usage notices.
assert.equal(answerNode.querySelector(".chat-usage")!.textContent, "test-model-1");
assert.doesNotMatch(answerText, /14019|1089|15108|8000|token|用量未提供/i);
const noUsage = context.addChatMessage("assistant", "沒有用量資料。", { metadata: { model: { model_id: "m" } } });
assert.equal(noUsage.querySelector(".chat-usage")!.textContent, "m");
assert.doesNotMatch(noUsage.textContent, /token|用量未提供/i);
for (const usage of [{ total_tokens: 15108 }, { input_tokens: 0, output_tokens: 0, total_tokens: 0 }, {}]) {
  const turn = context.addChatMessage("assistant", "回答內容。", { metadata: { usage } });
  assert.equal(turn.querySelector(".chat-usage"), null, "without a model there is no empty usage footer");
  assert.doesNotMatch(turn.textContent, /15108|token|用量未提供/i);
}

// --- answers show no follow-up questions; waiting shows an animation, not text ---
const followupSuggestions = {
  similar: ["可以用範例解釋這個觀念嗎？", "這個步驟有哪些細節？", "如何確認我已理解？"],
  related: ["這個觀念可以用在哪裡？", "它和其他段落有什麼關聯？", '<img src=x onerror="injected=true">這是字面文字嗎？'],
};
const followupVideo = { ...VIDEOS[0], has_media: true, segments: first.segments };
evaluate(`state.video = ${JSON.stringify(followupVideo)}; state.chatHistory = []; state.activeGenerationId = null`);
answerBox.replaceChildren();
byId("includeFrameInput").checked = false;
byId("googleSearchInput").checked = false;
let resolveFollowup: HarnessVoidResolveStub | null = null;
sandbox.fetch = async (url, options = {}) => {
  if (String(url).endsWith("/ask")) {
    await new Promise((resolve) => { resolveFollowup = resolve; });
    return fakeResponse({ answer: "這是回答正文。", suggestions: followupSuggestions, sources: [], messages: [] });
  }
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};
const followupButtons = () => answerBox.querySelectorAll("[data-question]");
const waitingAnswer = context.askQuestion("影片的核心觀念是什麼？");
await flush(2);
const waitingBubbles = answerBox.querySelectorAll(".chat-message.pending");
assert.equal(waitingBubbles.length, 1, "a waiting answer shows one pending bubble");
assert.equal(waitingBubbles[0].querySelectorAll(".ask-typing")[0].children.length, 3, "waiting is shown as animated dots");
assert.ok(!answerBox.textContent.includes("正在搜尋"), "no placeholder text while waiting");
resolveFollowup!();
await waitingAnswer;
assert.equal(answerBox.querySelectorAll(".chat-message.pending").length, 0, "the animation is replaced by the answer");
assert.equal(answerBox.querySelectorAll(".chat-answer").at(-1)!.textContent, "這是回答正文。");
assert.equal(answerBox.querySelectorAll(".ask-followups").length, 0, "answers never offer follow-up questions");
assert.equal(followupButtons().length, 0);
assert.equal(evaluate("state.chatHistory.at(-1)?.metadata?.suggestions"), undefined, "suggestions are not kept in history");

const stoppedFollowup = context.askQuestion("這次要停止");
await flush(2);
await context.stopGeneration();
resolveFollowup!();
await stoppedFollowup;
assert.equal(answerBox.querySelectorAll(".chat-message.pending").length, 0, "stopping removes the animation");
assert.equal(followupButtons().length, 0, "late cancelled responses cannot add questions");
sandbox.fetch = async () => fakeResponse({ cancelled: true, answer: "不要顯示", suggestions: followupSuggestions });
assert.equal(await context.askQuestion("伺服器已取消的問題"), false);
assert.equal(followupButtons().length, 0);

const savedFollowups = [
  { role: "user", content: "第一題" },
  { role: "assistant", content: "第一答", metadata: { suggestions: followupSuggestions } },
  { role: "user", content: "第二題" },
  { role: "assistant", content: "第二答", metadata: { suggestions: followupSuggestions } },
];
sandbox.fetch = async (url, options = {}) => fakeResponse(
  String(url).endsWith("/chat") && options.method !== "DELETE"
    ? { messages: savedFollowups } : jsonPayloadFor(String(url), options.method || "GET"),
);
await context.loadChatHistory(followupVideo.id);
assert.ok(answerBox.textContent.includes("第二答"), "history restores saved answers");
assert.equal(answerBox.querySelectorAll(".ask-followups").length, 0, "saved suggestions are not shown");
assert.equal(followupButtons().length, 0);
await context.clearChatHistory();
assert.equal(followupButtons().length, 0, "clearing a conversation leaves no follow-ups");
assert.equal(documentStub.body.classList.contains("ask-ai-compact"), false, "clearing restores the three initial questions");
context.addChatMessage("assistant", "舊影片回答", { metadata: { suggestions: followupSuggestions } });
assert.equal(followupButtons().length, 0, "answers carrying suggestions render none");
let resolveSwitchedHistory: HarnessResolveStub | undefined;
sandbox.fetch = async (url, options = {}) => {
  if (String(url).endsWith("/chat")) return new Promise((resolve) => { resolveSwitchedHistory = resolve; });
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};
const switchingFollowups = context.openVideo(VIDEOS[1].id);
await flush();
assert.ok(!answerBox.textContent.includes("舊影片回答"), "switching videos clears the old conversation before history loads");
resolveSwitchedHistory!(fakeResponse({ messages: [] }));
await switchingFollowups;

// --- one question at a time ------------------------------------------------
const guardVideo = { ...VIDEOS[0], has_media: true, segments: first.segments };
evaluate(`state.video = ${JSON.stringify(guardVideo)}`);
evaluate("state.chatToken = 0; state.activeGenerationId = null");
const deferredAsk: HarnessTimerStub[] = [];
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  if (String(url).includes("/ask")) {
    return new Promise((resolve) => { deferredAsk.push(() => resolve(fakeResponse({
      answer: "回答", sources: [], web_sources: [], messages: [],
    }))); });
  }
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};
const firstAsk = context.askQuestion("第一個問題");
await flush(2);
assert.ok(evaluate("state.activeGenerationId"), "the first question registers a generation");
assert.equal(byId("questionInput").disabled, true, "the input is locked while a question runs");
assert.equal(byId("stopGenerationButton").hidden, false, "the stop control is available");

const secondAsk = await context.askQuestion("第二個問題");
assert.equal(secondAsk, false, "a second question is refused while one runs");
assert.equal(deferredAsk.length, 1, "only one request is made");
assert.equal(evaluate("state.chatToken"), 1, "the refused question does not start a second generation");

deferredAsk.shift()!();
await firstAsk;
await flush(2);
assert.equal(byId("questionInput").disabled, false, "the input is free again after the answer");
assert.equal(byId("stopGenerationButton").hidden, true, "the stop control hides again");
assert.equal(evaluate("state.activeFramePreview"), null, "completed requests release their frame preview");

const frameControlBeforeStop = {
  checked: byId("includeFrameInput").checked, disabled: byId("includeFrameInput").disabled,
};
byId("includeFrameInput").checked = true;
byId("includeFrameInput").disabled = false;
const snapshotBeforeStop = evaluate("state.askSnapshot");
evaluate('state.askSnapshot = { videoId: state.video.id, timeMs: 74000, dataUrl: "data:image/jpeg;base64,AAAA" }');
const stoppedFrameAsk = context.askQuestion("停止附圖提問");
await flush(2);
const stoppedFrameQuestion = lastQuestionBubble();
assert.ok(!stoppedFrameQuestion.textContent.includes("提問時間"), "the staged frame shows as the image alone");
assert.ok(stoppedFrameQuestion.querySelector(".chat-frame-thumbnail"));
await context.stopGeneration();
assert.ok(!stoppedFrameQuestion.textContent.includes("已送交模型"),
  "stop updates the frame immediately without waiting for the provider to return");
assert.equal(evaluate("state.activeFramePreview"), null);
deferredAsk.shift()!();
await stoppedFrameAsk;
assert.ok(!stoppedFrameQuestion.textContent.includes("已送交模型"),
  "a late cancelled answer must not claim that the frame was confirmed");
Object.assign(byId("includeFrameInput"), frameControlBeforeStop);
evaluate(`state.askSnapshot = ${JSON.stringify(snapshotBeforeStop)}`);

// --- a failed question keeps its text and can be tried again ----------------
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  if (String(url).includes("/ask")) {
    return { ok: false, status: 500, headers: { get: () => "application/json" },
             json: async () => ({ error: "問答服務暫時無法使用" }) };
  }
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};
evaluate("state.chatToken = 0; state.activeGenerationId = null");
await context.askQuestion("會失敗的問題");
const failedTurn = byId("chatMessages").children[byId("chatMessages").children.length - 1];
assert.ok(failedTurn.textContent.includes("問答服務暫時無法使用"), "the failure is shown");
assert.ok(failedTurn.textContent.includes("重試這個問題"), "the failed turn can be tried again");
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};

// --- a turn shows the frame it carried, and no context meta text -----------
const contextTurn = context.addChatMessage("user", "這是問題", {
  context: { snapshot_time_ms: 20000, frame_attachment: true, search_used: true,
             subtitle_revision: 3, summary_revision: 3, frame_thumbnail: "data:image/jpeg;base64,AAAA" },
});
const contextText = contextTurn.textContent;
assert.ok(contextText.includes("這是問題"), `the question text stays: ${contextText}`);
assert.ok(!contextText.includes("提問時間") && !contextText.includes("附上畫面")
  && !contextText.includes("網路搜尋") && !contextText.includes("r3"),
  "times, framing and revisions stay out of the visible text");
assert.equal(contextTurn.querySelector(".chat-frame-thumbnail")?.src, "data:image/jpeg;base64,AAAA");
const thumbnailOnly = context.addChatMessage("user", "舊紀錄只有縮圖", {
  context: { frame_thumbnail: "data:image/png;base64,AAAA" },
});
assert.equal(thumbnailOnly.querySelector(".chat-frame-thumbnail")?.src, "data:image/png;base64,AAAA",
  "a saved thumbnail does not require a separate context label");
context.updateChatContext(thumbnailOnly, { frame_thumbnail: "https://example.org/untrusted.png" });
assert.equal(thumbnailOnly.querySelector(".chat-frame-thumbnail"), null, "only captured data images are rendered");

// --- a conversation that cannot be loaded says so --------------------------
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  if (String(url).includes("/chat") && (options.method || "GET") === "GET") {
    return { ok: false, status: 500, headers: { get: () => "application/json" },
             json: async () => ({ error: "無法載入對話" }) };
  }
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};
evaluate(`state.video = ${JSON.stringify(guardVideo)}`);
await context.loadChatHistory(guardVideo.id);
assert.ok(byId("chatMessages").textContent.includes("載入失敗"), "a failed load is not an empty conversation");
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};

// --- a clear that fails keeps the conversation ------------------------------
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  if (String(url).includes("/chat") && options.method === "DELETE") {
    return { ok: false, status: 500, headers: { get: () => "application/json" },
             json: async () => ({ error: "清除失敗" }) };
  }
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};
evaluate("state.chatHistory = [{ role: 'user', content: '還在的問題', sources: [], web_sources: [] }]");
await context.clearChatHistory();
assert.equal(evaluate("state.chatHistory.length"), 1, "a failed clear keeps the conversation");
sandbox.fetch = async (url, options = {}) => {
  requests.push(String(url));
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET"));
};

// --- the panel gives the focus back when it closes -------------------------
const focusLog: string[] = [];
byId("askAiToggleButton").focus = () => { focusLog.push("toggle"); };
byId("questionInput").focus = () => { focusLog.push("input"); };
context.toggleAskAiPanel(true);
assert.ok(focusLog.includes("input"), "opening the panel focuses the question field");
focusLog.length = 0;
context.toggleAskAiPanel(false);
assert.ok(focusLog.includes("toggle"), "closing the panel returns the focus to its entry");

// --- the dock hosts the chat and the caption style as tabs, one at a time ---
context.toggleAskAiPanel(true, "style");
assert.equal(byId("assistantCard").hidden, true, "the style tab hides the chat card");
assert.equal(byId("settingsCard").hidden, false, "the style tab shows the caption style card");
assert.equal(byId("dockTabStyle")["aria-selected"], "true");
assert.equal(byId("dockTabAsk")["aria-selected"], "false");
context.toggleAskAiPanel(false);
context.toggleAskAiPanel(true);
assert.equal(byId("assistantCard").hidden, false, "opening Ask AI always lands on the chat");
assert.equal(byId("settingsCard").hidden, true);
// Arrow keys move through all three tools with a roving tabindex.
focusLog.length = 0;
byId("dockTabStyle").focus = () => { focusLog.push("style-tab"); };
byId("dockTabAsk").dispatch("keydown", { key: "ArrowRight", preventDefault() {} });
assert.equal(byId("chaptersCard").hidden, false, "ArrowRight selects chapters");
assert.equal(byId("assistantCard").hidden, true);
assert.equal(byId("settingsCard").hidden, true);
byId("dockTabChapters").dispatch("keydown", { key: "ArrowRight", preventDefault() {} });
assert.equal(byId("settingsCard").hidden, false, "A second ArrowRight selects caption style");
assert.ok(focusLog.includes("style-tab"), "the selected tab takes the focus");
assert.equal(byId("dockTabStyle").tabIndex, 0);
assert.equal(byId("dockTabAsk").tabIndex, -1);
byId("dockTabStyle").dispatch("keydown", { key: "Home", preventDefault() {} });
assert.equal(byId("settingsCard").hidden, true, "Home selects the first tab, the chat");
byId("dockTabAsk").dispatch("keydown", { key: "End", preventDefault() {} });
assert.equal(byId("settingsCard").hidden, false, "End selects the last tab, the caption style");
context.toggleAskAiPanel(false);

// Chapter jobs refresh the same video without dismissing the tool being used.
context.toggleAskAiPanel(true, "chapters");
const chapterVideoId = evaluate<string>("state.video.id");
await context.openVideo(chapterVideoId);
assert.equal(byId("studyView").classList.contains("assistant-collapsed"), false);
assert.equal(byId("chaptersCard").hidden, false);
assert.equal(byId("chaptersButton")["aria-expanded"], "true");
const originalMatchMedia = windowStub.matchMedia;
windowStub.matchMedia = () => ({ matches: true });
const detachedChapterButton = makeElement("<button>");
for (const handler of listeners.get("click") || []) {
  handler({ target: detachedChapterButton, composedPath: () => [detachedChapterButton, byId("assistantPanel"), documentStub.body] });
}
assert.equal(byId("studyView").classList.contains("assistant-collapsed"), false,
  "a chapter rerender does not turn the original inside click into an outside dismissal");
for (const handler of listeners.get("click") || []) {
  handler({ target: documentStub.body, composedPath: () => [documentStub.body] });
}
assert.equal(byId("studyView").classList.contains("assistant-collapsed"), true,
  "an actual outside click still dismisses the floating dock");
windowStub.matchMedia = originalMatchMedia;
context.toggleAskAiPanel(false);

// Saved chapters populate the timeline even when the chapter dock stays closed.
const timelineFetch = sandbox.fetch;
const timelineRequests: HarnessTimelineRequestStub[] = [];
let timelineTitle = "不開啟面板也看得到的小節";
let timelineRevision = 1;
let timelineJob: HarnessJsonPayloadStub | null = null;
sandbox.fetch = async (url, options = {}) => {
  if (String(url).endsWith("/chat")) return fakeResponse({ messages: [] });
  if (String(url).endsWith("/job")) return fakeResponse({ job: timelineJob });
  if (String(url).endsWith("/chapters")) {
    timelineRequests.push({ url: String(url), method: options.method || "GET" });
    return fakeResponse({ video_id: chapterVideoId, revision: timelineRevision, chapters: [
      { id: "timeline-chapter", title: timelineTitle, start_ms: 0, end_ms: 120000, points: [] },
    ] });
  }
  return timelineFetch(url, options);
};
await context.openVideo(chapterVideoId);
await flush(20);
assert.equal(byId("studyView").classList.contains("assistant-collapsed"), true);
assert.equal(byId("playerWrap").querySelector(".player-current-chapter")!.textContent, "不開啟面板也看得到的小節");
assert.ok(timelineRequests.length > 0);
assert.ok(timelineRequests.every((item) => item.method === "GET"), "Loading timeline chapters never generates AI chapters");
const controlButton = byId("playerWrap").querySelector(".player-control-button")!;
const controlClosest = controlButton.closest;
controlButton.closest = () => byId("playerWrap").querySelector(".player-controls");
const beforeControlKey = byId("videoPlayer").playCount;
context.handleShortcuts({ key: " ", code: "Space", target: controlButton,
  preventDefault() { assert.fail("A focused custom button owns its native Space activation"); } });
assert.equal(byId("videoPlayer").playCount, beforeControlKey);
controlButton.closest = controlClosest;
for (const kind of ["pipeline", "transcribe"]) {
  const running = { id: `automatic-chapters-${kind}`, video_id: chapterVideoId, kind,
    status: "running", progress: 95, step: "分析字幕主題", attempt: 0 };
  evaluate(`state.currentJob = ${JSON.stringify(running)}`);
  timelineTitle = `${kind} 完成後自動產生的小節`;
  timelineRevision += 1;
  timelineJob = { ...running, status: "completed", progress: 100,
    checkpoint: { automatic_chapters: true, chapters_revision: timelineRevision } };
  await context.refreshProcessingStatus();
  await flush(20);
  assert.equal(byId("playerWrap").querySelector(".player-current-chapter")!.textContent, timelineTitle,
    `${kind} completion refreshes saved chapter markers without opening the dock`);
  assert.equal(byId("studyView").classList.contains("assistant-collapsed"), true);
  const fetched = timelineRequests.length;
  await context.refreshProcessingStatus();
  await flush(10);
  assert.equal(timelineRequests.length, fetched, "A completed job refreshes chapters only once");
}
const findChapterAction = (action: string) => byId("chaptersContent").querySelectorAll("button")
  .find((button: HarnessElement) => button.dataset.chapterAction === action)!;
findChapterAction("edit")!.dispatch("click");
const chapterDraftTitle = byId("chaptersContent").querySelector("input")!;
chapterDraftTitle.value = "尚未儲存的人工編修";
const draftJob = { id: "automatic-chapters-with-local-draft", video_id: chapterVideoId, kind: "transcribe",
  status: "running", progress: 95, step: "分析字幕主題", attempt: 0 };
evaluate(`state.currentJob = ${JSON.stringify(draftJob)}`);
timelineTitle = "背景完成後的遠端版本";
timelineRevision += 1;
timelineJob = { ...draftJob, status: "completed", progress: 100,
  checkpoint: { automatic_chapters: true, chapters_revision: timelineRevision } };
await context.refreshProcessingStatus();
await flush(20);
assert.equal(evaluate("chapterController.hasDraft()"), true, "Automatic completion preserves unsaved edits");
assert.equal(byId("chaptersContent").querySelector("input")!.value, "尚未儲存的人工編修");
assert.ok(timelineRequests.every((entry) => entry.method === "GET"),
  "Completion refresh only reads chapters; it never starts another AI generation");
const draftUploadFetch = sandbox.fetch;
const draftUploadVideo = video("33333333-3333-4333-8333-333333333333", "上傳影片");
let completedDraftUpload = false;
let uploadVisible = true;
sandbox.fetch = async (url, options = {}) => {
  const path = String(url).split("?")[0];
  const method = options.method || "GET";
  if (path === "/api/videos" && method === "GET") {
    const listed = uploadVisible ? [...VIDEOS, draftUploadVideo] : VIDEOS;
    return fakeResponse({ videos: listed, total: listed.length });
  }
  if (path === `/api/videos/${draftUploadVideo.id}` && method === "GET") {
    return fakeResponse({ video: draftUploadVideo });
  }
  if (path.includes("/uploads/") && path.endsWith("/complete")) completedDraftUpload = true;
  return draftUploadFetch(url, options);
};
evaluate("state.search = ''; state.tags = []; state.uploadTargetId = null; state.uploadSession = null");
for (const visible of [true, false]) {
  uploadVisible = visible;
  completedDraftUpload = false;
  const uploadingWithDraft = context.uploadVideo({
    name: "with-draft.mp4", size: 5, type: "video/mp4", lastModified: 1,
    slice(start: number, end: number) { return { size: end - start }; },
  });
  await flush(50);
  assert.equal(byId("workspaceConfirmDialog").open, false, "upload must not ask to discard a chapter draft");
  await uploadingWithDraft;
  assert.equal(completedDraftUpload, true);
  assert.equal(windowStub.location.hash, `#video=${chapterVideoId}`);
  assert.equal(byId("chaptersContent").querySelector("input")!.value, "尚未儲存的人工編修");
}
const leaveChapterDraft = context.openVideo(draftUploadVideo.id);
assert.equal(byId("workspaceConfirmDialog").open, true, "a deliberate video switch still protects the draft");
byId("workspaceConfirmCancel").dispatch("click");
await leaveChapterDraft;
assert.equal(windowStub.location.hash, `#video=${chapterVideoId}`);
assert.equal(byId("chaptersContent").querySelector("input")!.value, "尚未儲存的人工編修");
const changeChapterHash = (id: string) => {
  windowStub.location.hash = `#video=${id}`;
  for (const handler of listeners.get("window:hashchange") ?? []) handler({});
};
changeChapterHash(draftUploadVideo.id);
assert.equal(byId("workspaceConfirmDialog").open, true);
changeChapterHash(chapterVideoId);
await flush(10);
assert.equal(byId("workspaceConfirmDialog").open, false, "returning to the current video cancels the pending switch");
byId("workspaceConfirmProceed").dispatch("click");
assert.equal(evaluate("state.video.id"), chapterVideoId);
assert.equal(byId("chaptersContent").querySelector("input")!.value, "尚未儲存的人工編修");
findChapterAction("discard")!.dispatch("click");
sandbox.fetch = timelineFetch;

// --- the actions menu closes after a choice and on Escape, and the focus comes back to its button ---
const menu = byId("videoActionsMenu");
const menuButton = byId("moreActionsButton");
const openMenu = () => { menu.hidden = false; menuButton.setAttribute("aria-expanded", "true"); };
const clickOn = (item: HarnessOpenerStub) => menu.dispatch("click", { target: { closest: () => item } });
const entry = (id: string) => ({ id, disabled: false, closest: () => null });
openMenu();
clickOn(entry("renameVideoButton"));
assert.equal(menu.hidden, true, "choosing an action closes the menu");
assert.equal(menuButton["aria-expanded"], "false");
openMenu();
clickOn(entry("exportMenuButton"));
assert.equal(menu.hidden, false, "the export entry opens its formats inside the menu");
clickOn({ id: "addLanguageCandidateButton", disabled: false, closest: (selector: string) => selector === "#languageCandidateRow" ? {} : null });
assert.equal(menu.hidden, false, "language candidates are edited without closing the menu");
clickOn({ id: "refetchVideoButton", disabled: true, closest: () => null });
assert.equal(menu.hidden, false, "a disabled entry does nothing");
focusLog.length = 0;
menuButton.focus = () => { focusLog.push("more"); };
menu.dispatch("keydown", { key: "Escape", preventDefault() {} });
assert.equal(menu.hidden, true, "Escape closes the menu");
assert.ok(focusLog.includes("more"), "Escape returns the focus to the menu button");
// A dialog opened from a menu entry hands the focus back to the menu button, not to the hidden entry.
focusLog.length = 0;
const menuEntry = { closest: (selector: string) => selector === "#videoActionsMenu" ? {} : null, focus() { focusLog.push("entry"); } };
context.openDialog(byId("revisionDialog"), menuEntry);
context.closeDialog(byId("revisionDialog"));
assert.deepEqual(focusLog, ["more"], "focus lands on the menu button");

// --- a long conversation makes room for the answers -------------------------
const body = byId("chatMessages");
const hadExchange = body.querySelector(".chat-message");
assert.ok(!hadExchange, "the panel starts without an exchange");
context.addChatMessage("user", "第一個問題", {});
assert.ok(context.document.body.classList.contains("ask-ai-compact"),
           "the introduction steps aside once there is an exchange");
context.renderChatPlaceholder("", {});
assert.equal(body.children.length, 0, "an empty conversation needs no extra welcome message");
assert.ok(!context.document.body.classList.contains("ask-ai-compact"),
           "an empty conversation brings the introduction back");

// --- the separator says how far it may go -----------------------------------
const page = readFileSync(new URL("../../static/index.html", import.meta.url), "utf8");
const handleMarkup = page.match(/<[^>]*id="assistantResizeHandle"[^>]*>/);
assert.ok(handleMarkup, "the panel separator is in the page");
assert.match(handleMarkup[0], /aria-valuemin="\d+"/, "the separator has a lower limit");
assert.match(handleMarkup[0], /aria-valuemax="\d+"/, "the separator has an upper limit");
assert.match(handleMarkup[0], /aria-valuenow="\d+"/, "the separator names its current width");

assert.ok(!source.includes("innerHTML"), "transcript and model text must never become markup");

// --- the library list shows playback records and finished videos -----------
evaluate(`state.search = ""; state.tags = []; state.archived = false; state.currentFolderId = null;
  state.videos = [
    {id:"done",folder_id:"f1",title:"看完",filename:"d.mp4",media_size_bytes:1024,duration_ms:45000,favorite:0,last_played_ms:44500,tags:[],has_media:true},
    {id:"half",folder_id:"f1",title:"一半",filename:"h.mp4",media_size_bytes:1024,duration_ms:45000,favorite:0,last_played_ms:20000,tags:[],has_media:true},
    {id:"fresh",folder_id:"f1",title:"未看",filename:"f.mp4",media_size_bytes:1024,duration_ms:45000,favorite:0,last_played_ms:0,tags:[],has_media:true}];`);
context.renderVideoNav();
const playbackMarks = () => [...byId("videoList").children].map((row: HarnessElement) => row.children[1].children[2]);
assert.ok(playbackMarks()[0].textContent.includes("✓ 已看完"), "a finished video is marked in the list");
assert.ok(playbackMarks()[0].title.includes("已看完（上次播放"), "the finished mark keeps the saved record in its details");
assert.ok(playbackMarks()[1].textContent.includes("上次 00:00:20"), "a half-watched video keeps its resume record");
assert.ok(!playbackMarks()[1].title.includes("已看完"), "a half-watched video is not marked finished");
assert.ok(!playbackMarks()[2].textContent.includes("已看完") && !playbackMarks()[2].textContent.includes("上次"),
  "an unwatched video shows no playback record");

// --- owner folder order and batch moves use complete, explicit lists --------
const ownerCalls: HarnessOwnerCallStub[] = [];
const originalRequest = context.request;
const originalRefresh = context.refreshVideos;
context.refreshVideos = async () => {};
context.request = async (path: string, options: HarnessRequestOptionsStub = {}) => {
  ownerCalls.push({ path, method: options.method, payload: options.body ? JSON.parse(options.body) as HarnessJsonPayloadStub : null });
  return { videos: [] };
};
evaluate(`state.search = ""; state.tags = []; state.archived = false;
  state.currentFolderId = "f1"; state.folderOrder = ["c", "a", "b"];
  state.folderOrderFolderId = "f1"; state.folderOrderRevision = 7;
  state.videos = [{id:"a",folder_id:"f1",title:"A"},{id:"b",folder_id:"f1",title:"B"},{id:"c",folder_id:"f1",title:"C"}];
  state.activeFolders = [{id:"f1",name:"One"},{id:"f2",name:"Two"}];
  state.selectedVideoIds = new Set(); state.libraryMutating = false;`);
assert.equal(evaluate("visibleLibraryVideos().map(v => v.id).join(',')"), "c,a,b");
context.renderVideoNav();
let ownerRows = byId("videoList").children;
assert.equal(ownerRows.length, 3);
assert.equal(ownerRows[0].children[2].children[0].disabled, true, "first item cannot move up");
assert.equal(ownerRows[2].children[2].children[1].disabled, true, "last item cannot move down");
ownerRows[1].children[0].checked = true;
ownerRows[1].children[0].dispatch("change", {});
assert.equal(evaluate("state.selectedVideoIds.has('a')"), true);
assert.match(byId("librarySelectionCount").textContent, /1/);
assert.equal(byId("libraryBulkActions").dataset.count, "1", "the bulk bar tells the stylesheet how many videos are selected");
await context.reorderFolderVideo("b", "c");
assert.deepEqual(ownerCalls.at(-1), { path: "/api/folders/f1/order", method: "PUT", payload: { video_ids: ["b", "c", "a"], expected_revision: 7 } });
const beforeFilteredOrder = ownerCalls.length;
evaluate('state.search = "search"');
context.renderVideoNav();
assert.equal(byId("videoList").children[0].children.length, 2, "filtered library has selection but no reorder controls");
await context.reorderFolderVideo("b", "a");
assert.equal(ownerCalls.length, beforeFilteredOrder, "filters never submit a partial order");
evaluate('state.search = ""; state.currentFolderId = null');
assert.equal(evaluate("visibleLibraryVideos().map(v => v.id).join(',')"), "a,b,c", "all-library retains original server order");
evaluate('state.currentFolderId = "f1"');
context.renderVideoNav();
ownerRows = byId("videoList").children;
ownerRows[0].dispatch("dragstart", { dataTransfer: { setData() {} } });
ownerRows[2].dispatch("drop", { preventDefault() {} });
await flush();
assert.deepEqual(ownerCalls.at(-1)!.payload!.video_ids, ["a", "b", "c"], "drag drop persists full folder membership");
byId("bulkMoveFolderSelect").value = "f2";
await context.moveSelectedVideos();
assert.deepEqual(ownerCalls.at(-1), { path: "/api/videos/move", method: "POST", payload: { video_ids: ["a"], folder_id: "f2" } });
assert.equal(evaluate("state.selectedVideoIds.size"), 0);
context.request = async (path: string) => {
  const offset = Number(new URL(path, "https://test.local").searchParams.get("offset"));
  return { videos: [{ id: String(offset) }], total: 3 };
};
const paged = await context.fetchLibraryVideos(new URLSearchParams({ folder_id: "f1", q: "term", tags: "one" }));
assert.equal(paged.videos.map((v: HarnessVideoIdStub) => v.id).join(","), "0,1,2", "order and selection loaders follow pagination");
context.request = async () => { throw new Error("move failed"); };
evaluate('state.selectedVideoIds.add("b")');
byId("bulkMoveFolderSelect").value = "f2";
await context.moveSelectedVideos();
assert.equal(evaluate("state.selectedVideoIds.has('b')"), true, "failed move preserves selection");
assert.equal(evaluate("state.libraryMutating"), false);
context.refreshVideos = originalRefresh;
const originalOpenVideo = context.openVideo;
context.openVideo = async () => {};
context.request = async (path: string) => {
  if (path.endsWith("/order")) return { videos: [{ id: "a", folder_id: "f1" }], revision: 8 };
  if (path === "/api/videos/move-undos") return { undos: [{ id: "undo-1", video_count: 2, created_at: new Date().toISOString(), expires_at: new Date(Date.now() + 60000).toISOString() }] };
  if (path.startsWith("/api/folders")) return { folders: path.includes("archived=1") ? [] : [{ id: "f1", name: "One" }, { id: "f2", name: "Two" }] };
  const videos = [{ id: "a", title: "Visible", folder_id: "f1" }, { id: "hidden", title: "Other folder", folder_id: "f2" }];
  const scoped = new URL(path, "https://test.local").searchParams.has("folder_id");
  return { videos: scoped ? videos.slice(0, 1) : videos, total: scoped ? 1 : 2 };
};
evaluate('state.currentFolderId = "f1"; state.selectedVideoIds = new Set(["a", "hidden"]);');
await context.refreshVideos(null, { saveProgress: false });
assert.equal(evaluate("[...state.selectedVideoIds].join(',')"), "a", "refresh prunes selected videos hidden in other folders");
assert.equal(evaluate("state.videos.length"), 2, "pruning uses visible rows, not the full loaded library");
assert.equal(evaluate("state.folderOrderRevision"), 8, "refresh takes revision from the order snapshot");
assert.equal(evaluate("state.folderOrderFolderId"), "f1");
assert.equal(byId("moveUndoSection").hidden, false, "durable undo appears after a fresh library load");
assert.equal(byId("moveUndoList").children.length, 1);
assert.match(byId("moveUndoList").children[0].title, /不恢復分享授權/);
byId("bulkMoveFolderSelect").value = "f2";
const visibleMoves: HarnessJsonPayloadStub[] = [];
context.request = async (path: string, options: HarnessRequestOptionsStub = {}) => { if (options.method === "POST") visibleMoves.push(JSON.parse(options.body!) as HarnessJsonPayloadStub); return {}; };
context.refreshVideos = async () => {};
await context.moveSelectedVideos();
assert.deepEqual(visibleMoves, [{ video_ids: ["a"], folder_id: "f2" }], "invisible stale selections cannot be moved");
let conflictRefreshes = 0;
let conflictWrites = 0;
context.refreshVideos = async () => {
  conflictRefreshes += 1;
  evaluate('state.folderOrder = ["b", "a"]; state.folderOrderRevision = 10;');
};
context.request = async () => {
  conflictWrites += 1;
  const error = new Error("排序版本衝突") as HarnessStatusErrorStub; error.status = 409; throw error;
};
evaluate('state.currentFolderId = "f1"; state.folderOrderFolderId = "f1"; state.folderOrderRevision = 8; state.folderOrder = ["a", "b"];');
await context.reorderFolderVideo("a", "b");
assert.equal(conflictWrites, 1, "a stale order is never automatically retried");
assert.equal(conflictRefreshes, 1, "conflicts load the latest snapshot");
assert.equal(evaluate('state.folderOrder.join(",")'), "b,a");
assert.equal(evaluate("state.folderOrderRevision"), 10);
assert.equal(evaluate("state.libraryMutating"), false);
let undoPath = "";
context.request = async (path: string, options: HarnessRequestOptionsStub) => { undoPath = path; assert.equal(options.method, "POST"); return { restored: true }; };
await context.undoLibraryMove("undo-1");
assert.equal(undoPath, "/api/videos/move-undos/undo-1/undo");
assert.equal(conflictRefreshes, 2, "undo refreshes membership and order");
context.request = async () => { const error = new Error("無法復原：資料夾已變更") as HarnessStatusErrorStub; error.status = 409; throw error; };
await context.undoLibraryMove("undo-1");
assert.equal(conflictRefreshes, 3, "undo conflicts also load latest state");
assert.equal(evaluate("state.libraryMutating"), false);
evaluate('state.moveUndos = [{id:"expired", expires_at:"2000-01-01T00:00:00Z"}];');
context.renderMoveUndos();
assert.equal(byId("moveUndoSection").hidden, true, "expired records cannot be clicked");
evaluate('state.folderOrderFolderId = "another-folder";');
assert.equal(evaluate("canReorderLibrary()"), false, "navigation cannot reuse a different folder snapshot");
context.request = originalRequest;
context.refreshVideos = originalRefresh;
context.openVideo = originalOpenVideo;

// --- existing long cues are split automatically on first open (P4) --------
const autoSplitFetch = async (url: string, options: HarnessRequestOptionsStub = {}) => {
  requests.push(String(url));
  return fakeResponse(jsonPayloadFor(String(url), options.method || "GET", options.body || ""));
};
const previousAutoSplitFetch = sandbox.fetch;
sandbox.fetch = autoSplitFetch;
const autoSplitVideo = VIDEOS[0];
sandbox.localStorage.removeItem(`vidora:auto-split:${autoSplitVideo.id}`);
autoSplitVideo.current_subtitle_revision = 1;
autoSplitVideo.segments = [
  { id: 1, ordinal: 0, start_ms: 0, end_ms: 6000,
    source_text: "First sentence with enough words to exceed the visible width limit before the next cue begins.",
    translated_text: "第一句。第二句。" },
  { id: 2, ordinal: 1, start_ms: 9000, end_ms: 12000,
    source_text: "第三句。", translated_text: "Third." },
];
autoSplitVideo.segment_count = autoSplitVideo.segments.length;
Object.assign(autoSplitVideo, { caption_timeline: {
  repaired: false, segments: autoSplitVideo.segments, translation_cues: [],
} });
requests.length = 0;
await context.openVideo(autoSplitVideo.id);
await flush();
assert.ok(
  requests.some((url) => url.endsWith("/subtitles/preview")),
  "display pagination must not disable the split preview for other long cues",
);
Reflect.deleteProperty(autoSplitVideo, "caption_timeline");
assert.ok(
  requests.some((url) => url.endsWith("/subtitles")),
  `the automatic split must be persisted: ${JSON.stringify(requests)}`,
);
assert.equal(
  evaluate(`state.video.current_subtitle_revision`), 2,
  "the automatic split must adopt the new revision",
);
assert.equal(
  sandbox.localStorage.getItem(`vidora:auto-split:${autoSplitVideo.id}`), "1",
  "the automatic split must be remembered per video",
);
assert.equal(
  evaluate(`state.video.translation_cues?.[0]?.text`), "最新譯文",
  "the player must adopt the rebuilt translation cues without a reload",
);
requests.length = 0;
await context.openVideo(autoSplitVideo.id);
await flush();
assert.ok(
  !requests.some((url) => url.endsWith("/subtitles/preview")),
  "an already handled video must not be split again on every open",
);
// Two short sentences still need one cue each; width and duration alone miss them.
sandbox.localStorage.removeItem(`vidora:auto-split:${autoSplitVideo.id}`);
autoSplitVideo.current_subtitle_revision = 1;
autoSplitVideo.segments = [
  { id: 1, ordinal: 0, start_ms: 0, end_ms: 2000,
    source_text: "Short one. Short two.",
    translated_text: "短的。兩句。" },
];
autoSplitVideo.segment_count = 1;
requests.length = 0;
await context.openVideo(autoSplitVideo.id);
await flush();
assert.ok(
  requests.some((url) => url.endsWith("/subtitles/preview")),
  "a short cue with multiple sentences must still be auto-split",
);
assert.ok(
  requests.some((url) => url.endsWith("/subtitles")),
  "a multi-sentence cue must not be skipped just because it is short",
);
assert.equal(
  sandbox.localStorage.getItem(`vidora:auto-split:${autoSplitVideo.id}`), "1",
);
sandbox.fetch = previousAutoSplitFetch;

// --- chunked uploads keep each request small and resume by offset (G14) ----
const uploadedVideo = video("33333333-3333-4333-8333-333333333333", "上傳影片");
let releaseCompletion: () => void;
let completionWaiting = false;
sandbox.fetch = async (url, options = {}) => {
  const path = String(url).split("?")[0];
  const method = options.method || "GET";
  requests.push(String(url));
  if (path === "/api/videos" && method === "GET") {
    return fakeResponse({ videos: [...VIDEOS, uploadedVideo], total: VIDEOS.length + 1 });
  }
  if (path === `/api/videos/${uploadedVideo.id}`) return fakeResponse({ video: uploadedVideo });
  if (path.includes("/uploads/") && path.endsWith("/complete")) {
    await new Promise<void>((resolve) => {
      releaseCompletion = resolve;
      completionWaiting = true;
    });
  }
  return fakeResponse(jsonPayloadFor(String(url), method, options.body || ""));
};
await context.openVideo(VIDEOS[0].id);
evaluate("state.search = ''; state.tags = []; state.uploadTargetId = null; state.uploadSession = null");
chunkUploads.length = 0;
requests.length = 0;
const uploadFile = {
  name: "lecture.mp4", size: 5, type: "video/mp4", lastModified: 1234,
  slice(start: number, end: number) { return { size: end - start }; },
};
const newUpload = context.uploadVideo(uploadFile);
await flush(40);
assert.equal(completionWaiting, true);
assert.equal(windowStub.location.hash, `#video=${VIDEOS[0].id}`, "preparation only reloads the library list");
releaseCompletion!();
await newUpload;
assert.equal(windowStub.location.hash, `#video=${uploadedVideo.id}`, "visible upload opens after completion");
assert.deepEqual(
  chunkUploads.map((item) => [item.start, item.size]), [[0, 2], [2, 2], [4, 1]],
  `the browser must send sequential chunks: ${JSON.stringify(chunkUploads)}`,
);
const completeRequest = requests.find((url) => url.includes("/uploads/") && url.includes("/complete"));
assert.ok(completeRequest, `the upload must be completed through the API: ${JSON.stringify(requests)}`);
assert.ok(completeRequest.includes("auto_process=1"), "the completion must carry the processing choice");
assert.equal(evaluate("state.uploadTargetId"), null, "a finished upload must release its target video");
assert.equal(evaluate("state.uploadSession"), null, "a finished upload must release its session");

chunkUploads.length = 0;
requests.length = 0;
chunkConflicts = [2];
completionWaiting = false;
const resumedUpload = context.uploadVideo({
  ...uploadFile, name: "resume.mp4",
  slice(start: number, end: number) { return { size: end - start }; },
});
await flush(40);
assert.equal(completionWaiting, true);
await context.openVideo(VIDEOS[1].id);
releaseCompletion!();
await resumedUpload;
assert.equal(windowStub.location.hash, `#video=${VIDEOS[1].id}`, "upload completion respects a newer video choice");
assert.deepEqual(
  chunkUploads.map((item) => item.start), [0, 2, 4],
  `a 409 offset must resume from the server position: ${JSON.stringify(chunkUploads)}`,
);
assert.equal(evaluate("state.uploadSession"), null, "a resumed upload must also release its session");

for (const applied of [false, true]) {
  const target = VIDEOS[0];
  let mediaKey = target.media_key;
  evaluate(`state.uploadTargetId = ${JSON.stringify(target.id)}`);
  sandbox.fetch = async (url, options = {}) => {
    const path = String(url).split("?")[0];
    const method = options.method || "GET";
    if (path === "/api/videos" && method === "GET") return fakeResponse({ videos: [VIDEOS[1]], total: 1 });
    if (path.includes("/uploads/")) {
      if (path.endsWith("/complete") && applied) mediaKey = "replacement.mp4";
      return { ...fakeResponse({ error: "工作階段已不存在" }), ok: false, status: 404 };
    }
    if (path === `/api/videos/${target.id}`) return fakeResponse({ video: { ...target, media_key: mediaKey } });
    return fakeResponse(jsonPayloadFor(String(url), method, options.body || ""));
  };
  await context.uploadVideo(uploadFile);
  assert.equal(evaluate("state.uploadTargetId"), applied ? null : target.id,
    "a missing upload session only means success when the target media changed");
  assert.equal(windowStub.location.hash, `#video=${VIDEOS[1].id}`);
}

// Workspace confirmations gate the request and keep the native unload guard
// available for closing the tab. An accepted logout consumes it once.
await context.openVideo(VIDEOS[0].id);
await flush();
const dialogWrites: { method: string; path: string }[] = [];
let rejectFolderName = true;
let reloads = 0;
const unloadPrevented = () => {
  let prevented = false;
  for (const handler of listeners.get("window:beforeunload") ?? []) {
    handler({ preventDefault() { prevented = true; } });
  }
  return prevented;
};
windowStub.location.reload = () => {
  reloads += 1;
  assert.equal(unloadPrevented(), false, "logout must not ask a second question during reload");
};
sandbox.fetch = async (url, options = {}) => {
  const path = String(url);
  const method = options.method || "GET";
  if (method !== "GET") dialogWrites.push({ method, path });
  if (path === "/api/folders" && method === "POST") {
    return rejectFolderName
      ? { ...fakeResponse({ error: "名稱重複" }), ok: false, status: 409 }
      : fakeResponse({ folder: FOLDER });
  }
  if (path === `/api/videos/${VIDEOS[0].id}` && method === "PUT") {
    return fakeResponse({ video: { ...VIDEOS[0], title: "更新名稱" } });
  }
  return fakeResponse(jsonPayloadFor(path, method, options.body || ""));
};

byId("newFolderButton").dispatch("click");
assert.equal(byId("workspaceNameDialog").open, true);
byId("workspaceNameInput").value = "驗收資料夾";
assert.equal(unloadPrevented(), true, "an unfinished folder name protects an actual page exit");
byId("workspaceNameForm").dispatch("submit", { preventDefault() {} });
await flush(20);
assert.equal(byId("workspaceNameDialog").open, true);
assert.equal(byId("workspaceNameError").hidden, false);
assert.equal(byId("workspaceNameInput").value, "驗收資料夾");
rejectFolderName = false;
byId("workspaceNameForm").dispatch("submit", { preventDefault() {} });
byId("workspaceNameForm").dispatch("submit", { preventDefault() {} });
await flush(30);
assert.equal(dialogWrites.filter(({ path }) => path === "/api/folders").length, 2);
assert.equal(byId("workspaceNameDialog").open, false);
assert.equal(unloadPrevented(), false, "a saved folder name no longer protects an exit");

await context.openVideo(VIDEOS[0].id);
byId("renameVideoButton").dispatch("click");
assert.equal(byId("workspaceNameInput").value, VIDEOS[0].title);
byId("workspaceNameInput").value = "更新名稱";
byId("workspaceNameForm").dispatch("submit", { preventDefault() {} });
await flush(20);
assert.equal(evaluate("state.video.title"), "更新名稱");
byId("deleteVideoButton").dispatch("click");
assert.equal(byId("workspaceConfirmDialog").open, true);
byId("workspaceConfirmDialog").dispatch("cancel", { preventDefault() {} });
await flush();
assert.equal(dialogWrites.some(({ method }) => method === "DELETE"), false);
assert.equal(evaluate("state.video.title"), "更新名稱");

const deletingId = VIDEOS[0].id;
let deleted = false;
let finishDelete: () => void;
const beforeDeleteFetch = sandbox.fetch;
sandbox.fetch = async (url, options = {}) => {
  const path = String(url).split("?")[0];
  if (path === `/api/videos/${deletingId}` && options.method === "DELETE") {
    await new Promise<void>((resolve) => { finishDelete = resolve; });
    deleted = true;
    return fakeResponse({ deleted: true });
  }
  if (path === "/api/videos" && deleted) return fakeResponse({ videos: [VIDEOS[1]], total: 1 });
  return beforeDeleteFetch(url, options);
};
byId("deleteVideoButton").dispatch("click");
byId("workspaceConfirmProceed").dispatch("click");
await flush(10);
assert.ok(finishDelete!);
await context.openVideo(VIDEOS[1].id);
finishDelete!();
await flush(20);
assert.equal(windowStub.location.hash, `#video=${VIDEOS[1].id}`);
assert.equal(evaluate(`state.videos.some(video => video.id === ${JSON.stringify(deletingId)})`), false,
  "a successful deletion removes the row even after navigating to another video");

evaluate("chapterController.hasDraft = () => true");
assert.equal(unloadPrevented(), true, "manually leaving a dirty tab keeps its protection");
byId("logoutEverywhereButton").dispatch("click");
byId("workspaceConfirmCancel").dispatch("click");
await flush();
assert.equal(dialogWrites.some(({ path }) => path.startsWith("/auth/logout")), false);
byId("logoutEverywhereButton").dispatch("click");
byId("workspaceConfirmProceed").dispatch("click");
byId("workspaceConfirmProceed").dispatch("click");
await flush(20);
assert.deepEqual(dialogWrites.filter(({ path }) => path.startsWith("/auth/logout")),
  [{ path: "/auth/logout?all=1", method: "POST" }]);
assert.equal(reloads, 1);
assert.equal(unloadPrevented(), true, "only the accepted logout reload gets the one-shot exception");

process.stdout.write("FRONTEND_HARNESS_OK\n");
