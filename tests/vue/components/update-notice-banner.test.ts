/**
 * UpdateNoticeBanner 重新整理頁面 — the `collectPositions` seam (D04/X27).
 *
 * With the seam (the workspace player) the live `{id, hashed source, time,
 * rate, paused}` entry lands in the `vidora:update-resume:v1` envelope before
 * the reload — the capture path asserted through the real service. Without
 * the seam (home/history) the refresh keeps the legacy pages-without-players
 * forget-only path (update-notice.ts:292-322).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import UpdateNoticeBanner from "@/components/UpdateNoticeBanner.vue";
import type { ResponseLike } from "@/api/transport";
import type { AppVersionInfo } from "@/core/dto";
import { RESUME_STORAGE_KEY, type ResumeEnvelope, type ResumePosition } from "@/core/updateResume";

const PAGE_REVISION = "a".repeat(64);
const POSITION: ResumePosition = {
  id: "videoPlayer",
  source: "e".repeat(64),
  time: 42,
  rate: 1.25,
  paused: false,
};

function jsonResponse(body: unknown): ResponseLike {
  const text = JSON.stringify(body);
  return {
    ok: true,
    status: 200,
    headers: { get: (name: string) => (name.toLowerCase() === "content-type" ? "application/json" : null) },
    async json() { return JSON.parse(text) as unknown; },
    async text() { return text; },
    async blob() { return new Blob([text]); },
  };
}

let wrapper: VueWrapper | null = null;
let reload: ReturnType<typeof vi.fn<() => void>>;

beforeEach(() => {
  // Make the notice visible with an enabled refresh button: the page's meta
  // revision differs from the served one (X3 — the banner only informs).
  const meta = document.createElement("meta");
  meta.setAttribute("name", "vidora-app-revision");
  meta.setAttribute("content", PAGE_REVISION);
  meta.setAttribute("data-test", "revision");
  document.head.append(meta);
  const served: AppVersionInfo = { revision: "b".repeat(64), version: "test" };
  vi.stubGlobal("fetch", () => Promise.resolve(jsonResponse(served)));
  window.sessionStorage.clear();
  reload = vi.fn();
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = null;
  document.head.querySelector('[data-test="revision"]')?.remove();
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
});

describe("UpdateNoticeBanner 重新整理頁面 (D04/X27, update-notice.ts:292-322)", () => {
  it("captures the player seam's positions into the resume envelope before reloading (有 seam)", async () => {
    const collectPositions = vi.fn((): ResumePosition[] => [POSITION]);
    wrapper = mount(UpdateNoticeBanner, { props: { collectPositions, reload } });
    await flushPromises(); // onMounted checkNow → newer revision → visible

    const button = wrapper.get("button");
    expect(button.text()).toBe("重新整理頁面");
    expect(button.attributes("disabled")).toBeUndefined();
    await button.trigger("click");
    // The reload fires strictly after the capture (update-notice.ts:322-323),
    // so waiting for it also waits out the async SHA-256 source fingerprint.
    await vi.waitFor(() => {
      expect(reload).toHaveBeenCalledTimes(1);
    });

    expect(collectPositions).toHaveBeenCalledTimes(1);
    const raw = window.sessionStorage.getItem(RESUME_STORAGE_KEY);
    expect(raw).not.toBeNull();
    const envelope = JSON.parse(raw ?? "null") as ResumeEnvelope;
    expect(envelope.players).toEqual([POSITION]);
  });

  it("keeps the forget-only refresh without the seam (無 seam, pages without players)", async () => {
    // A stale envelope must still die before the reload.
    window.sessionStorage.setItem(RESUME_STORAGE_KEY, JSON.stringify({
      page: "f".repeat(64),
      createdAt: Date.now(),
      players: [],
    }));
    wrapper = mount(UpdateNoticeBanner, { props: { reload } });
    await flushPromises();

    await wrapper.get("button").trigger("click");
    await vi.waitFor(() => {
      expect(reload).toHaveBeenCalledTimes(1);
    });

    expect(window.sessionStorage.getItem(RESUME_STORAGE_KEY)).toBeNull();
  });
});
