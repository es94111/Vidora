/** Dependency-free runtime checks against the actual sharing scripts and markup. */
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";

process.env.TZ = process.env.VIDORA_SHARING_TEST_TZ || "Asia/Taipei";
const asset = (name) => readFileSync(new URL(`../../static/${name}`, import.meta.url), "utf8");
const malicious = '<img src=x onerror="globalThis.injected=true">';
const origin = "https://vidora.example.test";
const initialTime = Date.parse("2026-10-23T12:00:00Z");
const flush = async () => { for (let i = 0; i < 5; i += 1) await new Promise((resolve) => setImmediate(resolve)); };
const deferred = () => { let resolve; const promise = new Promise((done) => { resolve = done; }); return { promise, resolve }; };

function matches(element, selector) {
  if (selector.startsWith("#")) return element.id === selector.slice(1);
  if (selector.startsWith(".")) return element.className.split(/\s+/).includes(selector.slice(1));
  if (selector.startsWith("[data-")) {
    const name = selector.slice(6, -1).replace(/-([a-z])/g, (_, letter) => letter.toUpperCase());
    return name in element.dataset;
  }
  return element.tagName === selector.toUpperCase();
}
class Element {
  constructor(tagName, document) {
    this.tagName = tagName.toUpperCase();
    this.document = document;
    this.id = this.className = this.value = this.src = this.ownText = "";
    this.children = [];
    this.parentElement = null;
    this.attributes = new Map();
    this.dataset = {};
    this.listeners = new Map();
    this.disabled = this.hidden = this.checked = this.required = this.open = false;
    this.defaultChecked = false;
    this.defaultValue = "";
    this.paused = true;
    this.loadCount = this.focusCount = this.selectionCount = 0;
    this.playbackRate = this.volume = 1;
    this.currentTime = this.readyState = this.videoWidth = this.videoHeight = 0;
    this.seeking = false;
    this.duration = Number.NaN;
    this.muted = this.loop = false;
    this.canvasCommands = [];
    if (this.tagName === "TRACK") this.track = { mode: "disabled", cues: [] };
  }
  get textContent() { return this.ownText + this.children.map((child) => child.textContent).join(""); }
  set textContent(value) { this.replaceChildren(); this.ownText = String(value ?? ""); }
  set innerHTML(_) { throw new Error("Unsafe HTML rendering"); }
  set outerHTML(_) { throw new Error("Unsafe HTML rendering"); }
  get textTracks() {
    const tracks = this.querySelectorAll("track").map((track) => track.track);
    tracks.addEventListener = (type, handler) => this.addEventListener(`tracks:${type}`, handler);
    return tracks;
  }
  setAttribute(name, value) {
    this.attributes.set(name, String(value));
    if (["hidden", "checked", "disabled", "required", "open"].includes(name)) this[name] = true;
    else if (name.startsWith("data-")) this.dataset[name.slice(5).replace(/-([a-z])/g, (_, letter) => letter.toUpperCase())] = String(value);
    else this[name] = String(value);
    if (name === "id") this.document.ids.set(String(value), this);
    if (name === "checked") this.defaultChecked = true;
    if (name === "value") this.defaultValue = String(value);
  }
  getAttribute(name) { return this.attributes.get(name) ?? null; }
  removeAttribute(name) { this.attributes.delete(name); if (name === "src") this.src = ""; }
  append(...nodes) {
    nodes.forEach((entry) => {
      const element = typeof entry === "string" ? this.document.createTextNode(entry) : entry;
      element.remove();
      element.parentElement = this;
      this.children.push(element);
    });
  }
  replaceChildren(...nodes) {
    this.children.forEach((child) => { child.parentElement = null; });
    this.children = [];
    this.ownText = "";
    this.append(...nodes);
  }
  remove() {
    if (this.parentElement) this.parentElement.children = this.parentElement.children.filter((child) => child !== this);
    this.parentElement = null;
  }
  querySelectorAll(selector) {
    const selectors = selector.split(",").map((part) => part.trim());
    const found = [];
    const visit = (parent) => parent.children.forEach((child) => {
      if (selectors.some((part) => matches(child, part))) found.push(child);
      visit(child);
    });
    visit(this);
    return found;
  }
  querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
  closest(selector) {
    if (selector.split(",").some((part) => matches(this, part.trim()))) return this;
    return this.parentElement?.closest(selector) || null;
  }
  click() {
    if (this.tagName === "A") this.document.downloads.push({ href: this.href, download: this.download });
    return this.dispatch("click");
  }
  getContext() {
    const commands = this.canvasCommands;
    return {
      drawImage: (...args) => { if (this.tainted) throw new Error("Tainted canvas"); commands.push(["drawImage", ...args.slice(1)]); },
      measureText: (text) => ({ width: String(text).length * 10 }),
      fillText(text, ...args) { commands.push(["fillText", text, ...args, this.fillStyle]); },
      fillRect: (...args) => commands.push(["fillRect", ...args]),
    };
  }
  toBlob(callback) { if (this.deferBlob) this.blobCallback = callback; else callback({ type: "image/png" }); }
  addEventListener(type, handler) { if (!this.listeners.has(type)) this.listeners.set(type, []); this.listeners.get(type).push(handler); }
  async dispatch(type, properties = {}) {
    const event = { target: this, preventDefault() { this.defaultPrevented = true; }, ...properties };
    await Promise.all((this.listeners.get(type) || []).map((handler) => handler(event)));
  }
  focus() {
    let cursor = this;
    while (cursor) { if (cursor.disabled) return; cursor = cursor.parentElement; }
    this.focusCount += 1;
    this.document.activeElement = this;
  }
  select() { this.selectionCount += 1; }
  setSelectionRange(start, end) { this.selection = [start, end]; }
  showModal() { this.open = true; }
  close() { this.open = false; this.dispatch("close"); }
  reset() { this.querySelectorAll("input, textarea").forEach((input) => { input.value = input.defaultValue; input.checked = input.defaultChecked; }); }
  pause() { this.paused = true; }
  async play() { this.paused = false; await this.dispatch("play"); }
  load() { this.loadCount += 1; }
  async requestFullscreen() { this.document.fullscreenElement = this; }
}
function makeDocument(markup) {
  const document = {
    ids: new Map(), hidden: false, fullscreenElement: null, activeElement: null, downloads: [],
    createElement(tag) { return new Element(tag, this); },
    createTextNode(text) { const node = new Element("#text", this); node.ownText = text; return node; },
    getElementById(id) { return this.ids.get(id) || null; },
    querySelectorAll(selector) { return this.root.querySelectorAll(selector); },
    addEventListener(type, handler) { this.root.addEventListener(type, handler); },
    dispatch(type, properties) { return this.root.dispatch(type, properties); },
    async exitFullscreen() { this.fullscreenElement = null; },
    execCommand() { return false; },
  };
  document.root = document.createElement("document");
  const stack = [document.root];
  const voids = new Set(["meta", "link", "input", "track", "br", "hr", "img", "source"]);
  for (const token of markup.matchAll(/<!--[\s\S]*?-->|<![^>]*>|<\/?[\w-]+(?:\s[^<>]*?)?\/?\s*>|[^<]+/g)) {
    const text = token[0];
    if (text.startsWith("<!")) continue;
    if (text.startsWith("</")) { stack.pop(); continue; }
    if (!text.startsWith("<")) { stack.at(-1).append(document.createTextNode(text)); continue; }
    const tag = /^<([\w-]+)/.exec(text)[1];
    const element = document.createElement(tag);
    const attrs = text.slice(tag.length + 1, -1);
    for (const match of attrs.matchAll(/([\w-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+)))?/g)) element.setAttribute(match[1], match[2] ?? match[3] ?? match[4] ?? "");
    stack.at(-1).append(element);
    if (!voids.has(tag) && !text.endsWith("/>")) stack.push(element);
  }
  document.body = document.root.querySelector("body") || document.root;
  document.root.querySelectorAll("select").forEach((select) => {
    select.value = (select.querySelectorAll("option").find((option) => option.getAttribute("selected") !== null) || select.querySelector("option"))?.value || "";
  });
  return document;
}
function runtime(markup, script, fetcher) {
  const document = makeDocument(markup);
  let now = initialTime;
  let nextTimer = 1;
  const timers = new Map();
  const timer = (callback, delay, interval) => { const id = nextTimer++; timers.set(id, { callback, delay, at: now + delay, interval }); return id; };
  const window = new Element("window", document);
  window.location = { origin, pathname: "/s/external_token/" };
  const navigator = {};
  class Clock extends Date {
    constructor(...args) { super(...(args.length ? args : [now])); }
    static now() { return now; }
  }
  const blobs = new Map();
  class LocalURL extends URL {
    static createObjectURL(blob) { const url = `blob:test-${blobs.size}`; blobs.set(url, blob); return url; }
    static revokeObjectURL(url) { blobs.delete(url); }
  }
  function Option(text, value) { const option = document.createElement("option"); option.textContent = text; option.value = value; return option; }
  const context = createContext({
    window, document, navigator, URL: LocalURL, Option, Intl, AbortController, Date: Clock, console,
    fetch: async (url, options) => {
      const operation = Promise.resolve().then(() => fetcher(url, options));
      return new Promise((resolve, reject) => {
        options.signal?.addEventListener("abort", () => reject(new Error("Aborted")), { once: true });
        operation.then(resolve, reject);
      });
    },
    setTimeout: (callback, delay) => timer(callback, delay, false), clearTimeout: (id) => timers.delete(id),
    setInterval: (callback, delay) => timer(callback, delay, true), clearInterval: (id) => timers.delete(id),
  });
  const page = {
    document, window, navigator, timers, blobs, context, now: () => now,
    el(id) { const found = document.getElementById(id); assert.ok(found, `Missing actual markup #${id}`); return found; },
    async fire(id, type = "click", event) { await this.el(id).dispatch(type, event); await flush(); },
    start() { runInContext(asset(script), context, { filename: script }); },
    async interval(delay) {
      const entry = [...timers.values()].find((value) => value.interval && value.delay === delay);
      assert.ok(entry, `No ${delay}ms interval`);
      await entry.callback(); await flush();
    },
    async advance(milliseconds) {
      const end = now + milliseconds;
      while (true) {
        const [id, next] = [...timers].filter(([, value]) => value.at <= end).sort(([, a], [, b]) => a.at - b.at)[0] || [];
        if (!next) break;
        now = next.at;
        if (next.interval) next.at += next.delay; else timers.delete(id);
        await next.callback(); await flush();
      }
      now = end;
    },
  };
  return page;
}
const response = (data, status = 200) => ({ ok: status >= 200 && status < 300, status, json: async () => data });
function row(id = "share-1", extra = {}) {
  return { id, path: `/s/${id}_token/`, label: `連結 ${id}`, created_at: "2026-10-20T00:00:00Z", expires_at: null, revoked_at: null, max_views: null, view_count: 2, last_view_at: "2026-10-21T12:00:00Z", password_protected: true, allowed_emails: [], watermark_enabled: true, watermark_text: "僅供授權觀看", subtitles_enabled: true, status: "active", daily_views: [{ day: "2026-10-21", views: 2 }], recent_views: [{ started_at: "2026-10-21T12:00:00Z", email: "a***@example.test" }], ...extra };
}
function manager(handler, folder = null) {
  const html = '<button id="shareFolderButton" type="button">資料夾分享</button><button id="shareVideoButton" type="button">分享</button>' + asset("index.html").match(/<dialog class="share-manager-dialog"[\s\S]*?<\/dialog>/)[0];
  const page = runtime(html, "share-manager.js");
  const requests = [];
  const video = { id: "video-A", title: malicious, translated_title: "" };
  page.start();
  let closeCount = 0;
  page.window.VidoraSharing.init({
    dialog: page.el("shareManagerDialog"), getVideo: () => video, getFolder: () => folder,
    request: async (path, options) => { requests.push({ path, ...options, payload: options.body ? JSON.parse(options.body) : null }); return handler(path, options); },
    openDialog(dialog, opener) { dialog.showModal(); assert.equal(opener.id, folder ? "shareFolderButton" : "shareVideoButton"); },
    closeDialog(dialog) { closeCount += 1; dialog.close(); page.el("shareVideoButton").focus(); },
  });
  return Object.assign(page, { requests, video, closeCount: () => closeCount });
}
function clickByText(root, text) {
  const button = root.querySelectorAll("button").find((entry) => entry.textContent === text);
  assert.ok(button, `Missing button ${text}`);
  return button.dispatch("click");
}

async function managerLifecycle() {
  const shares = [row("existing", { label: malicious, password: "must-not-render" })];
  let count = 0;
  let postBarrier = null;
  let failDelete = false;
  const page = manager(async (path, options) => {
    if (options.method === "POST") {
      if (postBarrier) await postBarrier.promise;
      const payload = JSON.parse(options.body);
      const created = row(`new-${++count}`, { ...payload, password: undefined, password_protected: Boolean(payload.password), path: `/s/new_token_${count}/` });
      shares.unshift(created);
      return { share: created };
    }
    if (options.method === "DELETE") {
      if (failDelete) throw new Error("取消測試錯誤");
      Object.assign(shares.find((entry) => entry.id === path.split("/").at(-1)), { status: "revoked", revoked_at: "2026-10-23T12:00:00Z" });
      return { revoked: true };
    }
    return { shares: [...shares], email_available: true, sharing_enabled: true };
  });
  await page.fire("shareVideoButton");
  assert.equal(page.el("shareManagerVideo").textContent, malicious);
  assert.ok(page.el("shareLinkList").textContent.includes("2026-10-21：2 次"));
  assert.ok(page.el("shareLinkList").textContent.includes("a***@example.test"));
  assert.ok(!page.el("shareLinkList").textContent.includes("must-not-render"));
  assert.equal(page.el("shareCreateFields").disabled, false);
  assert.match(page.el("shareTimezone").textContent, /本機時區/);

  page.el("sharePassword").value = "short";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /8–128/);
  assert.equal(page.requests.filter((entry) => entry.method === "POST").length, 0);
  page.el("sharePassword").value = "  StrongPassword!  ";
  page.el("shareLabel").value = " 審閱一 ";
  page.el("shareExpires").value = "2099-01-20T15:45";
  page.el("shareMaxViews").value = "4";
  page.el("shareEmails").value = "Alice@example.test； BOB@example.test\nalice@example.test";
  page.el("shareWatermarkText").value = malicious;
  page.el("shareSubtitlesEnabled").checked = false;
  postBarrier = deferred();
  const first = page.fire("shareCreateForm", "submit");
  assert.equal(page.el("shareCreateFields").disabled, true);
  await page.fire("shareCreateForm", "submit");
  assert.equal(page.requests.filter((entry) => entry.method === "POST").length, 1);
  postBarrier.resolve();
  await first;
  postBarrier = null;
  const sent = page.requests.find((entry) => entry.method === "POST");
  assert.deepEqual(sent.payload, {
    label: "審閱一", password: "  StrongPassword!  ", expires_at: process.env.TZ === "Asia/Taipei" ? "2099-01-20T07:45:00.000Z" : "2099-01-20T20:45:00.000Z", max_views: 4,
    allowed_emails: ["alice@example.test", "bob@example.test"], watermark_enabled: true, watermark_text: malicious, subtitles_enabled: false,
  });
  assert.equal(sent.headers["Content-Type"], "application/json");
  assert.equal(sent.credentials, "same-origin");
  assert.equal(sent.cache, "no-store");
  assert.equal(page.el("sharePassword").value, "");
  assert.match(page.el("shareManagerStatus").textContent, /隨時重新開啟/);
  assert.equal(page.el("shareLinkList").querySelector("input").value, `${origin}/s/new_token_1/`);
  assert.equal(page.el("shareLinkList").querySelectorAll("input").length, 2);

  page.navigator.clipboard = { async writeText() { throw new Error("Permission denied"); } };
  await clickByText(page.el("shareLinkList"), "複製網址");
  const linkInput = page.el("shareLinkList").querySelector("input");
  assert.equal(linkInput.selectionCount, 1);
  assert.deepEqual(linkInput.selection, [0, linkInput.value.length]);
  assert.match(page.el("shareManagerStatus").textContent, /無法自動複製/);
  let copied = "";
  page.navigator.clipboard.writeText = async (text) => { copied = text; };
  await clickByText(page.el("shareLinkList"), "複製網址");
  assert.equal(copied, `${origin}/s/new_token_1/`);
  page.navigator.clipboard = undefined;
  page.document.execCommand = (command) => command === "copy";
  await clickByText(page.el("shareLinkList"), "複製網址");
  assert.match(page.el("shareManagerStatus").textContent, /網址已複製/);

  page.el("shareExpires").value = "2099-02-30T15:45";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /不存在/);
  if (process.env.TZ === "America/New_York") {
    const secondSunday = 1 + (7 - new Date(2099, 2, 1).getDay()) % 7 + 7;
    page.el("shareExpires").value = `2099-03-${String(secondSunday).padStart(2, "0")}T02:30`;
    await page.fire("shareCreateForm", "submit");
    assert.match(page.el("shareManagerError").textContent, /不存在/);
  }
  page.el("shareExpires").value = "2020-01-01T00:00";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /晚於現在/);
  page.el("shareExpires").value = "";
  page.el("shareMaxViews").value = "1.5";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /正整數/);
  page.el("shareMaxViews").value = "1000001";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /1–1,000,000/);
  assert.equal(page.requests.filter((entry) => entry.method === "POST").length, 1);
  page.el("shareMaxViews").value = "";
  page.el("shareEmails").value = "invalid";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /有效的電子郵件/);
  page.el("shareEmails").value = Array.from({ length: 21 }, (_, i) => `u${i}@example.test`).join(",");
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /最多 20/);
  page.el("shareEmails").value = "";
  page.el("shareLabel").value = "第二個連結";
  page.el("shareWatermarkEnabled").checked = false;
  await page.fire("shareWatermarkEnabled", "change");
  assert.equal(page.el("shareWatermarkText").disabled, true);
  await page.fire("shareCreateForm", "submit");
  assert.equal(page.el("shareLinkList").querySelectorAll("input").length, 3);
  const secondPayload = page.requests.filter((entry) => entry.method === "POST").at(-1).payload;
  assert.equal(secondPayload.expires_at, null);
  assert.equal(secondPayload.max_views, null);
  assert.equal(secondPayload.watermark_enabled, false);
  assert.ok(!("password" in secondPayload));

  let card = page.el("shareLinkList").children.find((entry) => entry.textContent.includes("審閱一"));
  await clickByText(card, "取消分享");
  failDelete = true;
  await clickByText(card, "確定取消");
  assert.match(page.el("shareManagerError").textContent, /取消測試錯誤/);
  assert.equal(page.el("shareCreateFields").disabled, false);
  failDelete = false;
  await clickByText(card, "確定取消");
  assert.ok(page.requests.some((entry) => entry.method === "DELETE" && entry.path.endsWith("/new-1")));
  assert.equal(page.el("shareLinkList").querySelectorAll("input").length, 3);
  assert.ok(page.el("shareLinkList").textContent.includes("已取消"));
  await page.fire("shareManagerClose");
  assert.equal(page.closeCount(), 1);
  assert.equal(page.el("shareLinkList").children.length, 0);
  assert.equal(page.el("shareManagerDialog").open, false);
  assert.ok(page.el("shareVideoButton").focusCount > 0);
  await page.fire("shareVideoButton");
  assert.deepEqual(page.el("shareLinkList").querySelectorAll("input").map((input) => input.value), [`${origin}/s/new_token_2/`, `${origin}/s/new_token_1/`, `${origin}/s/existing_token/`]);
  assert.match(page.el("shareLinkList").textContent, /複製網址不會恢復授權/);
  await clickByText(page.el("shareLinkList"), "複製網址");
  assert.match(page.el("shareManagerStatus").textContent, /網址已複製/);
  await page.el("shareManagerDialog").dispatch("cancel");
  assert.equal(page.closeCount(), 2);
}
async function managerIsolation() {
  const staleList = deferred();
  let delayFirst = true;
  let enabled = true;
  let fail = false;
  const page = manager(async (path) => {
    if (fail) throw new Error("清單測試錯誤");
    if (path.includes("video-A") && delayFirst) { delayFirst = false; await staleList.promise; return { shares: [row("A")], sharing_enabled: true, email_available: true }; }
    return { shares: [row("B")], sharing_enabled: enabled, email_available: false };
  });
  const oldOpen = page.fire("shareVideoButton");
  page.video.id = "video-B";
  await page.fire("shareVideoButton");
  staleList.resolve(); await oldOpen;
  assert.ok(page.el("shareLinkList").textContent.includes("連結 B"));
  assert.ok(!page.el("shareLinkList").textContent.includes("連結 A"));
  assert.equal(page.el("shareEmails").disabled, true);
  assert.equal(page.el("shareEmailUnavailable").hidden, false);
  enabled = false;
  await page.fire("shareRefreshButton");
  assert.equal(page.el("shareManagerUnavailable").hidden, false);
  assert.equal(page.el("shareCreateFields").disabled, true);
  assert.match(page.el("shareManagerUnavailable").textContent, /Google 登入/);
  fail = true;
  await page.fire("shareRefreshButton");
  assert.match(page.el("shareManagerError").textContent, /清單測試錯誤/);
  page.video.id = "video-C";
  await page.fire("shareCreateForm", "submit");
  assert.equal(page.el("shareManagerDialog").open, false);

  const stalePost = deferred();
  const postPage = manager(async (path, options) => {
    if (options.method === "POST") { await stalePost.promise; return { share: row("stale", { path: "/s/do_not_show/" }) }; }
    return { shares: [], email_available: true, sharing_enabled: true };
  });
  await postPage.fire("shareVideoButton");
  const creating = postPage.fire("shareCreateForm", "submit");
  postPage.video.id = "video-B";
  await postPage.fire("shareVideoButton");
  stalePost.resolve(); await creating;
  assert.equal(postPage.el("shareLinkList").querySelectorAll("input").length, 0);
  assert.equal(postPage.el("shareLinkList").textContent, "尚未建立分享連結。");
}
function guestServer({ password = false, email = false, subtitles = true, watermark = true, expiry = 60000, initialStatus = 200 } = {}) {
  const requests = [];
  let successfulOpens = 0;
  let status = initialStatus;
  let codeBarrier = null;
  const server = {
    requests, opens: () => successfulOpens,
    setStatus(value) { status = value; }, setCodeBarrier(value) { codeBarrier = value; },
    async fetch(url, options) {
      const payload = options.body ? JSON.parse(options.body) : null;
      requests.push({ url, ...options, payload });
      const action = url.split("/").at(-1);
      if (action === "info") return response({ password_required: password, email_required: email });
      if (action === "code") { if (codeBarrier) await codeBarrier.promise; return response({ message: "若符合授權條件，驗證碼已寄送。", challenge: "memory-only-challenge" }, 202); }
      if (action === "open") {
        if ((password && payload.password !== "correct password") || (email && (payload.email !== "guest@example.test" || payload.code !== "123456" || payload.challenge !== "memory-only-challenge"))) return response({ error: "驗證未完成，請確認資料。" }, 403);
        successfulOpens += 1;
        return response({ view: { title: malicious, translated_title: "測試分享影片", media_url: "/s/external_token/media", caption_tracks: subtitles ? [{ label: "原文", language: "en", url: "/s/external_token/captions/original", default: false }, { label: "中文", language: "zh-Hant", url: "/s/external_token/captions/translated", default: false }, { label: "雙語", language: "zh-Hant", url: "/s/external_token/captions/bilingual", default: true }] : [], watermark: { enabled: watermark, text: malicious, viewer: email ? "guest@example.test" : "" }, expires_at: expiry == null ? null : new Date(initialTime + expiry).toISOString() } });
      }
      if (action === "status") return status === 200 ? response({ active: true, expires_at: expiry == null ? null : new Date(initialTime + expiry).toISOString() }) : response({ error: `授權已失效（${status}）` }, status);
      throw new Error(`Unexpected public request ${url}`);
    },
  };
  return server;
}
async function guest(server) {
  const page = runtime(asset("share.html"), "share.js", (url, options) => server.fetch(url, options));
  page.start(); await flush();
  return page;
}
async function guestCredentials() {
  const server = guestServer({ password: true, email: true });
  const page = await guest(server);
  assert.equal(server.opens(), 0);
  assert.equal(page.el("shareTitle").textContent, "分享影片");
  assert.equal(page.el("shareUnlockForm").hidden, false);
  assert.equal(page.el("shareUnlockButton").disabled, true);
  assert.ok(!page.document.root.textContent.includes("測試分享影片"));
  await page.fire("shareSendCode");
  assert.match(page.el("shareError").textContent, /觀看密碼/);
  page.el("shareGuestPassword").value = "wrong password";
  page.el("shareGuestEmail").value = " Guest@Example.Test ";
  await page.fire("shareSendCode");
  assert.deepEqual(server.requests.find((entry) => entry.url.endsWith("/code")).payload, { password: "wrong password", email: "guest@example.test" });
  assert.equal(page.el("shareCodeRow").hidden, false);
  assert.ok(page.el("shareGuestCode").focusCount > 0, "The code field is focused after the fieldset is re-enabled");
  page.el("shareGuestCode").value = "123456";
  await page.fire("shareUnlockForm", "submit");
  assert.equal(server.opens(), 0);
  assert.match(page.el("shareError").textContent, /驗證未完成/);
  assert.equal(page.el("sharedVideo").src, "");
  page.el("shareGuestPassword").value = "correct password";
  await page.fire("shareGuestPassword", "input");
  assert.equal(page.el("shareGuestCode").value, "");
  assert.equal(page.el("shareUnlockButton").disabled, true);
  const codeBarrier = deferred();
  server.setCodeBarrier(codeBarrier);
  const sending = page.fire("shareSendCode");
  await page.fire("shareSendCode");
  assert.equal(page.el("shareUnlockFields").disabled, true);
  await page.advance(15000);
  assert.equal(server.requests.at(-1).signal.aborted, false, "SMTP may take longer than a regular API request");
  assert.equal(page.el("shareUnlockFields").disabled, true);
  codeBarrier.resolve(); await sending; server.setCodeBarrier(null);
  assert.equal(server.requests.filter((entry) => entry.url.endsWith("/code")).length, 2);
  page.el("shareGuestCode").value = "12345";
  await page.fire("shareUnlockForm", "submit");
  assert.match(page.el("shareError").textContent, /6 位數/);
  page.el("shareGuestCode").value = "123456";
  await Promise.all([page.fire("shareUnlockForm", "submit"), page.fire("shareUnlockForm", "submit")]);
  assert.equal(server.opens(), 1);
  assert.equal(server.requests.filter((entry) => entry.url.endsWith("/open")).length, 2);
  const opened = server.requests.filter((entry) => entry.url.endsWith("/open")).at(-1);
  assert.deepEqual(opened.payload, { password: "correct password", email: "guest@example.test", code: "123456", challenge: "memory-only-challenge" });
  assert.equal(page.el("shareGuestPassword").value, "");
  assert.equal(page.el("shareGuestCode").value, "");
  assert.equal(page.el("sharedVideo").src, `${origin}/s/external_token/media`);
  assert.equal(page.el("sharePlayback").hidden, false);
  assert.equal(page.el("shareUnlockForm").hidden, true);
  const mark = page.el("shareWatermark");
  assert.ok(mark.textContent.includes(malicious));
  assert.ok(mark.textContent.includes("guest@example.test"));
  assert.equal(mark.children.length, 0);
  assert.equal(page.context.injected, undefined);
  const oldPosition = mark.dataset.corner;
  await page.interval(10000);
  assert.notEqual(mark.dataset.corner, oldPosition);
  const tracks = page.el("sharedVideo").querySelectorAll("track");
  assert.deepEqual(tracks.map((track) => track.label), ["原文", "中文", "雙語"]);
  assert.equal(tracks.filter((track) => track.default).length, 1);
  await tracks[2].dispatch("load");
  assert.equal(tracks[2].track.mode, "showing");
  assert.equal(page.el("sharedVideo").disablePictureInPicture, true);
  assert.equal(page.el("sharedVideo").disableRemotePlayback, true);
  await page.fire("shareFullscreen");
  assert.equal(page.document.fullscreenElement, page.el("sharePlayerWrap"));
  assert.equal(mark.parentElement, page.el("sharePlayerWrap"));
  assert.equal(page.el("sharePlayerWrap").querySelector("fieldset"), null, "fullscreen contains only video stage, not settings");
  assert.ok(page.el("sharePlayerWrap").parentElement.children.indexOf(page.el("shareViewingFields")) < page.el("sharePlayerWrap").parentElement.children.indexOf(page.el("sharePlayerWrap")), "settings precede video");
  for (let i = 0; i < 4; i += 1) { await page.fire("sharedVideo", "play"); await page.fire("sharedVideo", "timeupdate"); }
  await page.interval(15000);
  assert.equal(server.opens(), 1, "Playback, subtitle load and status checks do not count another view");
  assert.ok(server.requests.every((entry) => entry.url.startsWith("/s/external_token/") && !entry.url.includes("?")));
  assert.ok(server.requests.every((entry) => entry.credentials === "same-origin" && entry.cache === "no-store"));
  await page.window.dispatch("pagehide"); await flush();
  assert.equal(page.timers.size, 0);
  assert.equal(page.document.fullscreenElement, null);
  assert.equal(page.el("sharedVideo").src, "");
  assert.equal(tracks[2].src, "");
  assert.equal(tracks[2].track.mode, "disabled");
}
async function guestOpenCounting() {
  const server = guestServer();
  const page = await guest(server);
  assert.equal(server.opens(), 1);
  await page.window.dispatch("pageshow", { persisted: false });
  assert.equal(server.opens(), 1);
  await page.window.dispatch("pagehide"); await flush();
  assert.equal(page.timers.size, 0);
  await page.window.dispatch("pageshow", { persisted: true }); await flush();
  assert.equal(server.opens(), 2, "bfcache restore requires a new info and counted open");
  assert.equal(server.requests.filter((entry) => entry.url.endsWith("/info")).length, 2);
  const reloaded = await guest(server);
  assert.equal(server.opens(), 3, "A freshly loaded page opens again even with an existing cookie");
  await page.window.dispatch("pagehide");
  await reloaded.window.dispatch("pagehide"); await flush();
  assert.equal(reloaded.timers.size, 0);

  const passwordOnly = guestServer({ password: true });
  const protectedPage = await guest(passwordOnly);
  assert.equal(passwordOnly.opens(), 0);
  protectedPage.el("shareGuestPassword").value = "correct password";
  await protectedPage.fire("shareUnlockForm", "submit");
  assert.equal(passwordOnly.opens(), 1);
  assert.deepEqual(passwordOnly.requests.find((entry) => entry.url.endsWith("/open")).payload, { password: "correct password" });
  await protectedPage.window.dispatch("pagehide");
  const emailOnly = guestServer({ email: true });
  const emailPage = await guest(emailOnly);
  emailPage.el("shareGuestEmail").value = "guest@example.test";
  await emailPage.fire("shareSendCode");
  assert.deepEqual(emailOnly.requests.find((entry) => entry.url.endsWith("/code")).payload, { email: "guest@example.test" });
  emailPage.el("shareGuestCode").value = "123456";
  await emailPage.fire("shareUnlockForm", "submit");
  assert.equal(emailOnly.opens(), 1);
  await emailPage.window.dispatch("pagehide");
}
async function readyVideo(page) {
  const video = page.el("sharedVideo");
  Object.assign(video, { readyState: 3, videoWidth: 640, videoHeight: 360, duration: 120, currentTime: 12.5 });
  video.textTracks.forEach((track, index) => { track.cues = [{ startTime: 0, endTime: 90, getCueAsHTML: () => ({ textContent: index === 2 ? "Hello\n你好" : "Caption" }) }]; });
  for (const track of video.querySelectorAll("track")) await track.dispatch("load");
  await page.fire("sharedVideo", "loadeddata");
  return video;
}
async function guestViewingControls() {
  const server = guestServer();
  const page = await guest(server);
  assert.equal(page.el("shareSnapshot").disabled, true);
  assert.equal(page.el("shareViewingFields").disabled, false);
  const video = await readyVideo(page);
  const requests = server.requests.length;
  assert.equal(page.el("shareSnapshot").disabled, false);
  video.seeking = true;
  await page.fire("sharedVideo", "seeking");
  assert.equal(page.el("shareSnapshot").disabled, true);
  await page.fire("shareSnapshot");
  assert.equal(page.el("shareSnapshotPreview").hidden, true, "Do not capture the previous frame while seeking");
  video.seeking = false;
  await page.fire("sharedVideo", "seeked");
  assert.equal(page.el("shareSnapshot").disabled, false);
  page.el("shareSpeed").value = "2";
  await page.fire("shareSpeed", "change");
  assert.equal(video.playbackRate, 2);
  page.el("shareVolume").value = "35";
  await page.fire("shareVolume", "input");
  assert.equal(video.volume, 0.35);
  await page.fire("shareMute");
  assert.equal(video.muted, true);
  assert.equal(page.el("shareMute").getAttribute("aria-pressed"), "true");
  Object.assign(video, { volume: 0.75, muted: false });
  await page.fire("sharedVideo", "volumechange");
  assert.equal(page.el("shareVolume").value, "75");
  await page.fire("sharePlayPause");
  assert.equal(video.paused, false);
  assert.equal(page.el("sharePlayPause").textContent, "暫停");
  await page.fire("sharePlayPause");
  assert.equal(video.paused, true);
  await page.fire("shareSeekBack");
  assert.equal(video.currentTime, 2.5);
  await page.fire("shareSeekBack");
  assert.equal(video.currentTime, 0);
  video.currentTime = 119;
  await page.fire("shareSeekForward");
  assert.equal(video.currentTime, 120);
  page.el("shareLoop").checked = true;
  await page.fire("shareLoop", "change");
  assert.equal(video.loop, true);
  await page.fire("shareTheater");
  assert.equal(page.el("sharePage").dataset.theater, "true");
  page.el("shareCaptions").value = "0";
  await page.fire("shareCaptions", "change");
  assert.deepEqual(video.textTracks.map((track) => track.mode), ["showing", "disabled", "disabled"]);
  video.textTracks[0].mode = "disabled";
  video.textTracks[2].mode = "showing";
  await video.dispatch("tracks:change");
  assert.equal(page.el("shareCaptions").value, "2", "Native subtitle controls remain in sync");
  for (const [id, value] of [["shareCaptionSize", "large"], ["shareCaptionColor", "yellow"], ["shareCaptionBackground", "black"], ["shareCaptionPosition", "top"]]) {
    page.el(id).value = value; await page.fire(id, "change");
  }
  page.el("shareCaptionOutline").checked = false;
  await page.fire("shareCaptionOutline", "change");
  assert.equal(video.dataset.captionSize, "large");
  assert.equal(video.dataset.captionColor, "yellow");
  assert.equal(video.dataset.captionBackground, "black");
  assert.equal(video.dataset.captionOutline, "false");
  assert.ok(video.textTracks.every((track) => track.cues[0].line === 12 && track.cues[0].snapToLines === false));
  const key = (value, extra = {}) => page.document.dispatch("keydown", { key: value, target: video, ...extra });
  await key("9"); assert.equal(video.currentTime, 108);
  await key("ArrowLeft"); assert.equal(video.currentTime, 98);
  await key("C"); assert.ok(video.textTracks.every((track) => track.mode === "disabled"));
  await key("C"); assert.equal(video.textTracks[2].mode, "showing");
  await key("."); assert.equal(video.playbackRate, 2.25);
  video.playbackRate = 3;
  await key("."); assert.equal(video.playbackRate, 3);
  await key(","); assert.equal(video.playbackRate, 2.75);
  await key(" "); assert.equal(video.paused, false);
  await key(" "); assert.equal(video.paused, true);
  const time = video.currentTime;
  for (const target of [page.el("shareVolume"), page.el("shareCaptions"), page.el("sharePlayPause"), page.document.querySelectorAll("summary")[0]]) await key("0", { target });
  await key("0", { isComposing: true });
  await key("0", { ctrlKey: true });
  await key("0", { defaultPrevented: true });
  assert.equal(video.currentTime, time, "Typing and controls own their keyboard input");
  video.currentTime = 12.5;
  await page.fire("shareSnapshot");
  const canvas = page.el("shareSnapshotCanvas");
  assert.equal(page.el("shareSnapshotPreview").hidden, false);
  assert.equal(canvas.width, 640);
  assert.equal(canvas.height, 360);
  assert.ok(canvas.canvasCommands.some(([action]) => action === "drawImage"));
  const text = canvas.canvasCommands.filter(([action]) => action === "fillText").map((entry) => entry[1]);
  assert.ok(text.includes("Hello") && text.includes("你好"));
  assert.ok(text.join("").includes(malicious), "Screenshots retain the complete watermark as plain text even when wrapped");
  assert.equal(page.context.injected, undefined);
  assert.match(page.el("shareSnapshotTime").textContent, /0:12/);
  await page.fire("shareSaveSnapshot");
  assert.equal(page.blobs.size, 1);
  assert.equal(page.document.downloads[0].download, "vidora-screenshot.png");
  assert.ok(page.document.downloads[0].href.startsWith("blob:"));
  await page.fire("shareClearSnapshot");
  assert.equal(page.blobs.size, 0);
  assert.equal(canvas.width, 0);
  assert.equal(page.el("shareSnapshotPreview").hidden, true);
  await page.fire("shareResetSettings");
  assert.equal(video.currentTime, 12.5);
  assert.equal(video.paused, true);
  assert.equal(video.playbackRate, 1);
  assert.equal(video.volume, 1);
  assert.equal(video.loop, false);
  assert.equal(video.dataset.captionSize, "normal");
  assert.equal(page.el("sharePage").dataset.theater, "false");
  page.el("shareCaptionColor").value = "red; background: url(https://invalid.test)";
  await page.fire("shareCaptionColor", "change");
  assert.equal(video.dataset.captionColor, "white");
  canvas.tainted = true;
  await page.fire("shareSnapshot");
  assert.equal(page.el("shareSnapshotPreview").hidden, true);
  assert.match(page.el("sharePlayerMessage").textContent, /無法截圖/);
  canvas.tainted = false;
  await page.fire("shareFullscreen");
  await page.fire("shareSnapshot");
  assert.match(page.el("sharePlayerMessage").textContent, /離開全螢幕/);
  await page.fire("shareSaveSnapshot");
  assert.equal(server.requests.length, requests, "Viewing, settings and screenshots never call owner or AI endpoints");
  assert.equal(server.opens(), 1);
  await page.window.dispatch("pagehide");
  assert.equal(canvas.width, 0);
  assert.equal(page.blobs.size, 0);
  assert.equal(page.timers.size, 0);
  assert.equal(page.el("shareViewingFields").disabled, true);
}
async function guestSnapshotAuthorization() {
  const server = guestServer();
  const page = await guest(server);
  const video = await readyVideo(page);
  const oldTrack = video.querySelectorAll("track")[2];
  Object.assign(video, { videoWidth: 3840, videoHeight: 2160 });
  await page.fire("shareSnapshot");
  const canvas = page.el("shareSnapshotCanvas");
  assert.equal(canvas.width, 1920);
  assert.equal(canvas.height, 1080);
  canvas.deferBlob = true;
  await page.fire("shareSaveSnapshot");
  const oldCallback = canvas.blobCallback;
  await page.fire("shareSnapshot");
  oldCallback({ type: "image/png" });
  assert.equal(page.blobs.size, 0, "Replacing a snapshot invalidates pending downloads");
  await page.fire("shareSaveSnapshot");
  server.setStatus(410);
  await page.interval(15000);
  canvas.blobCallback({ type: "image/png" });
  assert.equal(page.document.downloads.length, 0);
  assert.equal(page.blobs.size, 0);
  assert.equal(canvas.width, 0);
  assert.equal(page.el("shareSnapshotPreview").hidden, true);
  assert.equal(page.el("shareViewingFields").disabled, true);
  page.el("shareSpeed").value = "3";
  await page.fire("shareSpeed", "change");
  await page.fire("shareSnapshot");
  await page.fire("shareSaveSnapshot");
  assert.equal(page.el("sharedVideo").playbackRate, 1);
  assert.equal(canvas.width, 0);
  assert.equal(page.document.downloads.length, 0);
  assert.equal(page.timers.size, 0);
  await oldTrack.dispatch("load");
  assert.equal(page.el("shareCaptions").value, "off", "Late subtitle loads cannot restore a revoked player");
  const expiring = await guest(guestServer({ expiry: 2000 }));
  await readyVideo(expiring);
  await expiring.fire("shareSnapshot");
  const expiringCanvas = expiring.el("shareSnapshotCanvas");
  expiringCanvas.deferBlob = true;
  await expiring.fire("shareSaveSnapshot");
  await expiring.advance(2500);
  expiringCanvas.blobCallback({ type: "image/png" });
  assert.equal(expiringCanvas.width, 0);
  assert.equal(expiring.blobs.size, 0);
  assert.equal(expiring.document.downloads.length, 0);
  assert.equal(expiring.timers.size, 0);
  assert.equal(expiring.el("shareViewingFields").disabled, true);
  const withoutCaptions = await guest(guestServer({ subtitles: false, watermark: false }));
  await readyVideo(withoutCaptions);
  assert.equal(withoutCaptions.el("shareCaptions").disabled, true);
  assert.equal(withoutCaptions.el("shareCaptionFields").disabled, true);
  assert.equal(withoutCaptions.el("sharedVideo").textTracks.length, 0);
  await withoutCaptions.document.dispatch("keydown", { key: "C", target: withoutCaptions.el("sharedVideo") });
  assert.equal(withoutCaptions.el("shareCaptions").value, "off");
  await withoutCaptions.fire("shareSnapshot");
  assert.equal(withoutCaptions.el("shareWatermark").hidden, true);
  assert.ok(withoutCaptions.el("shareSnapshotCanvas").canvasCommands.every(([action]) => action !== "fillText"));
  await withoutCaptions.window.dispatch("pagehide");
}
async function guestAuthorization() {
  for (const status of [401, 403, 404, 410, 429, 503]) {
    const server = guestServer();
    const page = await guest(server);
    const tracks = page.el("sharedVideo").querySelectorAll("track");
    server.setStatus(status);
    await page.interval(15000);
    assert.equal(page.el("sharedVideo").src, "", `HTTP ${status} clears the source`);
    assert.equal(page.el("sharedVideo").paused, true);
    assert.equal(page.el("sharedVideo").querySelectorAll("track").length, 0);
    assert.ok(tracks.every((track) => track.src === "" && track.track.mode === "disabled"));
    assert.equal(page.el("shareWatermark").textContent, "");
    assert.equal(page.el("sharePlayback").hidden, true);
    assert.equal(page.timers.size, 0, `HTTP ${status} clears all timers`);
    assert.match(page.el("shareError").textContent, new RegExp(String(status)));
  }
  const expiryServer = guestServer({ expiry: 5000 });
  const expiring = await guest(expiryServer);
  await expiring.advance(5000);
  assert.equal(expiring.el("sharedVideo").src, "");
  assert.equal(expiring.timers.size, 0);
  assert.match(expiring.el("shareError").textContent, /期限已到/);
  assert.equal(expiryServer.requests.filter((entry) => entry.url.endsWith("/status")).length, 0);
  const noExpiry = await guest(guestServer({ expiry: null }));
  assert.match(noExpiry.el("shareExpiry").textContent, /未設定到期時間/);
  await noExpiry.window.dispatch("pagehide");
  assert.equal(noExpiry.timers.size, 0);

  const delayedServer = guestServer({ email: true });
  const delayed = await guest(delayedServer);
  delayed.el("shareGuestEmail").value = "guest@example.test";
  const barrier = deferred(); delayedServer.setCodeBarrier(barrier);
  const send = delayed.fire("shareSendCode");
  await flush();
  assert.ok(delayed.timers.size > 0);
  await delayed.window.dispatch("pagehide");
  assert.equal(delayed.timers.size, 0, "pagehide synchronously cancels request timeout timers");
  barrier.resolve(); await send; await flush();
  assert.equal(delayed.el("shareCodeRow").hidden, true);
  assert.equal(delayed.el("shareGuestCode").value, "");
  assert.equal(delayed.el("sharedVideo").src, "");
}

async function folderManagerLifecycle() {
  const folder = { id: "folder-A", name: malicious };
  const videos = [{ id: "a", title: "A", has_media: true }, { id: "b", title: malicious, has_media: true }, { id: "c", title: "No media", has_media: false }];
  let shares = [row("folder-link", { video_ids: ["a"] })];
  let createCount = 0;
  const updates = [];
  const page = manager(async (path, options) => {
    if (path.startsWith("/api/videos?")) {
      const offset = Number(new URL(path, origin).searchParams.get("offset"));
      return { videos: videos.slice(offset, offset + 1), total: videos.length };
    }
    assert.ok(path.startsWith("/api/folders/folder-A/shares"));
    if (options.method === "POST") {
      const payload = JSON.parse(options.body);
      assert.deepEqual(payload.video_ids, createCount === 0 ? [] : ["b"]);
      shares.unshift(row(createCount++ === 0 ? "empty-folder-link" : "new-folder-link", { video_ids: payload.video_ids }));
      return { share: shares[0] };
    }
    if (options.method === "PUT") {
      const payload = JSON.parse(options.body);
      updates.push(payload);
      shares = shares.map((share) => path.endsWith(share.id) ? { ...share, video_ids: payload.video_ids } : share);
      return { share: shares[0] };
    }
    if (options.method === "DELETE") { shares = shares.filter((share) => !path.endsWith(share.id)); return {}; }
    return { sharing_enabled: true, email_available: true, shares: shares.map((share) => ({ ...share })) };
  }, folder);
  await page.el("shareFolderButton").click();
  assert.equal(page.el("shareManagerVideo").textContent, malicious);
  const choices = page.el("shareFolderVideos").querySelectorAll("input");
  assert.equal(choices.length, 2, "all pages loaded, non-playable videos excluded");
  assert.ok(choices.every((input) => !input.checked), "nothing implicitly shared");
  await page.el("shareCreateForm").dispatch("submit");
  assert.equal(page.el("shareManagerError").textContent, "");
  assert.deepEqual(page.requests.find((request) => request.method === "POST").payload.video_ids, [], "empty folder link can be created");
  page.el("shareFolderVideos").querySelectorAll("input")[1].checked = true;
  await page.el("shareCreateForm").dispatch("submit");
  assert.equal(page.el("shareLinkList").querySelectorAll("article").length, 3);
  let editor = page.el("shareLinkList").querySelectorAll("fieldset")[2];
  const existing = editor.querySelectorAll("input");
  assert.equal(existing[0].checked, true);
  assert.equal(existing[1].checked, false);
  existing[0].checked = false;
  existing[1].checked = true;
  await clickByText(editor, "儲存影片選取（不寄送通知）");
  assert.deepEqual(updates[0], { video_ids: ["b"], expected_revision: 0 });
  assert.ok(page.el("shareManagerStatus").textContent.includes("未寄信"));
  editor = page.el("shareLinkList").querySelectorAll("fieldset")[2];
  editor.querySelectorAll("input").forEach((input) => { input.checked = false; });
  const originalPath = shares.find((share) => share.id === "folder-link").path;
  await clickByText(editor, "儲存影片選取（不寄送通知）");
  assert.deepEqual(updates[1], { video_ids: [], expected_revision: 0 }, "all videos can be removed without revoking the link");
  assert.equal(shares.find((share) => share.id === "folder-link").path, originalPath);
  editor = page.el("shareLinkList").querySelectorAll("fieldset")[2];
  assert.ok(editor.querySelectorAll("input").every((input) => !input.checked));
  editor.querySelectorAll("input")[0].checked = true;
  await clickByText(editor, "儲存影片選取（不寄送通知）");
  assert.deepEqual(updates[2], { video_ids: ["a"], expected_revision: 0 }, "the same empty link can share videos again");
  assert.equal(shares.find((share) => share.id === "folder-link").path, originalPath);
  await page.el("shareManagerClose").click();
  await page.el("shareFolderButton").click();
  const urls = page.el("shareLinkList").querySelectorAll("input").filter((input) => input.readOnly);
  assert.equal(urls.length, 3, "multiple permanent links redisplay on reopen");
  assert.ok(urls.every((input) => input.value.startsWith(origin + "/s/")));
  const card = page.el("shareLinkList").querySelectorAll("article")[0];
  await clickByText(card, "取消分享");
  await clickByText(card, "確定取消");
  assert.ok(page.requests.some((request) => request.method === "DELETE"));
  folder.id = "different-folder";
  await page.el("shareRefreshButton").click();
  assert.equal(page.el("shareManagerDialog").open, false, "folder identity changes invalidate stale actions");
}

async function changeNotificationLifecycle() {
  let sends = 0;
  let fail = false;
  const share = row("changes-link", { video_ids: [], changes: { added: 1, removed: 1, revision: 42 },
    change_history: [{ id: 41, action: "removed", title: malicious, created_at: new Date(initialTime).toISOString() },
      { id: 42, action: "added", title: "Synthetic", created_at: new Date(initialTime).toISOString() }] });
  const page = manager(async (path, options) => {
    if (path.startsWith("/api/videos?")) return { videos: [], total: 0 };
    if (options.method === "PUT") {
      sends += 1;
      const payload = JSON.parse(options.body);
      assert.deepEqual(payload, { notification: { change_ids: [41], recipients: ["viewer@example.test"] } });
      if (fail) throw new Error("Synthetic response lost");
      return { content_saved: true, deliveries: [{ change_id: 41, recipient: "viewer@example.test", status: "unknown" }] };
    }
    return { sharing_enabled: true, email_available: true, shares: [share] };
  }, { id: "folder-A", name: "Synthetic" });
  await page.el("shareFolderButton").click();
  const history = () => page.el("shareLinkList").querySelectorAll("details").find((entry) => entry.textContent.includes("分享內容變更與自選通知"));
  await clickByText(history(), "寄送所選變更通知");
  assert.equal(sends, 0, "no implicit recipients or selected changes");
  const choose = () => {
    history().querySelectorAll("input").find((input) => input.type === "checkbox").checked = true;
    history().querySelectorAll("input").find((input) => input.type === "text").value = "viewer@example.test";
  };
  choose();
  await clickByText(history(), "寄送所選變更通知");
  assert.equal(sends, 1);
  assert.ok(page.el("shareManagerStatus").textContent.includes("內容已保留"));
  assert.ok(page.el("shareManagerStatus").textContent.includes("結果不明"));
  assert.equal(history().querySelectorAll("img").length, 0, "history titles are text-only");
  fail = true;
  choose();
  await clickByText(history(), "寄送所選變更通知");
  assert.ok(page.el("shareManagerError").textContent.includes("分享內容不受影響"));
}

async function guestFolderLifecycle() {
  let opens = 0;
  let revoked = false;
  const requests = [];
  let videos = [{ id: "first", title: malicious }, { id: "second", title: "Second" }];
  const expiry = new Date(initialTime + 60000).toISOString();
  const folder = () => ({ title: malicious, videos, expires_at: expiry,
    changes: { revision: 42, added: 2, removed: 1, changed_at: new Date(initialTime).toISOString() } });
  const page = await guest({ async fetch(url, options) {
    requests.push({ url, ...options });
    if (url.endsWith("/info")) return response({ password_required: false, email_required: false });
    if (url.endsWith("/open")) { opens += 1; return response({ folder: folder() }); }
    if (revoked) return response({ error: "影片已移出分享" }, 410);
    if (url.endsWith("/videos")) return response({ folder: folder() });
    if (url.endsWith("/status")) return response({ active: true, expires_at: expiry });
    const id = url.split("/").at(-1);
    return response({ view: { title: id, media_url: `/s/external_token/videos/${id}/media`, caption_tracks: [], watermark: { enabled: true, text: "Authorized" }, expires_at: expiry } });
  } });
  assert.equal(page.el("shareFolder").hidden, false);
  assert.equal(page.el("sharePlayback").hidden, true);
  assert.equal(page.el("shareFolderTitle").children.length, 0, "folder titles are rendered as text");
  assert.ok(page.el("shareFolderChanges").textContent.includes("新增 2 部、移除 1 部"));
  assert.equal(page.el("shareFolderVideos").querySelectorAll("button").length, 2);
  await page.el("shareFolderVideos").querySelectorAll("button")[1].dispatch("click");
  await flush();
  assert.equal(page.el("sharedVideo").src, `${origin}/s/external_token/videos/second/media`);
  await page.fire("shareFullscreen");
  assert.equal(page.document.fullscreenElement, page.el("sharePlayerWrap"));
  await page.el("shareFolderVideos").querySelectorAll("button")[0].dispatch("click");
  await flush();
  assert.equal(page.el("sharedVideo").src, `${origin}/s/external_token/videos/first/media`);
  assert.equal(page.document.fullscreenElement, null, "switching clears prior fullscreen state");
  await page.interval(15000);
  assert.ok(requests.some((entry) => entry.url.endsWith("/videos/first/status")), "heartbeat is video-membership scoped");
  assert.equal(opens, 1, "switching videos never re-admits or recounts");
  videos = [{ id: "second", title: "Second" }];
  await page.fire("shareFolderRefresh");
  assert.equal(page.el("sharePlayback").hidden, true, "deselected playback is cleared on list refresh");
  assert.equal(page.el("sharedVideo").src, "");
  assert.equal(page.el("shareFolderVideos").querySelectorAll("button").length, 1);
  revoked = true;
  await page.interval(15000);
  assert.equal(page.el("shareFolder").hidden, true);
  assert.equal(page.el("shareFolderVideos").children.length, 0);
  assert.equal(page.el("shareRetry").hidden, false);
  assert.ok(requests.every((entry) => entry.url.startsWith("/s/external_token/") && !entry.url.includes("/api/")));
}

await guestFolderLifecycle();
await changeNotificationLifecycle();
await folderManagerLifecycle();
await managerLifecycle();
await managerIsolation();
if (!process.argv.includes("--owner-only")) {
  await guestCredentials();
  await guestOpenCounting();
  await guestAuthorization();
  await guestViewingControls();
  await guestSnapshotAuthorization();
}
console.log(`SHARING_FRONTEND_HARNESS_OK (${process.env.TZ}): manager folder subsets/pagination/PUT edits and repeatable links/copy/revoke/isolation; ${process.argv.includes("--owner-only") ? "owner-only" : "guest playback/settings/shortcuts/captions/watermarked snapshots/authorization/cleanup"}`);
