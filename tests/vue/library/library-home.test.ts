import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia, type Pinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { VideoListItem } from "@/api/types";
import LibraryHome from "@/features/library/LibraryHome.vue";
import VideoThumb from "@/features/library/VideoThumb.vue";
import { useLibraryStore } from "@/stores/library";

let pinia: Pinia;
let wrapper: VueWrapper;

function video(id: string, overrides: Partial<VideoListItem> = {}): VideoListItem {
  return {
    id, title: `影片 ${id}`, translatedTitle: null, filename: "a.mp4", folderId: null, hasMedia: true, durationMs: 600_000,
    mediaSizeBytes: 1, mediaKey: id, lastPlayedMs: 0, favorite: false, sourceUrl: null, tags: [],
    currentSubtitleRevision: null, segmentCount: 3, ...overrides,
  };
}

async function openHome(videos: VideoListItem[]): Promise<VueWrapper> {
  const store = useLibraryStore();
  store.videos = videos;
  store.status = "ready";
  wrapper = mount(LibraryHome, { global: { plugins: [pinia] } });
  await flushPromises();
  return wrapper;
}

beforeEach(() => {
  pinia = createPinia();
  setActivePinia(pinia);
});

afterEach(() => {
  wrapper.unmount();
  vi.useRealTimers();
});

describe("LibraryHome", () => {
  it("asks a new user for one thing: the first video", async () => {
    const page = await openHome([]);
    expect(page.find(".library-home").exists()).toBe(false);
    await page.findAll("button").find((button) => button.text() === "上傳檔案")?.trigger("click");
    expect(page.emitted("add-video")).toEqual([["file"]]);
  });

  it("brings back what was being watched and what waits for an answer", async () => {
    const page = await openHome([
      video("a", { lastPlayedMs: 60_000, lastPlayedAt: "2026-12-02T00:00:00Z" }),
      video("b", { proofreadingOpen: 3 }),
    ]);
    expect(page.get("[data-testid=home-resume]").text()).toContain("看到 1:00，剩 9 分鐘");
    const waiting = page.get("[data-testid=home-waiting]");
    expect(waiting.text()).toContain("3 處");
    await waiting.get("button").trigger("click");
    expect(page.emitted("start-review")).toEqual([["b"]]);
  });

  it("lists a long library in steps", async () => {
    const page = await openHome(Array.from({ length: 20 }, (_, at) => video(String(at))));
    const list = page.get("[data-testid=home-list]");
    expect(list.findAll("li")).toHaveLength(12);
    await list.get(".home-more").trigger("click");
    expect(list.findAll("li")).toHaveLength(20);
    expect(list.find(".home-more").exists()).toBe(false);
  });

  it("says what was searched and how to get back", async () => {
    useLibraryStore().search = "量子";
    const page = await openHome([]);
    expect(page.get("h1").text()).toBe("搜尋結果");
    expect(page.get("header [role=status]").text()).toBe("「量子」：找到 0 部影片");
    expect(page.text()).toContain("清除搜尋");
  });
});

describe("VideoThumb", () => {
  it("asks again while the poster is being made, then keeps the icon", async () => {
    vi.useFakeTimers();
    wrapper = mount(VideoThumb, { props: { video: video("a", { posterUrl: "/poster.jpg" }) }, global: { plugins: [pinia] } });
    for (const wait of [2_000, 5_000, 12_000, 30_000]) {
      await wrapper.get("img").trigger("error");
      expect(wrapper.find("img").exists()).toBe(false);
      await vi.advanceTimersByTimeAsync(wait);
    }
    await wrapper.get("img").trigger("error");
    await vi.advanceTimersByTimeAsync(120_000);
    expect(wrapper.find("img").exists()).toBe(false);
    expect(wrapper.find("svg").exists()).toBe(true);
  });
});
