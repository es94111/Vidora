import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";

type ChaptersHarnessCallback = () => void;
interface ChaptersHarnessStyle {
  cssText: string;
  left: string;
  width: string;
  [key: string]: string;
}
interface ChaptersHarnessClassList {
  contains(name: string): boolean;
  toggle(name: string, enabled?: boolean): void;
  remove(...names: string[]): void;
}
interface ChaptersHarnessEventProperties {
  clientX?: number;
  pointerType?: string;
}
interface ChaptersHarnessEvent extends ChaptersHarnessEventProperties {
  preventDefault(): void;
}
type ChaptersHarnessHandler = (event: ChaptersHarnessEvent) => unknown;
type ChaptersHarnessElement = Element;
interface ChaptersHarnessVideoPlayer extends ChaptersHarnessElement {
  currentTime: number;
  duration: number;
  readyState: number;
  src: string;
  controls: boolean;
  volume: number;
  playbackRate: number;
  muted: boolean;
  paused: boolean;
  playCount: number;
  play(): Promise<void>;
  pause(): void;
}
interface ChaptersHarnessDocumentStub {
  createElement(tag: string): ChaptersHarnessElement;
  createElementNS(namespace: string, tag: string): ChaptersHarnessElement;
  addEventListener(type: string, callback: ChaptersHarnessHandler): void;
  fullscreenElement: ChaptersHarnessElement | null;
  exitFullscreen(): Promise<void>;
}
interface ChaptersHarnessChapter {
  id: string;
  title: string;
  points: string[];
  start_ms: number;
  end_ms: number;
}
interface ChaptersHarnessSaved {
  video_id: string;
  revision: number;
  source_revision: number;
  source_version: string;
  needs_update: boolean;
  manually_edited: boolean;
  model: string;
  updated_at: string;
  chapters: ChaptersHarnessChapter[];
}
interface ChaptersHarnessJob {
  id: string;
  kind: string;
  video_id: string;
  status: string;
}
interface ChaptersHarnessJobsPayload {
  jobs: ChaptersHarnessJob[];
}
interface ChaptersHarnessJobPayload {
  job: ChaptersHarnessJob;
}
type ChaptersHarnessResponse = ChaptersHarnessSaved | ChaptersHarnessJobsPayload | ChaptersHarnessJobPayload;
type ChaptersHarnessHookResult = ChaptersHarnessResponse | undefined;
interface ChaptersHarnessRequestBody {
  expected_revision?: number;
  chapters?: ChaptersHarnessChapter[];
  overwrite_confirmed?: boolean;
}
interface ChaptersHarnessRequestOptions {
  method?: string;
  body?: string;
}
interface ChaptersHarnessCall {
  path: string;
  method: string;
  body: ChaptersHarnessRequestBody;
}
interface ChaptersHarnessState {
  saved: ChaptersHarnessSaved;
  jobs: ChaptersHarnessJob[];
  failSave: boolean;
  enabled: boolean;
  allowed: boolean;
  errors: Error[];
}
interface ChaptersHarnessHookInput {
  path: string;
  method: string;
  body: ChaptersHarnessRequestBody;
  state: ChaptersHarnessState;
}
interface ChaptersHarnessRuntimeOptions {
  saved?: ChaptersHarnessSaved;
  readOnly?: boolean;
  available?: boolean;
  hook?: (input: ChaptersHarnessHookInput) => ChaptersHarnessHookResult | Promise<ChaptersHarnessHookResult>;
}
interface ChaptersHarnessTimelineChapter {
  title?: string;
  start_ms: number;
  end_ms: number;
}
interface ChaptersHarnessPlayerControls {
  setChapters(chapters: (ChaptersHarnessTimelineChapter | null | undefined)[]): void;
  sync(): void;
}
interface ChaptersHarnessPlayerControlsOptions {
  player: ChaptersHarnessVideoPlayer;
  container: ChaptersHarnessElement;
  enabled: () => boolean;
  canInteract: () => boolean;
  onError: (error: Error) => void;
}
interface ChaptersHarnessPlayerControlsApi {
  create(options: ChaptersHarnessPlayerControlsOptions): ChaptersHarnessPlayerControls;
}
interface ChaptersHarnessShowOptions extends Partial<ChaptersHarnessSaved> {
  enabled: boolean;
}
interface ChaptersHarnessController {
  setVideo(video: { id: string; duration_ms?: number }): void;
  load(): Promise<void>;
  hasDraft(): boolean;
  show(data: ChaptersHarnessShowOptions): void;
  clear(): void;
}
interface ChaptersHarnessCreateOptions {
  root: ChaptersHarnessElement;
  player: ChaptersHarnessVideoPlayer;
  request(path: string, options?: ChaptersHarnessRequestOptions): Promise<ChaptersHarnessResponse>;
  readOnly: boolean;
  canGenerate: () => boolean;
  onChange: (chapters: ChaptersHarnessTimelineChapter[]) => void;
}
interface ChaptersHarnessApi {
  time(ms: number, withMilliseconds?: boolean): string;
  parseTime(text: string): number;
  create(options: ChaptersHarnessCreateOptions): ChaptersHarnessController;
}
interface ChaptersHarnessVmContext {
  VidoraChapters: ChaptersHarnessApi;
  VidoraPlayerControls: ChaptersHarnessPlayerControlsApi;
  document: ChaptersHarnessDocumentStub;
}

const source = readFileSync(new URL("../../static/chapters.js", import.meta.url), "utf8");
const clone = <T>(value: T): T => JSON.parse(JSON.stringify(value));
const flush = async () => { for (let index = 0; index < 20; index += 1) await Promise.resolve(); };
class Element {
  declare tagName: string;
  declare children: ChaptersHarnessElement[];
  declare dataset: Record<string, string>;
  declare attributes: Record<string, string>;
  declare listeners: Record<string, ChaptersHarnessHandler[]>;
  declare value: string;
  declare disabled: boolean;
  declare hidden: boolean;
  declare className: string;
  declare style: ChaptersHarnessStyle;
  declare classList: ChaptersHarnessClassList;
  declare ownText?: string;
  declare max: string;
  declare requestFullscreen?: () => Promise<void>;
  constructor(tag: string) {
    this.tagName = tag.toUpperCase(); this.children = []; this.dataset = {}; this.attributes = {};
    this.listeners = {}; this.value = ""; this.disabled = false; this.hidden = false; this.className = "";
    this.style = Object.defineProperty({}, "cssText", { set() { assert.fail("No interpolated CSS text"); } }) as ChaptersHarnessStyle;
    this.classList = {
      contains: (name: string) => this.className.split(/\s+/).includes(name),
      toggle: (name: string, enabled?: boolean) => {
        const names = new Set(this.className.split(/\s+/).filter(Boolean));
        if (enabled ?? !names.has(name)) names.add(name); else names.delete(name);
        this.className = [...names].join(" ");
      },
      remove: (...names: string[]) => {
        this.className = this.className.split(/\s+/).filter((name) => name && !names.includes(name)).join(" ");
      },
    };
  }
  set textContent(value: string) { this.ownText = String(value); this.children = []; }
  get textContent() { return (this.ownText || "") + this.children.map((child) => child.textContent).join(""); }
  append(...children: ChaptersHarnessElement[]) { this.children.push(...children); }
  replaceChildren(...children: ChaptersHarnessElement[]) { this.children = []; this.ownText = ""; this.append(...children); }
  setAttribute(key: string, value: string | number) { assert.notEqual(key, "style"); this.attributes[key] = String(value); }
  getAttribute(key: string) { return this.attributes[key] ?? null; }
  removeAttribute(key: string) { delete this.attributes[key]; }
  addEventListener(name: string, callback: ChaptersHarnessHandler) { (this.listeners[name] ||= []).push(callback); }
  querySelectorAll(selector: string) {
    const result: ChaptersHarnessElement[] = [];
    const walk = (root: ChaptersHarnessElement) => root.children.forEach((child) => {
      if (selector.startsWith(".") ? child.classList.contains(selector.slice(1)) : child.tagName === selector.toUpperCase()) result.push(child);
      walk(child);
    });
    walk(this); return result;
  }
  querySelector(selector: string) { return this.querySelectorAll(selector)[0] || null; }
  getBoundingClientRect() { return { width: 600, height: 30, left: 100, top: 0 }; }
  async dispatch(name: string, properties: ChaptersHarnessEventProperties = {}) {
    if (this.disabled) return;
    for (const handler of this.listeners[name] || []) await handler({ preventDefault() {}, ...properties });
    await flush();
  }
}
const sample = (): ChaptersHarnessSaved => ({ video_id: "A", revision: 1, source_revision: 2, source_version: "source-1",
  needs_update: false, manually_edited: false, model: "test-model", updated_at: "2026-01-01",
  chapters: [
    { id: "one", title: "<img src=x onerror=alert(1)>", points: ["第一點", "第二點", "第三點"], start_ms: 0, end_ms: 30000 },
    { id: "two", title: "實作", points: ["第四點", "第五點", "第六點"], start_ms: 30000, end_ms: 60000 },
    { id: "three", title: "總結", points: [], start_ms: 60000, end_ms: 90000 },
  ],
});
function runtime({ saved = sample(), readOnly = false, available = true, hook }: ChaptersHarnessRuntimeOptions = {}) {
  const root = new Element("section"); const player = new Element("video") as ChaptersHarnessVideoPlayer;
  Object.assign(player, { currentTime: 0, duration: 90, readyState: 4, src: "/media/A", controls: true,
    volume: 1, playbackRate: 1, muted: false, paused: true, playCount: 0,
    async play(this: ChaptersHarnessVideoPlayer) { this.playCount += 1; this.paused = false; await this.dispatch("play"); },
    pause() { this.paused = true; } });
  const stage = new Element("div"); stage.append(player);
  const events = new Element("document");
  const document: ChaptersHarnessDocumentStub = { createElement: (tag: string) => new Element(tag), createElementNS: (_ns: string, tag: string) => new Element(tag),
    addEventListener: (type: string, callback: ChaptersHarnessHandler) => events.addEventListener(type, callback), fullscreenElement: null,
    async exitFullscreen() { this.fullscreenElement = null; await events.dispatch("fullscreenchange"); } };
  stage.requestFullscreen = async () => { document.fullscreenElement = stage; await events.dispatch("fullscreenchange"); };
  const calls: ChaptersHarnessCall[] = []; const timers = new Map<number, ChaptersHarnessCallback>(); let timerId = 0;
  const context = createContext({ document, console,
    setTimeout: (callback: ChaptersHarnessCallback) => { timers.set(++timerId, callback); return timerId; }, clearTimeout: (id: number) => timers.delete(id) });
  context.window = context;
  runInContext(source, context);
  runInContext(readFileSync(new URL("../../static/player-controls.js", import.meta.url), "utf8"), context);
  const state: ChaptersHarnessState = { saved: clone(saved), jobs: [], failSave: false, enabled: true, allowed: true, errors: [] };
  const playerControls = (context.VidoraPlayerControls as ChaptersHarnessPlayerControlsApi).create({ player, container: stage,
    enabled: () => state.enabled, canInteract: () => state.allowed, onError: (error: Error) => state.errors.push(error) });
  async function request(path: string, options: ChaptersHarnessRequestOptions = {}): Promise<ChaptersHarnessResponse> {
    const method = options.method || "GET";
    const body: ChaptersHarnessRequestBody = options.body ? JSON.parse(options.body) : null;
    calls.push({ path, method, body });
    if (hook) { const value = await hook({ path, method, body, state }); if (value !== undefined) return value; }
    if (path === "/api/jobs") return { jobs: clone(state.jobs) };
    if (path.endsWith("/cancel")) { state.jobs[0].status = "cancelled"; return { job: clone(state.jobs[0]) }; }
    if (path.endsWith("/generate")) {
      state.jobs = [{ id: "job-1", kind: "chapters", video_id: "A", status: "running" }];
      return { job: clone(state.jobs[0]) };
    }
    if (method === "PUT") {
      if (state.failSave) throw Object.assign(new Error("revision conflict"), { status: 409 });
      assert.equal(body.expected_revision, state.saved.revision);
      state.saved = { ...state.saved, chapters: clone(body.chapters!), revision: state.saved.revision + 1, manually_edited: true };
    }
    return clone(state.saved);
  }
  const controller = (context.VidoraChapters as ChaptersHarnessApi).create({ root, player, request, readOnly, canGenerate: () => available,
    onChange: (chapters: ChaptersHarnessTimelineChapter[]) => playerControls.setChapters(chapters) });
  const action = (name: string) => root.querySelectorAll("button").find((button) => button.dataset.chapterAction === name)!;
  const click = async (name: string) => { assert.ok(action(name), `Missing action ${name}`); await action(name).dispatch("click"); };
  const editor = (index: number) => root.querySelectorAll("fieldset")[index];
  return { root, player, controller, calls, timers, state, context: context as ChaptersHarnessVmContext, action, click, editor, stage, playerControls,
    control: (selector: string) => stage.querySelector(selector)!,
    async tick() { const [id, callback] = [...timers][0] || []; assert.ok(callback, "Expected polling timer"); timers.delete(id); await callback(); await flush(); } };
}

{
  const page = runtime();
  assert.equal(page.context.VidoraChapters.time(3723456, true), "01:02:03.456");
  assert.equal(page.context.VidoraChapters.parseTime("01:02:03.4"), 3723400);
  for (const invalid of ["01:60:00", "00:00:60", "0", "-1:00:00", "00:00:01.1234"]) assert.ok(Number.isNaN(page.context.VidoraChapters.parseTime(invalid)));
  page.controller.setVideo({ id: "A", duration_ms: 90000 });
  assert.equal(page.calls.length, 0, "Selecting a video must not call AI or fetch chapters until opened");
  await page.controller.load();
  assert.equal(page.calls.filter((call) => call.method === "POST").length, 0);
  assert.equal(page.root.querySelectorAll(".chapter-item").length, 3);
  assert.ok(page.root.textContent.includes("<img src=x"));
  assert.equal(page.root.querySelectorAll("img").length, 0, "Model output is text, never markup");
  assert.equal(page.action("seek-0").getAttribute("aria-current"), "true");
  await page.click("next"); assert.equal(page.player.currentTime, 30);
  assert.equal(page.action("seek-1").getAttribute("aria-current"), "true");
  await page.click("previous"); assert.equal(page.player.currentTime, 0);
  await page.click("seek-2"); assert.equal(page.player.currentTime, 60);
  assert.equal(page.action("next").disabled, true);
  page.player.currentTime = 29.999; await page.player.dispatch("timeupdate");
  assert.equal(page.action("seek-0").getAttribute("aria-current"), "true");
  page.player.currentTime = 30; await page.player.dispatch("timeupdate");
  assert.equal(page.action("seek-0").getAttribute("aria-current"), null);
  assert.equal(page.action("seek-1").getAttribute("aria-current"), "true");
  await page.click("edit");
  assert.ok(page.controller.hasDraft());
  const end = page.editor(0).querySelectorAll("input")[2]; end.value = "00:00:35.250"; await end.dispatch("change");
  assert.equal(page.editor(1).querySelectorAll("input")[1].value, "00:00:35.250");
  page.editor(0).querySelectorAll("input")[0].value = "已修改的名稱";
  await page.root.querySelector("form")!.dispatch("submit");
  assert.equal(page.controller.hasDraft(), false);
  assert.equal(page.state.saved.chapters[0].end_ms, 35250);
  assert.equal(page.state.saved.chapters[1].start_ms, 35250);
  assert.equal(page.state.saved.chapters[0].id, "one");
  assert.equal(page.calls.filter((call) => call.method === "PUT").length, 1);
  await page.click("generate");
  assert.equal(page.calls.filter((call) => call.method === "POST").length, 0, "Regeneration requires explicit confirmation");
  await page.click("keep"); assert.equal(page.action("confirm-generate"), undefined);
}
{
  const page = runtime(); page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  await page.click("edit"); await page.click("merge-0");
  assert.equal(page.root.querySelectorAll("fieldset").length, 2);
  assert.equal(page.editor(0).querySelector("textarea")!.value.split("\n").length, 6, "Merging must not silently truncate points");
  await page.root.querySelector("form")!.dispatch("submit");
  assert.equal(page.calls.filter((call) => call.method === "PUT").length, 0);
  assert.match(page.root.textContent, /最多 5 個重點/);
  page.editor(0).querySelector("textarea")!.value = "合併重點一\n合併重點二";
  await page.root.querySelector("form")!.dispatch("submit");
  assert.equal(page.state.saved.chapters.length, 2); assert.equal(page.state.saved.chapters[0].end_ms, 60000);
  await page.click("edit"); page.player.currentTime = 25.125; await page.click("split-0");
  assert.equal(page.root.querySelectorAll("fieldset").length, 3);
  await page.root.querySelector("form")!.dispatch("submit");
  assert.equal(page.state.saved.chapters[0].end_ms, 25125);
  assert.equal(page.state.saved.chapters[1].start_ms, 25125);
  assert.notEqual(page.state.saved.chapters[0].id, page.state.saved.chapters[1].id);
  assert.equal(page.state.saved.chapters[0].id, "one");
}
{
  const page = runtime({ saved: { ...sample(), needs_update: true } });
  page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  assert.match(page.root.textContent, /需重新生成/);
  await page.click("edit"); page.editor(0).querySelectorAll("input")[0].value = "保留草稿";
  page.controller.setVideo({ id: "A", duration_ms: 90000 });
  assert.equal(page.editor(0).querySelectorAll("input")[0].value, "保留草稿", "Same-video refresh retains unsaved fields");
  page.state.failSave = true;
  await page.root.querySelector("form")!.dispatch("submit");
  assert.equal(page.editor(0).querySelectorAll("input")[0].value, "保留草稿");
  assert.match(page.root.textContent, /你的編修仍保留/);
  page.state.failSave = false; await page.root.querySelector("form")!.dispatch("submit");
  assert.equal(page.state.saved.needs_update, true, "Editing must not remove stale provenance");
  assert.match(page.root.textContent, /需重新生成/);
}
{
  const page = runtime({ available: false }); page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  assert.equal(page.action("generate").disabled, true); await page.click("generate");
  assert.equal(page.calls.filter((call) => call.method === "POST").length, 0);
  await page.click("edit");
  page.editor(0).querySelectorAll("input")[2].value = "00:00:00.000";
  await page.root.querySelector("form")!.dispatch("submit");
  assert.equal(page.calls.filter((call) => call.method === "PUT").length, 0);
  assert.match(page.root.textContent, /時間必須連續/);
}
for (const action of ["save", "split-0", "merge-0"]) {
  const page = runtime(); page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  await page.click("edit");
  page.editor(0).querySelectorAll("input")[2].value = "bad-time";
  if (action === "save") await page.root.querySelector("form")!.dispatch("submit");
  else await page.click(action);
  assert.equal(page.editor(0).querySelectorAll("input")[2].value, "bad-time", "Invalid time input remains available to correct");
  assert.equal(page.calls.filter((call) => call.method === "PUT").length, 0);
  assert.equal(page.root.querySelectorAll("fieldset").length, 3);
}
for (const outcome of ["completed", "failed", "cancelled"]) {
  const page = runtime(); page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  await page.click("generate"); await page.click("confirm-generate");
  await page.click("generate");
  assert.equal(page.calls.filter((call) => call.path.endsWith("/generate")).length, 1, "Busy generation cannot be enqueued twice");
  assert.equal(page.calls.find((call) => call.path.endsWith("/generate"))!.body.overwrite_confirmed, true);
  assert.equal(page.root.querySelectorAll(".chapter-item").length, 3, "Old chapters stay visible while generating");
  if (outcome === "cancelled") {
    await page.click("cancel-job");
    assert.equal(page.calls.filter((call) => call.path.endsWith("/cancel")).length, 1);
  } else {
    page.state.jobs[0].status = outcome;
    if (outcome === "completed") page.state.saved = { ...sample(), revision: 2, chapters: [{ id: "new", title: "新的結果", points: [], start_ms: 0, end_ms: 90000 }] };
    await page.tick();
  }
  assert.equal(page.timers.size, 0, "Terminal jobs stop polling");
  assert.equal(page.root.querySelectorAll(".chapter-item").length, outcome === "completed" ? 1 : 3);
  assert.equal(page.action("generate").disabled, false, "Failure and cancellation allow retry");
  page.controller.clear(); assert.equal(page.timers.size, 0);
}
{
  const page = runtime(); page.state.jobs = [{ id: "already-running", kind: "chapters", video_id: "A", status: "running" }];
  page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load(); await flush();
  assert.ok(page.action("cancel-job"), "Reopening restores the background job");
  assert.equal(page.calls.filter((call) => call.method === "POST").length, 0);
  page.controller.clear(); assert.equal(page.timers.size, 0);
}
{
  let finishPoll!: (jobs: ChaptersHarnessJobsPayload) => void; let finishCancel!: () => void; let holdPoll = false; let holdCancel = false;
  const page = runtime({ hook: async ({ path }: ChaptersHarnessHookInput) => {
    if (path === "/api/jobs" && holdPoll) {
      holdPoll = false; return await new Promise<ChaptersHarnessJobsPayload>((resolve) => { finishPoll = resolve; });
    }
    if (path.endsWith("/cancel") && holdCancel) {
      holdCancel = false; await new Promise<void>((resolve) => { finishCancel = resolve; });
    }
  } });
  page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  await page.click("generate"); await page.click("confirm-generate");
  holdPoll = true; const polling = page.tick(); await flush();
  holdCancel = true; const cancelling = page.click("cancel-job"); await flush();
  finishPoll({ jobs: [{ ...page.state.jobs[0], status: "completed" }] }); await polling;
  assert.ok(page.action("cancel-job"), "An older poll cannot clear a job while cancel is in flight");
  finishCancel(); await cancelling;
  assert.match(page.root.textContent, /已停止生成/);
  assert.equal(page.calls.filter((call) => call.path === "/api/videos/A/chapters").length, 2, "Cancellation still reloads the retained result");
  assert.equal(page.timers.size, 0);
}
{
  const page = runtime(); page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  await page.click("generate"); await page.click("confirm-generate");
  page.state.jobs = []; await page.tick();
  assert.equal(page.timers.size, 0, "A missing job must not poll forever");
  assert.equal(page.action("generate").disabled, false);
  assert.equal(page.root.querySelectorAll(".chapter-item").length, 3);
}
{
  const page = runtime({ hook: async ({ path }: ChaptersHarnessHookInput): Promise<undefined> => {
    if (path.endsWith("/generate")) throw new Error("provider unavailable");
  } });
  page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  await page.click("generate"); await page.click("confirm-generate");
  assert.equal(page.root.querySelectorAll(".chapter-item").length, 3);
  assert.equal(page.action("generate").disabled, false);
  assert.match(page.root.textContent, /provider unavailable/);
}
{
  let finish!: (value: ChaptersHarnessSaved) => void;
  const page = runtime({ hook: async ({ path }: ChaptersHarnessHookInput) => path.includes("/videos/A/") ? await new Promise<ChaptersHarnessSaved>((resolve) => { finish = resolve; }) : undefined });
  page.controller.setVideo({ id: "A", duration_ms: 90000 }); const pending = page.controller.load(); await flush();
  page.controller.setVideo({ id: "B", duration_ms: 90000 });
  finish(sample()); await pending;
  assert.equal(page.root.querySelectorAll(".chapter-item").length, 0, "A late response cannot appear in another video");
  assert.equal(page.control(".player-current-chapter").textContent, "", "A late response cannot repopulate another video's timeline");
  assert.equal(page.action("generate").disabled, true, "New video must load its own revision first");
}
{
  const page = runtime({ readOnly: true });
  page.controller.show({ enabled: true, ...sample() });
  assert.equal(page.root.querySelectorAll(".chapter-item").length, 3);
  for (const action of ["generate", "edit", "reload", "cancel-job"]) assert.equal(page.action(action), undefined);
  await page.click("seek-1"); assert.equal(page.player.currentTime, 30);
  assert.equal(page.calls.length, 0, "Public chapters do not use private APIs");
  page.controller.show({ enabled: false }); assert.equal(page.root.querySelectorAll(".chapter-item").length, 0);
}
{
  let finishJobs!: (value: ChaptersHarnessJobsPayload) => void;
  const page = runtime({ hook: ({ path }: ChaptersHarnessHookInput) => path === "/api/jobs"
    ? new Promise<ChaptersHarnessJobsPayload>((resolve) => { finishJobs = resolve; }) : undefined });
  page.controller.setVideo({ id: "A" });
  const loading = page.controller.load();
  await flush();
  assert.equal(page.stage.querySelectorAll(".player-chapter-segment").length, 3, "Slow job recovery cannot delay saved chapter markers");
  finishJobs({ jobs: [] }); await loading;
}
{
  const page = runtime(); page.controller.setVideo({ id: "A" }); await page.controller.load();
  const seek = page.control(".player-seek");
  assert.equal(page.player.controls, false, "Custom controls replace native controls only after setup");
  assert.equal(page.control(".player-controls").hidden, false);
  assert.equal(seek.getAttribute("aria-label"), "影片播放進度");
  assert.equal(seek.max, "90"); assert.equal(seek.disabled, false);
  assert.equal(page.stage.querySelectorAll(".player-chapter-segment").length, 3);
  const segments = page.stage.querySelectorAll(".player-chapter-segment");
  let sliderValue = seek.value;
  Object.defineProperty(seek, "value", {
    get: () => sliderValue,
    set: (value: string) => { sliderValue = String(Math.round(Number(value) * 10) / 10); },
  });
  assert.equal(segments[1].style.left, `${30 / 90 * 100}%`);
  assert.equal(segments[1].style.width, `${30 / 90 * 100}%`);
  for (const [position, title, fill] of [[29.999, sample().chapters[0].title, "0%"], [30, "實作", "0%"], [45, "實作", "50%"], [90, "總結", "100%"]] as const) {
    page.player.currentTime = position; await page.player.dispatch("timeupdate");
    assert.equal(page.control(".player-current-chapter").textContent, title);
    assert.equal(segments[1].querySelector(".player-chapter-fill")!.style.width, fill);
    assert.ok(seek.getAttribute("aria-valuetext")!.includes(title));
  }
  await page.control(".player-timeline").dispatch("pointermove", { clientX: 400 });
  assert.equal(page.control(".player-seek-title").textContent, "實作");
  assert.equal(page.control(".player-seek-time").textContent, "0:45");
  assert.equal(segments[1].classList.contains("is-previewed"), true);
  assert.equal(segments[1].querySelector(".player-chapter-preview-fill")!.style.width, "50%");
  await page.control(".player-timeline").dispatch("pointermove", { clientX: 100 });
  assert.equal(page.control(".player-seek-title").textContent, sample().chapters[0].title);
  assert.equal(page.control(".player-seek-time").textContent, "0:00");
  assert.equal(segments[1].classList.contains("is-previewed"), false);
  assert.equal(segments[0].classList.contains("is-previewed"), true);
  assert.equal(page.stage.querySelectorAll("img").length, 0, "Hover titles are also text, not HTML");
  await page.control(".player-timeline").dispatch("pointerleave");
  assert.equal(page.control(".player-seek-preview").hidden, true);
  assert.equal(segments[0].classList.contains("is-previewed"), false);
  seek.value = "40.5"; await seek.dispatch("input");
  assert.equal(page.player.currentTime, 40.5); assert.equal(page.player.paused, true);
  assert.equal(page.player.playCount, 0, "Scrubbing never autoplays a paused video");
  assert.match(page.control(".player-clock").textContent, /^0:40 \/ 1:30$/);
  await seek.dispatch("change"); assert.equal(page.control(".player-seek-preview").hidden, true);
  await page.player.play(); seek.value = "60"; await seek.dispatch("input"); await seek.dispatch("change");
  assert.equal(page.player.paused, false); assert.equal(page.player.playCount, 1, "Playing state is preserved while scrubbing");
  assert.equal(page.control(".player-current-chapter").textContent, "總結");
  const buttons = page.stage.querySelectorAll("button");
  await buttons[0].dispatch("click"); assert.equal(page.player.paused, true);
  await buttons[0].dispatch("click"); assert.equal(page.player.paused, false);
  await buttons[1].dispatch("click"); assert.equal(page.player.muted, true);
  const volume = page.control(".player-volume"); volume.value = "0.35"; await volume.dispatch("input");
  assert.equal(page.player.volume, 0.35); assert.equal(page.player.muted, false);
  const speed = page.control(".player-speed"); speed.value = "1.75"; await speed.dispatch("change");
  assert.equal(page.player.playbackRate, 1.75);
  await buttons[2].dispatch("click");
  assert.equal(page.context.document.fullscreenElement, page.stage, "Fullscreen contains timeline and captions, not just the video");
  assert.equal(buttons[2].getAttribute("aria-label"), "離開全螢幕");
  await buttons[2].dispatch("click"); assert.equal(page.context.document.fullscreenElement, null);
}
{
  const page = runtime(); page.controller.setVideo({ id: "A" }); await page.controller.load();
  const oldTitle = page.control(".player-current-chapter").textContent;
  await page.click("edit"); page.editor(0).querySelector("input")!.value = "新的小節標題";
  assert.equal(page.control(".player-current-chapter").textContent, oldTitle, "Unsaved drafts do not replace committed timeline data");
  page.state.failSave = true; await page.root.querySelector("form")!.dispatch("submit");
  assert.equal(page.control(".player-current-chapter").textContent, oldTitle, "A failed save keeps the original timeline");
  page.state.failSave = false;
  const end = page.editor(0).querySelectorAll("input")[2]; end.value = "00:00:35.250"; await end.dispatch("change");
  await page.root.querySelector("form")!.dispatch("submit");
  assert.equal(page.control(".player-current-chapter").textContent, "新的小節標題");
  assert.equal(page.control(".player-chapter-segment").style.width, `${35.25 / 90 * 100}%`);
  page.controller.setVideo({ id: "B" });
  assert.equal(page.control(".player-current-chapter").textContent, "", "Switching immediately clears the old chapter names");
  assert.equal(page.stage.querySelectorAll(".player-chapter-segment").length, 1, "No chapters use a normal progress bar");
}
{
  const page = runtime({ readOnly: true });
  page.controller.show({ enabled: true, ...sample() });
  assert.equal(page.stage.querySelectorAll(".player-chapter-segment").length, 3);
  page.state.allowed = false;
  const seek = page.control(".player-seek"); seek.value = "55"; await seek.dispatch("input");
  const volume = page.control(".player-volume"); volume.value = "0.2"; await volume.dispatch("input");
  const speed = page.control(".player-speed"); speed.value = "2"; await speed.dispatch("change");
  for (const button of page.stage.querySelectorAll("button")) await button.dispatch("click");
  await page.player.dispatch("click");
  assert.equal(page.player.currentTime, 0); assert.equal(page.player.playCount, 0);
  assert.equal(page.player.volume, 1); assert.equal(page.player.playbackRate, 1); assert.equal(page.player.muted, false);
  assert.equal(page.context.document.fullscreenElement, null, "Expired access cannot enter fullscreen");
  page.controller.show({ enabled: false });
  assert.equal(page.control(".player-current-chapter").textContent, "");
  assert.equal(page.stage.querySelectorAll(".player-chapter-segment").length, 1);
  assert.equal(page.calls.length, 0, "Custom public controls never fetch private chapter APIs");
  page.state.enabled = false; page.playerControls.sync();
  assert.equal(page.control(".player-controls").hidden, true); assert.equal(seek.disabled, true);
  assert.equal(page.stage.classList.contains("has-player-controls"), false);
}
{
  const page = runtime(); const seek = page.control(".player-seek");
  for (const duration of [NaN, Infinity, 0]) {
    page.player.duration = duration; await page.player.dispatch("durationchange");
    assert.equal(seek.disabled, true); assert.equal(seek.max, "0");
    assert.equal(page.control(".player-chapter-segment").style.width, "100%");
  }
  page.player.duration = 90; page.player.readyState = 0; await page.player.dispatch("loadedmetadata");
  assert.equal(seek.disabled, true);
  page.player.readyState = 1; await page.player.dispatch("loadedmetadata"); assert.equal(seek.disabled, false);
  seek.value = "40"; await seek.dispatch("input");
  page.player.currentTime = 0; await page.player.dispatch("emptied");
  assert.equal(seek.value, "0", "A replaced source ends a stale drag");
  assert.equal(page.control(".player-seek-preview").hidden, true);
  page.player.src = ""; await page.player.dispatch("emptied");
  assert.equal(page.control(".player-controls").hidden, true); assert.equal(seek.disabled, true);
  page.player.src = "/media/B"; page.player.duration = 3601; page.player.currentTime = 3600;
  await page.player.dispatch("loadedmetadata");
  assert.equal(page.control(".player-clock").textContent, "1:00:00 / 1:00:01");
  page.playerControls.setChapters(Array.from({ length: 200 }, (_, index) => ({ title: `小節 ${index}`,
    start_ms: index * 18005, end_ms: (index + 1) * 18005 })));
  const segments = page.stage.querySelectorAll(".player-chapter-segment");
  assert.equal(segments.length, 200);
  assert.equal(segments[100].style.left, "50%", "Gaps must not distort actual chapter timestamps, even with many chapters");
  assert.ok(Math.abs(parseFloat(segments[100].style.width) - 0.5) < 1e-10);
  page.playerControls.setChapters([null, undefined, { start_ms: NaN, end_ms: 10 }, { start_ms: -1, end_ms: 1 }, { start_ms: 1, end_ms: 0 }]);
  assert.equal(page.stage.querySelectorAll(".player-chapter-segment").length, 1);
}
{
  // YouTube-style auto hide: the bar fades while playing and returns on activity.
  const page = runtime();
  const bar = page.control(".player-controls");
  assert.equal(page.stage.classList.contains("controls-hidden"), false);
  await page.stage.dispatch("pointerleave", { pointerType: "mouse" });
  assert.equal(page.stage.classList.contains("controls-hidden"), false, "a paused player keeps its bar");
  await page.player.play();
  await page.stage.dispatch("pointerleave", { pointerType: "mouse" });
  assert.equal(page.stage.classList.contains("controls-hidden"), true, "leaving a playing player hides the bar");
  await page.stage.dispatch("pointermove");
  assert.equal(page.stage.classList.contains("controls-hidden"), false, "pointer activity brings the bar back");
  await bar.dispatch("focusin");
  await page.stage.dispatch("pointerleave", { pointerType: "mouse" });
  assert.equal(page.stage.classList.contains("controls-hidden"), false, "a focused control keeps the bar");
  await bar.dispatch("focusout");
  await page.stage.dispatch("pointerleave", { pointerType: "mouse" });
  assert.equal(page.stage.classList.contains("controls-hidden"), true);
  page.player.pause(); await page.player.dispatch("pause");
  assert.equal(page.stage.classList.contains("controls-hidden"), false, "pause brings the bar back for good");
  await page.player.play();
  await page.stage.dispatch("pointerleave", { pointerType: "touch" });
  assert.equal(page.stage.classList.contains("controls-hidden"), false,
    "a touch release re-arms the idle fade instead of hiding the bar instantly");
}
console.log("CHAPTERS_FRONTEND_HARNESS_OK: rendering, playback, edits, merge/split, provenance, conflicts, jobs, cancellation, persistence, isolation, sharing, chapter timeline, scrubbing, hover, controls, fullscreen, auto-hide");
