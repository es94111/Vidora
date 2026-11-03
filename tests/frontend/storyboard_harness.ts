import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";
import { setTimeout as delay } from "node:timers/promises";

type StoryboardTestClassList = {
  contains(name: string): boolean;
  toggle(name: string, enabled?: boolean): void;
};
type StoryboardTestEventProperties = { clientX?: number };
type StoryboardTestEvent = { preventDefault(): void; clientX?: number };
type StoryboardTestHandler = (event: StoryboardTestEvent) => void | Promise<void>;

class Element {
  declare tagName: string;
  declare children: Element[];
  declare dataset: Record<string, string | undefined>;
  declare attributes: Record<string, string>;
  declare listeners: Record<string, StoryboardTestHandler[]>;
  declare value: string;
  declare disabled: boolean;
  declare hidden: boolean;
  declare className: string;
  declare style: Record<string, string>;
  declare classList: StoryboardTestClassList;
  declare ownText: string;
  declare currentTime: number;
  declare duration: number;
  declare readyState: number;
  declare src: string;
  declare controls: boolean;
  declare volume: number;
  declare playbackRate: number;
  declare muted: boolean;
  declare paused: boolean;
  declare playCount: number;
  constructor(tag: string) {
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
      contains: (name: string) => this.className.split(/\s+/).includes(name),
      toggle: (name: string, enabled?: boolean) => {
        const names = new Set(this.className.split(/\s+/).filter(Boolean));
        if (enabled ?? !names.has(name)) names.add(name);
        else names.delete(name);
        this.className = [...names].join(" ");
      },
    };
  }
  set textContent(value: string) { this.ownText = String(value); this.children = []; }
  get textContent() { return (this.ownText || "") + this.children.map((child: Element) => child.textContent).join(""); }
  append(...children: Element[]) { this.children.push(...children); }
  replaceChildren(...children: Element[]) {
    this.children = [];
    this.ownText = "";
    this.append(...children);
  }
  setAttribute(key: string, value: string) { this.attributes[key] = String(value); }
  getAttribute(key: string) { return this.attributes[key] ?? null; }
  removeAttribute(key: string) { delete this.attributes[key]; }
  addEventListener(name: string, callback: StoryboardTestHandler) { (this.listeners[name] ||= []).push(callback); }
  removeEventListener(name: string, callback: StoryboardTestHandler) {
    this.listeners[name] = (this.listeners[name] || []).filter((item: StoryboardTestHandler) => item !== callback);
  }
  querySelectorAll(selector: string) {
    const result: Element[] = [];
    const walk = (root: Element) => root.children.forEach((child: Element) => {
      if (selector.startsWith(".") ? child.classList.contains(selector.slice(1)) : child.tagName === selector.toUpperCase()) result.push(child);
      walk(child);
    });
    walk(this);
    return result;
  }
  querySelector(selector: string) { return this.querySelectorAll(selector)[0] || null; }
  getBoundingClientRect() { return { width: 600, height: 30, left: 100, top: 0 }; }
  async dispatch(name: string, properties: StoryboardTestEventProperties = {}) {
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

type StoryboardTestBoard = {
  state: string;
  retry_after: number;
  status_url: string;
  url?: string;
  cols?: number;
  rows?: number;
  frames?: number;
  tile_width?: number;
  tile_height?: number;
  duration_ms?: number;
};
type StoryboardTestFetchResult = { storyboard: StoryboardTestBoard };
type StoryboardTestRuntimeOptions = {
  board?: StoryboardTestBoard | null;
  boardFactory?: (() => StoryboardTestBoard | null) | null;
  fetch?: ((url: string) => Promise<StoryboardTestFetchResult>) | null;
};
type StoryboardTestTimer = { callback: () => void | Promise<void>; ms: number };
type StoryboardTestPlayerOptions = {
  player: Element;
  container: Element;
  storyboards: () => StoryboardTestBoard | null;
  fetchStoryboard?: (url: string) => Promise<StoryboardTestFetchResult>;
};
type StoryboardTestPlayerControls = { sync(): void };
type StoryboardTestDocument = {
  createElement(tag: string): Element;
  createElementNS(ns: string, tag: string): Element;
  addEventListener(): void;
  fullscreenElement: Element | null;
};
type StoryboardTestSandbox = {
  window: StoryboardTestSandbox;
  document: StoryboardTestDocument;
  VidoraPlayerControls: { create(options: StoryboardTestPlayerOptions): StoryboardTestPlayerControls };
};
type StoryboardTestRuntime = {
  stage: Element;
  player: Element;
  control(selector: string): Element;
  fetches: string[];
  timers: Map<number, StoryboardTestTimer>;
  playerControls: StoryboardTestPlayerControls;
  preview(): Element;
  frame(): Element;
  seek(): Element;
  timeline(): Element;
  tick(): Promise<void>;
};

function runtime({ board, boardFactory = () => board as StoryboardTestBoard | null, fetch }: StoryboardTestRuntimeOptions = {}): StoryboardTestRuntime {
  const player = new Element("video");
  Object.assign(player, {
    currentTime: 0, duration: 60, readyState: 4, src: "/media/A", controls: true,
    volume: 1, playbackRate: 1, muted: false, paused: true, playCount: 0,
    async play(this: Element) { this.playCount += 1; this.paused = false; await this.dispatch("play"); },
    pause() { this.paused = true; },
  });
  const stage = new Element("div");
  stage.append(player);
  const document: StoryboardTestDocument = {
    createElement: (tag: string) => new Element(tag),
    createElementNS: (_ns: string, tag: string) => new Element(tag),
    addEventListener: () => {},
    fullscreenElement: null,
  };
  const timers = new Map<number, StoryboardTestTimer>();
  let timerId = 0;
  const context = createContext({
    document, console,
    setTimeout: (callback: () => void | Promise<void>, ms: number) => { timers.set(++timerId, { callback, ms }); return timerId; },
    clearTimeout: (id: number) => timers.delete(id),
  }) as StoryboardTestSandbox;
  context.window = context;
  runInContext(readFileSync(new URL("../../static/player-controls.js", import.meta.url), "utf8"), context);
  const fetches: string[] = [];
  const playerControls = context.VidoraPlayerControls.create({
    player, container: stage,
    storyboards: () => (boardFactory === null ? null : boardFactory()),
    fetchStoryboard: fetch === null ? undefined : async (url: string) => {
      fetches.push(url);
      return typeof fetch === "function" ? await fetch(url) : { storyboard: BOARD };
    },
  });
  const control = (selector: string) => stage.querySelector(selector)!;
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
  const page = runtime({ boardFactory: () => hosted, fetch: async (url: string) => ({ storyboard: url === first.status_url ? first : second }) });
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