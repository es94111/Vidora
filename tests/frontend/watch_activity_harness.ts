import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const code = readFileSync("static/watch-activity.js", "utf8");
const flush = async () => { for (let i = 0; i < 40; i++) await Promise.resolve(); };

type WatchActivityTestHandler = () => void;
type WatchActivityTestPayload = {
  session_id: string;
  sequence: number;
  occurred_at: number;
  event: string;
  position: number;
  duration: number;
  watch_seconds: number;
};
type WatchActivityTestFetchOptions = {
  method?: string;
  body: string;
  credentials: string;
  keepalive: boolean;
  headers: Record<string, string>;
  signal: { addEventListener(type: string, listener: () => void): void };
};
type WatchActivityTestResponse = {
  ok: boolean;
  status: number;
  headers?: { get(name: string): string | null };
};
type WatchActivityTestReply = (url: string, options: WatchActivityTestFetchOptions) => Promise<WatchActivityTestResponse>;
type WatchActivityTestResolve = (response: WatchActivityTestResponse) => void;
type WatchActivityTestCall = { url: string; options: WatchActivityTestFetchOptions; payload: WatchActivityTestPayload };
type WatchActivityTestTimer = { fn: () => void; delay: number };
type WatchActivityTestTimeout = { fn: () => void; at: number };
type WatchActivityTestPlayer = Events & {
  paused: boolean;
  ended: boolean;
  seeking: boolean;
  readyState: number;
  currentTime: number;
  duration: number;
};
type WatchActivityTestTracker = {
  setSource(videoId: string | null, endpoint?: string | null): void;
  destroy(): void;
};
type WatchActivityTestFixture = {
  tracker: WatchActivityTestTracker;
  player: WatchActivityTestPlayer;
  window: Events;
  calls: WatchActivityTestCall[];
  timers: Map<number, WatchActivityTestTimer>;
  timeouts: Map<number, WatchActivityTestTimeout>;
  epoch: number;
  advance(ms: number): void;
  runTimeouts(ms: number): Promise<void>;
  reply(fn: WatchActivityTestReply): void;
  play(): Promise<void>;
  pause(): Promise<void>;
  tick(ms?: number): Promise<void>;
  end(): Promise<void>;
};

class Events {
  declare events: Map<string, WatchActivityTestHandler[]>;
  declare crypto: { randomUUID(): string };
  declare VidoraWatch: { create(options: { player: WatchActivityTestPlayer }): WatchActivityTestTracker };
  constructor() { this.events = new Map(); }
  addEventListener(name: string, fn: WatchActivityTestHandler) { this.events.set(name, [...this.events.get(name) || [], fn]); }
  removeEventListener(name: string, fn: WatchActivityTestHandler) { this.events.set(name, (this.events.get(name) || []).filter((item: WatchActivityTestHandler) => item !== fn)); }
  fire(name: string) { for (const fn of [...this.events.get(name) || []]) fn(); }
}
function fixture(): WatchActivityTestFixture {
  let clock = 0;
  let counter = 0;
  let intervalId = 0;
  let reply: WatchActivityTestReply = async () => ({ ok: true, status: 200 });
  const timers = new Map<number, WatchActivityTestTimer>();
  const timeouts = new Map<number, WatchActivityTestTimeout>();
  const epoch = Date.now();
  const calls: WatchActivityTestCall[] = [];
  const player = Object.assign(new Events(), { paused: true, ended: false, seeking: false, readyState: 4, currentTime: 0, duration: 120 });
  const window = new Events();
  window.crypto = { randomUUID: () => `watch-session-${++counter}` };
  Object.defineProperty(window, "localStorage", { get() { throw new Error("Telemetry must never persist share tokens or device identifiers"); } });
  const context = vm.createContext({
    window, performance: { now: () => clock }, console, AbortController,
    Date: class extends Date { static now() { return epoch + clock; } },
    setInterval(fn: () => void, delay: number) { const id = ++intervalId; timers.set(id, { fn, delay }); return id; },
    clearInterval(id: number) { timers.delete(id); },
    setTimeout(fn: () => void, delay: number) { const id = ++intervalId; timeouts.set(id, { fn, at: clock + delay }); return id; },
    clearTimeout(id: number) { timeouts.delete(id); },
    async fetch(url: string, options: WatchActivityTestFetchOptions) { calls.push({ url, options, payload: JSON.parse(options.body) as WatchActivityTestPayload }); return reply(url, options); },
  });
  vm.runInContext(code, context);
  const tracker = window.VidoraWatch.create({ player });
  return {
    tracker, player, window, calls, timers, timeouts, epoch,
    advance(ms: number) { clock += ms; },
    async runTimeouts(ms: number) {
      clock += ms;
      for (const [id, item] of [...timeouts]) if (item.at <= clock) { timeouts.delete(id); item.fn(); }
      await flush();
    },
    reply(fn: WatchActivityTestReply) { reply = fn; },
    async play() { player.paused = false; player.ended = false; player.fire("playing"); await flush(); },
    async pause() { player.paused = true; player.fire("pause"); await flush(); },
    async tick(ms = 15000) { clock += ms; for (const { fn } of [...timers.values()]) fn(); await flush(); },
    async end() { player.ended = true; player.paused = true; player.fire("ended"); await flush(); },
  };
}
const tests: Array<[string, () => Promise<void>]> = [];
function test(name: string, fn: () => Promise<void>) { tests.push([name, fn]); }
const payloads = (f: WatchActivityTestFixture): WatchActivityTestPayload[] => f.calls.map((call: WatchActivityTestCall) => call.payload);

test("only actual playback starts a session and sends the exact public contract", async () => {
  const f = fixture();
  f.tracker.setSource("video-1", "/api/videos/video-1/watch");
  f.player.fire("loadedmetadata"); f.player.fire("timeupdate"); await flush();
  assert.equal(f.calls.length, 0);
  await f.play();
  assert.deepEqual(f.calls[0].payload, { session_id: "watch-session-1", sequence: 0, occurred_at: f.epoch, event: "start", position: 0, duration: 120, watch_seconds: 0 });
  assert.equal(f.calls[0].url, "/api/videos/video-1/watch");
  assert.equal(f.calls[0].options.credentials, "same-origin");
  assert.equal(f.calls[0].options.keepalive, true);
  assert.equal(f.calls[0].options.headers["Content-Type"], "application/json");
  assert.equal([...f.timers.values()][0].delay, 15000);
  f.player.currentTime = 30;
  await f.tick();
  assert.equal(payloads(f).at(-1)!.watch_seconds, 15, "time is wall-clock playback, not timeline movement or playback speed");
  f.tracker.destroy();
});

test("pause, buffering and seeks do not add playback time; resume retains the same session", async () => {
  const f = fixture(); f.tracker.setSource("video-1", "/api/videos/video-1/watch");
  await f.play(); await f.tick();
  f.advance(3000); f.player.fire("waiting"); await flush();
  assert.equal(payloads(f).at(-1)!.event, "pause");
  assert.equal(payloads(f).at(-1)!.watch_seconds, 18);
  assert.equal(f.timers.size, 0);
  f.advance(20000); await f.play();
  assert.equal(payloads(f).at(-1)!.watch_seconds, 18);
  f.advance(2000); f.player.seeking = true; f.player.fire("seeking"); await flush();
  assert.equal(payloads(f).at(-1)!.watch_seconds, 20);
  f.advance(10000); f.player.currentTime = 100; f.player.seeking = false; f.player.fire("seeked"); await flush();
  assert.equal(payloads(f).at(-1)!.event, "seek", "seeked records a jump, not actual playback");
  assert.equal(payloads(f).at(-1)!.watch_seconds, 20);
  assert.equal(f.timers.size, 0, "seeking alone does not resume playback accounting");
  await f.play(); f.advance(2000); await f.pause();
  assert.equal(payloads(f).at(-1)!.watch_seconds, 22);
  const count = f.calls.length; f.advance(30000); await f.pause();
  assert.equal(f.calls.length, count, "duplicate pause does not create another event");
  await f.play(); assert.equal(payloads(f).at(-1)!.watch_seconds, 22);
  assert.deepEqual(new Set(payloads(f).map((item) => item.session_id)), new Set(["watch-session-1"]));
  f.tracker.destroy();
});

test("ended sessions and replays use different identifiers", async () => {
  const f = fixture(); f.tracker.setSource("video-1", "/api/videos/video-1/watch");
  await f.play(); f.advance(5000); await f.end();
  assert.equal(payloads(f).at(-1)!.event, "ended");
  assert.equal(payloads(f).at(-1)!.watch_seconds, 5);
  await f.play();
  assert.equal(payloads(f).at(-1)!.session_id, "watch-session-2");
  assert.equal(payloads(f).at(-1)!.watch_seconds, 0);
  f.tracker.destroy();
});

test("source changes flush the old video and never mix its time into the next video", async () => {
  const f = fixture(); f.tracker.setSource("video-1", "/s/grant/videos/video-1/watch");
  await f.play(); f.advance(5000); f.player.currentTime = 45;
  f.tracker.setSource("video-1", "/s/grant/videos/video-1/watch");
  assert.equal(f.calls.length, 1, "same-source refresh preserves the session");
  f.tracker.setSource("video-2", "/s/grant/videos/video-2/watch");
  f.player.currentTime = 0; await f.play();
  assert.equal(f.calls[1].url, "/s/grant/videos/video-1/watch");
  assert.equal(f.calls[1].payload.position, 45);
  assert.equal(f.calls[1].payload.watch_seconds, 5);
  assert.equal(f.calls[1].payload.event, "ended");
  assert.equal(f.calls[2].url, "/s/grant/videos/video-2/watch");
  assert.equal(f.calls[2].payload.watch_seconds, 0);
  f.tracker.setSource(null); await flush();
  const count = f.calls.length; await f.play(); await f.tick();
  assert.equal(f.calls.length, count, "a locked or cleared share stops reporting");
  f.tracker.destroy();
});

test("requests are serialized, including events captured while the start is pending", async () => {
  const f = fixture(); let resolve!: WatchActivityTestResolve;
  f.reply(() => new Promise<WatchActivityTestResponse>((done) => { resolve = done; }));
  f.tracker.setSource("video-1", "/s/token/watch"); await f.play();
  await f.tick(); f.advance(2000); await f.pause();
  assert.equal(f.calls.length, 1);
  f.reply(async () => ({ ok: true, status: 200 }));
  resolve({ ok: true, status: 200 }); await flush();
  assert.deepEqual(payloads(f).map((item) => [item.event, item.watch_seconds]), [["start", 0], ["heartbeat", 15], ["pause", 17]]);
  f.tracker.destroy();
});

test("revoked grants stop reporting without breaking playback or leaking into another source", async () => {
  const f = fixture(); f.reply(async () => ({ ok: false, status: 410 }));
  f.tracker.setSource("video-1", "/s/expired/watch"); await f.play();
  await f.tick(); f.advance(1000); await f.pause(); await f.play();
  assert.equal(f.calls.length, 1);
  assert.equal(f.player.paused, false);
  f.reply(async () => ({ ok: true, status: 200 }));
  f.tracker.setSource("video-2", "/s/new/watch"); await f.play();
  assert.equal(f.calls.length, 2);
  assert.equal(f.calls.at(-1)!.url, "/s/new/watch");
  f.tracker.destroy();
});

test("pagehide flushes accumulated playback and cleanup removes timers and listeners", async () => {
  const f = fixture(); f.tracker.setSource("video-1", "/api/videos/video-1/watch");
  await f.play(); f.advance(4500); f.window.fire("pagehide"); await flush();
  assert.equal(payloads(f).at(-1)!.event, "ended");
  assert.equal(payloads(f).at(-1)!.watch_seconds, 4.5);
  assert.equal(f.timers.size, 0);
  f.tracker.destroy();
  const count = f.calls.length; await f.play();
  assert.equal(f.calls.length, count);
  assert.ok([...f.player.events.values()].every((items) => items.length === 0));
});

test("long-running sessions rotate before the server's 24-hour limit", async () => {
  const f = fixture(); f.tracker.setSource("video-1", "/s/token/watch");
  await f.play(); await f.tick(23 * 60 * 60 * 1000);
  assert.deepEqual(payloads(f).map((item) => item.event), ["start", "ended", "start"]);
  assert.equal(payloads(f).at(-1)!.session_id, "watch-session-2");
  assert.equal(payloads(f).at(-1)!.watch_seconds, 0);
  f.tracker.destroy();
});

test("metadata readiness defers delivery without losing the initial playback or disabling the source", async () => {
  const f = fixture();
  f.player.currentTime = NaN; f.player.duration = Infinity;
  f.tracker.setSource("video-1", "/s/token/watch"); await f.play();
  f.advance(1000); await f.pause();
  assert.equal(f.calls.length, 0, "unknown duration must not produce a 400 and disable telemetry");
  f.player.duration = 120; f.player.fire("loadedmetadata"); await flush();
  assert.deepEqual(payloads(f).map((item) => [item.event, item.watch_seconds]), [["start", 0], ["pause", 1]]);
  assert.equal(f.calls[0].payload.position, 0);
  assert.ok(payloads(f).every((item) => item.duration === 120));
  await f.play(); await f.tick();
  assert.equal(payloads(f).at(-1)!.watch_seconds, 16);
  f.tracker.destroy();
});

test("a lost start is retried identically before later events on reconnection", async () => {
  const f = fixture(); f.reply(async () => { throw new Error("lost start response"); });
  f.tracker.setSource("video-1", "/s/token/watch"); await f.play();
  await f.tick(); f.advance(5000); await f.pause();
  assert.equal(f.calls.length, 1);
  f.reply(async () => ({ ok: true, status: 200 }));
  f.window.fire("online"); await flush();
  assert.deepEqual(payloads(f)[0], payloads(f)[1], "retry preserves its event identity, timestamp and zero baseline");
  assert.deepEqual(payloads(f).slice(1).map((item) => [item.sequence, item.event, item.watch_seconds, item.occurred_at - f.epoch]),
    [[0, "start", 0, 0], [1, "heartbeat", 15, 15000], [2, "pause", 20, 20000]]);
  assert.equal(f.timeouts.size, 0);
  f.tracker.destroy();
});

test("temporary server errors and rate limits retry with backoff, not permanent disabling", async () => {
  const f = fixture(); let attempt = 0;
  f.reply(async () => ++attempt === 1 ? { ok: false, status: 503 } : attempt === 2
    ? { ok: false, status: 429, headers: { get: () => "3" } } : { ok: true, status: 200 });
  f.tracker.setSource("video-1", "/s/token/watch"); await f.play();
  await f.runTimeouts(999); assert.equal(f.calls.length, 1);
  await f.runTimeouts(1); assert.equal(f.calls.length, 2);
  await f.runTimeouts(2999); assert.equal(f.calls.length, 2);
  await f.runTimeouts(1); assert.equal(f.calls.length, 3);
  assert.deepEqual(payloads(f)[0], payloads(f)[2]);
  await f.tick(); assert.equal(payloads(f).at(-1)!.event, "heartbeat");
  f.tracker.destroy();
});

test("a hung fetch times out and recovers rather than blocking its queue forever", async () => {
  const f = fixture();
  f.reply((_url: string, options: WatchActivityTestFetchOptions) => new Promise<WatchActivityTestResponse>((_resolve, reject) => options.signal.addEventListener("abort", () => reject(new Error("timeout")))));
  f.tracker.setSource("video-1", "/s/token/watch"); await f.play();
  await f.runTimeouts(10000);
  f.reply(async () => ({ ok: true, status: 200 }));
  await f.runTimeouts(1000);
  assert.equal(f.calls.length, 2);
  assert.deepEqual(payloads(f)[0], payloads(f)[1]);
  f.tracker.destroy();
});

test("an expired session rotates without permanently disabling a playable source", async () => {
  const f = fixture(); let attempt = 0;
  f.reply(async () => ({ ok: ++attempt > 1, status: attempt === 1 ? 409 : 200 }));
  f.tracker.setSource("video-1", "/s/token/watch"); await f.play();
  await f.runTimeouts(1000);
  assert.equal(f.calls.length, 2);
  assert.equal(payloads(f).at(-1)!.session_id, "watch-session-2");
  assert.equal(payloads(f).at(-1)!.sequence, 0);
  await f.tick(); assert.equal(payloads(f).at(-1)!.watch_seconds, 15);
  f.tracker.destroy();
});

test("an invalid event response can recover with a fresh zero-baseline session", async () => {
  const f = fixture(); let attempt = 0;
  f.reply(async () => ({ ok: ++attempt > 1, status: attempt === 1 ? 400 : 200 }));
  f.tracker.setSource("video-1", "/s/token/watch"); await f.play();
  await f.runTimeouts(1000);
  assert.equal(f.calls.length, 2);
  assert.equal(payloads(f).at(-1)!.session_id, "watch-session-2");
  assert.equal(payloads(f).at(-1)!.watch_seconds, 0);
  f.tracker.destroy();
});

test("a failing old source cannot block reporting for a new video", async () => {
  const f = fixture();   f.reply(async (url: string) => { if (url.includes("old")) throw new Error("offline"); return { ok: true, status: 200 }; });
  f.tracker.setSource("video-1", "/s/old/watch"); await f.play(); f.advance(2000);
  f.tracker.setSource("video-2", "/s/new/watch"); await f.play();
  assert.equal(f.calls.at(-1)!.url, "/s/new/watch");
  assert.equal(payloads(f).at(-1)!.watch_seconds, 0);
  f.tracker.destroy();
  await flush();
  assert.equal(f.timeouts.size, 0, "destroy does not leave backoff timers running");
});

test("BFCache restoration resumes with a fresh session", async () => {
  const f = fixture(); f.tracker.setSource("video-1", "/s/token/watch");
  await f.play(); f.advance(2000); f.window.fire("pagehide"); await flush();
  f.window.fire("pageshow"); await flush();
  assert.deepEqual(payloads(f).map((item) => item.event), ["start", "ended", "start"]);
  assert.equal(payloads(f).at(-1)!.session_id, "watch-session-2");
  f.tracker.destroy();
});

for (const [name, fn] of tests) { await fn(); console.log(`PASS ${name}`); }
console.log(`WATCH_ACTIVITY_HARNESS_OK ${tests.length}`);
