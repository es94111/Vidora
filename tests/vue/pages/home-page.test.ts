/// <reference types="node" />
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { nextTick } from "vue";
import HomePage from "@/pages/HomePage.vue";
import type { ResponseLike } from "@/api/transport";
import { CHAPTER_STARTS, LESSON_SECONDS, chapterAt, clockAt } from "@/features/home/sceneMath";

// 首頁（一頁式結構、與舊版殼一致、hash 轉址）、U01（主題跨分頁）、U05（更新提示狀態）、
// U06（storage 壞值／禁用安全退回）。

const REPO_ROOT =
  [process.cwd(), join(process.cwd(), "..")].find((dir) => existsSync(join(dir, "static", "home.html"))) ?? "";

function readRepoFile(path: string): string {
  return readFileSync(join(REPO_ROOT, path), "utf8");
}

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

/** Text and names assistive technology gets, in reading order: aria-hidden subtrees are skipped,
 * a labelled link or button contributes its label instead of its contents, and a labelled
 * landmark contributes its label before its contents. */
function spokenText(root: Element): string[] {
  const out: string[] = [];
  const visit = (node: Node): void => {
    if (node.nodeType === Node.TEXT_NODE) {
      const text = (node.textContent ?? "").replace(/\s+/g, " ").trim();
      if (text) out.push(text);
      return;
    }
    if (!(node instanceof Element) || node.getAttribute("aria-hidden") === "true") return;
    const label = node.getAttribute("aria-label");
    if (label) out.push(label);
    if (label && (node.localName === "a" || node.localName === "button")) return;
    node.childNodes.forEach(visit);
  };
  root.childNodes.forEach(visit);
  return out;
}

/** One line per element and text node, for comparing the two shells' markup. Comments and
 * whitespace are ignored, and so are the attributes only one shell has: the Vue mount marker
 * and the theme toggle's label, which the theme scripts keep current at runtime. */
function describeTree(root: Element): string[] {
  const out: string[] = [];
  const visit = (node: Node, depth: number): void => {
    const pad = "  ".repeat(depth);
    if (node.nodeType === Node.TEXT_NODE) {
      const text = (node.textContent ?? "").replace(/\s+/g, " ").trim();
      if (text) out.push(`${pad}"${text}"`);
      return;
    }
    if (!(node instanceof Element)) return;
    const skipped = new Set(["data-vidora-page"]);
    if (node.hasAttribute("data-theme-toggle")) {
      skipped.add("aria-label");
      skipped.add("title");
    }
    const attributes = [...node.attributes]
      .filter((attribute) => !skipped.has(attribute.name))
      .map((attribute) => `${attribute.name}="${attribute.value}"`)
      .sort();
    out.push(`${pad}<${node.localName}${attributes.length ? ` ${attributes.join(" ")}` : ""}>`);
    node.childNodes.forEach((child) => visit(child, depth + 1));
  };
  root.childNodes.forEach((child) => visit(child, 0));
  return out;
}

describe("pages/HomePage（一頁式首頁）", () => {
  it("has only the header, the hero and the one-line footer (FR-001–FR-005, SC-008)", async () => {
    const wrapper = mountHome();
    await flushPromises();
    expect(wrapper.find('main[data-vidora-page="home"]').exists()).toBe(true);
    expect(wrapper.find("nav.home-nav").attributes("aria-label")).toBe("主要導覽");
    const links = wrapper
      .findAll("a")
      .map((node) => [node.attributes("aria-label") ?? node.text(), node.attributes("href")]);
    expect(links).toEqual([
      ["跳至主要內容", "#main"],
      ["Vidora 首頁", "/"],
      ["進入工作區", "/workspace"],
      ["開始你的學習", "/workspace"],
    ]);
    expect(wrapper.findAll("button")).toHaveLength(1);
    expect(wrapper.find("button.theme-toggle").exists()).toBe(true);
    // 沒有產品介紹段落：整頁只有主標題一個標題，沒有任何段落區塊。
    expect(wrapper.findAll("h1, h2, h3, h4, h5, h6").map((node) => node.text())).toEqual([
      "讓每一部影片，都成為你的知識。",
    ]);
    expect(wrapper.findAll("section")).toHaveLength(0);
    // 示意畫面以圖說命名（不是每個瀏覽器都會自動以 figcaption 命名 figure）。
    const caption = wrapper.find("figure.home-bar figcaption");
    expect(caption.text()).toContain("示意畫面，不會載入或播放影片");
    expect(caption.attributes("id")).toBeTruthy();
    expect(wrapper.find("figure.home-bar").attributes("aria-labelledby")).toBe(caption.attributes("id"));
    expect(wrapper.findAll("video, audio, iframe, img, object, embed")).toHaveLength(0);
    expect(wrapper.find("footer.home-footer").text()).toBe("把看過的影片，變成自己的知識。");
    // 靜止的中間那一格：第 3 章、09:20。
    expect(wrapper.find("[data-home-stage]").attributes("data-chapter")).toBe("2");
    expect(wrapper.find("[data-home-clock]").text()).toBe("09:20");
  });

  // 標記上的章節時間、總長與靜止的那一格，必須是滑鼠場景實際播放的這堂課。
  it("labels the chapters, the length and the resting frame the way the scene plays them", async () => {
    const wrapper = mountHome();
    await flushPromises();
    expect(wrapper.findAll(".home-mark-time").map((node) => node.text())).toEqual(
      CHAPTER_STARTS.map((start) => clockAt(start / LESSON_SECONDS)),
    );
    expect(wrapper.find(".home-clock-total").text()).toBe(`/ ${clockAt(1)}`);
    expect(wrapper.find("[data-home-clock]").text()).toBe(clockAt(0.5));
    expect(wrapper.find("[data-home-stage]").attributes("data-chapter")).toBe(String(chapterAt(0.5)));
  });

  it("lets assistive technology read the words, the buttons and the illustration's name only (FR-017)", async () => {
    const wrapper = mountHome();
    await flushPromises();
    expect(spokenText(wrapper.element)).toEqual([
      "跳至主要內容",
      "主要導覽",
      "Vidora 首頁",
      "切換顯示主題，目前：跟隨系統，點擊切換為亮色",
      "進入工作區",
      "為好奇心，留一個專注的空間",
      "讓每一部影片，",
      "都成為",
      "你的知識。",
      "從看過，到真正理解。",
      "用雙語字幕讀懂內容，",
      "讓 AI 整理脈絡，",
      "隨時回到值得記住的那一刻。",
      "開始你的學習",
      "學習如何學習 ·",
      "示意畫面，不會載入或播放影片",
      "把看過的影片，變成自己的知識。",
    ]);
  });

  it("renders the same markup as the legacy shell static/home.html", async () => {
    // Compare the static scene in both shells with reduced motion enabled.
    vi.stubGlobal("matchMedia", (media: string) => Object.assign(new EventTarget(), {
      media,
      matches: media === "(prefers-reduced-motion: reduce)",
    }));
    const wrapper = mountHome();
    await flushPromises();
    const legacy = new DOMParser().parseFromString(readRepoFile("static/home.html"), "text/html").body;
    expect(legacy.classList.contains("home-page")).toBe(true);
    expect(describeTree(wrapper.element)).toEqual(describeTree(legacy));
  });

  it("styles both shells from the one sheet static/home.css", () => {
    const sheet = readRepoFile("frontend/vue/src/features/home/home-page.css")
      .replace(/\/\*[\s\S]*?\*\//g, "")
      .trim();
    expect(sheet).toBe('@import "../../../../../static/home.css";');
  });

  it("runs the pointer scene on the stage while mounted", async () => {
    vi.stubGlobal("matchMedia", (media: string) => ({
      matches: false,
      media,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    const wrapper = mountHome();
    await flushPromises();
    const stage = wrapper.find("[data-home-stage]");
    expect(stage.attributes("data-scene")).toBe("on");
    wrapper.unmount();
    wrappers = wrappers.filter((item) => item !== wrapper);
    expect(stage.attributes("data-scene")).toBeUndefined();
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
