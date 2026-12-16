import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, type VueWrapper } from "@vue/test-utils";
import {
  CAPTION_EXPORT_LANGUAGE_OPTIONS,
  captionExportLanguage,
} from "@/features/jobs/download";
import { useCaptionsStore } from "@/stores/captions";
import { useJobsStore } from "@/stores/jobs";
import { useLibraryStore } from "@/stores/library";
import { ID_A, createShellHarness, detail, type ShellHarness } from "../workspace/shellHarness";

// W08 留白⑤：downloadExport 版面語言選單（C11）。W09 CaptionOutputDialog 的
// 版面語言選項接上 downloadExport；預設值沿 exportLanguageDefault 語意
// （版面語言，app.ts:1105-1107）；播放偏好（caption_mode）不改變輸出預設。

let harness: ShellHarness;
let clickedAnchors: HTMLAnchorElement[] = [];
let anchorSpy: ReturnType<typeof vi.spyOn> | null = null;

async function openExportMenu(wrapper: VueWrapper): Promise<void> {
  await wrapper.get("#exportMenuButton").trigger("click");
  await vi.waitFor(() => expect(wrapper.find("[data-testid='export-language-select']").exists()).toBe(true));
}

beforeEach(() => {
  harness = createShellHarness();
  harness.reset();
  useJobsStore().setDeps({
    client: { listJobs: async () => [], runJobAction: async () => undefined },
    onTerminal: () => undefined,
  });
  useLibraryStore().currentVideo = detail(ID_A);
  clickedAnchors = [];
  anchorSpy = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    clickedAnchors.push(this);
  });
});

afterEach(() => {
  anchorSpy?.mockRestore();
  anchorSpy = null;
  harness.restore();
});

describe("features/jobs/download — downloadExport 版面語言選單", () => {
  it("offers the W09 CaptionOutputDialog language options with the layout-language default", async () => {
    expect(CAPTION_EXPORT_LANGUAGE_OPTIONS.map((option) => [option.value, option.label])).toEqual([
      ["original", "原文"],
      ["translated", "中文"],
      ["bilingual", "雙語"],
    ]);

    const wrapper = harness.mountShell();
    await flushPromises();
    await openExportMenu(wrapper);

    const select = wrapper.get("[data-testid='export-language-select']");
    const labels = select.findAll("option").map((option) => option.text());
    expect(labels).toEqual(["原文", "中文", "雙語"]);
    // exportLanguageDefault（版面語言；無版面 → bilingual）就是選單預設。
    expect((select.element as HTMLSelectElement).value).toBe("bilingual");
  });

  it("a playback preference never changes the output default (C11)", async () => {
    const captions = useCaptionsStore();
    const wrapper = harness.mountShell();
    await flushPromises();

    // 播放偏好：畫面字幕模式改為中文/無，都不影響輸出預設。
    captions.settings.captionMode = "translated";
    captions.settings.captionLanguageOverride = "zh";
    await openExportMenu(wrapper);
    expect(
      (wrapper.get("[data-testid='export-language-select']").element as HTMLSelectElement).value,
    ).toBe("bilingual");
  });

  it("the chosen language feeds the download URL and filename", async () => {
    const wrapper = harness.mountShell();
    await flushPromises();
    await openExportMenu(wrapper);

    const select = wrapper.get("[data-testid='export-language-select']");
    await select.setValue("original");
    await wrapper.get("[data-testid='export-format-select']").setValue("srt");
    await wrapper.get("#exportMenu form").trigger("submit");

    expect(clickedAnchors).toHaveLength(1);
    expect(clickedAnchors[0].href).toContain(
      `/api/videos/${ID_A}/captions?format=srt&language=original`,
    );
    expect(clickedAnchors[0].download).toBe("vidora-original.srt");
  });

  it("updates a single ZIP link for each bundle choice", async () => {
    const wrapper = harness.mountShell();
    await flushPromises();
    await openExportMenu(wrapper);
    const select = wrapper.get("[data-testid='bundle-kind-select']");
    for (const kind of ["all", "text", "captions"]) {
      await select.setValue(kind);
      expect(wrapper.get("[data-testid='download-bundle']").attributes("href")).toBe(`/api/videos/${ID_A}/bundle?kind=${kind}`);
    }
    const captions = wrapper.get("[data-testid='download-caption-zip']");
    expect(captions.attributes("href")).toBe(`/api/videos/${ID_A}/bundle?kind=captions`);
    await select.setValue("text");
    expect(captions.attributes("href")).toBe(`/api/videos/${ID_A}/bundle?kind=captions`);
    expect(wrapper.findAll("#exportMenu a")).toHaveLength(2);
  });

  it("an unknown pick falls back to the exportLanguageDefault semantics", () => {
    expect(captionExportLanguage("nope", "translated")).toBe("translated");
    expect(captionExportLanguage("original", "translated")).toBe("original");
    expect(captionExportLanguage(null, "bilingual")).toBe("bilingual");
  });
});
