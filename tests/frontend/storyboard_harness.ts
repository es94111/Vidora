import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";
import { setTimeout as delay } from "node:timers/promises";

class Element {
  [key: string]: any;
  constructor(tag: any) {
    this.tagName = tag.toUpperCase();
    this.children = [];
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.value = "";
    this.disabled = false;
    this.hidden = false;
    this.className = "";
    this.style = {};
    this.classList = {
      contains: (name: any) => this.className.split(/\s+/).includes(name),
      toggle: (name: any, enabled: any) => {
        const names = new Set(this.className.split(/\s+/).filter(Boolean));
        if (enabled ?? !names.has(name)) names.add(name);
        else names.delete(name);
        this.className = [...names].join(" ");
      },
    };
  }
  set textContent(value: any) { this.ownText = String(value); this.children = []; }
  get textContent() { return (this.ownText || "") + this.children.map((child: any) => child.textContent).join(""); }
  append(...children: any[]) { this.children.push(...children); }
  replaceChildren(...children: any[]) {
    this.children = [];
    this.ownText = "";
    this.append(...children);
  }
  setAttribute(key: any, value: any) { this.attributes[key] = String(value); }
  getAttribute(key: any) { return this.attributes[key] ?? null; }
  removeAttribute(key: any) { delete this.attributes[key]; }
  addEventListener(name: any, callback: any) { (this.listeners[name] ||= []).push(callback); }
  removeEventListener(name: any, callback: any) {
    this.listeners[name] = (this.listeners[name] || []).filter((item: any) => item !== callback);
  }
  querySelectorAll(selector: any) {
    const result: any[] = [];
    const walk = (root: any) => root.children.forEach((child: any) => {
      if (selector.startsWith(".") ? child.classList.contains(selector.slice(1)) : child.tagName === selector.toUpperCase()) result.push(child);
      walk(child);
    });
    walk(this);
    return result;
  }
  querySelector(selector: any) { return this.querySelectorAll(selector)[0] || null; }
  getBoundingClientRect() { return { width: 600, height: 30, left: 100, top: 0 }; }
  async dispatch(name: any, properties = {}) {
    if (this.disabled) return;
    for (const handler of [...(this.listeners[name] || [])]) await handler({ preventDefault() {}, ...properties });
    await Promise.resolve();
  }
}

const BOARD = {
  state: "ready", url: "/media/A/storyboards/" + "a".repeat(64) + ".jpg",
  cols: 10, rows: 10, frames: 100, tile_width: 160, tile_height: 90,
  duration_ms: 60000, status_url: "/api/videos/A/storyboards", retry_after: 0,
};

function runtime({ board, boardFactory = () => board, fetch }: any = {}) {
  const player = new Element("video");
  Object.assign(player, {
    currentTime: 0, duration: 60, readyState: 4, src: "/media/A", controls: true,
    volume: 1, playbackRate: 1, muted: false, paused: true, playCount: 0,
    async play(this: any) { this.playCount += 1; this.paused = false; await this.dispatch("play"); },
    pause() { this.paused = true; },
  });
  const stage = new Element("div");
  stage.append(player);
  const document = {
    createElement: (tag: any) => new Element(tag),
    createElementNS: (_ns: any, tag: any) => new Element(tag),
    addEventListener: () => {},
    fullscreenElement: null,
  };
  const timers = new Map();
  let timerId = 0;
  const context = createContext({
    document, console,
    setTimeout: (callback: any, ms: any) => { timers.set(++timerId, { callback, ms }); return timerId; },
    clearTimeout: (id: any) => timers.delete(id),
  });
  context.window = context;
  runInContext(readFileSync(new URL("../../static/player-controls.js", import.meta.url), "utf8"), context);
  const fetches: any[] = [];
  const playerControls = context.VidoraPlayerControls.create({
    player, container: stage,
    storyboards: () => (boardFactory === null ? null : boardFactory()),
    fetchStoryboard: fetch === null ? undefined : async (url: any) => {
      fetches.push(url);
      return typeof fetch === "function" ? await fetch(url) : { storyboard: BOARD };
    },
  });
  const control = (selector: any) => stage.querySelector(selector);
  return {
    stage, player, control, fetches, timers, playerControls,
    preview: () => control(".player-seek-preview"),
    frame: () => control(".player-seek-frame"),
    seek: () => control(".player-seek"),
    timeline: () => control(".player-timeline"),
    async tick() {
      const [id, entry] = [...timers][0] || [];
      assert.ok(entry, "Expected storyboard polling timer");
      timers.delete(id);
      await entry.callback();
      await delay(1);
    },
  };
}

// Hovering a video with a ready sprite shows the mapped frame and time.
{
  const page = runtime({ board: BOARD });
  await page.timeline().dispatch("pointermove", { clientX: 100 });
  const preview = page.preview();
  assert.equal(preview.hidden, false);
  assert.equal(preview.classList.contains("has-frame"), true);
  const frame = page.frame();
  assert.equal(frame.hidden, false);
  assert.deepEqual(frame.style, {
    backgroundImage: `url("${BOARD.url}")`,
    backgroundSize: "1000% 1000%",
    backgroundPosition: "0% 0%",
  });
  assert.ok(preview.textContent.includes("0:00"), preview.textContent);
  // Half-way hover lands on frame 50 (row 5, col 0 → 55.55…%).
  await page.timeline().dispatch("pointermove", { clientX: 400 });
  assert.equal(frame.style.backgroundPosition, "0% 55.55555555555556%");
  await page.timeline().dispatch("pointerleave");
  assert.equal(preview.hidden, true);
  assert.equal(frame.hidden, false, "Sprite state survives leaving; tooltip visibility does not");
  // The last frame maps to the final column at the very end.
  await page.timeline().dispatch("pointermove", { clientX: 700 });
  assert.equal(frame.style.backgroundPosition, "100% 100%");
}

// Without a storyboard the preview stays text-only.
{
  const page = runtime({ board: null });
  await page.timeline().dispatch("pointermove", { clientX: 400 });
  assert.equal(page.preview().hidden, false);
  assert.equal(page.preview().classList.contains("has-frame"), false);
  assert.equal(page.frame().hidden, true);
  assert.match(page.preview().textContent, /^0:30$/);
}

// An unsupported storyboard never fetches and never shows a frame.
{
  const page = runtime({ board: { state: "unsupported", retry_after: 0, status_url: "/api/videos/A/storyboards" } });
  assert.equal(page.timers.size, 0, "Unsupported boards stop polling");
  assert.equal(page.fetches.length, 0);
  await page.timeline().dispatch("pointermove", { clientX: 400 });
  assert.equal(page.frame().hidden, true);
}

// A pending storyboard is polled until it becomes ready, then renders frames.
{
  const pending = { state: "preparing", retry_after: 5, status_url: BOARD.status_url };
  let calls = 0;
  const page = runtime({
    boardFactory: () => pending,
    fetch: async () => {
      calls += 1;
      return { storyboard: calls >= 1 ? BOARD : pending };
    },
  });
  assert.equal(page.frame().hidden, true);
  assert.ok([...page.timers.values()].some((entry) => entry.ms === 5000), `Expected scheduling: ${calls}`);
  await page.tick();
  assert.equal(page.timers.size, 0, "A ready board stops polling");
  calls = 0;
  await page.timeline().dispatch("pointermove", { clientX: 400 });
  const frame = page.frame();
  assert.equal(frame.hidden, false);
  assert.deepEqual(frame.style, {
    backgroundImage: `url("${BOARD.url}")`,
    backgroundSize: "1000% 1000%",
    backgroundPosition: "0% 55.55555555555556%",
  });
}

// A host refresh that only knows a stale idle payload keeps the poll progress.
{
  const idle = { state: "idle", retry_after: 0, status_url: BOARD.status_url };
  let hosted = idle;
  const page = runtime({ boardFactory: () => hosted });
  hosted = BOARD;
  page.playerControls.sync();
  await page.timeline().dispatch("pointermove", { clientX: 400 });
  assert.equal(page.frame().hidden, false);
  assert.equal(page.frame().style.backgroundImage, `url("${BOARD.url}")`);
}

// A different video resets the board so an old sprite is never shown.
{
  const first = BOARD;
  const second = { ...BOARD, url: "/media/B/storyboards/" + "b".repeat(64) + ".jpg",
    status_url: "/api/videos/B/storyboards", duration_ms: 30000 };
  let hosted = first;
  const page = runtime({ boardFactory: () => hosted, fetch: async (url: any) => ({ storyboard: url === first.status_url ? first : second }) });
  await page.timeline().dispatch("pointermove", { clientX: 400 });
  assert.equal(page.frame().hidden, false);
  hosted = second;
  page.playerControls.sync();
  assert.equal(page.frame().hidden, true, "Switching videos hides the old sprite frame");
  await page.timeline().dispatch("pointermove", { clientX: 400 });
  assert.equal(page.frame().hidden, false);
  assert.equal(page.frame().style.backgroundImage, `url("${second.url}")`);
}

console.log("Storyboard hover preview runtime: all checks passed");