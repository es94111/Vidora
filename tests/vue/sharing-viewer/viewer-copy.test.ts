/// <reference types="node" />
/**
 * SharePage viewer copy — S15/X33/AGENTS.md (mirrors
 * tests/vue/components/viewer-copy.test.ts's scan method).
 *
 * The viewer-facing share page must never disclose watch-event retention,
 * question retention or administrator logs — including hidden assistive text
 * (title / aria-label). This file scans the SharePage mount with every panel
 * open *and* walks the viewer source tree with the combined forbidden token
 * list (the shared components test scans the whole tree; this one pins the
 * share viewer specifically and is owned by the W11 batch).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { mount, type VueWrapper } from "@vue/test-utils";
import SharePage from "@/pages/SharePage.vue";
import type { ResponseLike } from "@/api/transport";

/** tests/vue/components/viewer-copy.test.ts FORBIDDEN + markup-contract.ts. */
const FORBIDDEN = [
  "觀看事件",
  "管理紀錄",
  "保存 90 天",
  "90 天",
  "活動紀錄",
  "提問保存",
  "本次觀看有效至",
  "個人對話與管理提問紀錄分開保存",
  "已登入：使用自己的每月 AI 額度",
  "已登入：個人對話保存在這個分享連結",
  "送出時自動附上整部逐字稿",
  "目前未登入：個人對話只留在這一頁",
  "分享內容曾變更",
  "僅顯示目前獲准觀看的影片",
];

const SRC_ROOT = [join(process.cwd(), "vue", "src"), join(process.cwd(), "frontend", "vue", "src")]
  .find((candidate) => existsSync(candidate)) ?? "";

function walkFiles(directory: string): string[] {
  if (!readdirSync) return [];
  const stat = statSync(directory);
  if (stat.isFile()) return [directory];
  const out: string[] = [];
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const full = join(directory, entry.name);
    if (entry.isDirectory()) out.push(...walkFiles(full));
    else if (entry.name.endsWith(".ts") || (entry.name.endsWith(".vue") || entry.name.endsWith(".css"))) out.push(full);
  }
  return out;
}

function collectedText(root: ParentNode): string {
  const parts: string[] = [];
  const walk = (node: ParentNode): void => {
    for (const child of Array.from(node.childNodes)) {
      if (child.nodeType === Node.TEXT_NODE) parts.push(child.textContent ?? "");
      else if (child instanceof HTMLElement) {
        parts.push(child.getAttribute("title") ?? "");
        parts.push(child.getAttribute("aria-label") ?? "");
        walk(child);
      }
    }
  };
  walk(root);
  return parts.join("\n");
}

function jsonResponse(body: unknown, status = 200): ResponseLike {
  return {
    ok: status < 400,
    status,
    headers: { get: () => "application/json" },
    text: async () => JSON.stringify(body),
    blob: async () => new Blob(),
    json: async () => body,
  };
}

let wrappers: VueWrapper[] = [];

beforeEach(() => {
  window.history.replaceState({}, "", "/s/tok-test/");
  document.body.innerHTML = "";
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("viewer copy — SharePage source tree (X33)", () => {
  it("keeps the share viewer sources free of the forbidden disclosure copy", () => {
    expect(SRC_ROOT).not.toBe("");
    const roots = [
      join(SRC_ROOT, "features", "sharing", "viewer"),
      join(SRC_ROOT, "features", "sharing", "types.ts"),
      join(SRC_ROOT, "features", "sharing", "preferenceScope.ts"),
      join(SRC_ROOT, "api", "clients", "share.ts"),
      join(SRC_ROOT, "pages", "SharePage.vue"),
      join(SRC_ROOT, "entries", "share.ts"),
    ];
    const offenders: string[] = [];
    for (const root of roots) {
      const files = walkFiles(root);
      for (const file of files) {
        const content = readFileSync(file, "utf8");
        for (const token of FORBIDDEN) {
          if (content.includes(token)) offenders.push(`${file}: ${token}`);
        }
      }
    }
    expect(offenders).toEqual([]);
  });
});

describe("viewer copy — mounted SharePage with every panel open (S15)", () => {
  it("renders unlock + player + all dock panels + snapshot without forbidden copy", async () => {
    vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
      const path = new URL(String(input), "http://localhost").pathname;
      const method = init?.method ?? "GET";
      if (path === "/api/app-version") {
        return Promise.resolve(jsonResponse({ revision: "a".repeat(64), version: "test" }));
      }
      if (path === "/s/tok-test/info") {
        return Promise.resolve(jsonResponse({
          password_required: true,
          google_required: true,
          google_authorized: true,
          google_email: "viewer@x.test",
        }));
      }
      if (path === "/s/tok-test/viewer") {
        return Promise.resolve(jsonResponse({ authenticated: true, email: "viewer@x.test" }));
      }
      if (path === "/s/tok-test/open" && method === "POST") {
        return Promise.resolve(jsonResponse({
          view: {
            id: "video-a",
            title: "原文標題",
            translated_title: "翻譯標題",
            duration_ms: 600_000,
            position_ms: null,
            media_url: "/s/tok-test/media",
            playback: {
              webm_url: "/s/tok-test/playback/src.webm",
              mime_type: 'video/webm; codecs="vp9, opus"',
              state: "ready",
              source_id: "src",
              status_url: "/s/tok-test/playback",
              retry_after: null,
              storyboard: null,
            },
            captions: {
              enabled: true,
              id: "video-a",
              revision: 1,
              preference_scope: { share_id: "share-1", video_id: "video-a" },
              schema: { fields: [], groups: [] },
              duration_ms: 600_000,
              settings: { caption_mode: "bilingual" },
              segments: [{ id: 1, start_ms: 0, end_ms: 1000, source_text: "hi", translated_text: "嗨" }],
              translation_cues: [],
              layout: null,
            },
            chapters: { enabled: true, chapters: [{ title: "開場", points: [], start_ms: 0, end_ms: 1000 }] },
            reading: {
              documents: [
                { kind: "summary_zh", title: "繁體摘要", available: true, body: "重點整理", format_error: false },
              ],
              revision: 1,
              needs_update: true,
              stale_kinds: ["summary_zh"],
              invalid_format_kinds: [],
            },
            watermark: { enabled: true, text: "僅供授權觀看", viewer: "viewer@x.test" },
            ai: {
              enabled: true,
              vision_available: true,
              anonymous: { configured: true, used: 0, limit: 3, remaining: 3 },
              memory: { enabled: true, authenticated: true, scope: "viewer" },
              web_search: { available: true, label: "Google" },
              notice: "分享者開放匿名提問。",
            },
            expires_at: null,
          },
        }));
      }
      if (/progress$/.test(path)) return Promise.resolve(jsonResponse({ position_ms: null }));
      return Promise.resolve(jsonResponse({ active: true, expires_at: null }));
    });
    const wrapper = mount(SharePage, { attachTo: document.body, global: { stubs: { teleport: true } } });
    wrappers.push(wrapper);
    const unlock = wrapper.get('[data-testid="share-unlock"]');
    await vi.waitFor(() => expect(unlock.isVisible()).toBe(true));
    const lockedCopy = collectedText(document.body);
    await unlock.get("#shareGuestPassword").setValue("fixture-password");
    await unlock.trigger("submit");
    await vi.waitFor(() => expect(wrapper.get("#shareTitle").text()).toBe("翻譯標題"));

    await wrapper.get('[data-testid="share-tool-ask"]').trigger("click");
    await vi.waitFor(() => expect(wrapper.find('[data-testid="share-ask-panel"]').isVisible()).toBe(true));
    for (const [tool, panel] of [["chapters", "share-chapters-panel"], ["style", "share-caption-settings"], ["reading", "share-reading-panel"]]) {
      await wrapper.get(`[data-testid="share-dock-tab-${tool}"]`).trigger("click");
      await vi.waitFor(() => expect(wrapper.find(`[data-testid="${panel}"]`).isVisible()).toBe(true));
    }
    await wrapper.get('[data-testid="share-more-actions"]').trigger("click");
    await vi.waitFor(() => expect(wrapper.find(".timezone-toggle").isVisible()).toBe(true));

    const rendered = lockedCopy + collectedText(document.body);
    for (const token of FORBIDDEN) {
      expect(rendered).not.toContain(token);
    }
    // Positive controls: the legacy viewer copy *does* render.
    expect(rendered).toContain("影片學習助理");
    expect(rendered).toContain("恢復分享者預設");
    expect(rendered).toContain("重點整理");
  });
});
