import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";

const source = readFileSync(new URL("../../static/home.js", import.meta.url), "utf8");
const noPrivateAccess = () => { throw new Error("the public homepage must not access private data or media"); };

// ---------- legacy #video=<uuid> links ----------
const videoId = "abcdef01-2345-4678-9012-abcdef012345";
for (const [hash, expected] of [
  ["", []],
  ["#main", []],
  ["#features", []],
  ["#how-it-works", []],
  ["#privacy", []],
  ["#video=invalid", []],
  [`#video=${"-".repeat(36)}`, []],
  [`#VIDEO=${videoId}`, []],
  [`#video=${videoId}&autoplay=1`, []],
  [`#video=${videoId}`, [`/workspace#video=${videoId}`]],
  [`#video=${videoId.toUpperCase()}`, [`/workspace#video=${videoId.toUpperCase()}`]],
]) {
  const replacements: string[] = [];
  const window = { location: { hash, replace: (url: string) => replacements.push(url) }, fetch: noPrivateAccess };
  Object.defineProperty(window, "localStorage", { get: noPrivateAccess });
  runInNewContext(source, { window, fetch: noPrivateAccess }, { filename: "home.js" });
  assert.deepEqual(replacements, expected, `unexpected navigation for ${JSON.stringify(hash)}`);
}

// ---------- the lesson frame follows the pointer ----------
// Same frames as the Vue scene maths (tests/vue/features/home-scene-math.test.ts), so the two
// shells show the same clock and chapter for the same pointer position.
interface SceneFrame { progress: number; clock: string; chapter: number }
const scene = JSON.parse(readFileSync(new URL("./fixtures/home-scene.json", import.meta.url), "utf8")) as { frames: SceneFrame[] };
const STAGE_WIDTH = 1000;
const STAGE_HEIGHT = 600;

type Listener = (event: { pointerType?: string; clientX?: number; clientY?: number }) => void;

class FakeTarget {
  listeners = new Map<string, Listener[]>();
  addEventListener(type: string, listener: Listener): void {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }
  removeEventListener(type: string, listener: Listener): void {
    this.listeners.set(type, (this.listeners.get(type) ?? []).filter((item) => item !== listener));
  }
  emit(type: string, event: Parameters<Listener>[0]): void {
    for (const listener of this.listeners.get(type) ?? []) listener(event);
  }
}

function runScene(reducedMotion: boolean) {
  const attributes = new Map<string, string>([["data-home-stage", ""], ["data-chapter", "2"]]);
  const properties = new Map<string, string>();
  const clock = { textContent: "09:20" };
  // The light rests at 68% / 34% of the 1000 × 600 stage (the stylesheet's job in a browser).
  const halo = { offsetLeft: 680, offsetTop: 204, offsetWidth: 0, offsetHeight: 0 };
  const root = new FakeTarget();
  const document = {
    documentElement: root,
    querySelector: (selector: string) => (selector === "[data-home-stage]" ? stage : null),
  };
  const stage = {
    ownerDocument: document,
    style: {
      setProperty: (name: string, value: string) => void properties.set(name, value),
      removeProperty: (name: string) => void properties.delete(name),
    },
    getAttribute: (name: string) => attributes.get(name) ?? null,
    setAttribute: (name: string, value: string) => void attributes.set(name, value),
    removeAttribute: (name: string) => void attributes.delete(name),
    querySelector: (selector: string) =>
      selector === "[data-home-clock]" ? clock : selector === "[data-home-halo]" ? halo : null,
    getBoundingClientRect: () => ({ left: 0, top: 0, width: STAGE_WIDTH, height: STAGE_HEIGHT }),
  };
  const motion = Object.assign(new FakeTarget(), { matches: reducedMotion });
  const frames = new Map<number, (time: number) => void>();
  let nextFrame = 1;
  let time = 1000;
  const window = Object.assign(new FakeTarget(), {
    location: { hash: "", replace: noPrivateAccess },
    fetch: noPrivateAccess,
    matchMedia: (query: string) => {
      assert.equal(query, "(prefers-reduced-motion: reduce)");
      return motion;
    },
    requestAnimationFrame: (callback: (time: number) => void) => {
      frames.set(nextFrame, callback);
      return nextFrame++;
    },
    cancelAnimationFrame: (handle: number) => void frames.delete(handle),
  });
  Object.defineProperty(window, "localStorage", { get: noPrivateAccess });
  runInNewContext(source, { window, document, fetch: noPrivateAccess }, { filename: "home.js" });

  const settle = () => {
    for (let count = 0; frames.size > 0; count += 1) {
      assert.ok(count < 600, "the animation loop must stop once everything has settled");
      const due = [...frames.values()];
      frames.clear();
      time += 1000 / 60;
      for (const callback of due) callback(time);
    }
  };
  const move = (clientX: number) => window.emit("pointermove", { pointerType: "mouse", clientX, clientY: 300 });
  const touch = (clientX: number) => window.emit("pointermove", { pointerType: "touch", clientX, clientY: 300 });
  return { attributes, properties, clock, motion, window, root, frames, settle, move, touch };
}

const page = runScene(false);
assert.equal(page.attributes.get("data-scene"), "on", "the scene must start for a visitor who allows motion");
assert.equal(page.frames.size, 0, "nothing may animate before the pointer moves");
// The first and the last pixel of the stage are the start and the end of the lesson (00:00 … 18:40).
for (const frame of scene.frames) {
  page.move(frame.progress * (STAGE_WIDTH - 1));
  page.settle();
  assert.equal(page.clock.textContent, frame.clock, `clock at progress ${frame.progress}`);
  assert.equal(page.attributes.get("data-chapter"), String(frame.chapter), `chapter at progress ${frame.progress}`);
}
page.touch(900);
assert.equal(page.frames.size, 0, "touch must not move the scene");
page.window.emit("blur", {});
page.settle();
assert.equal(page.attributes.get("data-chapter"), "2", "losing focus must return to the resting chapter");
assert.equal(page.clock.textContent, "09:20");
assert.equal(page.properties.get("--home-t"), "0.5000");
page.move(100);
page.settle();
page.root.emit("pointerleave", {});
page.settle();
assert.equal(page.properties.get("--home-px"), "0.0000", "leaving the page must return to the resting frame");
page.move(950);
page.motion.matches = true;
page.motion.emit("change", {});
assert.equal(page.frames.size, 0, "switching on reduced motion must stop the animation at once");
assert.equal(page.attributes.has("data-scene"), false);
assert.equal(page.properties.size, 0, "reduced motion must hand the stage back to the stylesheet defaults");
assert.equal(page.attributes.get("data-chapter"), "2");
assert.equal(page.clock.textContent, "09:20");

const still = runScene(true);
still.move(900);
assert.equal(still.frames.size, 0, "reduced motion must keep the resting frame");
assert.equal(still.attributes.has("data-scene"), false);
assert.equal(still.clock.textContent, "09:20");

console.log("HOME_HARNESS_OK");
