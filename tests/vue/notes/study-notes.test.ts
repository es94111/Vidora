import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { WORKSPACE_CONFIRM } from "@/features/workspace/confirmation";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import { decodeVideoDetail, type VideoDetailInfo } from "@/api/types";
import type { Transport, TransportRequest, TransportResult } from "@/api/transport";
import StudyNotesShelf from "@/features/notes/StudyNotesShelf.vue";
import {
  createStudyNotesClient,
  type StudyNote,
  type StudyNotesClient,
} from "@/features/notes/client";
import { useLibraryStore } from "@/stores/library";
import { useStudyNotesStore } from "@/stores/studyNotes";

interface Call {
  path: string;
  request: TransportRequest;
}

const note = (id: number, timestampMs: number, text = `note ${id}`, videoId = "A"): StudyNote => ({
  id,
  videoId,
  timestampMs,
  text,
  createdAt: "2026-11-10T00:00:00Z",
  updatedAt: "2026-11-10T00:00:00Z",
});

function detailFor(): VideoDetailInfo {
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

function wireNote(value: StudyNote): Record<string, unknown> {
  return {
    id: value.id,
    video_id: value.videoId,
    timestamp_ms: value.timestampMs,
    text: value.text,
    created_at: value.createdAt,
    updated_at: value.updatedAt,
  };
}

function transportHarness(responses: TransportResult[]) {
  const calls: Call[] = [];
  const transport: Transport = {
    send(path, request = {}) {
      calls.push({ path, request });
      const response = responses.shift();
      if (!response) throw new Error("unexpected request");
      return Promise.resolve(response);
    },
  };
  return { calls, transport };
}

let pinia: Pinia;

beforeEach(() => {
  pinia = createPinia();
  window.localStorage.clear();
});

afterEach(() => {
  document.body.innerHTML = "";
  vi.unstubAllGlobals();
});

describe("study notes API client", () => {
  it("uses the versioned notes contract for list, create, update, and delete", async () => {
    const created = note(7, 12_345, "created", "clip/1");
    const updated = { ...created, text: "updated" };
    const harness = transportHarness([
      { status: 200, body: { notes: [wireNote(created)] } },
      { status: 201, body: { note: wireNote(created) } },
      { status: 200, body: { note: wireNote(updated) } },
      { status: 200, body: { deleted: true, id: 7 } },
    ]);
    const client = createStudyNotesClient({ transport: harness.transport });

    expect(await client.list("clip/1")).toEqual([created]);
    expect(await client.create("clip/1", { timestampMs: 12_345, text: "created" })).toEqual(created);
    expect(await client.update("clip/1", 7, { timestampMs: 12_345, text: "updated" })).toEqual(updated);
    await client.delete("clip/1", 7);

    expect(harness.calls.map(({ path, request }) => [path, request.method])).toEqual([
      ["/api/videos/clip%2F1/notes", "GET"],
      ["/api/videos/clip%2F1/notes", "POST"],
      ["/api/videos/clip%2F1/notes/7", "PUT"],
      ["/api/videos/clip%2F1/notes/7", "DELETE"],
    ]);
    expect(JSON.parse(String(harness.calls[1].request.body))).toEqual({ timestamp_ms: 12_345, text: "created" });
    expect(JSON.parse(String(harness.calls[2].request.body))).toEqual({ timestamp_ms: 12_345, text: "updated" });
  });
});

describe("study notes store", () => {
  it("ignores stale loads when the selected video changes quickly", async () => {
    let resolveA: (value: StudyNote[]) => void = () => undefined;
    let resolveB: (value: StudyNote[]) => void = () => undefined;
    const client: StudyNotesClient = {
      list: vi.fn((videoId: string): Promise<StudyNote[]> => new Promise<StudyNote[]>((resolve) => {
        if (videoId === "A") resolveA = resolve;
        else resolveB = resolve;
      })),
      create: vi.fn(async () => note(3, 3_000)),
      update: vi.fn(async () => note(3, 3_000)),
      delete: vi.fn(async () => undefined),
    };
    const store = useStudyNotesStore(pinia);
    store.setClient(client);

    const loadingA = store.load("A");
    const loadingB = store.load("B");
    resolveB([note(2, 2, "B", "B")]);
    await loadingB;
    resolveA([note(1, 1, "A", "A")]);
    await loadingA;

    expect(store.videoId).toBe("B");
    expect(store.notes).toEqual([note(2, 2, "B", "B")]);
    expect(store.status).toBe("ready");
  });

  it("sorts notes, seeks by timestamp, and keeps CRUD scoped to the selected video", async () => {
    const created = note(3, 3_000, "new");
    const client: StudyNotesClient = {
      list: vi.fn(async () => [note(2, 5_000), note(1, 1_000)]),
      create: vi.fn(async () => created),
      update: vi.fn(async (_videoId, _noteId, input) => ({ ...created, ...input })),
      delete: vi.fn(async () => undefined),
    };
    const store = useStudyNotesStore(pinia);
    store.setClient(client);
    await store.load("A");
    const seek = vi.fn();
    store.setSeekHandler(seek);

    expect(store.sortedNotes.map((item) => item.timestampMs)).toEqual([1_000, 5_000]);
    store.setPlayheadMs(4_000);
    store.navigatePrevious();
    expect(seek).toHaveBeenLastCalledWith(1_000);
    store.navigateNext();
    expect(seek).toHaveBeenLastCalledWith(5_000);
    expect(await store.save({ timestampMs: 3_000, text: "new" })).toBe(true);
    expect(client.create).toHaveBeenCalledWith("A", { timestampMs: 3_000, text: "new" });
    expect(await store.remove(3)).toBe(true);
    expect(client.delete).toHaveBeenCalledWith("A", 3);
  });

  it("rejects overlapping create, update, and delete mutations until the active request settles", async () => {
    let resolveCreate: (value: StudyNote) => void = () => undefined;
    const created = note(3, 3_000, "new");
    const client: StudyNotesClient = {
      list: vi.fn(async () => [note(1, 1_000)]),
      create: vi.fn(() => new Promise<StudyNote>((resolve) => { resolveCreate = resolve; })),
      update: vi.fn(async () => created),
      delete: vi.fn(async () => undefined),
    };
    const store = useStudyNotesStore(pinia);
    store.setClient(client);
    await store.load("A");

    const activeSave = store.save({ timestampMs: 3_000, text: "new" });
    expect(store.saving).toBe(true);
    expect(await store.save({ timestampMs: 4_000, text: "duplicate" }, 1)).toBe(false);
    expect(await store.remove(1)).toBe(false);
    expect(client.create).toHaveBeenCalledOnce();
    expect(client.update).not.toHaveBeenCalled();
    expect(client.delete).not.toHaveBeenCalled();
    expect(store.saving).toBe(true);

    resolveCreate(created);
    expect(await activeSave).toBe(true);
    expect(store.saving).toBe(false);
    expect(store.notes).toContainEqual(created);
  });
});

describe("StudyNotesShelf", () => {
  it("asks before discarding a dirty draft and saves the timestamped note", async () => {
    const created = note(11, 0, "重點摘要");
    const client: StudyNotesClient = {
      list: vi.fn(async () => []),
      create: vi.fn(async (_videoId, input) => ({ ...created, ...input })),
      update: vi.fn(async (_videoId, _noteId, input) => ({ ...created, ...input })),
      delete: vi.fn(async () => undefined),
    };
    useLibraryStore(pinia).currentVideo = detailFor();
    const store = useStudyNotesStore(pinia);
    store.setClient(client);
    const confirm = vi.fn(() => false);
    const wrapper = mount(StudyNotesShelf, {
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true }, provide: { [WORKSPACE_CONFIRM]: confirm } },
    });
    await flushPromises();
    await wrapper.get(".study-notes__add").trigger("click");
    await wrapper.get("textarea").setValue("重點摘要");
    await wrapper.get(".study-notes__cancel").trigger("click");
    expect(confirm).toHaveBeenCalledOnce();
    expect(wrapper.find("[role='dialog']").exists()).toBe(true);

    confirm.mockReturnValue(true);
    await wrapper.get(".study-notes__save").trigger("click");
    await flushPromises();
    expect(client.create).toHaveBeenCalledWith("A", { timestampMs: 0, text: "重點摘要" });
    expect(wrapper.text()).toContain("重點摘要");
    wrapper.unmount();
  });

  it("blocks close and reopening during a save, then keeps a later draft independent of the completion", async () => {
    let resolveCreate: (value: StudyNote) => void = () => undefined;
    const created = note(11, 0, "第一則");
    const client: StudyNotesClient = {
      list: vi.fn(async () => [note(1, 1_000)]),
      create: vi.fn(() => new Promise<StudyNote>((resolve) => { resolveCreate = resolve; })),
      update: vi.fn(async (_videoId, _noteId, input) => ({ ...created, ...input })),
      delete: vi.fn(async () => undefined),
    };
    useLibraryStore(pinia).currentVideo = detailFor();
    const store = useStudyNotesStore(pinia);
    store.setClient(client);
    const confirm = vi.fn(() => true);
    const wrapper = mount(StudyNotesShelf, {
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true }, provide: { [WORKSPACE_CONFIRM]: confirm } },
    });
    await flushPromises();
    await wrapper.get(".study-notes__add").trigger("click");
    await wrapper.get("textarea").setValue("第一則");
    await wrapper.get("form").trigger("submit");

    expect(store.saving).toBe(true);
    expect((wrapper.get(".study-notes__add").element as HTMLButtonElement).disabled).toBe(true);
    expect((wrapper.get("li .study-notes__actions button").element as HTMLButtonElement).disabled).toBe(true);
    expect((wrapper.get("textarea").element as HTMLTextAreaElement).disabled).toBe(true);
    await wrapper.get(".vidora-dialog-close").trigger("click");
    await wrapper.get(".vidora-dialog-backdrop").trigger("keydown", { key: "Escape" });
    expect((wrapper.get(".study-notes__cancel").element as HTMLButtonElement).disabled).toBe(true);
    expect(wrapper.find("[role='dialog']").exists()).toBe(true);
    expect(confirm).not.toHaveBeenCalled();
    expect(client.create).toHaveBeenCalledOnce();

    resolveCreate(created);
    await flushPromises();
    expect(wrapper.find("[role='dialog']").exists()).toBe(false);
    await wrapper.get(".study-notes__add").trigger("click");
    await wrapper.get("textarea").setValue("第二則草稿");
    await flushPromises();
    expect(wrapper.find("[role='dialog']").exists()).toBe(true);
    expect(wrapper.get("textarea").element.value).toBe("第二則草稿");
    wrapper.unmount();
  });
});
