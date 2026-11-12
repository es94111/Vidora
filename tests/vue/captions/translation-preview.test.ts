import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia, type Pinia } from "pinia";
import TranslationPreviewDialog from "@/features/captions/TranslationPreviewDialog.vue";
import type { WorkspaceSubtitleApi } from "@/api/clients/workspace";
import type { JobDetailInfo, TranslationPreviewInfo } from "@/api/types";
import { useCaptionsStore } from "@/stores/captions";
import { useJobsStore } from "@/stores/jobs";
import { useLibraryStore } from "@/stores/library";
import { useToast } from "@/composables/useToast";
import { fakeClient, httpFailure } from "./helpers";
import { clientDouble, createShellHarness, ID_A, type ShellHarness } from "../workspace/shellHarness";

// P6 留白③：候選翻譯比較／套用對話框（app.ts:3458-3533 逐行為對齊）：
// 候選譯文讀取、原文／目前譯文／候選譯文三欄比較、套用／略過（保留目前字幕）、
// 衝突語意照既有 revision 契約（409 保留草稿、可讀遠端、不自動覆寫）。

type PreviewClient = Pick<WorkspaceSubtitleApi, "getTranslationPreview" | "applyTranslationPreview">;

const VIDEO_ID = ID_A;
const PREVIEW_ID = "preview-1";

let pinia: Pinia;
let wrappers: VueWrapper[] = [];

function freshPreview(overrides: Partial<TranslationPreviewInfo> = {}): TranslationPreviewInfo {
  return {
    id: PREVIEW_ID,
    videoId: VIDEO_ID,
    baseRevision: 7,
    stale: false,
    items: [
      {
        startMs: 1_000,
        endMs: 2_500,
        sourceText: "hello",
        currentText: null,
        candidateText: "哈囉",
      },
      {
        startMs: 3_000,
        endMs: 4_000,
        sourceText: "",
        currentText: "現有譯文",
        candidateText: "",
      },
    ],
    ...overrides,
  };
}

type PreviewStep = TranslationPreviewInfo | { reject: unknown };

function previewClient(options: { steps?: PreviewStep[]; applyError?: unknown } = {}): {
  client: PreviewClient;
  calls: string[];
} {
  const calls: string[] = [];
  const steps = [...(options.steps ?? [freshPreview()])];
  const client: PreviewClient = {
    async getTranslationPreview(videoId, previewId) {
      calls.push(`GET ${videoId}/${previewId}`);
      const next = steps.length > 1 ? steps.shift() : steps[0];
      if (next === undefined) return freshPreview();
      if ("reject" in next) throw next.reject;
      return next;
    },
    async applyTranslationPreview(videoId, previewId) {
      calls.push(`APPLY ${videoId}/${previewId}`);
      if (options.applyError) throw options.applyError;
    },
  };
  return { client, calls };
}

function mountPreview(client: PreviewClient): VueWrapper {
  const wrapper = mount(TranslationPreviewDialog, {
    props: { open: true, videoId: VIDEO_ID, previewId: PREVIEW_ID, client },
    global: { plugins: [pinia], stubs: { teleport: true } },
    attachTo: document.body,
  });
  wrappers.push(wrapper);
  return wrapper;
}

beforeEach(() => {
  pinia = createPinia();
  setActivePinia(pinia);
  wrappers = [];
  useToast().clear();
  useLibraryStore().setClient(clientDouble());
  useCaptionsStore().setClient(fakeClient().client);
});

afterEach(() => {
  for (const wrapper of wrappers) {
    if (!wrapper.vm.$.isUnmounted) wrapper.unmount();
  }
  wrappers = [];
  document.body.innerHTML = "";
});

describe("features/captions/TranslationPreviewDialog — 比較呈現", () => {
  it("renders the three-column comparison with the legacy fallbacks and status verbatim", async () => {
    const { client, calls } = previewClient();
    const wrapper = mountPreview(client);
    await flushPromises();

    expect(calls).toEqual([`GET ${VIDEO_ID}/${PREVIEW_ID}`]);
    const rows = wrapper.findAll(".translation-preview-row");
    expect(rows).toHaveLength(2);
    // app.ts:3465 `${formatTime(start)} – ${formatTime(end)}`.
    expect(rows[0].find(".translation-preview-time").text()).toBe("00:00:01 – 00:00:02");
    expect(rows[0].text()).toContain("原文");
    expect(rows[0].text()).toContain("hello");
    expect(rows[0].text()).toContain("目前譯文");
    expect(rows[0].text()).toContain("（目前沒有譯文）");
    expect(rows[0].text()).toContain("候選譯文");
    expect(rows[0].text()).toContain("哈囉");
    // 空欄位 →（空白）（app.ts:3475）。
    expect(rows[1].text()).toContain("（空白）");
    expect(rows[1].text()).toContain("現有譯文");

    // app.ts:3484-3486 fresh 狀態文案逐字。
    expect(wrapper.get("[data-testid='translation-preview-status']").text()).toBe(
      "候選根據字幕修訂 r7 產生，共 2 段。檢視完成後可套用，套用會保留目前字幕版本。",
    );
    expect(wrapper.get("[data-testid='translation-preview-apply']").attributes("disabled")).toBeUndefined();
    expect(wrapper.get("[data-testid='translation-preview-apply']").text()).toBe("套用候選並建立新版本");
    expect(wrapper.get("[data-testid='translation-preview-skip']").text()).toBe("保留目前字幕");
    expect(wrapper.text()).toContain("逐段比較原文、目前譯文與候選譯文；只有按下套用才會建立新字幕版本。");
  });

  it("略過（保留目前字幕）closes without applying anything", async () => {
    const { client, calls } = previewClient();
    const wrapper = mountPreview(client);
    await flushPromises();

    await wrapper.get("[data-testid='translation-preview-skip']").trigger("click");
    await flushPromises();

    expect(wrapper.emitted("close")).toHaveLength(1);
    expect(calls).toEqual([`GET ${VIDEO_ID}/${PREVIEW_ID}`]); // 沒有任何寫入
  });
});

describe("features/captions/TranslationPreviewDialog — 套用", () => {
  it("applies through POST …/apply once and reports the legacy notice", async () => {
    const { client, calls } = previewClient();
    const wrapper = mountPreview(client);
    await flushPromises();

    await wrapper.get("[data-testid='translation-preview-apply']").trigger("click");
    await flushPromises();

    expect(calls).toEqual([
      `GET ${VIDEO_ID}/${PREVIEW_ID}`,
      `APPLY ${VIDEO_ID}/${PREVIEW_ID}`,
    ]);
    expect(wrapper.emitted("close")).toHaveLength(1);
    expect(wrapper.emitted("applied")).toHaveLength(1);
    expect(useToast().toasts.value.map((item) => item.message)).toContain(
      "候選譯文已套用，原字幕已保留為可回復版本",
    );
  });

  it("a stale candidate renders the conflict copy and cannot be applied", async () => {
    const { client, calls } = previewClient({
      steps: [freshPreview({ stale: true, baseRevision: 8 })],
    });
    const wrapper = mountPreview(client);
    await flushPromises();

    expect(wrapper.get("[data-testid='translation-preview-status']").text()).toBe(
      "這份候選是根據字幕修訂 r8 產生；目前字幕已更新，為保護新修改，不能套用。",
    );
    const apply = wrapper.get("[data-testid='translation-preview-apply']");
    expect(apply.attributes("disabled")).toBeDefined();
    expect(calls).toEqual([`GET ${VIDEO_ID}/${PREVIEW_ID}`]);
  });
});

describe("features/captions/TranslationPreviewDialog — 409 衝突保留草稿（X12/E02）", () => {
  it("keeps the candidate rows, re-reads the remote preview and never auto-applies", async () => {
    const { client, calls } = previewClient({
      steps: [
        freshPreview(),
        freshPreview({ stale: true, baseRevision: 8 }),
      ],
      applyError: httpFailure(409, "字幕已更新", 8),
    });
    const wrapper = mountPreview(client);
    await flushPromises();

    await wrapper.get("[data-testid='translation-preview-apply']").trigger("click");
    await flushPromises();

    // 一次套用、失敗後重讀遠端（app.ts:3521-3527），絕不自動重送。
    expect(calls).toEqual([
      `GET ${VIDEO_ID}/${PREVIEW_ID}`,
      `APPLY ${VIDEO_ID}/${PREVIEW_ID}`,
      `GET ${VIDEO_ID}/${PREVIEW_ID}`,
    ]);
    // 草稿（候選比較）保留、對話框不關。
    expect(wrapper.findAll(".translation-preview-row")).toHaveLength(2);
    expect(wrapper.emitted("close")).toBeUndefined();
    // 重讀後是 stale → 衝突文案 + 不能套用。
    expect(wrapper.get("[data-testid='translation-preview-status']").text()).toBe(
      "這份候選是根據字幕修訂 r8 產生；目前字幕已更新，為保護新修改，不能套用。",
    );
    expect(wrapper.get("[data-testid='translation-preview-apply']").attributes("disabled")).toBeDefined();
  });

  it("keeps the actionable apply error when even the re-read fails", async () => {
    const { client } = previewClient({
      steps: [freshPreview(), { reject: httpFailure(500, "讀取失敗") }],
      applyError: httpFailure(409, "字幕已更新", 8),
    });
    const wrapper = mountPreview(client);
    await flushPromises();

    await wrapper.get("[data-testid='translation-preview-apply']").trigger("click");
    await flushPromises();

    // app.ts:3522-3527：重讀失敗時保留可操作的套用錯誤。
    expect(wrapper.get("[data-testid='translation-preview-status']").text()).toBe("字幕已更新");
    expect(wrapper.findAll(".translation-preview-row")).toHaveLength(2);
  });
});

describe("features/captions/TranslationPreviewDialog — 讀取失敗", () => {
  it("reports the legacy load-failure notice", async () => {
    const { client } = previewClient({ steps: [{ reject: httpFailure(502, "服務不可用") }] });
    mountPreview(client);
    await flushPromises();

    expect(useToast().toasts.value.map((item) => item.message)).toContain(
      "候選翻譯無法載入：服務不可用",
    );
  });
});

describe("features/workspace — translationPreviewOpener seam 掛到 JobCenterPanel", () => {
  let harness: ShellHarness;
  let originalFetch: typeof globalThis.fetch;

  beforeEach(() => {
    harness = createShellHarness();
    harness.reset();
    originalFetch = globalThis.fetch;
    globalThis.fetch = (async (input: string | URL | Request) => {
      const body = {
        preview: {
          id: PREVIEW_ID,
          video_id: ID_A,
          base_revision: 7,
          stale: false,
          items: [{ start_ms: 1_000, end_ms: 2_500, source_text: "hello", current_text: null, candidate_text: "哈囉" }],
        },
      };
      void input;
      return {
        ok: true,
        status: 200,
        headers: { get: () => "application/json" },
        text: async () => JSON.stringify(body),
        json: async () => body,
        blob: async () => new Blob(),
      };
    }) as unknown as typeof globalThis.fetch;
  });

  afterEach(() => {
    globalThis.fetch = originalFetch;
    harness.restore();
  });

  it("the 檢視候選譯文 action goes from hidden to usable and opens the compare dialog", async () => {
    const job: JobDetailInfo = {
      id: "job-preview",
      kind: "translate_preview",
      status: "completed",
      videoId: ID_A,
      videoTitle: "教材",
      step: "",
      progress: 100,
      attempt: 1,
      error: null,
      createdAt: "2026-11-10T00:00:00.000Z",
      startedAt: "2026-11-10T00:00:01.000Z",
      finishedAt: "2026-11-10T00:00:09.000Z",
      resultAssetId: null,
      checkpoint: { embedVideo: null, translationPreviewId: PREVIEW_ID },
    };
    useJobsStore().setDeps({
      client: { listJobs: async () => [job], runJobAction: async () => undefined },
      onTerminal: () => undefined,
    });

    const wrapper = harness.mountShell();
    await flushPromises();
    await wrapper.get("#workspaceEmptyMoreButton").trigger("click");
    await wrapper.get('[data-panel-id="jobs"]').trigger("click");
    await flushPromises();
    await flushPromises();
    // usePoller 的首輪排在 setTimeout(0)（real timers）：跨一個 macrotask。
    await new Promise((resolve) => setTimeout(resolve, 0));
    await flushPromises();

    // seam 掛上後動作鈕由隱藏→可用（JobCenterPanel prop 契約）。
    const review = wrapper.findAll("button").find((button) => button.text() === "檢視候選譯文");
    expect(review).toBeTruthy();

    await review?.trigger("click");
    await flushPromises();
    await flushPromises();

    // app.ts:5455-5461：開影片後開啟比較對話框，候選列已渲染。
    const rows = wrapper.findAll(".translation-preview-row");
    expect(rows).toHaveLength(1);
    expect(rows[0].text()).toContain("哈囉");
  });
});
