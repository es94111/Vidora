import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { WORKSPACE_CONFIRM } from "@/features/workspace/confirmation";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import { decodeVideoDetail } from "@/api/types";
import type { Transport, TransportRequest, TransportResult } from "@/api/transport";
import ReportProblemDialog from "@/features/feedback/ReportProblemDialog.vue";
import { createFeedbackClient } from "@/features/feedback/client";
import { useLibraryStore } from "@/stores/library";

function detailFor() {
  const decoded = decodeVideoDetail({
    id: "video-1",
    title: "選取的影片",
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
    current_subtitle_revision: 0,
    segment_count: 0,
    folder_archived: false,
    playback: null,
    segments: [],
    translation_cues: [],
    settings: {},
    language: { mode: "auto", ids: [] },
  });
  if (!decoded) throw new Error("video fixture decode failed");
  return decoded;
}

function response(body: unknown, status = 201): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}

let pinia: ReturnType<typeof createPinia>;

beforeEach(() => {
  pinia = createPinia();
  window.localStorage.clear();
});

afterEach(() => {
  document.body.innerHTML = "";
  vi.unstubAllGlobals();
});

describe("problem report client", () => {
  it("posts only the explicitly supplied description and video context", async () => {
    const calls: { path: string; request: TransportRequest }[] = [];
    const transport: Transport = {
      send(path, request = {}) {
        calls.push({ path, request });
        return Promise.resolve({ status: 201, body: { report: { id: 9, created_at: "2026-11-10T00:00:00Z" } } } satisfies TransportResult);
      },
    };
    const client = createFeedbackClient({ transport });
    await client.submit({ description: "畫面沒有載入", videoId: "video-1" });

    expect(calls).toHaveLength(1);
    expect(calls[0].path).toBe("/api/feedback");
    expect(calls[0].request.method).toBe("POST");
    expect(JSON.parse(String(calls[0].request.body))).toEqual({
      description: "畫面沒有載入",
      video_id: "video-1",
    });
  });
});

describe("ReportProblemDialog", () => {
  it("omits video context by default and sends only when the user opts in", async () => {
    useLibraryStore(pinia).currentVideo = detailFor();
    const responses = [
      response({ report: { id: 10, created_at: "2026-11-10T00:00:00Z" } }),
      response({ report: { id: 11, created_at: "2026-11-10T00:00:01Z" } }),
    ];
    const calls: { path: RequestInfo | URL; init: RequestInit | undefined }[] = [];
    const fetchMock = vi.fn(async (path: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ path, init });
      const next = responses.shift();
      if (!next) throw new Error("unexpected request");
      return next;
    });
    vi.stubGlobal("fetch", fetchMock);
    const wrapper = mount(ReportProblemDialog, {
      props: { open: true },
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    await wrapper.get("textarea").setValue("影片無法播放");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({ description: "影片無法播放" });
    expect(wrapper.emitted("submitted")).toHaveLength(1);

    await wrapper.setProps({ open: true });
    await wrapper.get("textarea").setValue("字幕顯示錯誤");
    await wrapper.get("input[type='checkbox']").setValue(true);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(JSON.parse(String(calls[1].init?.body))).toEqual({
      description: "字幕顯示錯誤",
      video_id: "video-1",
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);
    wrapper.unmount();
  });

  it("keeps the draft and shows an error after a failed submission", async () => {
    const fetchMock = vi.fn(async () => response({ message: "服務暫時無法使用" }, 503));
    vi.stubGlobal("fetch", fetchMock);
    const wrapper = mount(ReportProblemDialog, {
      props: { open: true },
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    await wrapper.get("textarea").setValue("目前頁面發生錯誤");
    await wrapper.get("form").trigger("submit");
    await flushPromises();

    expect(wrapper.get("textarea").element.value).toBe("目前頁面發生錯誤");
    expect(wrapper.get("[role='alert']").text()).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledOnce();
    wrapper.unmount();
  });

  it("blocks closing and duplicate submits, and ignores a late response after a parent close/reopen", async () => {
    const first = deferred<Response>();
    const calls: { path: RequestInfo | URL; init: RequestInit | undefined }[] = [];
    const fetchMock = vi.fn((path: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ path, init });
      return calls.length === 1 ? first.promise : Promise.resolve(response({
        report: { id: 13, created_at: "2026-11-10T00:00:02Z" },
      }));
    });
    vi.stubGlobal("fetch", fetchMock);
    const confirm = vi.fn(() => true);
    const wrapper = mount(ReportProblemDialog, {
      props: { open: true },
      global: { plugins: [pinia], stubs: { teleport: true }, provide: { [WORKSPACE_CONFIRM]: confirm } },
    });
    await flushPromises();
    await wrapper.get("textarea").setValue("舊回報草稿");
    await wrapper.get("form").trigger("submit");
    await wrapper.get("form").trigger("submit");

    expect(fetchMock).toHaveBeenCalledOnce();
    expect((wrapper.get("textarea").element as HTMLTextAreaElement).disabled).toBe(true);
    expect((wrapper.get(".problem-report__cancel").element as HTMLButtonElement).disabled).toBe(true);
    await wrapper.get(".vidora-dialog-close").trigger("click");
    await wrapper.get(".vidora-dialog-backdrop").trigger("keydown", { key: "Escape" });
    expect(wrapper.emitted("request-close")).toBeUndefined();
    expect(confirm).not.toHaveBeenCalled();

    await wrapper.setProps({ open: false });
    await wrapper.setProps({ open: true });
    await wrapper.get("textarea").setValue("新回報草稿");
    first.resolve(response({ report: { id: 12, created_at: "2026-11-10T00:00:01Z" } }));
    await flushPromises();
    expect(wrapper.get("textarea").element.value).toBe("新回報草稿");
    expect(wrapper.emitted("submitted")).toBeUndefined();
    expect(wrapper.emitted("request-close")).toBeUndefined();

    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(wrapper.emitted("submitted")).toHaveLength(1);
    wrapper.unmount();
  });

  it("clears the draft when the user confirms discarding it", async () => {
    const fetchMock = vi.fn(async () => response({ report: { id: 14, created_at: "2026-11-10T00:00:03Z" } }));
    vi.stubGlobal("fetch", fetchMock);
    const wrapper = mount(ReportProblemDialog, {
      props: { open: true },
      global: { plugins: [pinia], stubs: { teleport: true }, provide: { [WORKSPACE_CONFIRM]: () => true } },
    });
    await flushPromises();
    const library = useLibraryStore();
    expect(library.guardActive()).toBe(false);
    await wrapper.get("textarea").setValue("不再送出的內容");
    expect(library.guardActive("draft")).toBe(true);
    await wrapper.get(".problem-report__cancel").trigger("click");
    expect(wrapper.get("textarea").element.value).toBe("");
    expect(wrapper.emitted("request-close")).toEqual([["button"]]);
    expect(library.guardActive()).toBe(false);
    wrapper.unmount();
  });
});
