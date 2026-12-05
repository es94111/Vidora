/**
 * VideoPlayer component contracts (計畫 P4 item 1, §5.2/§5.5, P01/P02/P04/
 * P05/P12/P14, X09/X10/X23/G23).
 *
 * jsdom cannot decode media (G25): only `play`/`pause`/`load` and the media
 * getters are stubbed — every event, generation guard and lifecycle path under
 * test runs for real.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import VideoPlayer from "@/features/player/VideoPlayer.vue";
import type { PlayerMedia, PlayerPlaybackInfo } from "@/features/player/playback";
import type { ResumePosition } from "@/core/updateResume";
import { fingerprintSource } from "@/core/updateResume";
import {
  deferred,
  fire,
  installMediaStubEnv,
  jsonResponse,
  type MediaStubEnv,
} from "./helpers";
import type { ResponseLike } from "@/api/transport";

let mediaStub: MediaStubEnv | null = null;
let wrapper: VueWrapper | null = null;

beforeEach(() => {
  mediaStub = installMediaStubEnv();
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = null;
  mediaStub?.restore();
  mediaStub = null;
  vi.useRealTimers();
});

function media(id: string, key: string, patch: Partial<PlayerPlaybackInfo> = {}, withPlayback = true): PlayerMedia {
  return {
    videoId: id,
    mediaKey: key,
    playback: withPlayback ? {
      state: "ready",
      webmUrl: `/playback/${key}.webm`,
      originalUrl: `/media/${id}?v=${key}`,
      mimeType: 'video/webm; codecs="vp9, opus"',
      sourceId: `src-${key}`,
      statusUrl: `/api/videos/${id}/playback`,
      retryAfterSeconds: 5,
      storyboard: null,
      ...patch,
      streamOrigin: patch.streamOrigin ?? null,
    } : null,
  };
}

interface MountResult {
  player: VueWrapper<InstanceType<typeof VideoPlayer>>;
  element: HTMLVideoElement;
}

async function mountPlayer(props: Record<string, unknown>): Promise<MountResult> {
  const player = mount(VideoPlayer, {
    props: { playerId: "videoPlayer", ...props },
    attachTo: document.body,
  });
  wrapper = player as unknown as VueWrapper;
  await flushPromises();
  const element = player.find("video").element as HTMLVideoElement;
  return { player, element };
}

function absolute(path: string): string {
  return new URL(path, document.baseURI).href;
}

describe("VideoPlayer media node + source generations (X09/X10/P12)", () => {
  it("keeps one stable <video> node across A→B→A media switches and rerenders", async () => {
    const { player, element } = await mountPlayer({ media: media("v1", "k1") });
    element.setAttribute("data-marker", "keep-me");

    await player.setProps({ media: media("v2", "k2") });
    await player.setProps({ media: media("v1", "k1b") }); // same identity claim, new object
    await player.setProps({ lastPlayedMs: 5000 });
    await flushPromises();

    expect(player.find("video").element).toBe(element);
    expect(element.getAttribute("data-marker")).toBe("keep-me");
  });

  it("advances the generation per media identity and never re-keys the element", async () => {
    const { player, element } = await mountPlayer({ media: media("v1", "k1") });

    await player.setProps({ media: media("v2", "k2") });
    await player.setProps({ media: media("v1", "k1") });

    const sources = (player.emitted("source") ?? []).map((entry) => {
      const info = entry[0] as { url: string; generation: number };
      return info;
    });
    // A→B→A: every deliberate switch reports a strictly newer generation (X10)
    // while the element node itself stays untouched (X09).
    expect(sources.map((info) => info.url)).toEqual([
      "/playback/k1.webm",
      "/playback/k2.webm",
      "/playback/k1.webm",
    ]);
    expect(sources[1].generation).toBeGreaterThan(sources[0].generation);
    expect(sources[2].generation).toBeGreaterThan(sources[1].generation);
    expect(element.getAttribute("src")).toBe("/playback/k1.webm");
  });

  it("stale poll results for A never touch B (P12/X10)", async () => {
    vi.useFakeTimers();
    const poll = deferred<ResponseLike>();
    const { player, element } = await mountPlayer({
      media: media("v1", "k1", { state: "preparing" }),
      fetchImpl: () => poll.promise,
    });
    // Pending WebM transcode: the original format plays while polling (P01).
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1");

    await vi.advanceTimersByTimeAsync(5000); // legacy first poll delay
    await player.setProps({ media: media("v2", "k2") });
    expect(element.getAttribute("src")).toBe("/playback/k2.webm");

    // A's poll answers late with a *ready* descriptor for A — must be dropped.
    poll.resolve(jsonResponse({ playback: { state: "ready", source_id: "src-k1", webm_url: "/playback/k1.webm" } }));
    await vi.advanceTimersByTimeAsync(0);
    expect(element.getAttribute("src")).toBe("/playback/k2.webm");
  });

  it("stops polling with a notice when the descriptor belongs to another source (P12)", async () => {
    vi.useFakeTimers();
    let calls = 0;
    const { player } = await mountPlayer({
      media: media("v1", "k1", { state: "preparing" }),
      fetchImpl: () => {
        calls += 1;
        return Promise.resolve(jsonResponse({ playback: { state: "preparing", source_id: "someone-else" } }));
      },
    });
    await vi.advanceTimersByTimeAsync(5000);
    expect(player.vm.noticeText).toBe("影片來源已變更，請重新開啟影片。");
    await vi.advanceTimersByTimeAsync(600_000);
    expect(calls).toBe(1); // polling stopped; the stale descriptor cannot reschedule
  });

  it("switches to WebM once ready and preserves the play head (P01/P02, Range resume)", async () => {
    vi.useFakeTimers();
    const stub = mediaStub as MediaStubEnv;
    const { element } = await mountPlayer({
      media: media("v1", "k1", { state: "preparing", retryAfterSeconds: 2 }),
      fetchImpl: () => Promise.resolve(jsonResponse({
        playback: { state: "ready", source_id: "src-k1", webm_url: "/playback/k1-ready.webm", retry_after: 2 },
      })),
    });
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1");
    stub.configure(element, { duration: 60, readyState: 4, currentTime: 42.5, playbackRate: 1.5, paused: true });

    await vi.advanceTimersByTimeAsync(2000);
    expect(element.getAttribute("src")).toBe("/playback/k1-ready.webm");

    stub.configure(element, { duration: 60, readyState: 1 });
    fire(element, "loadedmetadata");
    await flushPromises();
    // Position/rate survive the switch; the paused flag keeps playback paused.
    expect(stub.state(element).currentTime).toBe(42.5);
    expect(stub.state(element).playbackRate).toBe(1.5);
    expect(stub.counters(element).play).toBe(0);
    expect(stub.state(element).paused).toBe(true);
  });

  it("falls back to the original format once on WebM error, preserving position (P01/P14)", async () => {
    const stub = mediaStub as MediaStubEnv;
    const { player, element } = await mountPlayer({ media: media("v1", "k1") });
    expect(element.getAttribute("src")).toBe("/playback/k1.webm");
    stub.configure(element, { duration: 60, readyState: 4, currentTime: 42, playbackRate: 2, paused: false });

    stub.configure(element, { error: { code: 3 } });
    fire(element, "error");
    await flushPromises();
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1");
    expect(player.vm.webmPhase).toBe("failed");
    expect(player.vm.noticeText).toBe("正在重試播放…");

    stub.configure(element, { error: null, duration: 60, readyState: 1 });
    fire(element, "loadedmetadata");
    await flushPromises();
    expect(stub.state(element).currentTime).toBe(42);
    expect(stub.state(element).playbackRate).toBe(2);
    expect(stub.counters(element).play).toBe(1); // was playing → resumes, caught (G23)
    fire(element, "canplay");
    expect(player.vm.noticeText).toBe(""); // canplay clears the transient notice (app.ts:1923)
  });

  it("direct playback: anonymous CORS, eager preload, preconnect, next-head warm-up, proxy fallback", async () => {
    const stub = mediaStub as MediaStubEnv;
    const { player, element } = await mountPlayer({
      media: media("v1", "k1", { streamOrigin: "https://s4.example.test" }),
      nextMedia: media("v2", "k2", {}, false),
    });
    // The WebM copy is same-origin, but the element already carries the
    // CORS mode the cross-origin original will need for frame capture.
    expect(element.getAttribute("src")).toBe("/playback/k1.webm");
    expect(element.crossOrigin).toBe("anonymous");
    expect(element.preload).toBe("auto");
    const link = document.querySelector("link[data-stream-preconnect]");
    expect(link?.getAttribute("href")).toBe("https://s4.example.test");
    const warm = document.querySelector("#nextVideoPrefetch") as HTMLVideoElement | null;
    expect(warm?.getAttribute("src")).toBe("/media/v2?v=k2");
    expect(warm?.preload).toBe("metadata");

    // WebM error → the original format, still as an anonymous-CORS load.
    stub.configure(element, { duration: 60, readyState: 4, currentTime: 10, paused: true });
    stub.configure(element, { error: { code: 3 } });
    fire(element, "error");
    await flushPromises();
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1");
    expect(element.crossOrigin).toBe("anonymous");

    // The bucket refuses the CORS load → drop CORS and reload through
    // the same-origin proxy path, exactly once.
    stub.configure(element, { error: { code: 4 } });
    fire(element, "error");
    await flushPromises();
    expect(element.getAttribute("crossorigin")).toBeNull();
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1&proxy=1");

    // Reapplying the same media (a library refresh) keeps the proxy
    // marker instead of returning to the cross-origin redirect.
    await player.setProps({
      media: media("v1", "k1", { state: "failed", streamOrigin: "https://s4.example.test" }),
    });
    await flushPromises();
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1&proxy=1");
    expect(element.getAttribute("crossorigin")).toBeNull();
  });

  it("keeps the proxy marker when a copy that became ready after the CORS fallback errors", async () => {
    vi.useFakeTimers();
    const stub = mediaStub as MediaStubEnv;
    const poll = deferred<ResponseLike>();
    const { element } = await mountPlayer({
      media: media("v1", "k1", { state: "preparing", streamOrigin: "https://s4.example.test" }),
      fetchImpl: () => poll.promise,
    });
    // Preparing: the cross-origin original plays while the poll waits.
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1");
    expect(element.crossOrigin).toBe("anonymous");

    // The bucket refuses the CORS load → proxy fallback mid-poll.
    stub.configure(element, { error: { code: 4 } });
    fire(element, "error");
    await flushPromises();
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1&proxy=1");
    expect(element.getAttribute("crossorigin")).toBeNull();

    // The copy becomes ready and the poll switches to it — through the
    // proxy, because the CORS fallback already fired for this video.
    await vi.advanceTimersByTimeAsync(5000);
    poll.resolve(jsonResponse({
      playback: { state: "ready", source_id: "src-k1", webm_url: "/playback/k1.webm" },
    }));
    await flushPromises();
    expect(element.getAttribute("src")).toBe("/playback/k1.webm?proxy=1");

    // A decode error on the copy returns to the *proxied* original,
    // never the bare cross-origin URL.
    stub.configure(element, { error: { code: 3 } });
    fire(element, "error");
    await flushPromises();
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1&proxy=1");
  });

  it("retries a ready copy through the proxy when the bucket refuses its CORS load", async () => {
    const stub = mediaStub as MediaStubEnv;
    const { player, element } = await mountPlayer({
      media: media("v1", "k1", { streamOrigin: "https://s4.example.test" }),
    });
    // The ready copy loads cross-origin so frame capture stays usable.
    expect(element.getAttribute("src")).toBe("/playback/k1.webm");
    expect(element.crossOrigin).toBe("anonymous");
    stub.configure(element, { duration: 60, readyState: 4, currentTime: 12, paused: true });

    // The bucket refuses the anonymous-CORS load (code 4: the bytes
    // never arrived): drop CORS and reload the *copy* through the
    // same-origin proxy path — falling back to the original could
    // strand the viewer on a file no browser can play.
    stub.configure(element, { error: { code: 4 } });
    fire(element, "error");
    await flushPromises();
    expect(element.getAttribute("crossorigin")).toBeNull();
    expect(element.getAttribute("src")).toBe("/playback/k1.webm?proxy=1");
    expect(player.vm.webmPhase).toBe("ready");

    // Reapplying the same media keeps the proxy marker on the copy.
    await player.setProps({
      media: media("v1", "k1", { streamOrigin: "https://s4.example.test" }),
    });
    await flushPromises();
    expect(element.getAttribute("src")).toBe("/playback/k1.webm?proxy=1");
    expect(element.getAttribute("crossorigin")).toBeNull();
  });

  it("classifies terminal errors without reload loops (P14)", async () => {
    const stub = mediaStub as MediaStubEnv;
    const { player, element } = await mountPlayer({ media: media("v1", "k1", {}, false) });
    // No playback descriptor: original format only.
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1");
    const loadCalls = stub.counters(element).load;

    stub.configure(element, { error: { code: 4 } });
    fire(element, "error");
    await flushPromises();
    expect(player.vm.noticeText).toBe("影片無法播放，請下載影片或使用其他瀏覽器。");
    expect(stub.counters(element).load).toBe(loadCalls); // no source reload loop (P14)
  });

  it("keeps the frame on media network loss and lets update-notice retry (P14)", async () => {
    const stub = mediaStub as MediaStubEnv;
    const noteUnavailable = vi.fn();
    const { player, element } = await mountPlayer({
      media: media("v1", "k1"),
      updateNotice: { noteUnavailable },
    });
    const before = element.getAttribute("src");
    stub.configure(element, { error: { code: 2 } });
    fire(element, "error");
    await flushPromises();
    expect(noteUnavailable).toHaveBeenCalledTimes(1);
    expect(element.getAttribute("src")).toBe(before);
    expect(player.vm.noticeText).toBe("影片連線暫時中斷，正在重試；播放位置會保留。");
  });
});

describe("VideoPlayer playback promise handling (P05, G23)", () => {
  it("catches play() rejection: blocked readback, no unhandled rejection, still operable", async () => {
    const stub = mediaStub as MediaStubEnv;
    const { player, element } = await mountPlayer({ media: media("v1", "k1") });
    stub.setPlayBehavior(element, "reject");

    await player.vm.attemptPlay(); // must resolve, never reject (G23)
    await flushPromises();
    expect(player.vm.playbackState).toBe("blocked");
    // The frame stays operable: a second attempt is possible immediately.
    stub.setPlayBehavior(element, "resolve");
    await player.vm.attemptPlay();
    expect(player.vm.playbackState).toBe("playing");
  });

  it("a refused envelope play never breaks the restore (P05/G23)", async () => {
    const stub = mediaStub as MediaStubEnv;
    const sourceHash = await fingerprintSource(absolute("/playback/k1.webm"));
    const { element } = await mountPlayer({
      media: media("v1", "k1"),
      resolveResume: (): Promise<ResumePosition | null> => Promise.resolve({
        id: "videoPlayer", source: sourceHash, time: 20, rate: 1, paused: false,
      }),
    });
    stub.setPlayBehavior(element, "reject");
    stub.configure(element, { duration: 60, readyState: 1, paused: true });
    fire(element, "loadedmetadata");
    await vi.waitFor(() => {
      expect(stub.counters(element).play).toBe(1); // attempted and caught (G23)
    });
    expect(stub.state(element).currentTime).toBe(20);
  });
});

describe("VideoPlayer resume restore verification (P04, X27)", () => {
  it("applies the envelope position only when player id + source hash still match", async () => {
    const stub = mediaStub as MediaStubEnv;
    const target = media("v1", "k1");
    const sourceHash = await fingerprintSource(absolute("/playback/k1.webm"));
    const lookup = vi.fn((): Promise<ResumePosition | null> => Promise.resolve({
      id: "videoPlayer", source: sourceHash, time: 12.5, rate: 1.5, paused: true,
    }));
    const consume = vi.fn();
    const { player, element } = await mountPlayer({ media: target, resolveResume: lookup, onResumeApplied: consume });
    stub.configure(element, { duration: 60, readyState: 1, paused: false });
    fire(element, "loadedmetadata");
    // The source fingerprint is real SHA-256 (async): wait for the lookup to
    // be reached rather than for a fixed microtask count.
    await vi.waitFor(() => {
      expect(lookup).toHaveBeenCalledWith("videoPlayer", sourceHash);
    });
    expect(stub.state(element).currentTime).toBe(12.5);
    expect(stub.state(element).playbackRate).toBe(1.5);
    expect(stub.counters(element).pause).toBe(1);
    expect(player.emitted("resume")?.[0]).toEqual([{ applied: true, origin: "envelope" }]);
    expect(consume).toHaveBeenCalledWith("videoPlayer", sourceHash); // consume-after-apply
  });

  it("rejects a position whose source hash does not match the loaded media (X27)", async () => {
    const stub = mediaStub as MediaStubEnv;
    const lookup = vi.fn((): Promise<ResumePosition | null> => Promise.resolve({
      id: "videoPlayer", source: "f".repeat(64), time: 12.5, rate: 1, paused: false,
    }));
    const { player, element } = await mountPlayer({
      media: media("v1", "k1"),
      resolveResume: lookup,
      lastPlayedMs: 0,
    });
    stub.configure(element, { duration: 60, readyState: 1 });
    fire(element, "loadedmetadata");
    await vi.waitFor(() => {
      expect(player.emitted("resume")).toBeDefined();
    });
    expect(stub.state(element).currentTime).toBe(0); // foreign position never applied
    expect(player.emitted("resume")?.[0]).toEqual([{ applied: false, origin: "none" }]);
  });

  it("drops a resume lookup that resolves after the media already changed (P12/X27)", async () => {
    const stub = mediaStub as MediaStubEnv;
    const slow = deferred<ResumePosition | null>();
    const consume = vi.fn();
    let lookups = 0;
    const { player, element } = await mountPlayer({
      media: media("v1", "k1"),
      resolveResume: () => {
        lookups += 1;
        return slow.promise;
      },
      onResumeApplied: consume,
    });
    stub.configure(element, { duration: 60, readyState: 1, currentTime: 5 });
    fire(element, "loadedmetadata");
    await vi.waitFor(() => {
      expect(lookups).toBe(1); // fingerprint resolved and the lookup started
    });

    await player.setProps({ media: media("v2", "k2") });
    stub.configure(element, { duration: 90, readyState: 1, currentTime: 1 });
    slow.resolve({ id: "videoPlayer", source: "a".repeat(64), time: 55, rate: 3, paused: false });
    await flushPromises();

    expect(stub.state(element).currentTime).toBe(1); // B's head untouched
    expect(stub.state(element).playbackRate).toBe(1);
    expect(consume).not.toHaveBeenCalled(); // a dropped lookup never spends the entry
  });

  it("falls back to last_played_ms once per media identity, never near the end (P04)", async () => {
    const stub = mediaStub as MediaStubEnv;
    const { element } = await mountPlayer({ media: media("v1", "k1"), lastPlayedMs: 30_000 });
    stub.configure(element, { duration: 60, readyState: 1 });
    fire(element, "loadedmetadata");
    await flushPromises();
    expect(stub.state(element).currentTime).toBe(30);

    // A second metadata pass must not re-apply (resumeHandled), e.g. after a
    // same-media source fallback.
    stub.configure(element, { currentTime: 45 });
    fire(element, "loadedmetadata");
    await flushPromises();
    expect(stub.state(element).currentTime).toBe(45);
  });

  it("treats a position in the final second as completion, not a resume target (P04)", async () => {
    const stub = mediaStub as MediaStubEnv;
    const { element } = await mountPlayer({ media: media("v1", "k1"), lastPlayedMs: 59_500 });
    stub.configure(element, { duration: 60, readyState: 1, currentTime: 2 });
    fire(element, "loadedmetadata");
    await flushPromises();
    expect(stub.state(element).currentTime).toBe(2);
  });
});

describe("private playback checkpoints", () => {
  it("keeps the playhead when refreshed playback details arrive during a fallback load", async () => {
    const stub = mediaStub as MediaStubEnv;
    const save = vi.fn<SavePlaybackPosition>().mockResolvedValue("saved");
    const { player, element } = await mountPlayer({
      media: media("v1", "k1"), lastPlayedMs: 25_000, savePlaybackPosition: save,
    });
    stub.configure(element, { duration: 60, readyState: 1 });
    fire(element, "loadedmetadata");
    await flushPromises();
    expect(element.currentTime).toBe(25);

    stub.configure(element, { error: { code: 4 } });
    fire(element, "error");
    expect(element.getAttribute("src")).toBe("/media/v1?v=k1");
    stub.configure(element, { currentTime: 0, readyState: 0, error: null });
    await player.setProps({ media: media("v1", "k1", { state: "failed" }) });

    stub.configure(element, { readyState: 1 });
    fire(element, "loadedmetadata");
    await flushPromises();
    fire(element, "seeked");
    expect(element.currentTime).toBe(25);
    expect(save).not.toHaveBeenCalled();
  });

  it("restores paused, saves during playback and flushes the previous file on a switch", async () => {
    vi.useFakeTimers();
    const stub = mediaStub as MediaStubEnv;
    const save = vi.fn<SavePlaybackPosition>().mockResolvedValue("saved");
    const { player, element } = await mountPlayer({
      media: media("v1", "k1"), lastPlayedMs: 10_000, savePlaybackPosition: save,
    });
    stub.configure(element, { duration: 60, readyState: 1 });
    fire(element, "loadedmetadata");
    await flushPromises();
    fire(element, "seeked");
    fire(element, "pause");
    expect(element.currentTime).toBe(10);
    expect(element.paused).toBe(true);
    expect(save).not.toHaveBeenCalled();

    stub.configure(element, { paused: false, currentTime: 11 });
    fire(element, "playing");
    fire(element, "timeupdate");
    await vi.advanceTimersByTimeAsync(4500);
    stub.configure(element, { currentTime: 14 });
    fire(element, "timeupdate");
    expect(save).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(500);
    expect(save).toHaveBeenNthCalledWith(1, expect.objectContaining({ videoId: "v1", mediaKey: "k1" }), 14_000);

    stub.configure(element, { currentTime: 15.4 });
    await player.setProps({ media: media("v2", "k2"), lastPlayedMs: 0 });
    expect(save).toHaveBeenNthCalledWith(2, expect.objectContaining({ videoId: "v1", mediaKey: "k1" }), 15_400);
    stub.configure(element, { paused: true, currentTime: 0 });
    fire(element, "loadedmetadata");
    await flushPromises();
    window.dispatchEvent(new Event("pagehide"));
    expect(save).toHaveBeenCalledTimes(2);
  });

  it("persists a backward seek to zero, the final position and the playhead on page exit", async () => {
    const stub = mediaStub as MediaStubEnv;
    const save = vi.fn<SavePlaybackPosition>().mockResolvedValue("saved");
    const { element } = await mountPlayer({ media: media("v1", "k1"), lastPlayedMs: 9000, savePlaybackPosition: save });
    stub.configure(element, { duration: 60, readyState: 1 });
    fire(element, "loadedmetadata");
    await flushPromises();

    stub.configure(element, { currentTime: 0 });
    fire(element, "seeked");
    stub.configure(element, { paused: false, currentTime: 5.75 });
    fire(element, "playing");
    window.dispatchEvent(new Event("pagehide"));
    stub.configure(element, { currentTime: 59.999, paused: true });
    fire(element, "ended");
    expect(save.mock.calls.map(([, position]) => position)).toEqual([0, 5750, 60_000]);
  });

  it("serializes keepalive writes before a fast reopen and keeps the latest backward seek", async () => {
    const first = deferred<ResponseLike>();
    const fetchImpl = vi.fn()
      .mockReturnValueOnce(first.promise)
      .mockResolvedValue(jsonResponse({}));
    vi.stubGlobal("fetch", fetchImpl);
    try {
      const saved = vi.fn();
      const writer = window.VidoraPlaybackProgress.createWriter(saved);
      const target = { videoId: "v1", mediaKey: "k1" };
      void writer.save(target, 18_000);
      void writer.save(target, 19_000);
      void writer.save(target, 3500);
      expect(fetchImpl).toHaveBeenCalledTimes(1);
      const reopened = writer.waitFor(target.videoId);
      first.resolve(jsonResponse({}));
      await reopened;
      expect(fetchImpl).toHaveBeenCalledTimes(2);
      expect(fetchImpl).toHaveBeenLastCalledWith("/api/videos/v1", expect.objectContaining({
        method: "PUT", keepalive: true, body: JSON.stringify({ last_played_ms: 3500, playback_media_key: "k1" }),
      }));
      expect(saved).toHaveBeenLastCalledWith(target, 3500);
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe("VideoPlayer event stream + unmount symmetry (P13)", () => {
  it("maps media events to the playback readback", async () => {
    const stub = mediaStub as MediaStubEnv;
    const { player, element } = await mountPlayer({ media: media("v1", "k1") });
    fire(element, "play");
    expect(player.vm.playbackState).toBe("playing");
    fire(element, "waiting");
    expect(player.vm.playbackState).toBe("waiting");
    fire(element, "pause");
    expect(player.vm.playbackState).toBe("paused");
    fire(element, "ended");
    expect(player.vm.playbackState).toBe("ended");
    stub.counters(element); // stable API surface
  });

  it("emits duration in milliseconds (1.4.4)", async () => {
    const stub = mediaStub as MediaStubEnv;
    const { player, element } = await mountPlayer({ media: media("v1", "k1") });
    stub.configure(element, { duration: 123.456, readyState: 1 });
    fire(element, "loadedmetadata");
    await flushPromises();
    expect(player.emitted("duration")?.[0]).toEqual([123_456]);
  });

  it("clears the poll timer and src on unmount and never fires afterwards (P13)", async () => {
    vi.useFakeTimers();
    let calls = 0;
    const local = mount(VideoPlayer, {
      props: {
        playerId: "videoPlayer",
        media: media("v1", "k1", { state: "preparing" }),
        fetchImpl: () => {
          calls += 1;
          return Promise.resolve(jsonResponse({ playback: { state: "preparing", source_id: "src-k1" } }));
        },
      },
      attachTo: document.body,
    });
    await flushPromises();
    local.unmount();
    await vi.advanceTimersByTimeAsync(600_000);
    expect(calls).toBe(0);
  });
});
