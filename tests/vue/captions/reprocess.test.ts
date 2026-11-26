import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { WORKSPACE_CONFIRM, type WorkspaceConfirm } from "@/features/workspace/confirmation";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import "../../../frontend/src/captions";
import SubtitleEditor from "@/features/captions/SubtitleEditor.vue";
import { REPROCESS_COPY, runVideoProcessing, type ReprocessDeps } from "@/features/captions/reprocess";
import { createTransport, type FetchLike, type ResponseLike } from "@/api/transport";
import { createWorkspaceClient } from "@/api/clients/workspace";
import { useCaptionsStore } from "@/stores/captions";
import { useLibraryStore } from "@/stores/library";
import { useSessionStore } from "@/stores/session";
import { useToast } from "@/composables/useToast";
import { decodeVideoDetail, type AppConfigInfo, type LanguageSelectionInfo, type VideoDetailInfo } from "@/api/types";
import fixtures from "./fixtures/subtitle-fixtures.json";
import { fakeClient, httpFailure, type RecordedRequest } from "./helpers";

// P6 留白④：重新執行全流程（app.ts:5670-5683 startVideoProcessing）：
// 字幕／閱讀區的「重新執行」入口 + 端點呼叫照舊碼；確認對話框文案逐字。
// 覆蓋：守衛順序與文案、確認框逐字、POST /api/videos/{id}/process 的
// `{ language_selection }` 契約、取消確認不發請求、失敗通知。

let pinia: Pinia;
let requests: RecordedRequest[];

const CONFIG_OK: AppConfigInfo = {
  searchLabel: null,
  webSearchAvailable: false,
  googleSearchAvailable: false,
  visionAvailable: false,
  aiAvailable: true,
  transcriptionAvailable: true,
  maxUploadBytes: null,
  uploadChunkBytes: null,
  version: null,
  buildCommit: null,
};

function detailFor(overrides: Record<string, unknown> = {}): VideoDetailInfo {
  const decoded = decodeVideoDetail({
    id: "A",
    title: "測試影片",
    translated_title: null,
    filename: "clip.mkv",
    folder_id: null,
    has_media: true,
    duration_ms: 60_000,
    media_size_bytes: 1,
    media_key: "key",
    last_played_ms: 0,
    favorite: false,
    source_url: null,
    tags: [],
    current_subtitle_revision: 7,
    segment_count: 7,
    folder_archived: false,
    playback: null,
    segments: fixtures.segments,
    translation_cues: fixtures.translationCues,
    settings: fixtures.settings,
    language: { mode: "auto", ids: [] },
    ...overrides,
  });
  if (!decoded) throw new Error("fixture decode failed");
  return decoded;
}

interface FlowRecord {
  notices: string[];
  confirms: string[];
  starts: Array<{ mode: string; ids: string[] }>;
}

function flowDeps(record: FlowRecord, overrides: Partial<ReprocessDeps> = {}): ReprocessDeps {
  return {
    hasMedia: true,
    transcriptionAvailable: true,
    aiAvailable: true,
    hasSegments: true,
    language: { mode: "auto", ids: [], detected: null, detectedLabel: null, mismatch: false },
    confirm: (message) => {
      record.confirms.push(message);
      return true;
    },
    notify: (message, isError) => {
      record.notices.push(`${isError ? "error" : "success"}:${message}`);
    },
    start: async (selection) => {
      record.starts.push({ mode: selection.mode, ids: [...selection.ids] });
    },
    ...overrides,
  };
}

beforeEach(() => {
  pinia = createPinia();
  requests = [];
  useToast().clear();
  window.localStorage.clear();
});

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("features/captions/reprocess — 守衛與確認（app.ts:5670-5676 逐行）", () => {
  it("runs the legacy guards in order with the verbatim copy", async () => {
    const record: FlowRecord = { notices: [], confirms: [], starts: [] };

    expect(await runVideoProcessing(flowDeps(record, { hasMedia: false }))).toBe(false);
    expect(await runVideoProcessing(flowDeps(record, { hasMedia: true, transcriptionAvailable: false }))).toBe(false);
    expect(await runVideoProcessing(flowDeps(record, { hasMedia: true, transcriptionAvailable: true, aiAvailable: false }))).toBe(false);
    expect(record.notices).toEqual([
      `error:${REPROCESS_COPY.noMedia}`,
      `error:${REPROCESS_COPY.transcriptionKeyHint}`,
      `error:${REPROCESS_COPY.aiKeyHint}`,
    ]);
    expect(record.confirms).toEqual([]);
    expect(record.starts).toEqual([]);
  });

  it("asks the verbatim confirm only when subtitles exist and a cancel starts nothing", async () => {
    const record: FlowRecord = { notices: [], confirms: [], starts: [] };
    const cancelled = flowDeps(record, { confirm: (message) => {
      record.confirms.push(message);
      return false;
    } });
    expect(await runVideoProcessing(cancelled)).toBe(false);
    expect(record.confirms).toEqual([
      "重新處理會以新的轉錄取代現有字幕，再翻譯並產生摘要與 AI 小節；人工小節編修會保留。要繼續嗎？",
    ]);
    expect(record.starts).toEqual([]);

    // 沒有字幕就不問（app.ts:5673 `activeSegments().length && …`）。
    const noSegments = flowDeps(record, { hasSegments: false });
    expect(await runVideoProcessing(noSegments)).toBe(true);
    expect(record.confirms).toHaveLength(1);
  });

  it("starts with the validated language_selection and reports the legacy notice", async () => {
    const record: FlowRecord = { notices: [], confirms: [], starts: [] };
    const language: LanguageSelectionInfo = {
      mode: "fixed", ids: ["zh"], detected: null, detectedLabel: null, mismatch: false,
    };
    expect(await runVideoProcessing(flowDeps(record, { language }))).toBe(true);
    expect(record.starts).toEqual([{ mode: "fixed", ids: ["zh"] }]);
    expect(record.notices).toEqual([`success:${REPROCESS_COPY.started}`]);
  });

  it("rejects an invalid language selection before any request (checkedLanguageSelection)", async () => {
    const record: FlowRecord = { notices: [], confirms: [], starts: [] };
    const language: LanguageSelectionInfo = {
      mode: "fixed", ids: [], detected: null, detectedLabel: null, mismatch: false,
    };
    expect(await runVideoProcessing(flowDeps(record, { language }))).toBe(false);
    expect(record.notices).toEqual(["error:指定單一語言時必須選擇一種語言。"]);
    expect(record.starts).toEqual([]);
  });

  it("reports the request failure without claiming success", async () => {
    const record: FlowRecord = { notices: [], confirms: [], starts: [] };
    const failing = flowDeps(record, {
      start: async () => {
        throw httpFailure(500, "處理失敗");
      },
    });
    expect(await runVideoProcessing(failing)).toBe(false);
    expect(record.notices).toEqual(["error:處理失敗"]);
  });
});

describe("features/captions/SubtitleEditor — 「重新執行」呼叫點與確認", () => {
  async function mountEditor(confirm: WorkspaceConfirm = () => false): Promise<VueWrapper> {
    const language = { mode: "auto", ids: [] };
    const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
    const store = useCaptionsStore(pinia);
    store.setClient(fake.client);
    store.attach(detailFor({ language }));
    useLibraryStore().setClient(fake.client);
    useLibraryStore().currentVideo = detailFor({ language });
    useSessionStore().capabilities = CONFIG_OK;
    const wrapper = mount(SubtitleEditor, {
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true }, provide: { [WORKSPACE_CONFIRM]: confirm } },
    });
    await flushPromises();
    return wrapper;
  }

  it("the entry confirms with the verbatim copy and posts /process with language_selection", async () => {
    const confirms: string[] = [];
    const wrapper = await mountEditor(async (message) => {
      confirms.push(message);
      return true;
    });

    const button = wrapper.get("[data-testid='reprocess-video-button']");
    expect(button.text()).toBe(REPROCESS_COPY.button);
    expect(button.attributes("disabled")).toBeUndefined();
    expect(button.attributes("title")).toBe(REPROCESS_COPY.readyTitle);

    await button.trigger("click");
    await flushPromises();

    // 確認對話框文案逐字（app.ts:5673）。
    expect(confirms).toEqual([REPROCESS_COPY.confirm]);
    // 端點呼叫照舊碼（app.ts:5678-5680）。
    expect(requests).toContainEqual({
      path: "/api/videos/A/process",
      method: "POST",
      body: { language_selection: { mode: "auto", ids: [] } },
    });
    expect(useToast().toasts.value.map((item) => item.message)).toContain(REPROCESS_COPY.started);
  });

  it("cancelling the confirm never calls the endpoint", async () => {
    const wrapper = await mountEditor(async () => false);

    await wrapper.get("[data-testid='reprocess-video-button']").trigger("click");
    await flushPromises();

    expect(requests.filter((entry) => entry.path.endsWith("/process"))).toHaveLength(0);
    expect(useToast().toasts.value.map((item) => item.message)).not.toContain(REPROCESS_COPY.started);
  });

  it("keeps the legacy disabled gates and titles (renderProcessingStatus)", async () => {
    const wrapper = await mountEditor();
    useSessionStore().capabilities = { ...CONFIG_OK, transcriptionAvailable: false };
    await flushPromises();
    const button = wrapper.get("[data-testid='reprocess-video-button']");
    expect(button.attributes("disabled")).toBeDefined();
    expect(button.attributes("title")).toBe(REPROCESS_COPY.transcriptionKeyHint);
  });
});

describe("api/clients workspace.startVideoProcessing — wire contract", () => {
  it("posts /api/videos/{id}/process with the legacy body verbatim", async () => {
    const captured: Array<{ path: string; method: string; body: string }> = [];
    const ok: ResponseLike = {
      ok: true,
      status: 200,
      headers: { get: () => "application/json" },
      async text() {
        return "{\"job\":null}";
      },
      async json() {
        return { job: null };
      },
      async blob() {
        return new Blob();
      },
    };
    const fetchImpl: FetchLike = async (input, init) => {
      captured.push({
        path: input,
        method: init?.method ?? "GET",
        body: typeof init?.body === "string" ? init.body : "",
      });
      return ok;
    };
    const client = createWorkspaceClient({ transport: createTransport({ fetchImpl }) });

    await client.startVideoProcessing("A", { languageSelection: { mode: "fixed", ids: ["zh"] } });

    expect(captured).toHaveLength(1);
    expect(captured[0].path).toBe("/api/videos/A/process");
    expect(captured[0].method).toBe("POST");
    expect(JSON.parse(captured[0].body)).toEqual({
      language_selection: { mode: "fixed", ids: ["zh"] },
    });
  });
});
