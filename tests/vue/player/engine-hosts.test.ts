/**
 * Engine adapter lifecycle tests against the *real* classic engines
 * (計畫 P4 item 2+8, 5.4.1-5.4.7, P06/P09/P10/P13, C05/C08, X20).
 *
 * The legacy engine sources are executed here exactly as `/static/*.js` run in
 * the browser (side-effect imports). Only the media element is stubbed (G25):
 * DOM mutation, engine scheduling, object URLs and listener lifecycles are the
 * real engine code paths.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "../../../frontend/src/captions";
import "../../../frontend/src/player-controls";
import "../../../frontend/src/chapters";
import { mountControlsEngine } from "@/features/player/controlsEngine";
import { mountCaptionsEngine } from "@/features/captions/captionsEngine";
import { mountChaptersEngine } from "@/features/chapters/chaptersEngine";
import type { ChapterRequestResult, ControlsChapter } from "@/adapters/classicEngines";
import {
  createStubVideo,
  deferred,
  installListenerLedger,
  installMediaStubEnv,
  installObjectUrlLedger,
  installObserverLedger,
  installTrackStub,
  jsonResponse,
  type ListenerLedger,
  type MediaStubEnv,
  type ObjectUrlLedger,
  type ObserverLedger,
} from "./helpers";

const noLoad = (): Promise<void> => Promise.resolve();
let mediaStub: MediaStubEnv | null = null;
let ledger: ListenerLedger | null = null;
let urls: ObjectUrlLedger | null = null;
let observers: ObserverLedger | null = null;

beforeEach(() => {
  mediaStub = installMediaStubEnv();
});

afterEach(() => {
  ledger?.restore();
  ledger = null;
  urls?.restore();
  urls = null;
  observers?.restore();
  observers = null;
  mediaStub?.restore();
  mediaStub = null;
  vi.useRealTimers();
});

describe("controls engine adapter (P06/P07/P10/P13)", () => {
  it("appends the engine subtree into the wrap and hands the DOM back on dispose (5.4.1)", async () => {
    ledger = installListenerLedger([document, document.body]);
    const container = document.createElement("div");
    container.className = "player-wrap";
    document.body.append(container);
    const player = createStubVideo();
    player.src = "/media/x?v=1"; // available() requires a loaded source

    const instance = await mountControlsEngine({
      player,
      container,
      loadEngine: noLoad,
    });
    instance.sync();
    expect(container.querySelector(".player-controls")).not.toBeNull();
    expect(container.classList.contains("has-player-controls")).toBe(true);
    const volume = container.querySelector<HTMLInputElement>(".player-volume");
    expect(volume?.step).toBe("0.01");
    if (volume) {
      volume.value = "0.43";
      volume.dispatchEvent(new Event("input"));
      expect(player.volume).toBe(0.43);
    }

    instance.dispose();
    expect(container.querySelector(".player-controls")).toBeNull();
    expect(container.classList.contains("has-player-controls")).toBe(false);
    expect(container.classList.contains("controls-hidden")).toBe(false);
    // The destroy-less engine's document fullscreen listeners were captured
    // and removed symmetrically (5.4.6).
    expect(ledger.active.size).toBe(0);
    container.remove();
  });

  it("feeds chapter segments to the timeline through one command channel (P09)", async () => {
    const container = document.createElement("div");
    document.body.append(container);
    const player = createStubVideo();
    const instance = await mountControlsEngine({ player, container, loadEngine: noLoad });
    const chapters: ControlsChapter[] = [
      { start_ms: 0, end_ms: 30_000, title: "上" },
      { start_ms: 30_000, end_ms: 60_000, title: "下" },
    ];
    instance.setChapters(chapters);
    // The engine renders one segment per chapter + boundary gaps.
    expect(container.querySelectorAll(".player-chapter-segment")).not.toHaveLength(0);
    instance.dispose();
    container.remove();
  });

  it("terminates storyboard polling on dispose — no timer or fetch survives (P10/P13)", async () => {
    vi.useFakeTimers();
    urls = installObjectUrlLedger();
    let fetches = 0;
    const container = document.createElement("div");
    document.body.append(container);
    const player = createStubVideo();
    const instance = await mountControlsEngine({
      player,
      container,
      loadEngine: noLoad,
      fetchImpl: () => {
        fetches += 1;
        return Promise.resolve(jsonResponse({
          storyboard: { status_url: "/api/storyboard/1", url: "", state: "preparing" },
        }));
      },
    });

    // Host descriptor turns preparing → the engine polls its status_url (P10).
    instance.setStoryboard({ status_url: "/api/storyboard/1", url: "", state: "preparing", retry_after: 2 });
    await vi.advanceTimersByTimeAsync(2000);
    expect(fetches).toBe(1);

    instance.dispose();
    // dispose adopts a null descriptor which clears the engine's pending poll
    // timer (player-controls.ts:146-152) — nothing accumulates across mounts.
    expect(vi.getTimerCount()).toBe(0);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(fetches).toBe(1);
    expect(urls.pending()).toHaveLength(0);
    container.remove();
  });

  it("falls back to text-only hover when no storyboard exists (P10 adapter 面)", async () => {
    vi.useFakeTimers();
    let fetches = 0;
    const container = document.createElement("div");
    document.body.append(container);
    const player = createStubVideo();
    const instance = await mountControlsEngine({
      player,
      container,
      loadEngine: noLoad,
      fetchImpl: () => {
        fetches += 1;
        return Promise.resolve(jsonResponse({}));
      },
    });
    instance.setStoryboard(null);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(fetches).toBe(0); // nothing to poll; the label stays text-only
    instance.dispose();
    expect(vi.getTimerCount()).toBe(0);
    container.remove();
  });
});

describe("captions engine adapter (C05/C08, X20, P13)", () => {
  interface CaptionFixture {
    player: HTMLVideoElement;
    overlay: HTMLElement;
    source: HTMLElement;
    translation: HTMLElement;
    track: HTMLTrackElement;
  }

  function captionFixture(): CaptionFixture {
    const player = createStubVideo();
    const overlay = document.createElement("div");
    const source = document.createElement("span");
    const translation = document.createElement("span");
    overlay.append(translation, source);
    const track = document.createElement("track");
    installTrackStub(track);
    document.body.append(player, overlay);
    return { player, overlay, source, translation, track };
  }

  it("manages native track object URLs and revokes them on reset + dispose (X20/C08)", async () => {
    urls = installObjectUrlLedger();
    observers = installObserverLedger();
    const fixture = captionFixture();
    let generationData: "A" | "B" = "A";
    const instance = await mountCaptionsEngine({
      ...fixture,
      loadEngine: noLoad,
      data: () => ({
        id: generationData,
        revision: 1,
        duration_ms: 60_000,
        segments: [{ id: 1, start_ms: 0, end_ms: 2_000, source_text: "hello", translated_text: "你好" }],
        translation_cues: [],
      }),
    });
    instance.commands.render();
    expect(urls.created.length).toBeGreaterThan(0);
    expect(fixture.track.getAttribute("src")).toBeTruthy();
    expect(urls.pending().length).toBeGreaterThan(0);

    // X20/C08: the media identity changes — A's track/URLs must not survive.
    generationData = "B";
    instance.commands.resetForNewMedia();
    expect(fixture.track.getAttribute("src")).toBeNull();
    expect(urls.pending()).toHaveLength(0);
    expect(fixture.overlay.hidden).toBe(true);
    expect(fixture.source.childNodes).toHaveLength(0);

    instance.dispose();
    expect(urls.pending()).toHaveLength(0);
    // destroy() disconnects the ResizeObserver and empties the hosts (5.4.6).
    expect(observers.disconnected).toBeGreaterThan(0);
    expect(fixture.translation.childNodes).toHaveLength(0);
    fixture.overlay.remove();
    fixture.player.remove();
  });

  it("reads the data provider per tick so cue arrays are replaced, not mutated (X25/C15)", async () => {
    urls = installObjectUrlLedger();
    observers = installObserverLedger();
    const fixture = captionFixture();
    let text = "第一句";
    const instance = await mountCaptionsEngine({
      ...fixture,
      loadEngine: noLoad,
      data: () => ({
        id: "v1",
        revision: 1,
        duration_ms: 60_000,
        mode: "original",
        // ASS drives the overlay path; plain VTT renders through the native
        // track instead (captions.ts syncNativeTrack contract, C03/C05).
        settings: { caption_format: "ass" },
        segments: [{ id: 1, start_ms: 0, end_ms: 60_000, source_text: text }],
        translation_cues: [],
      }),
    });
    const stub = mediaStub as MediaStubEnv;
    stub.configure(fixture.player, { duration: 60, readyState: 4, currentTime: 1 });
    instance.commands.render();
    expect(fixture.source.textContent).toContain("第一句");

    text = "第二句";
    instance.commands.render();
    expect(fixture.source.textContent).toContain("第二句");
    expect(fixture.source.textContent).not.toContain("第一句");
    instance.dispose();
    fixture.overlay.remove();
    fixture.player.remove();
  });
});

describe("chapters engine adapter (P09/P10/P13)", () => {
  it("routes jump commands and chapter readback through the adapter boundary (P09)", async () => {
    const root = document.createElement("div");
    document.body.append(root);
    const player = createStubVideo();
    const seeks: number[] = [];
    const changes: number[] = [];
    const instance = await mountChaptersEngine({
      root,
      player,
      loadEngine: noLoad,
      onSeek: (ms: number) => seeks.push(ms),
      onChange: (list) => changes.push(list.length),
    });

    instance.setVideo({ id: "v1", duration_ms: 60_000 });
    instance.show({
      video_id: "v1",
      enabled: true,
      revision: 1,
      chapters: [
        { title: "開場", points: [], start_ms: 0, end_ms: 30_000 },
        { title: "結語", points: [], start_ms: 30_000, end_ms: 60_000 },
      ],
    });
    expect(changes.at(-1)).toBe(2);

    const stub = mediaStub as MediaStubEnv;
    stub.configure(player, { duration: 60, readyState: 4, currentTime: 5 });
    instance.updateCurrent();
    const next = root.querySelector<HTMLButtonElement>('button[data-chapter-action="next"]');
    expect(next).not.toBeNull();
    next?.click();
    expect(seeks).toEqual([30_000]); // 下一節 jumps to the second chapter start (P09)

    stub.configure(player, { currentTime: 35 });
    instance.updateCurrent();
    const previous = root.querySelector<HTMLButtonElement>('button[data-chapter-action="previous"]');
    previous?.click();
    expect(seeks).toEqual([30_000, 0]); // 上一節 back to the first chapter start

    instance.dispose();
    expect(root.childNodes).toHaveLength(0); // hand-over root returned empty
    root.remove();
  });

  it("aborts adapter-owned requests and empties the host on dispose (5.4.6/P13)", async () => {
    ledger = installListenerLedger([document]);
    const root = document.createElement("div");
    document.body.append(root);
    const player = createStubVideo();
    const pending = deferred<ChapterRequestResult>();
    let sawAbort: AbortSignal | null = null;
    const instance = await mountChaptersEngine({
      root,
      player,
      loadEngine: noLoad,
      request: (_url, init) => {
        sawAbort = init?.signal ?? null;
        return pending.promise;
      },
    });
    instance.setVideo({ id: "v1", duration_ms: 60_000 });
    void instance.load();
    await Promise.resolve();
    expect(sawAbort).not.toBeNull();

    instance.dispose();
    expect((sawAbort as AbortSignal | null)?.aborted).toBe(true);
    expect(root.childNodes).toHaveLength(0);
    expect(ledger.active.size).toBe(0); // its four player listeners were captured
    // The late response resolves into the engine's dead scope and repaints nothing.
    pending.resolve({ chapters: [] });
    await Promise.resolve();
    root.remove();
  });
});
