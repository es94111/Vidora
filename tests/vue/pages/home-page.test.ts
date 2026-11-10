import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { nextTick } from "vue";
import HomePage from "@/pages/HomePage.vue";
import type { ResponseLike } from "@/api/transport";

// 首頁（P3-1/P3-2 結構與 hash 轉址）、U01（主題跨分頁）、U05（更新提示狀態）、
// U06（storage 壞值／禁用安全退回）。

const REVISION_A = "a".repeat(64);
const REVISION_B = "b".repeat(64);

let wrappers: VueWrapper[] = [];
let fetchCalls: string[] = [];

function versionResponse(revision: string): ResponseLike {
  const body = { revision, version: "1.0.0" };
  return {
    ok: true,
    status: 200,
    headers: { get: () => "application/json" },
    text: async () => JSON.stringify(body),
    blob: async () => new Blob(),
    json: async () => body,
  };
}

function stubFetch(handler: (url: string) => ResponseLike | Promise<ResponseLike>): void {
  vi.stubGlobal("fetch", (input: string | URL | Request) => {
    const url = String(input);
    fetchCalls.push(url);
    return Promise.resolve(handler(url));
  });
}

function setPageRevision(revision: string): void {
  const meta = document.createElement("meta");
  meta.setAttribute("name", "vidora-app-revision");
  meta.setAttribute("content", revision);
  meta.setAttribute("data-test", "page-revision");
  document.head.append(meta);
}

function resetThemeSingleton(): void {
  window.localStorage.clear();
  window.dispatchEvent(new StorageEvent("storage", { key: "vidora-theme", newValue: null }));
}

beforeEach(() => {
  fetchCalls = [];
  window.localStorage.clear();
  setPageRevision(REVISION_A);
  stubFetch(() => versionResponse(REVISION_A));
  resetThemeSingleton();
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.head.querySelectorAll('[data-test="page-revision"]').forEach((node) => node.remove());
  document.body.innerHTML = "";
});

function mountHome(): VueWrapper {
  const wrapper = mount(HomePage);
  wrappers.push(wrapper);
  return wrapper;
}

describe("pages/HomePage（static/home.html 結構與文案）", () => {
  it("renders the legacy landing structure and copy verbatim", async () => {
    const wrapper = mountHome();
    await flushPromises();
    expect(wrapper.find('main[data-vidora-page="home"]').exists()).toBe(true);
    expect(wrapper.find("h1#hero-title").text()).toBe("讓每一部影片，都成為你的知識。");
    expect(wrapper.find("a.home-skip-link").text()).toBe("跳至主要內容");
    expect(wrapper.find("nav.home-nav").attributes("aria-label")).toBe("主要導覽");
    const links = wrapper.findAll(".home-nav-links a").map((node) => node.text());
    expect(links).toEqual(["功能特色", "如何開始", "私密與分享"]);
    expect(wrapper.find("#features h2").text()).toBe("少一點切換，多一點理解。");
    expect(wrapper.find("#how-it-works h2").text()).toBe("從一部想看的影片開始。");
    expect(wrapper.find("#privacy h2").text()).toBe("私人的收藏，有選擇的分享。");
    expect(wrapper.find("footer.home-footer p").text()).toBe("把看過的影片，變成自己的知識。");
    expect(wrapper.findAll("svg.icon-sprite symbol")).toHaveLength(7);
    expect(wrapper.find("figure.home-preview figcaption").text()).toContain("靜態示意，不會載入或播放影片");
  });

  it("keeps the update notice quiet for the current revision (§1.4.6)", async () => {
    const wrapper = mountHome();
    await flushPromises();
    expect(fetchCalls).toContain("/api/app-version");
    expect(wrapper.find("section.vidora-update-notice").exists()).toBe(false);
    // 斷線／更新都不清畫面：首頁內容維持。
    expect(wrapper.find("h1#hero-title").exists()).toBe(true);
  });
});

describe("pages/HomePage 主題（U01／U06）", () => {
  it("cycles the theme through the legacy button contract and persists vidora-theme", async () => {
    const wrapper = mountHome();
    await flushPromises();
    const button = wrapper.find("button.theme-toggle");
    expect(button.attributes("data-mode")).toBe("auto");
    expect(button.attributes("aria-label")).toBe("切換顯示主題，目前：跟隨系統，點擊切換為亮色");

    await button.trigger("click");
    expect(window.localStorage.getItem("vidora-theme")).toBe("light");
    expect(document.documentElement.dataset.themeMode).toBe("light");
    expect(button.attributes("aria-label")).toBe("切換顯示主題，目前：亮色，點擊切換為暗色");
    expect(button.attributes("title")).toBe(button.attributes("aria-label"));

    await button.trigger("click");
    expect(window.localStorage.getItem("vidora-theme")).toBe("dark");
    await button.trigger("click");
    expect(window.localStorage.getItem("vidora-theme")).toBe("auto");
  });

  it("follows cross-tab changes through the storage event (U01 跨分頁)", async () => {
    const wrapper = mountHome();
    await flushPromises();
    window.localStorage.setItem("vidora-theme", "dark");
    window.dispatchEvent(new StorageEvent("storage", { key: "vidora-theme", newValue: "dark" }));
    await nextTick();
    const button = wrapper.find("button.theme-toggle");
    expect(button.attributes("data-mode")).toBe("dark");
    expect(button.attributes("aria-label")).toContain("目前：暗色");
  });

  it("falls back safely on corrupt or blocked storage (U06/X32)", async () => {
    window.localStorage.setItem("vidora-theme", "banana");
    window.dispatchEvent(new StorageEvent("storage", { key: "vidora-theme", newValue: "banana" }));
    const wrapper = mountHome();
    await flushPromises();
    expect(wrapper.find("h1#hero-title").exists()).toBe(true);
    expect(wrapper.find("button.theme-toggle").attributes("data-mode")).toBe("auto");

    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("storage denied");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("storage denied");
    });
    const blocked = mountHome();
    await flushPromises();
    expect(blocked.find("h1#hero-title").exists()).toBe(true);
    await blocked.find("button.theme-toggle").trigger("click");
    expect(blocked.find("button.theme-toggle").attributes("data-mode")).toBe("light");
  });
});

describe("pages/HomePage 更新提示（U05／斷線不清畫面）", () => {
  it("announces a new build with the legacy copy and keeps both entries", async () => {
    stubFetch(() => versionResponse(REVISION_B));
    const wrapper = mountHome();
    await flushPromises();
    const banner = wrapper.find("section.vidora-update-notice");
    expect(banner.exists()).toBe(true);
    expect(banner.attributes("aria-label")).toBe("Vidora 更新與連線狀態");
    expect(banner.find("p").text()).toBe(
      "新版已就緒，可繼續使用目前畫面，由你決定何時重新整理；請先儲存尚未提交的編輯。",
    );
    const buttons = banner.findAll("button").map((node) => node.text());
    expect(buttons).toEqual(["重新整理頁面", "繼續使用目前畫面"]);

    await banner.findAll("button")[1].trigger("click");
    expect(wrapper.find("section.vidora-update-notice").exists()).toBe(false);
    expect(wrapper.find("h1#hero-title").exists()).toBe(true);
  });

  it("keeps the screen on disconnect and only informs (斷線不清畫面)", async () => {
    stubFetch(() => Promise.reject(new Error("offline")));
    const wrapper = mountHome();
    await flushPromises();
    const banner = wrapper.find("section.vidora-update-notice");
    expect(banner.exists()).toBe(true);
    expect(banner.find("p").text()).toBe(
      "服務暫時無法連線，正在重連；目前畫面與播放位置會保留，不會自動重新整理。" +
        " 重新整理會嘗試保留播放位置、速度與暫停狀態；請先儲存尚未提交的編輯。",
    );
    // 斷線時重新整理按鈕停用；畫面不清空。
    expect(banner.findAll("button")[0].attributes("disabled")).toBeDefined();
    expect(wrapper.find("h1#hero-title").exists()).toBe(true);
  });
});
