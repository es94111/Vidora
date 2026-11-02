import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import { createContext, runInContext } from "node:vm";

// Reuse the existing dependency-free DOM fixtures without running unrelated scenarios.
const fixturesUrl = new URL("./sharing_harness.ts", import.meta.url);
const rawPrelude = readFileSync(fixturesUrl, "utf8").split("\nawait changeNotificationLifecycle();")[0]
  .replace(/^import .*;\n/gm, "").replaceAll("import.meta.url", JSON.stringify(fixturesUrl.href));
const emitWarning = process.emitWarning;
process.emitWarning = ((...args: any[]) => { if (String(args[0]).includes("stripTypeScriptTypes")) return; return (emitWarning as any)(...args); }) as any;
const fixtures = stripTypeScriptTypes(rawPrelude);
process.emitWarning = emitWarning;
const fixtureContext = createContext({ assert, readFileSync, createContext, runInContext, process,
  URL, URLSearchParams, Intl, AbortController, console, Blob, queueMicrotask, setImmediate });
runInContext(fixtures, fixtureContext, { filename: "sharing-fixtures.mjs" });
const { guest, guestServer, readyVideo, response } = runInContext("({ guest, guestServer, readyVideo, response })", fixtureContext);

{
  const server = guestServer({ expiry: null });
  let offline = false;
  const page = await guest({ fetch: (url: any, options: any) => {
    if (offline && url.endsWith("/status")) throw new TypeError("Connection refused");
    return server.fetch(url, options);
  } });
  const player = await readyVideo(page);
  player.currentTime = 78.25; player.playbackRate = 1.75; player.paused = false;
  const src = player.src, loads = player.loadCount, track = player.querySelector("track");
  for (const failure of [503, 502, 429, 408]) {
    server.setStatus(failure); await page.interval(15000);
    assert.equal(player.src, src); assert.equal(player.currentTime, 78.25);
    assert.equal(player.playbackRate, 1.75); assert.equal(player.paused, false);
    assert.equal(player.loadCount, loads); assert.equal(player.querySelector("track"), track);
    assert.equal(page.el("sharePlayback").hidden, false);
    assert.match(page.el("shareStatus").textContent, /正在等待重新連線/);
  }
  offline = true; await page.interval(15000);
  assert.equal(player.src, src); assert.equal(player.currentTime, 78.25);
  offline = false; server.setStatus(200); await page.interval(15000);
  assert.match(page.el("shareStatus").textContent, /已重新連線/);
  assert.equal(player.src, src); assert.equal(server.opens(), 1, "An update must not replay admission POSTs or recount views");
}
for (const status of [401, 403, 404, 410]) {
  const server = guestServer({ expiry: null });
  let rejected = false;
  const page = await guest({ fetch: (url: any, options: any) => rejected && url.endsWith("/status")
    ? Promise.resolve({ ok: false, status, json: async () => { throw new SyntaxError("Proxy returned HTML"); } })
    : server.fetch(url, options) });
  await readyVideo(page); rejected = true; await page.interval(15000);
  assert.equal(page.el("sharedVideo").src, "", `${status} must stop playback even with a non-JSON response`);
  assert.equal(page.el("sharePlayback").hidden, true);
  assert.equal(page.el("shareRetry").hidden, false);
}
for (const statusReply of [response({ active: false }), response({ active: true }),
  response({ active: true, expires_at: "not-a-date" }), response({ active: true, expires_at: 0 }),
  { ok: true, status: 200, json: async () => { throw new SyntaxError("Invalid JSON"); } }]) {
  const server = guestServer({ expiry: null });
  const page = await guest({ fetch: (url: any, options: any) => url.endsWith("/status") ? statusReply : server.fetch(url, options) });
  await readyVideo(page); await page.interval(15000);
  assert.equal(page.el("sharedVideo").src, "", "An explicit inactive or malformed authorization response is never a transient failure");
}
{
  const server = guestServer({ expiry: 2000 });
  const page = await guest(server); await readyVideo(page);
  server.setStatus(503); await page.interval(15000); await page.advance(2500);
  assert.equal(page.el("sharedVideo").src, "", "The local expiry timer remains authoritative while disconnected");
}
{
  let failure = false, revoked = false, opens = 0;
  const ids = ["first", "second"];
  const folder = { title: "Shared folder", videos: ids.map((id) => ({ id, title: id })), expires_at: null };
  const page = await guest({ async fetch(url: any, options: any) {
    if (url.endsWith("/info")) return response({ password_required: false, google_required: false });
    if (url.endsWith("/open")) { opens += 1; return response({ folder }); }
    if (url.endsWith("/progress")) return response({ position_ms: null });
    if (url.endsWith("/status")) return response({ active: true, expires_at: null });
    if (revoked) return response({ error: "Revoked" }, 410);
    if (failure) return response({ error: "Restarting" }, 503);
    if (url.endsWith("/videos")) return response({ folder });
    const id = url.split("/").at(-1);
    return response({ view: { id, title: id, media_url: `/s/external_token/videos/${id}/media`, caption_tracks: [],
      captions: { enabled: false }, watermark: { enabled: false }, expires_at: null } });
  } });
  await page.el("shareFolderVideos").querySelectorAll("button")[0].dispatch("click");
  const player = await readyVideo(page);
  player.currentTime = 54; player.playbackRate = 2; player.paused = false;
  const src = player.src, loads = player.loadCount;
  failure = true;
  await page.fire("shareFolderRefresh");
  assert.equal(player.src, src); assert.equal(player.loadCount, loads);
  assert.equal(page.el("shareFolderRefresh").disabled, false);
  await page.el("shareFolderVideos").querySelectorAll("button")[1].dispatch("click");
  assert.equal(player.src, src); assert.equal(player.currentTime, 54);
  assert.equal(player.playbackRate, 2); assert.equal(player.paused, false);
  assert.equal(page.el("shareFolderVideos").querySelectorAll("button").length, 2);
  failure = false; await page.fire("shareFolderRefresh");
  assert.equal(player.src, src); assert.equal(opens, 1);
  revoked = true; await page.fire("shareFolderRefresh");
  assert.equal(player.src, ""); assert.equal(page.el("shareFolder").hidden, true);
}
console.log("share update continuity assertions passed");
