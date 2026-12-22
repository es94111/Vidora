/**
 * PlayerShell integration contracts (計畫 P4 item 3+8, §1.4.5, P03/P13, N04,
 * X09/X14).
 *
 * Real classic engines + real Vue patching; only the media element capabilities
 * are stubbed (G25). Focus areas:
 * - the `<video>` node survives panel toggles, theme churn and list updates
 *   (X09: no :key rebuilds — marker attribute proves node identity),
 * - 100 mount/unmount cycles leave zero residual listeners, timers, object
 *   URLs and observers (P13/5.4.6),
 * - exactly one watch reporter per page and no request after dispose (N04).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type ComponentMountingOptions, type VueWrapper } from "@vue/test-utils";
import { h } from "vue";
import PlayerShell from "@/features/player/PlayerShell.vue";
import type { PlayerMedia } from "@/features/player/playback";
import {
  installListenerLedger,
  installMediaStubEnv,
  installObjectUrlLedger,
  installObserverLedger,
  installTrackStubEnv,
  jsonResponse,
  type ListenerLedger,
  type MediaStubEnv,
  type ObjectUrlLedger,
  type ObserverLedger,
  type TrackStubEnv,
} from "./helpers";
import "../../../frontend/src/captions";
import "../../../frontend/src/player-controls";
import "../../../frontend/src/chapters";
import "../../../frontend/src/watch-activity";

const noLoad = (): Promise<void> => Promise.resolve();
let mediaStub: MediaStubEnv | null = null;
let trackStub: TrackStubEnv | null = null;
let ledger: ListenerLedger | null = null;
let urls: ObjectUrlLedger | null = null;
let observers: ObserverLedger | null = null;
let mounted: VueWrapper[] = [];

beforeEach(() => {
  mediaStub = installMediaStubEnv();
  trackStub = installTrackStubEnv();
  // Keep native track URLs inside the media stubs, independent of jsdom Blob internals.
  urls = installObjectUrlLedger();
});

afterEach(() => {
  for (const shell of mounted) shell.unmount();
  mounted = [];
  ledger?.restore();
  ledger = null;
  urls?.restore();
  urls = null;
  observers?.restore();
  observers = null;
  mediaStub?.restore();
  mediaStub = null;
  trackStub?.restore();
  trackStub = null;
  vi.restoreAllMocks();
  vi.useRealTimers();
  document.body.innerHTML = "";
  document.documentElement.className = "";
});

function media(id: string, key: string): PlayerMedia {
  return {
    videoId: id,
    mediaKey: key,
    playback: {
      state: "ready",
      webmUrl: `/playback/${key}.webm`,
      originalUrl: `/media/${id}?v=${key}`,
      mimeType: 'video/webm; codecs="vp9, opus"',
      sourceId: `src-${key}`,
      statusUrl: `/api/videos/${id}/playback`,
      retryAfterSeconds: 5,
      storyboard: null,
      streamOrigin: null,
    },
  };
}

function captionsData(): Record<string, unknown> {
  return {
    id: "v1",
    revision: 1,
    duration_ms: 60_000,
    segments: [{ id: 1, start_ms: 0, end_ms: 60_000, source_text: "字幕" }],
    translation_cues: [],
  };
}

function mountShell(props: Record<string, unknown> = {}, slots?: ComponentMountingOptions<typeof PlayerShell>["slots"]): VueWrapper {
  const shell = mount(PlayerShell, {
    props: {
      playerId: "videoPlayer",
      media: media("v1", "k1"),
      loadEngine: noLoad,
      captionsData: () => captionsData(),
      ...props,
    },
    ...(slots ? { slots } : {}),
    attachTo: document.body,
  });
  mounted.push(shell);
  return shell;
}

/** VTU's mount generics drop `defineExpose` members — read them typed. */
function shellVm(wrapper: VueWrapper): InstanceType<typeof PlayerShell> {
  return wrapper.vm as InstanceType<typeof PlayerShell>;
}

describe("PlayerShell fallback chapters host", () => {
  it("renders the classic chapters host by default", async () => {
    const shell = mountShell();
    await flushPromises();
    expect(shell.findAll('[data-testid="player-chapters-root"]')).toHaveLength(1);
  });

  it("omits the classic chapters host when showChaptersHost is false", async () => {
    const shell = mountShell({ showChaptersHost: false });
    await flushPromises();
    expect(shell.find('[data-testid="player-chapters-root"]').exists()).toBe(false);
  });
});

describe("PlayerShell media node stability (P03, X09)", () => {
  it("never rebuilds the <video> across panel toggles, theme changes and list updates", async () => {
    const shell = mountShell({}, { periphery: () => h("div", { class: "ask-panel" }, "面板") });
    await flushPromises();
    const video = shell.find("video").element as HTMLVideoElement;
    video.setAttribute("data-marker", "stable");

    // 開面板/關面板（v-if 只切周邊）
    await shell.setProps({ showPeriphery: false });
    await flushPromises();
    expect(shell.find(".ask-panel").exists()).toBe(false);
    await shell.setProps({ showPeriphery: true });
    await flushPromises();
    expect(shell.find(".ask-panel").exists()).toBe(true);

    // 換主題/時區（頁面級 class churn around the player）
    document.documentElement.classList.add("theme-dark");
    document.documentElement.setAttribute("data-timezone", "Asia/Taipei");

    // 更新清單：同身分新物件（library refresh）— 不得觸碰來源與節點
    const stub = mediaStub as MediaStubEnv;
    stub.configure(video, { currentTime: 42.5, duration: 60, readyState: 4, paused: false, playbackRate: 1.5 });
    const loadsBefore = stub.counters(video).load;
    await shell.setProps({ media: media("v1", "k1") });
    await flushPromises();

    const after = shell.find("video").element as HTMLVideoElement;
    expect(after).toBe(video);
    expect(after.getAttribute("data-marker")).toBe("stable");
    // Range 續播不重設播放頭：same identity + same src → element untouched.
    expect(stub.counters(after).load).toBe(loadsBefore);
    expect(stub.state(after).currentTime).toBe(42.5);
    expect(stub.state(after).paused).toBe(false);
    expect(stub.state(after).playbackRate).toBe(1.5);
    expect(after.getAttribute("src")).toBe("/playback/k1.webm");
  });

  it("switches only the source when the media identity changes (X09/X10)", async () => {
    const shell = mountShell();
    await flushPromises();
    const video = shell.find("video").element as HTMLVideoElement;
    video.setAttribute("data-marker", "stable");

    await shell.setProps({ media: media("v2", "k2") });
    await flushPromises();
    expect(shell.find("video").element).toBe(video);
    expect(video.getAttribute("data-marker")).toBe("stable");
    expect(video.getAttribute("src")).toBe("/playback/k2.webm");
  });
});

describe("PlayerShell mount/unmount leak cycle (P13)", () => {
  it("100 cycles leave zero residual listeners, timers, object URLs and observers", async () => {
    vi.useFakeTimers();
    ledger = installListenerLedger([document, document.body]);
    const objectUrls = urls as ObjectUrlLedger;
    observers = installObserverLedger();
    const cycles = 100;

    for (let index = 0; index < cycles; index += 1) {
      const shell = mountShell();
      await flushPromises();
      const video = shell.find("video").element as HTMLVideoElement;
      mediaStub?.configure(video, { duration: 60, readyState: 4 });
      // Drive one caption render so each cycle exercises object-URL handling.
      video.dispatchEvent(new Event("loadedmetadata"));
      await flushPromises();
      shell.unmount();
      mounted.pop();
      await flushPromises();
    }

    // Document/body listeners (controls fullscreenchange, shortcut keydown …)
    // are all back to baseline (5.4.6 capture symmetry).
    expect(ledger.active.size).toBe(0);
    // No engine/board/poll/resume timer survives the cycles.
    expect(vi.getTimerCount()).toBe(0);
    // Every native-track object URL created per cycle was revoked (X20).
    expect(objectUrls.created.length).toBeGreaterThanOrEqual(cycles);
    expect(objectUrls.pending()).toHaveLength(0);
    // The captions engine observed player+container per cycle and disconnected
    // exactly one observer per cycle on destroy.
    expect(observers.observed).toBeGreaterThanOrEqual(cycles * 2);
    expect(observers.disconnected).toBeGreaterThanOrEqual(cycles);
  }, 60_000);
});

describe("PlayerShell watch reporter singleton (N01-N04, X14)", () => {
  function stubWatchFetch(events: string[] = []): { calls: number[] } {
    const calls: number[] = [];
    vi.stubGlobal("fetch", (input: RequestInfo | URL, init?: RequestInit): Promise<unknown> => {
      calls.push(Date.now());
      const body = typeof init?.body === "string" ? (JSON.parse(init.body) as { event?: unknown }) : null;
      if (body && typeof body.event === "string") events.push(body.event);
      void input;
      return Promise.resolve(jsonResponse({ ok: true }));
    });
    return { calls };
  }

  it("creates exactly one tracker per page; the second player fails loudly (X14/N04)", async () => {
    const createSpy = vi.spyOn(window.VidoraWatch, "create");
    stubWatchFetch();
    const first = mountShell();
    await flushPromises();
    expect(createSpy).toHaveBeenCalledTimes(1);

    const second = mountShell({ playerId: "shareVideo", media: media("v2", "k2") });
    await flushPromises();
    // A second reporter would double-count every heartbeat — rejected instead.
    expect(shellVm(second).watchStatus).toBe("failed");
    expect(createSpy).toHaveBeenCalledTimes(1);

    // Releasing the first frees the page slot again.
    first.unmount();
    mounted = mounted.filter((shell) => shell !== first);
    await flushPromises();
    const third = mountShell({ playerId: "videoPlayer" });
    await flushPromises();
    expect(shellVm(third).watchStatus).toBe("active");
    expect(createSpy).toHaveBeenCalledTimes(2);
  });

  it("dispose stops the reporting loop — no request is ever sent afterwards (N04)", async () => {
    vi.useFakeTimers();
    const events: string[] = [];
    const fetches = stubWatchFetch(events);
    const shell = mountShell({
      watchTarget: { videoId: "v1", url: "/api/videos/v1/watch" },
    });
    await vi.advanceTimersByTimeAsync(0);
    const video = shell.find("video").element as HTMLVideoElement;
    const stub = mediaStub as MediaStubEnv;
    // S12: loading metadata alone reports nothing.
    stub.configure(video, { duration: 60, readyState: 4, paused: true });
    video.dispatchEvent(new Event("loadedmetadata"));
    await vi.advanceTimersByTimeAsync(0);
    expect(fetches.calls).toHaveLength(0);

    // Recording starts on the playing transition only.
    stub.configure(video, { paused: false });
    video.dispatchEvent(new Event("playing"));
    await vi.advanceTimersByTimeAsync(0);
    expect(fetches.calls).toHaveLength(1);

    shell.unmount();
    mounted = mounted.filter((item) => item !== shell);
    await vi.advanceTimersByTimeAsync(0);
    // The dispose-time teardown closes the session with one final report —
    // that send is initiated *during* release() (legacy pagehide semantics).
    const settled = fetches.calls.length;
    expect(events).toEqual(["start", "ended"]); // N01/N02 order, no duplicates

    // dispose 後無新請求 (N04): events and timers may fire, nothing is sent.
    await vi.advanceTimersByTimeAsync(3_600_000);
    video.dispatchEvent(new Event("playing"));
    video.dispatchEvent(new Event("timeupdate"));
    await vi.advanceTimersByTimeAsync(3_600_000);
    expect(fetches.calls).toHaveLength(settled);
    expect(events).toEqual(["start", "ended"]);
    expect(vi.getTimerCount()).toBe(0);
  });
});
