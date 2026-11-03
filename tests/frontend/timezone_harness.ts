import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const source = readFileSync(new URL("../../static/timezone.js", import.meta.url), "utf8");

type TimezoneTestNode = { dataset: Record<string, string>; textContent: string };
type TimezoneTestStorage = {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
};
type TimezoneTestApi = {
  zone(): string;
  format(value: string | null, options?: { dateOnly?: boolean }): string;
  localInput(value: string): string;
  fromLocal(value: string): string | null;
  daily(value: string, reverse?: boolean): string;
  watch(node: TimezoneTestNode, render: () => void): void;
  set(zone: string): void;
};
type TimezoneTestWindow = EventTarget & {
  VidoraTime: TimezoneTestApi;
  localStorage: TimezoneTestStorage;
};
type TimezoneTestSetup = {
  time: TimezoneTestApi;
  window: TimezoneTestWindow;
  storage: Map<string, string>;
  nodes: TimezoneTestNode[];
};

function setup(initial?: string | null, unavailable: boolean = false): TimezoneTestSetup {
  const storage = new Map<string, string>(initial ? [["vidora.timezone", initial]] : []);
  const window = new EventTarget() as TimezoneTestWindow;
  const nodes: TimezoneTestNode[] = [];
  const document = { readyState: "loading", addEventListener() {}, querySelectorAll(selector: string) { return selector === "[data-timezone-aware]" ? nodes : []; } };
  const localStorage: TimezoneTestStorage = {
    getItem(key: string) { if (unavailable) throw Error("blocked"); return storage.get(key) ?? null; },
    setItem(key: string, value: string) { if (unavailable) throw Error("blocked"); storage.set(key, value); },
  };
  window.localStorage = localStorage;
  vm.runInNewContext(source, { window, document, localStorage, Intl, Date, CustomEvent });
  return { time: window.VidoraTime, window, storage, nodes };
}
const { time, window, storage, nodes } = setup();
assert.equal(time.zone(), "Asia/Taipei");
assert.equal(time.format("2026-06-15 20:30:00"), "2026/06/16 04:30:00");
assert.equal(time.format("2026-06-15T20:30:00Z", { dateOnly: true }), "2026/06/16");
assert.equal(time.format("2026-06-16T04:30:00+08:00"), "2026/06/16 04:30:00");
assert.equal(time.localInput("2026-06-15T20:30:27Z"), "2026-06-16T04:30:27");
assert.equal(time.fromLocal("2026-06-16T04:30"), "2026-06-15T20:30:00.000Z");
assert.equal(time.fromLocal("2026-06-16T04:30:27"), "2026-06-15T20:30:27.000Z");
assert.equal(time.daily("20:30"), "04:30");
assert.equal(time.daily("04:30", true), "20:30");
assert.equal(time.daily("99:00"), "");
assert.equal(time.format("not a time"), "—");
assert.equal(time.format(null), "—");
assert.equal(time.fromLocal(""), null);
for (const input of ["2026-02-30T05:00", "2026-01-01T24:00", "garbage", "2026-01-01T01:00Z"]) assert.throws(() => time.fromLocal(input));
const node = { dataset: {}, textContent: "" };
nodes.push(node);
time.watch(node, () => { node.textContent = time.format("2026-06-15T20:30:00Z"); });
let changes = 0;
window.addEventListener("vidora:timezone-change", () => { changes++; });
time.set("UTC");
assert.equal(node.textContent, "2026/06/15 20:30:00");
assert.equal(changes, 1);
assert.equal(storage.get("vidora.timezone"), "UTC");
assert.equal(time.localInput("2026-06-15T20:30:27Z"), "2026-06-15T20:30:27");
assert.equal(time.fromLocal("2026-06-15T20:30"), "2026-06-15T20:30:00.000Z");
assert.equal(time.daily("20:30"), "20:30");
assert.equal(setup("UTC").time.zone(), "UTC");
assert.equal(setup("unsupported").time.zone(), "Asia/Taipei");
const cancel = (event: Event) => event.preventDefault();
window.addEventListener("vidora:timezone-beforechange", cancel);
time.set("Asia/Taipei");
assert.equal(time.zone(), "UTC");
assert.equal(changes, 1);
window.removeEventListener("vidora:timezone-beforechange", cancel);
time.set("not a zone");
assert.equal(time.zone(), "UTC");
const event = new Event("storage");
Object.assign(event, { key: "vidora.timezone", newValue: "Asia/Taipei" });
window.dispatchEvent(event);
assert.equal(time.zone(), "Asia/Taipei");
assert.equal(node.textContent, "2026/06/16 04:30:00");
const blocked = setup(null, true).time;
assert.equal(blocked.zone(), "Asia/Taipei");
blocked.set("UTC");
assert.equal(blocked.zone(), "UTC");
console.log("Timezone conversion, persistence, live updates, and edit guard passed.");
