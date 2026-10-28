import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";

const source = readFileSync(new URL("../../static/chapters.js", import.meta.url), "utf8");
const clone = (value) => JSON.parse(JSON.stringify(value));
const flush = async () => { for (let index = 0; index < 20; index += 1) await Promise.resolve(); };
class Element {
  constructor(tag) {
    this.tagName = tag.toUpperCase(); this.children = []; this.dataset = {}; this.attributes = {};
    this.listeners = {}; this.value = ""; this.disabled = false; this.hidden = false; this.className = "";
    this.classList = {
      contains: (name) => this.className.split(/\s+/).includes(name),
      toggle: (name, enabled) => {
        const names = new Set(this.className.split(/\s+/).filter(Boolean));
        if (enabled ?? !names.has(name)) names.add(name); else names.delete(name);
        this.className = [...names].join(" ");
      },
    };
  }
  set textContent(value) { this.ownText = String(value); this.children = []; }
  get textContent() { return (this.ownText || "") + this.children.map((child) => child.textContent).join(""); }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = []; this.ownText = ""; this.append(...children); }
  setAttribute(key, value) { this.attributes[key] = String(value); }
  getAttribute(key) { return this.attributes[key] ?? null; }
  removeAttribute(key) { delete this.attributes[key]; }
  addEventListener(name, callback) { (this.listeners[name] ||= []).push(callback); }
  querySelectorAll(selector) {
    const result = [];
    const walk = (root) => root.children.forEach((child) => {
      if (selector.startsWith(".") ? child.classList.contains(selector.slice(1)) : child.tagName === selector.toUpperCase()) result.push(child);
      walk(child);
    });
    walk(this); return result;
  }
  querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
  async dispatch(name) {
    if (this.disabled) return;
    for (const handler of this.listeners[name] || []) await handler({ preventDefault() {} });
    await flush();
  }
}
const sample = () => ({ video_id: "A", revision: 1, source_revision: 2, source_version: "source-1",
  needs_update: false, manually_edited: false, model: "test-model", updated_at: "2026-01-01",
  chapters: [
    { id: "one", title: "<img src=x onerror=alert(1)>", points: ["第一點", "第二點", "第三點"], start_ms: 0, end_ms: 30000 },
    { id: "two", title: "實作", points: ["第四點", "第五點", "第六點"], start_ms: 30000, end_ms: 60000 },
    { id: "three", title: "總結", points: [], start_ms: 60000, end_ms: 90000 },
  ],
});
function runtime({ saved = sample(), readOnly = false, available = true, hook } = {}) {
  const root = new Element("section"); const player = new Element("video"); player.currentTime = 0;
  const calls = []; const timers = new Map(); let timerId = 0;
  const context = createContext({ document: { createElement: (tag) => new Element(tag) }, console,
    setTimeout: (callback) => { timers.set(++timerId, callback); return timerId; }, clearTimeout: (id) => timers.delete(id) });
  context.window = context;
  runInContext(source, context);
  const state = { saved: clone(saved), jobs: [], failSave: false };
  async function request(path, options = {}) {
    const method = options.method || "GET";
    const body = options.body ? JSON.parse(options.body) : null;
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
      state.saved = { ...state.saved, chapters: clone(body.chapters), revision: state.saved.revision + 1, manually_edited: true };
    }
    return clone(state.saved);
  }
  const controller = context.VidoraChapters.create({ root, player, request, readOnly, canGenerate: () => available });
  const action = (name) => root.querySelectorAll("button").find((button) => button.dataset.chapterAction === name);
  const click = async (name) => { assert.ok(action(name), `Missing action ${name}`); await action(name).dispatch("click"); };
  const editor = (index) => root.querySelectorAll("fieldset")[index];
  return { root, player, controller, calls, timers, state, context, action, click, editor,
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
  await page.root.querySelector("form").dispatch("submit");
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
  assert.equal(page.editor(0).querySelector("textarea").value.split("\n").length, 6, "Merging must not silently truncate points");
  await page.root.querySelector("form").dispatch("submit");
  assert.equal(page.calls.filter((call) => call.method === "PUT").length, 0);
  assert.match(page.root.textContent, /最多 5 個重點/);
  page.editor(0).querySelector("textarea").value = "合併重點一\n合併重點二";
  await page.root.querySelector("form").dispatch("submit");
  assert.equal(page.state.saved.chapters.length, 2); assert.equal(page.state.saved.chapters[0].end_ms, 60000);
  await page.click("edit"); page.player.currentTime = 25.125; await page.click("split-0");
  assert.equal(page.root.querySelectorAll("fieldset").length, 3);
  await page.root.querySelector("form").dispatch("submit");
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
  await page.root.querySelector("form").dispatch("submit");
  assert.equal(page.editor(0).querySelectorAll("input")[0].value, "保留草稿");
  assert.match(page.root.textContent, /你的編修仍保留/);
  page.state.failSave = false; await page.root.querySelector("form").dispatch("submit");
  assert.equal(page.state.saved.needs_update, true, "Editing must not remove stale provenance");
  assert.match(page.root.textContent, /需重新生成/);
}
{
  const page = runtime({ available: false }); page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  assert.equal(page.action("generate").disabled, true); await page.click("generate");
  assert.equal(page.calls.filter((call) => call.method === "POST").length, 0);
  await page.click("edit");
  page.editor(0).querySelectorAll("input")[2].value = "00:00:00.000";
  await page.root.querySelector("form").dispatch("submit");
  assert.equal(page.calls.filter((call) => call.method === "PUT").length, 0);
  assert.match(page.root.textContent, /時間必須連續/);
}
for (const action of ["save", "split-0", "merge-0"]) {
  const page = runtime(); page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  await page.click("edit");
  page.editor(0).querySelectorAll("input")[2].value = "bad-time";
  if (action === "save") await page.root.querySelector("form").dispatch("submit");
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
  assert.equal(page.calls.find((call) => call.path.endsWith("/generate")).body.overwrite_confirmed, true);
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
  let finishPoll; let finishCancel; let holdPoll = false; let holdCancel = false;
  const page = runtime({ hook: async ({ path }) => {
    if (path === "/api/jobs" && holdPoll) {
      holdPoll = false; return await new Promise((resolve) => { finishPoll = resolve; });
    }
    if (path.endsWith("/cancel") && holdCancel) {
      holdCancel = false; await new Promise((resolve) => { finishCancel = resolve; });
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
  const page = runtime({ hook: async ({ path }) => {
    if (path.endsWith("/generate")) throw new Error("provider unavailable");
  } });
  page.controller.setVideo({ id: "A", duration_ms: 90000 }); await page.controller.load();
  await page.click("generate"); await page.click("confirm-generate");
  assert.equal(page.root.querySelectorAll(".chapter-item").length, 3);
  assert.equal(page.action("generate").disabled, false);
  assert.match(page.root.textContent, /provider unavailable/);
}
{
  let finish;
  const page = runtime({ hook: async ({ path }) => path.includes("/videos/A/") ? await new Promise((resolve) => { finish = resolve; }) : undefined });
  page.controller.setVideo({ id: "A", duration_ms: 90000 }); const pending = page.controller.load(); await flush();
  page.controller.setVideo({ id: "B", duration_ms: 90000 });
  finish(sample()); await pending;
  assert.equal(page.root.querySelectorAll(".chapter-item").length, 0, "A late response cannot appear in another video");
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
console.log("CHAPTERS_FRONTEND_HARNESS_OK: rendering, playback, edits, merge/split, provenance, conflicts, jobs, cancellation, persistence, isolation, sharing");
