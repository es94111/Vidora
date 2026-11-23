/**
 * Shared jsdom helpers for the W09 captions tests (C01-C15, E01-E10).
 *
 * The fake workspace client records every request (path + body) so the tests
 * can assert the exact legacy wire contract — `base_revision`, snake_case
 * operation keys, the preview/apply identity (E03) and the absence of any
 * write on preview paths (C09).
 */
import { mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import type { SubtitleOperation, WorkspaceTransferClient } from "@/api/clients/workspace";
import { createHttpError } from "@/api/errors";

export interface RecordedRequest {
  path: string;
  method: string;
  body: unknown;
}

export interface FakeClientOptions {
  onRequest?: (request: RecordedRequest) => void;
}

/** A typed client double: every method is a stub that records its request. */
export function fakeClient(options: FakeClientOptions = {}): {
  client: WorkspaceTransferClient;
  requests: RecordedRequest[];
} {
  const requests: RecordedRequest[] = [];
  const record = (path: string, method: string, body: unknown): void => {
    const entry = { path, method, body };
    requests.push(entry);
    options.onRequest?.(entry);
  };
  const ok = async <T>(path: string, method: string, body: unknown, value: T): Promise<T> => {
    record(path, method, body);
    return value;
  };
  const emptyLayout = { preview: null, active: null, layouts: [], currentRevision: null, contentHash: "", warnings: [], reasons: [], languageMode: null };
  const client = {
    getSession: () => ok("/api/session", "GET", null, { authenticated: true, email: "a@b", displayName: "A", authEnabled: true, adminRole: false }),
    getConfig: () => ok("/api/config", "GET", null, { searchLabel: null, webSearchAvailable: false, googleSearchAvailable: false, visionAvailable: false, aiAvailable: true, transcriptionAvailable: true, maxUploadBytes: null, uploadChunkBytes: null, version: null, buildCommit: null }),
    getWorkspaceConfig: () => ok("/api/config", "GET", null, { searchLabel: null, webSearchAvailable: false, googleSearchAvailable: false, visionAvailable: false, aiAvailable: true, transcriptionAvailable: true, maxUploadBytes: null, uploadChunkBytes: null, version: null, buildCommit: null, captionStyle: null }),
    listVideos: () => ok("/api/videos", "GET", null, { videos: [], total: 0 }),
    listAllVideos: () => ok("/api/videos", "GET", null, { videos: [], total: 0 }),
    listFolders: () => ok("/api/folders", "GET", null, { folders: [] }),
    getVideoJob: () => ok("/api/videos/v/job", "GET", null, null),
    logout: () => ok("/auth/logout", "POST", null, null),
    getVideo: (videoId: string) => ok(`/api/videos/${videoId}`, "GET", null, { id: videoId }),
    createFolder: () => ok("/api/folders", "POST", null, { id: "f", name: "n", archived: false, videoCount: 0, playableCount: null, totalDurationMs: null, mediaSizeBytes: null, updatedAt: null }),
    updateFolder: (folderId: string, values: unknown) => ok(`/api/folders/${folderId}`, "PUT", values, undefined),
    deleteFolder: (folderId: string) => ok(`/api/folders/${folderId}`, "DELETE", null, { name: "n", videoCount: 0 }),
    getFolderOrder: () => ok("/api/folders/f/order", "GET", null, { videos: [], revision: null }),
    putFolderOrder: (folderId: string, videoIds: unknown, expectedRevision: unknown) => ok(`/api/folders/${folderId}/order`, "PUT", { videoIds, expectedRevision }, undefined),
    listMoveUndos: () => ok("/api/videos/move-undos", "GET", null, []),
    undoMove: (undoId: string) => ok(`/api/videos/move-undos/${undoId}/undo`, "POST", null, undefined),
    moveVideos: () => ok("/api/videos/move", "POST", null, undefined),
    updateVideo: (videoId: string, values: unknown) => ok(`/api/videos/${videoId}`, "PUT", values, { id: videoId }),
    deleteVideo: (videoId: string) => ok(`/api/videos/${videoId}`, "DELETE", null, undefined),
    refetchVideo: (videoId: string) => ok(`/api/videos/${videoId}/refetch`, "POST", null, { id: videoId }),
    createVideo: () => ok("/api/videos", "POST", null, { id: "v" }),
    createUpload: () => ok("/api/videos/v/uploads", "POST", null, { uploadId: "u", offset: 0, chunkSize: null, size: 0 }),
    getUpload: () => ok("/api/videos/v/uploads/u", "GET", null, { uploadId: "u", offset: 0, chunkSize: null, size: 0 }),
    cancelUpload: () => ok("/api/videos/v/uploads/u", "DELETE", null, undefined),
    completeUpload: () => ok("/api/videos/v/uploads/u/complete", "POST", null, { video: { id: "v" }, job: null }),
    getSourceResolutions: () => ok("/api/videos/import-url/resolutions", "POST", null, []),
    importUrl: () => ok("/api/videos/import-url", "POST", null, { previewId: null, playlistTitle: null, entries: [], skippedEntries: [], skippedCount: 0, totalCount: null, truncated: false, expiresAt: null, video: null }),
    confirmImportPreview: () => ok("/api/videos/import-url/confirm", "POST", null, { videos: [], importedCount: null, skippedCount: null }),
    cancelImportPreview: () => ok("/api/videos/import-url/cancel", "POST", null, undefined),
    getLanguages: () => ok("/api/languages", "GET", null, { languages: [{ id: "en", code: "en", label: "英文" }], maxCandidates: 4 }),
    listJobs: () => ok("/api/jobs", "GET", null, []),
    runJobAction: (jobId: string, action: string) => ok(`/api/jobs/${jobId}/${action}`, "POST", null, undefined),
    getSubtitleLayouts: () => ok("/api/videos/v/subtitle-layouts", "GET", null, { collection: { ...emptyLayout }, active: { ...emptyLayout } }),
    previewSubtitleLayout: (videoId: string, body: unknown) => ok(`/api/videos/${videoId}/subtitle-layouts/preview`, "POST", body, { raw: {}, layout: { ...emptyLayout } }),
    applySubtitleLayout: (videoId: string, body: unknown) => ok(`/api/videos/${videoId}/subtitle-layouts/apply`, "POST", body, { raw: {}, layout: { ...emptyLayout } }),
    restoreSubtitleLayout: (videoId: string, body: unknown) => ok(`/api/videos/${videoId}/subtitle-layouts/restore`, "POST", body, { raw: {}, layout: { ...emptyLayout } }),
    importTranscript: (videoId: string, input: unknown) => ok(`/api/videos/${videoId}/transcript`, "POST", input, { count: 3 }),
    saveTranscriptSegment: (videoId: string, segmentId: string, input: unknown) => ok(`/api/videos/${videoId}/transcript/${segmentId}`, "PUT", input, { segment: { id: segmentId, startMs: 0, endMs: 1, sourceText: "s", translatedText: "t", speaker: null }, translationCues: null, revision: 8 }),
    mergeTranslationCues: (videoId: string, cueIds: unknown) => ok(`/api/videos/${videoId}/translation-cues/merge`, "POST", { cueIds }, { translationCues: [], revision: 8 }),
    updateTranslationCue: (videoId: string, cueId: string, input: unknown) => ok(`/api/videos/${videoId}/translation-cues/${cueId}`, "PUT", input, { translationCues: [], revision: 8 }),
    splitTranslationCue: (videoId: string, cueId: string, input: unknown) => ok(`/api/videos/${videoId}/translation-cues/${cueId}/split`, "POST", input, { translationCues: [], revision: 8 }),
    previewSubtitles: (videoId: string, body: unknown) => ok(`/api/videos/${videoId}/subtitles/preview`, "POST", body, { segments: [], summary: "沒有需要變更的內容。", conflict: false, revision: 7, changes: [] }),
    putSubtitles: (videoId: string, body: unknown) => ok(`/api/videos/${videoId}/subtitles`, "PUT", body, { applied: true, segments: [], translationCues: null, summary: "ok", revision: 8 }),
    listSubtitleRevisions: () => ok("/api/videos/v/subtitle-revisions", "GET", null, { revisions: [], currentRevision: 7 }),
    getSubtitleRevision: () => ok("/api/videos/v/subtitle-revisions/r", "GET", null, null),
    getReading: () => ok("/api/videos/v/reading", "GET", null, { documents: [], revision: 0, needsUpdate: false, staleKinds: [], invalidFormatKinds: [] }),
    getLexicon: () => ok("/api/lexicon", "GET", null, { entries: [], revision: 0, limit: 500, maxSourceLength: 120 }),
    saveLexicon: (input: unknown) => ok("/api/lexicon", "PUT", input, { entries: [], revision: 1, limit: 500, maxSourceLength: 120 }),
    getCorrectionLexicon: () => ok("/api/correction-lexicon", "GET", null, { entries: [], revision: 0, limit: 200, maxFieldLength: 120 }),
    saveCorrectionLexicon: (input: unknown) => ok("/api/correction-lexicon", "PUT", input, { entries: [], revision: 1, limit: 200, maxFieldLength: 120 }),
    updateVideoLanguage: (videoId: string, input: unknown) => ok(`/api/videos/${videoId}/language`, "PUT", input, { mode: "auto", ids: [], detected: null, detectedLabel: null, mismatch: false }),
    startVideoJob: (videoId: string, kind: string, body: unknown, query: string) => ok(`/api/videos/${videoId}/jobs?kind=${kind}${query}`, "POST", body, null),
    getTranslationPreview: (videoId: string, previewId: string) => ok(`/api/videos/${videoId}/translation-previews/${previewId}`, "GET", null, {
      id: previewId,
      videoId,
      baseRevision: 7,
      stale: false,
      items: [],
    }),
    applyTranslationPreview: (videoId: string, previewId: string) => ok(`/api/videos/${videoId}/translation-previews/${previewId}/apply`, "POST", null, undefined),
    startVideoProcessing: (videoId: string, input: { languageSelection: { mode: string; ids: readonly string[] } }) => ok(`/api/videos/${videoId}/process`, "POST", {
      language_selection: { mode: input.languageSelection.mode, ids: [...input.languageSelection.ids] },
    }, null),
    getChapters: () => ok("/api/videos/v/chapters", "GET", null, { revision: 1, videoId: "v", enabled: true, needsUpdate: false, chapters: [] }),
    saveChapters: (videoId: string, input: unknown) => ok(`/api/videos/${videoId}/chapters`, "PUT", input, { revision: 2, videoId, enabled: true, needsUpdate: false, chapters: [] }),
    generateChapters: (videoId: string, input: unknown) => ok(`/api/videos/${videoId}/chapters/generate`, "POST", input, { job: null }),
  };
  return { client: client as unknown as WorkspaceTransferClient, requests };
}

/** A failed save as the transport classifies it (409 carries the remote revision). */
export function httpFailure(status: number, message: string, revision: number | null = null): unknown {
  return createHttpError(status, { error: message, message: null, revision }, null, 0);
}

export function mountWithPinia(component: unknown, options: { attachTo?: HTMLElement } = {}): { wrapper: VueWrapper; pinia: Pinia } {
  const pinia = createPinia();
  const wrapper = mount(component as Parameters<typeof mount>[0], {
    attachTo: options.attachTo ?? document.body,
    global: { plugins: [pinia], stubs: { teleport: true } },
  });
  return { wrapper, pinia };
}

/** The operations a batch request sent, for preview/apply identity checks (E03). */
export function batchOperationsOf(requests: RecordedRequest[], pathSuffix: string): unknown {
  const request = requests.find((entry) => entry.path.endsWith(pathSuffix));
  return request ? (request.body as { operations: SubtitleOperation[] }).operations : null;
}
