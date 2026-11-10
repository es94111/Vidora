/**
 * ShareUpdateNotice 重新整理頁面 — D04/X27 (update-notice.ts:292-322).
 *
 * The button's promise is the legacy refresh contract: forget any stale
 * envelope, capture the live player as `{ id, hashed source, time, rate,
 * paused }` via captureResume, rewrite `?resume=<id>` for folder shares in the
 * single-parameter shape history.ts safeSharePath accepts, and only then
 * reload. Capture trouble never blocks the refresh.
 */
import { afterEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { computed, ref } from "vue";
import ShareUpdateNotice from "@/features/sharing/viewer/ShareUpdateNotice.vue";
import type { UpdateNoticeService } from "@/composables/useUpdateNotice";
import type { AppVersionInfo } from "@/core/dto";
import type { ResumePosition } from "@/core/updateResume";

const POSITION: ResumePosition = {
  id: "sharedVideo",
  source: "c".repeat(64),
  time: 91.5,
  rate: 1.5,
  paused: true,
};

interface FakeUpdateService extends UpdateNoticeService {
  captures: ResumePosition[][];
}

/** Visible, refreshable notice (reconnected) with order-tracking seams. */
function fakeService(events: string[]): FakeUpdateService {
  const service: FakeUpdateService = {
    baseline: ref("a".repeat(64)),
    latest: ref<AppVersionInfo | null>({ revision: "b".repeat(64), version: "test" }),
    changed: computed(() => true),
    disconnected: ref(false),
    reconnected: ref(true),
    checkNow: () => Promise.resolve(true),
    noteUnavailable: () => undefined,
    isTransientError: () => true,
    captureResume: (players) => {
      events.push("capture");
      service.captures.push([...players]);
      return Promise.resolve(true);
    },
    restorePosition: () => Promise.resolve(null),
    consumeResume: () => Promise.resolve(),
    forgetResume: () => {
      events.push("forget");
      return Promise.resolve();
    },
    dispose: () => undefined,
    captures: [],
  };
  return service;
}

afterEach(() => {
  window.history.replaceState(null, "", "/");
});

describe("ShareUpdateNotice 重新整理頁面 (D04/X27, update-notice.ts:292-322)", () => {
  it("captures the live position and rewrites ?resume= for folder shares before reloading", async () => {
    window.history.replaceState(null, "", "/s/tok-test/");
    const events: string[] = [];
    const service = fakeService(events);
    const wrapper = mount(ShareUpdateNotice, {
      props: {
        service,
        collectPositions: () => [POSITION],
        resumeVideoId: () => "video-b",
        reload: () => {
          events.push("reload");
        },
      },
    });
    await wrapper.get("button").trigger("click");
    await flushPromises();

    // forget-first, then the capture with the exact {time, rate, paused} —
    // and the reload happens only after both resolved.
    expect(events).toEqual(["forget", "capture", "reload"]);
    expect(service.captures).toEqual([[POSITION]]);
    // safeSharePath shape: /s/<token>/?resume=<id> as the only parameter.
    expect(window.location.pathname).toBe("/s/tok-test/");
    expect(window.location.search).toBe("?resume=video-b");
    wrapper.unmount();
  });

  it("captures without a ?resume= rewrite on single-video shares", async () => {
    window.history.replaceState(null, "", "/s/tok-test/");
    const events: string[] = [];
    const service = fakeService(events);
    const wrapper = mount(ShareUpdateNotice, {
      props: {
        service,
        collectPositions: () => [POSITION],
        resumeVideoId: () => null,
        reload: () => {
          events.push("reload");
        },
      },
    });
    await wrapper.get("button").trigger("click");
    await flushPromises();

    expect(events).toEqual(["forget", "capture", "reload"]);
    expect(service.captures).toEqual([[POSITION]]);
    expect(window.location.search).toBe("");
    wrapper.unmount();
  });

  it("keeps the forget-only refresh without the player seam", async () => {
    window.history.replaceState(null, "", "/s/tok-test/");
    const events: string[] = [];
    const service = fakeService(events);
    const wrapper = mount(ShareUpdateNotice, {
      props: {
        service,
        reload: () => {
          events.push("reload");
        },
      },
    });
    await wrapper.get("button").trigger("click");
    await flushPromises();

    expect(events).toEqual(["forget", "reload"]);
    expect(service.captures).toEqual([]);
    expect(window.location.search).toBe("");
    wrapper.unmount();
  });

  it("still reloads when the capture fails (update-notice.ts:322)", async () => {
    window.history.replaceState(null, "", "/s/tok-test/");
    const events: string[] = [];
    const service = fakeService(events);
    service.captureResume = () => {
      events.push("capture");
      return Promise.reject(new Error("storage blocked"));
    };
    const wrapper = mount(ShareUpdateNotice, {
      props: {
        service,
        collectPositions: () => [POSITION],
        resumeVideoId: () => "video-b",
        reload: () => {
          events.push("reload");
        },
      },
    });
    await wrapper.get("button").trigger("click");
    await flushPromises();

    expect(events).toEqual(["forget", "capture", "reload"]);
    expect(service.captures).toEqual([]);
    wrapper.unmount();
  });
});
