import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises } from "@vue/test-utils";
import UploadDialog from "@/features/upload/UploadDialog.vue";
import type { UploadTask } from "@/features/upload/service";
import { useJobsStore } from "@/stores/jobs";
import { useLibraryStore } from "@/stores/library";
import { useUploadStore } from "@/stores/upload";
import { ID_A, ID_B, createShellHarness, detail, type ShellHarness } from "./shellHarness";

// W08 留白②：PlayerStagePanel 的 placeholderUploadButton 接上傳 ——
// app.ts:6071 `showUrlImportDialog("file", state.video?.id || null)`：
// 入口開 UploadDialog(targetVideoId)，成功後呼叫既有 releaseMedia() 掛鉤
// 釋放舊媒體資源（L09/X10）。X21：入口只開對話框，不誤觸下載／重播。

let harness: ShellHarness;
let clickedAnchors: HTMLAnchorElement[] = [];
let anchorSpy: ReturnType<typeof vi.spyOn> | null = null;

function doneTask(id: string, targetId: string | null): UploadTask {
  return {
    id,
    file: new File(["x"], "clip.mp4", { type: "video/mp4" }),
    fileName: "clip.mp4",
    fileSize: 1,
    fileLastModified: 0,
    requestedTargetId: targetId,
    folderId: null,
    autoProcess: false,
    languageSelection: null,
    fallbackChunkSize: 1,
    videoId: targetId,
    uploadId: "u-1",
    phase: "done",
    offset: 1,
    chunkSize: 1,
    transferredBytes: 1,
    progressPercent: 100,
    statusText: "影片已上傳；目前只儲存影片，AI 處理尚未啟用",
    errorMessage: "",
    result: null,
    controller: new AbortController(),
  };
}

beforeEach(() => {
  harness = createShellHarness();
  harness.reset();
  useJobsStore().setDeps({
    client: { listJobs: async () => [], runJobAction: async () => undefined },
    onTerminal: () => undefined,
  });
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

describe("features/workspace — W08 留白② 媒體替換入口", () => {
  it("opens UploadDialog(targetVideoId) on the file tab without downloading or replaying (X21)", async () => {
    const store = useLibraryStore();
    store.currentVideo = detail(ID_A, { hasMedia: false, playerMedia: null });
    const wrapper = harness.mountShell();
    await flushPromises();

    const placeholder = wrapper.get("[data-testid='placeholder-upload-button']");
    expect(placeholder.attributes("disabled")).toBeUndefined();

    const video = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;
    const playsBefore = harness.media.counters(video).play;

    await placeholder.trigger("click");
    await flushPromises();

    // app.ts:6071：file 分頁 + 目前影片為換檔目標（state.uploadTargetId）。
    const dialog = wrapper.findComponent(UploadDialog);
    expect(dialog.exists()).toBe(true);
    expect(dialog.props("open")).toBe(true);
    expect(dialog.props("tab")).toBe("file");
    expect(dialog.props("targetVideoId")).toBe(ID_A);

    // X21：沒有任何下載錨點被點擊、影片沒有被重播。
    expect(clickedAnchors).toHaveLength(0);
    expect(harness.media.counters(video).play).toBe(playsBefore);
  });

  it("releases the old media on upload success and re-arms with the new media key (L09)", async () => {
    const store = useLibraryStore();
    store.currentVideo = detail(ID_A, {
      mediaKey: "key-old",
      playerMedia: { videoId: ID_A, mediaKey: "key-old", playback: null },
    });
    const wrapper = harness.mountShell();
    await flushPromises();
    const video = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;
    expect(video.getAttribute("src")).toContain("v=key-old");

    // 成功（phase "done"）→ releaseMedia() 先釋放舊來源。
    useUploadStore().tasks.push(doneTask("upload-done", ID_A));
    await flushPromises();
    expect(video.getAttribute("src")).toBeNull();

    // 刷新後新 media key 進來 → 源頭重新掛載、video 節點不變（X09）。
    store.currentVideo = detail(ID_A, {
      mediaKey: "key-new",
      playerMedia: { videoId: ID_A, mediaKey: "key-new", playback: null },
    });
    await flushPromises();
    expect(wrapper.get("video[data-testid='player-video']").element).toBe(video);
    expect(video.getAttribute("src")).toContain("v=key-new");
  });

  it("does not release the open video for an upload targeting another video", async () => {
    const store = useLibraryStore();
    store.currentVideo = detail(ID_A, {
      mediaKey: "key-a",
      playerMedia: { videoId: ID_A, mediaKey: "key-a", playback: null },
    });
    const wrapper = harness.mountShell();
    await flushPromises();
    const video = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;

    useUploadStore().tasks.push(doneTask("upload-other", ID_B));
    await flushPromises();
    expect(video.getAttribute("src")).toContain("v=key-a");
  });
});
