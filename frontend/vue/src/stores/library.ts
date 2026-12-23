/**
 * Library store — 影片／資料夾的唯一資料擁有者（計畫 5.2、P5、W07）。
 *
 * Every legacy library behaviour is ported 1:1 from frontend/src/app.ts (the
 * exact call sites are noted per method). Ownership rules honoured here:
 * - Stable IDs everywhere; every async query carries a generation and its own
 *   AbortController, and a late response is *always* discarded — a slow A
 *   response can never overwrite B's result (L02/L07, X10, G14). Abort is a
 *   throttle; the generation comparison is the correctness fence.
 * - Selection (`#video=<id>`) syncs bidirectionally with the address bar
 *   exactly like app.ts:1822-1831/:6744-6780 (replaceState + hashchange —
 *   there is no router and none may rewrite the hash, X08/L06) and persists
 *   only the whitelisted `vidora:library-selection` preference
 *   (app.ts:4410-4446; corrupt/unknown values fall back safely, X32). The
 *   store itself is never persisted wholesale (X16).
 * - Move/undo restores folder membership and order only; it never re-grants
 *   share grants (L05 — sharing is P7) and says so in the legacy copy.
 * - 已看完/上次位置 keeps the legacy `playbackCompleted` judgement from
 *   core/state (app.ts:1717-1722): last position and actual watch time stay
 *   different data and are never conflated (L04/X31).
 * - No DOM nodes, media elements, tokens or drafts are stored (X16/§5.2);
 *   dialogs and toasts stay in the view layer, with one injectable confirm
 *   seam so the protect flows (L09) stay testable.
 */
import { computed, ref, type ComputedRef, type Ref } from "vue";
import { defineStore } from "pinia";
import {
  createWorkspaceClient,
  type WorkspaceLibraryClient,
  type VideoListQuery,
} from "../api/clients/workspace";
import { isApiError, isCancelled } from "../api/errors";
import type {
  FolderDeleteResultInfo,
  FolderListItem,
  MoveUndoInfo,
  VideoDetailInfo,
  VideoListItem,
  VideoUpdateValues,
} from "../api/types";
import { formatDuration, formatFileSize } from "../core/format";
import { playbackCompleted } from "../core/state";
import { parseJsonValue, safeGet, safeSet, windowStorage, type KeyValueStore } from "../core/storage";
import { isRecord, readBoolean } from "../core/validate";
import type { WorkspaceConfirm } from "../features/workspace/confirmation";
import "../../../src/playback-progress";

/** Legacy key + payload shape (app.ts:4410-4433). Whitelisted preference only. */
export const LIBRARY_SELECTION_KEY = "vidora:library-selection";

export interface LibrarySelectionPreference {
  folderId: string;
  archived: boolean;
}

/** Legacy confirm copy (app.ts call sites noted) + the L09 draft-guard copy. */
export const LIBRARY_COPY = {
  draftLeaveConfirm: "仍有未儲存的編輯。切換影片會放棄這些變更。",
  /** L09: delete/refetch with editor drafts (upload probe joins later, W08). */
  draftDeleteConfirm: "編修草稿尚未儲存，要放棄草稿並刪除這部影片嗎？",
  draftReplaceConfirm: "編修草稿尚未儲存，要放棄草稿並重新取得影片嗎？",
  /** app.ts:6539 — delete video. */
  deleteVideoConfirm: (title: string): string => `要刪除「${title}」與它的字幕嗎？`,
  /** app.ts:6250 — refetch (source replace). */
  refetchConfirm: "重新下載原始網址的影片？既有字幕與摘要會被清除。",
  /** app.ts:1510 — permanent folder delete. */
  deleteFolderConfirm: (name: string, scope: string): string =>
    `永久刪除「${name}」？\n\n刪除範圍：${scope}，以及這些影片的字幕版本、閱讀素材與工作紀錄。磁碟或 S3 中的媒體檔案會一併清除，無法復原。`,
  /** app.ts:6763 — unknown/deleted `#video=` target. */
  hashVideoMissing: "找不到連結中的影片，可能已被刪除或不在你的媒體庫",
  /** app.ts:1357/:1498/:1516/:1590/:1614/:1642/:5691-5694 success notices. */
  folderCreated: "資料夾已建立",
  /** app.ts:6395 — the rename notice is 「名稱已更新」, not a rename claim. */
  folderNameUpdated: "資料夾名稱已更新",
  folderArchived: "資料夾已封存",
  folderRestored: "資料夾已還原",
  /** app.ts:6399 — archiving needs its own confirmation. */
  archiveFolderConfirm: (name: string): string => `封存「${name}」？資料夾中的影片會移到已封存清單。`,
  /** app.ts:6391/:6408 — dialog validation lines. */
  folderMissing: "找不到這個資料夾。",
  folderNameRequired: "請輸入資料夾名稱。",
  folderDeleted: (name: string, count: number): string => `已刪除「${name}」與 ${count} 部影片`,
  videoMoved: "已移動所選影片，24 小時內可復原；不自動恢復分享授權",
  moveUndone: "已還原原資料夾與排序；分享授權不會自動恢復",
  orderSaved: "影片順序已儲存",
  videoFolderMoved: "影片已移至新資料夾",
  favoriteAdded: "已加入我的最愛",
  favoriteRemoved: "已從我的最愛移除",
  videoDeleted: "影片已刪除",
  videoRefetched: "影片已重新取得",
} as const;

export type LibraryStatus = "idle" | "loading" | "ready" | "error";

interface LibraryRefreshOptions {
  saveProgress?: boolean;
  listOnly?: boolean;
  canAutoSelect?: () => boolean;
}

type GuardKind = "draft" | "transfer";
type VideoMetadata = Partial<Pick<VideoListItem,
  "title" | "translatedTitle" | "favorite" | "tags" | "folderId" | "durationMs" | "lastPlayedMs">>;
type VideoDetailEdit = VideoMetadata & Partial<Pick<VideoDetailInfo, "folderArchived" | "settings">>;

/** Legacy `(error as Error).message` surfacing (every app.ts catch clause),
 *  over the shared error model: ApiError values are plain objects (5.3). */
export function libraryErrorMessage(cause: unknown): string {
  if (isApiError(cause)) return cause.message;
  return cause instanceof Error && cause.message ? cause.message : String(cause);
}

function isTransientFailure(cause: unknown): boolean {
  // app.ts:6755-6758 defers to VidoraUpdates.isTransientError for the hash
  // open: transport-classified outages must not read as "video not found".
  if (isCancelled(cause)) return true;
  if (!isApiError(cause)) return false;
  if (cause.kind === "network" || cause.kind === "timeout" || cause.kind === "invalid-response") return true;
  return cause.kind === "http" && (cause.status >= 500 || cause.status === 429 || cause.status === 408);
}

export function httpStatusOf(cause: unknown): number | null {
  return isApiError(cause) && cause.kind === "http" ? cause.status : null;
}

/** `#video=<uuid>` (app.ts:1822-1824, :6750, :6777). */
export const VIDEO_HASH_PATTERN = /^#video=([0-9a-fA-F-]{36})$/;

export function videoLocationHash(videoId: string): string {
  return `#video=${videoId}`;
}

export function readLibrarySelectionValue(store: KeyValueStore | null | undefined): LibrarySelectionPreference | null {
  const parsed = parseJsonValue(safeGet(store ?? null, LIBRARY_SELECTION_KEY));
  if (!isRecord(parsed)) return null;
  return {
    folderId: typeof parsed.folderId === "string" ? parsed.folderId : "",
    archived: readBoolean(parsed.archived),
  };
}

export const useLibraryStore = defineStore("library", () => {
  /* ── state ─────────────────────────────────────────────────────────── */
  const activeFolders: Ref<FolderListItem[]> = ref([]);
  const archivedFolders: Ref<FolderListItem[]> = ref([]);
  const archived: Ref<boolean> = ref(false);
  const currentFolderId: Ref<string | null> = ref(null);
  /** 使用者點開來看的資料夾，首頁會改列這個資料夾；空值表示總覽。 */
  const browsedFolderId: Ref<string | null> = ref(null);
  const search: Ref<string> = ref("");
  const tags: Ref<string[]> = ref([]);
  const activeTagOptions: Ref<string[]> = ref([]);
  const archivedTagOptions: Ref<string[]> = ref([]);
  const availableTags: ComputedRef<string[]> = computed(() =>
    archived.value ? archivedTagOptions.value : activeTagOptions.value,
  );
  const videos: Ref<VideoListItem[]> = ref([]);
  const libraryTotal: Ref<number> = ref(0);
  const folderOrder: Ref<string[]> = ref([]);
  const folderOrderRevision: Ref<number | null> = ref(null);
  const folderOrderFolderId: Ref<string | null> = ref(null);
  const moveUndos: Ref<MoveUndoInfo[]> = ref([]);
  const selectedIds: Ref<Set<string>> = ref(new Set<string>());
  const currentVideo: Ref<VideoDetailInfo | null> = ref(null);
  const pendingVideoId = ref<string | null>(null);
  const videoEdits = ref(new Map<string, VideoMetadata>());
  const folderNames = ref(new Map<string, string>());
  const savingOrderFolderId = ref<string | null>(null);
  const savingOrder = computed(() => savingOrderFolderId.value !== null && savingOrderFolderId.value === currentFolderId.value);
  const mutating: Ref<boolean> = ref(false);
  const status: Ref<LibraryStatus> = ref("idle");
  /** 清單至少載入過一次；在那之前「沒有資料夾」還不是事實。 */
  const loaded = ref(false);
  const errorMessage: Ref<string> = ref("");
  /** One-shot flow notices/errors (legacy notify() copy); views toast them. */
  const lastNotice: Ref<string> = ref("");
  const lastError: Ref<string> = ref("");

  /* ── generations + abort (L07/X10/G14) ─────────────────────────────── */
  let refreshGeneration = 0;
  let openGeneration = 0;
  let selectionIntent = 0;
  let orderGeneration = 0;
  let loadedQuery: string | null = null;
  // A read started before a write may return older metadata.
  let listEdits: {
    videos: Map<string, VideoMetadata>;
    folders: Map<string, Partial<FolderListItem>>;
  } | null = null;
  const detailEdits = new Map<string, Set<VideoDetailEdit>>();
  let browsingRevision = 0;
  let activeRefresh: Promise<void> | null = null;
  let refreshAbort: AbortController | null = null;
  let openAbort: AbortController | null = null;
  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let client: WorkspaceLibraryClient | null = null;
  let confirmFn: WorkspaceConfirm = () => false;
  let storage: KeyValueStore | null | undefined;
  const playbackProgress = window.VidoraPlaybackProgress.createWriter(({ videoId, mediaKey }, position) => {
    const video = currentVideo.value;
    if (video?.id === videoId && video.mediaKey === mediaKey) video.lastPlayedMs = position;
    const listed = videos.value.find((item) => item.id === videoId && item.mediaKey === mediaKey);
    if (listed) {
      listed.lastPlayedMs = position;
      listed.lastPlayedAt = new Date().toISOString();
    }
  });

  function api(): WorkspaceLibraryClient {
    return (client ??= createWorkspaceClient());
  }

  /** Test seam: the api layer is mocked with a WorkspaceLibraryClient double. */
  function setClient(next: WorkspaceLibraryClient | null): void {
    client = next;
  }

  function mergeTagOptions(values: string[]): string[] {
    const seen = new Set<string>();
    return values
      .map((value) => value.trim().replace(/\s+/g, " "))
      .filter((value) => {
        const key = value.toLocaleLowerCase();
        if (!value || seen.has(key)) return false;
        seen.add(key);
        return true;
      })
      .sort((a, b) => a.localeCompare(b, undefined, { sensitivity: "base" }));
  }

  function updateAvailableTags(query: VideoListQuery, items: VideoListItem[]): void {
    const target = query.archived ? archivedTagOptions : activeTagOptions;
    const queryTags = query.tags ?? [];
    const keepExisting = Boolean((query.search ?? "").trim() || queryTags.length);
    target.value = mergeTagOptions([
      ...(keepExisting ? target.value : []),
      ...queryTags,
      ...items.flatMap((video) => video.tags),
    ]);
  }

  /** The workspace supplies its dialog controller for the L09 protect flows. */
  function setConfirm(next: WorkspaceConfirm | null): void {
    confirmFn = next ?? (() => false);
  }

  function localStore(): KeyValueStore | null {
    if (storage === undefined) storage = windowStorage("local");
    return storage;
  }

  /* ── derived (legacy pure judgements) ───────────────────────────────── */

  const folders = computed(() => {
    const items = archived.value ? archivedFolders.value : activeFolders.value;
    if (!folderNames.value.size) return items;
    return items.map((folder) => {
      const name = folderNames.value.get(folder.id);
      return name === undefined ? folder : { ...folder, name };
    });
  });

  function withVideoEdit<T extends VideoListItem>(video: T): T {
    const edit = videoEdits.value.get(video.id);
    return edit ? { ...video, ...edit } : video;
  }

  const displayedVideo = computed(() => currentVideo.value ? withVideoEdit(currentVideo.value) : null);
  const pendingVideo = computed(() => pendingVideoId.value
    ? videos.value.find((video) => video.id === pendingVideoId.value) ?? null
    : null);

  const libraryFilterActive: ComputedRef<boolean> = computed(() =>
    Boolean(search.value.trim()) || tags.value.length > 0);

  /** app.ts:1522-1530 visibleLibraryVideos (server-side search, folder order). */
  const orderedVideos = computed(() => {
    if (libraryFilterActive.value) return videos.value;
    const inFolder = videos.value.filter(
      (video) => !currentFolderId.value || video.folderId === currentFolderId.value);
    if (!currentFolderId.value || folderOrderFolderId.value !== currentFolderId.value) return inFolder;
    const positions = new Map<string, number>(folderOrder.value.map((id, index) => [id, index]));
    return [...inFolder].sort((a, b) =>
      (positions.get(a.id) ?? Number.POSITIVE_INFINITY) - (positions.get(b.id) ?? Number.POSITIVE_INFINITY));
  });

  /** app.ts:1532-1536 canReorderLibrary. */
  const visibleVideos = computed(() =>
    videoEdits.value.size ? orderedVideos.value.map(withVideoEdit) : orderedVideos.value);
  const videoPositions = computed(() => new Map(orderedVideos.value.map((video, index) => [video.id, index])));

  const canReorder: ComputedRef<boolean> = computed(() =>
    Boolean(currentFolderId.value) && folderOrderFolderId.value === currentFolderId.value
      && Number.isInteger(folderOrderRevision.value) && folderOrder.value.length <= 1000
      && !archived.value && !libraryFilterActive.value && !mutating.value && savingOrderFolderId.value === null);

  /** app.ts:1566 — undos expire with the server-provided window. */
  const activeMoveUndos: ComputedRef<MoveUndoInfo[]> = computed(() => {
    const now = Date.now();
    return moveUndos.value.filter((undo) => {
      const expires = Date.parse(undo.expiresAt);
      return Number.isNaN(expires) || expires > now;
    });
  });

  const visibleSelection = computed(() => {
    if (!selectedIds.value.size) return [];
    const visibleIds = new Set(visibleVideos.value.map((video) => video.id));
    return [...selectedIds.value].filter((id) => visibleIds.has(id));
  });
  const selectionCount: ComputedRef<number> = computed(() => visibleSelection.value.length);

  /** app.ts:1717-1722 via core/state — position ≠ watch time (X31/L04). */
  function isCompleted(video: VideoListItem): boolean {
    return playbackCompleted(video.lastPlayedMs, video.durationMs);
  }

  /* ── selection persistence (app.ts:4410-4446) ───────────────────────── */

  function saveLibrarySelection(): void {
    safeSet(localStore(), LIBRARY_SELECTION_KEY, JSON.stringify({
      folderId: currentFolderId.value || "",
      archived: Boolean(archived.value),
    }));
  }

  function readLibrarySelection(): LibrarySelectionPreference | null {
    return readLibrarySelectionValue(localStore());
  }

  /* ── address-bar sync (app.ts:1827-1831, :6744-6780) ────────────────── */

  /** The address bar follows the click, not the network. */
  function showVideoInAddressBar(videoId: string): void {
    const hash = videoId ? videoLocationHash(videoId) : "";
    if (window.location.hash === hash) return;
    window.history.replaceState(null, "", hash || window.location.pathname + window.location.search);
  }

  function currentHashVideoId(): string | null {
    const match = VIDEO_HASH_PATTERN.exec(window.location.hash);
    return match ? match[1] : null;
  }

  function isViewingVideo(videoId: string): boolean {
    const linkedVideoId = currentHashVideoId();
    return currentVideo.value?.id === videoId && (!linkedVideoId || linkedVideoId === videoId);
  }

  /* ── refresh (app.ts:1249-1323 refreshVideos) ───────────────────────── */

  function runRefresh(preferredId?: string | null, options: LibraryRefreshOptions = {}): Promise<void> {
    const refresh = loadLibrary(preferredId, options);
    activeRefresh = refresh;
    return refresh.finally(() => {
      if (activeRefresh === refresh) activeRefresh = null;
    });
  }

  function captureUploadRefresh() {
    const revision = browsingRevision;
    return (videoId: string, phase: "preparing" | "complete") => refreshInBackground(
      videoId, phase === "complete" ? () => revision === browsingRevision : undefined,
    );
  }

  async function refreshInBackground(videoId?: string, canAutoSelect?: () => boolean): Promise<void> {
    // Let a folder or filter change already in flight finish first.
    while (activeRefresh) await activeRefresh.catch(() => undefined);
    await runRefresh(videoId, { saveProgress: false, listOnly: !canAutoSelect, canAutoSelect });
  }

  /**
   * 背景工作做完後更新清單。正在看的那支影片只換上新內容，不會因為清單正在
   * 搜尋或篩選就被關掉，也不會搶走使用者剛選的影片。
   */
  async function refreshAfterJob(videoId: string): Promise<void> {
    await refreshInBackground();
    if (!videoId || currentVideo.value?.id !== videoId || pendingVideoId.value) return;
    await openVideo(videoId, () => currentVideo.value?.id === videoId && !pendingVideoId.value);
  }

  /**
   * Reload folders + videos + move-undos + folder order. `preferredId` is the
   * video to keep/reopen (legacy default = the current one); a viewer switch
   * made while the refresh was in flight always wins (app.ts:1282-1285).
   * app.ts:1249-1323 refreshVideos.
   */
  function libraryQuery(): VideoListQuery {
    return { archived: archived.value, search: search.value.trim(), tags: tags.value };
  }

  async function loadLibrary(
    preferredId: string | null | undefined = currentVideo.value?.id,
    options: LibraryRefreshOptions = {},
  ): Promise<void> {
    void options.saveProgress; // The player checkpoints when its media actually changes.
    const generation = ++refreshGeneration;
    const openSnapshot = openGeneration;
    const openingAtStart = pendingVideoId.value !== null;
    refreshAbort?.abort();
    const controller = new AbortController();
    refreshAbort = controller;
    const query = libraryQuery();
    const edits = { videos: new Map<string, VideoMetadata>(), folders: new Map<string, Partial<FolderListItem>>() };
    listEdits = edits;
    status.value = "loading";
    try {
      const [activeFolderPayload, archivedFolderPayload, videoPayload] = await Promise.all([
        api().listFolders(false, controller.signal),
        api().listFolders(true, controller.signal),
        api().listAllVideos(query, controller.signal),
      ]);
      if (generation !== refreshGeneration) return; // a newer refresh already won
      const withFolderEdit = (folder: FolderListItem) => {
        const edit = edits.folders.get(folder.id);
        return edit ? { ...folder, ...edit } : folder;
      };
      activeFolders.value = activeFolderPayload.folders.map(withFolderEdit);
      archivedFolders.value = archivedFolderPayload.folders.map(withFolderEdit);
      videos.value = videoPayload.videos.map((video) => {
        const edit = edits.videos.get(video.id);
        return edit ? { ...video, ...edit } : video;
      });
      loadedQuery = JSON.stringify(query);
      loaded.value = true;
      updateAvailableTags(query, videos.value);
      libraryTotal.value = videoPayload.total;
      if (!folders.value.some((folder) => folder.id === currentFolderId.value)) {
        // Invalid/missing folder ids fall back safely (X32/5.6).
        currentFolderId.value = folders.value[0]?.id ?? null;
      }
      selectedIds.value = new Set(visibleSelection.value);
      const folderId = currentFolderId.value;
      // Show the rows while ordering and undo controls catch up.
      await Promise.all([
        folderId && !savingOrder.value ? loadFolderOrder(folderId, controller.signal) : undefined,
        api().listMoveUndos(controller.signal).then((undos) => {
          if (generation === refreshGeneration) moveUndos.value = undos;
        }),
      ]);
      if (generation !== refreshGeneration) return;
      status.value = "ready";
      errorMessage.value = "";
    } catch (cause) {
      // L01 error state: only the *current* query may surface a failure, and a
      // cancelled/aborted run is not a failure (G22).
      if (generation === refreshGeneration && !isCancelled(cause)) {
        status.value = "error";
        errorMessage.value = libraryErrorMessage(cause);
      }
      throw cause;
    } finally {
      if (listEdits === edits) listEdits = null;
    }
    // The viewer may have switched videos while this refresh was in flight.
    if (options.listOnly || openingAtStart || pendingVideoId.value || openSnapshot !== openGeneration) return;
    const canAutoSelect = options.canAutoSelect;
    if (canAutoSelect && preferredId) {
      await openVideo(preferredId, () => {
        const currentId = currentVideo.value?.id ?? "";
        if (generation !== refreshGeneration) return false;
        if (currentId === preferredId) return isViewingVideo(preferredId);
        if ((currentHashVideoId() ?? "") !== currentId) return false;
        return canAutoSelect() && !guardActive("draft") && visibleVideos.value.some((video) => video.id === preferredId);
      });
      return;
    }
    const nextId = preferredId && visibleVideos.value.some((video) => video.id === preferredId)
      ? preferredId
      : null;
    if (nextId) {
      await openVideo(nextId);
    } else {
      clearCurrentVideo();
    }
  }

  /* ── open / clear video (app.ts:2006-2068 openVideo) ────────────────── */

  function clearCurrentVideo(): void {
    if (currentVideo.value) browsingRevision += 1;
    cancelVideoOpen();
    currentVideo.value = null;
    showVideoInAddressBar("");
    saveLibrarySelection();
  }

  /** 回到首頁總覽：先問還沒儲存的編輯，再關閉影片，並清掉搜尋、篩選與已封存的檢視。 */
  async function goHome(): Promise<void> {
    if (pendingVideoId.value) {
      cancelVideoOpen();
      showVideoInAddressBar(currentVideo.value?.id ?? "");
    }
    const intent = ++selectionIntent;
    if (currentVideo.value && guardActive("draft")
      && (!await confirmDraftSwitch() || intent !== selectionIntent)) return;
    browsingRevision += 1;
    clearTimeout(searchTimer);
    search.value = "";
    tags.value = [];
    archived.value = false;
    browsedFolderId.value = null;
    if (currentVideo.value) clearCurrentVideo();
    if (loadedQuery !== JSON.stringify(libraryQuery())) await runRefresh(null, { saveProgress: false });
  }

  function cancelVideoOpen(): void {
    selectionIntent += 1;
    openGeneration += 1;
    openAbort?.abort();
    pendingVideoId.value = null;
  }

  function trackDetailEdits(videoId: string) {
    const patch: VideoDetailEdit = {};
    const reads = detailEdits.get(videoId) ?? new Set<VideoDetailEdit>();
    detailEdits.set(videoId, reads);
    reads.add(patch);
    return {
      patch,
      release: () => {
        reads.delete(patch);
        if (!reads.size) detailEdits.delete(videoId);
      },
    };
  }

  async function openVideo(videoId: string, allowAutomaticOpen?: () => boolean): Promise<void> {
    const previousVideoId = currentVideo.value?.id ?? "";
    if (allowAutomaticOpen && !allowAutomaticOpen()) return;
    const switching = previousVideoId !== videoId;
    let intent = selectionIntent;
    if (!allowAutomaticOpen) {
      if (pendingVideoId.value === videoId) return;
      if (pendingVideoId.value) {
        cancelVideoOpen();
        showVideoInAddressBar(previousVideoId);
        if (!switching) return;
      }
      intent = ++selectionIntent;
    }
    const draftAtStart = switching && !allowAutomaticOpen && guardActive("draft");
    if (draftAtStart) {
      const pendingGeneration = openGeneration;
      const pendingHash = window.location.hash;
      const accepted = await confirmDraftSwitch();
      if (intent !== selectionIntent || pendingGeneration !== openGeneration
        || window.location.hash !== pendingHash || (currentVideo.value?.id ?? "") !== previousVideoId) return;
      if (!accepted) {
        showVideoInAddressBar(previousVideoId);
        return;
      }
    }
    const controller = new AbortController();
    const beginOpen = (): number => {
      openAbort?.abort();
      openAbort = controller;
      pendingVideoId.value = switching && !allowAutomaticOpen ? videoId : null;
      showVideoInAddressBar(videoId);
      return ++openGeneration;
    };
    if (!allowAutomaticOpen && switching) browsingRevision += 1;
    // An upload only takes over the player after its detail is ready and the
    // viewer's selection and draft state still allow it.
    let generation = allowAutomaticOpen ? openGeneration : beginOpen();
    const read = trackDetailEdits(videoId);
    try {
      const saving = playbackProgress.waitFor(videoId);
      if (saving) {
        await saving;
        if (generation !== openGeneration) return;
      }
      const video = await api().getVideo(videoId, controller.signal);
      if (generation !== openGeneration || (allowAutomaticOpen ? !allowAutomaticOpen() : intent !== selectionIntent)) return;
      if (!allowAutomaticOpen && switching && !draftAtStart && guardActive("draft")) {
        const accepted = await confirmDraftSwitch();
        if (intent !== selectionIntent || generation !== openGeneration) return;
        if (!accepted) {
          showVideoInAddressBar(previousVideoId);
          return;
        }
      }
      if (allowAutomaticOpen) generation = beginOpen();
      const opened = { ...video, ...read.patch };
      currentVideo.value = opened;
      if (allowAutomaticOpen && !switching) return;
      currentFolderId.value = opened.folderId || currentFolderId.value;
      saveLibrarySelection();
      if (opened.folderId && folderOrderFolderId.value !== opened.folderId && !savingOrder.value) {
        void loadFolderOrder(opened.folderId).catch(() => {});
      }
    } catch (cause) {
      if (generation !== openGeneration) return;
      if (!allowAutomaticOpen && !isCancelled(cause)) showVideoInAddressBar(previousVideoId);
      throw cause;
    } finally {
      read.release();
      if (!allowAutomaticOpen && generation === openGeneration) pendingVideoId.value = null;
    }
  }

  async function loadFolderOrder(folderId: string, signal?: AbortSignal): Promise<void> {
    const request = ++orderGeneration;
    const isCurrent = () => request === orderGeneration && !signal?.aborted && currentFolderId.value === folderId;
    try {
      const ordered = await api().getFolderOrder(folderId, signal);
      if (!isCurrent()) return;
      folderOrder.value = ordered.videos;
      folderOrderRevision.value = ordered.revision;
      folderOrderFolderId.value = folderId;
    } catch (cause) {
      if (isCurrent()) throw cause;
    }
  }

  /** app.ts:6744-6768 openVideoFromHash — deep link wins over saved prefs. */
  async function openFromHash(): Promise<boolean> {
    const videoId = currentHashVideoId();
    if (!videoId) return false;
    openAbort?.abort();
    const controller = new AbortController();
    openAbort = controller;
    const generation = ++openGeneration;
    pendingVideoId.value = videoId;
    const isCurrent = () => generation === openGeneration && currentHashVideoId() === videoId;
    let opened = false;
    const read = trackDetailEdits(videoId);
    try {
      const video = { ...await api().getVideo(videoId, controller.signal), ...read.patch };
      if (isCurrent()) {
        archived.value = Boolean(video.folderArchived);
        currentFolderId.value = video.folderId || null;
        currentVideo.value = video;
        saveLibrarySelection();
        opened = true;
      }
    } catch (cause) {
      if (isCurrent()) {
        if (isTransientFailure(cause)) throw cause;
        // Unknown, deleted or someone else's video: say nothing about which one.
        lastError.value = LIBRARY_COPY.hashVideoMissing;
        showVideoInAddressBar("");
        return false;
      }
    } finally {
      read.release();
      if (generation === openGeneration) pendingVideoId.value = null;
    }
    if (!opened) return generation !== openGeneration;
    // Load the sidebar independently so a sidebar failure leaves the player available.
    await runRefresh(undefined, { listOnly: true });
    return true;
  }

  /** app.ts:6776-6780 — back/forward and manual hash edits reselect. */
  function handleHashChange(): void {
    const videoId = currentHashVideoId();
    if (!videoId || videoId === currentVideo.value?.id) {
      selectionIntent += 1;
      if (pendingVideoId.value) cancelVideoOpen();
      return;
    }
    // A replacement deep link still defines the opening folder context.
    const open = status.value === "idle" && !currentVideo.value ? bootstrap() : openVideo(videoId);
    void open.catch(parkError);
  }

  /** app.ts:6818 boot order: hash → saved selection → plain refresh. */
  async function bootstrap(): Promise<void> {
    if (await openFromHash()) return;
    const saved = readLibrarySelection();
    if (saved) {
      archived.value = saved.archived;
      currentFolderId.value = saved.folderId || null;
      try {
        await runRefresh(null, { saveProgress: false });
        return;
      } catch { /* fall through to the plain refresh like app.ts:4441-4445 */ }
    }
    await runRefresh(null, { saveProgress: false });
  }

  /* ── search / tag filter (app.ts:6175-6178, :6282-6296, :1413-1420) ─── */

  /** app.ts:6282-6296 fire-and-forget paths surface like legacy notify(). */
  function parkError(cause: unknown): void {
    if (!isCancelled(cause)) lastError.value = libraryErrorMessage(cause);
  }

  /** input → 220ms debounce then a server query (app.ts:6282-6289). */
  function setSearch(value: string): void {
    if (search.value !== value) browsingRevision += 1;
    search.value = value;
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      void runRefresh(undefined, { saveProgress: false }).catch(parkError);
    }, 220);
  }

  /** The native `search` event (clear button) queries at once (app.ts:6290-6292). */
  function flushSearch(): void {
    clearTimeout(searchTimer);
    void runRefresh(undefined, { saveProgress: false }).catch(parkError);
  }

  function toggleTagFilter(tag: string): void {
    browsingRevision += 1;
    const key = tag.toLocaleLowerCase();
    const existing = tags.value.some((item) => item.toLocaleLowerCase() === key);
    tags.value = existing
      ? tags.value.filter((item) => item.toLocaleLowerCase() !== key)
      : [...tags.value, tag];
    void runRefresh(undefined, { saveProgress: false }).catch(parkError);
  }

  function clearTagFilters(): void {
    if (tags.value.length) browsingRevision += 1;
    tags.value = [];
    void runRefresh(undefined, { saveProgress: false }).catch(parkError);
  }

  /** app.ts:6164-6173 folder tabs. */
  async function setArchivedTab(next: boolean): Promise<void> {
    if (archived.value === next) return;
    browsingRevision += 1;
    archived.value = next;
    currentFolderId.value = null;
    browsedFolderId.value = null;
    cancelVideoOpen();
    showVideoInAddressBar(currentVideo.value?.id ?? "");
    await runRefresh(undefined);
  }

  function confirmDraftSwitch(): boolean | Promise<boolean> {
    return confirmFn(LIBRARY_COPY.draftLeaveConfirm, {
      title: "放棄編輯變更？", label: "放棄並切換", destructive: true,
    });
  }

  /** app.ts:1677-1688 folder row click. */
  async function selectFolder(folderId: string): Promise<void> {
    if (pendingVideoId.value) {
      cancelVideoOpen();
      showVideoInAddressBar(currentVideo.value?.id ?? "");
    }
    const intent = ++selectionIntent;
    if (currentVideo.value && guardActive("draft")) {
      const accepted = await confirmDraftSwitch();
      if (!accepted || intent !== selectionIntent) return;
    }
    browsingRevision += 1;
    currentFolderId.value = folderId;
    browsedFolderId.value = folderId;
    selectedIds.value = new Set();
    orderGeneration += 1;
    folderOrder.value = [];
    folderOrderRevision.value = null;
    folderOrderFolderId.value = null;
    clearCurrentVideo();
    if (loadedQuery !== JSON.stringify(libraryQuery())) {
      await runRefresh(null);
    } else if (!savingOrder.value) {
      await loadFolderOrder(folderId);
    }
  }

  /* ── folders (app.ts:1348-1360, :1451-1520) ─────────────────────────── */

  /** app.ts:1451-1460 folderScopeText (delete-confirm scope line). */
  function folderScopeText(folder: FolderListItem): string {
    const playable = folder.playableCount;
    return [
      `${folder.videoCount} 部影片`,
      playable ? `其中 ${playable} 部有媒體檔案` : playable === 0 ? "沒有媒體檔案" : "",
      folder.totalDurationMs ? `總時長 ${formatDuration(folder.totalDurationMs)}` : "",
      folder.mediaSizeBytes ? `媒體大小 ${formatFileSize(folder.mediaSizeBytes)}` : "",
    ].filter(Boolean).join(" · ");
  }

  async function createFolder(name: string): Promise<void> {
    const trimmed = name.trim();
    if (!trimmed) return;
    const currentBrowsing = browsingRevision;
    const folder = await api().createFolder(trimmed);
    if (!activeFolders.value.some((item) => item.id === folder.id)) {
      activeFolders.value = [...activeFolders.value, folder];
    }
    if (currentBrowsing === browsingRevision && !archived.value) {
      currentFolderId.value = folder.id;
      saveLibrarySelection();
    }
    void runRefresh(undefined, { listOnly: true }).catch(parkError);
    lastNotice.value = LIBRARY_COPY.folderCreated;
  }

  /** app.ts:1491-1506 updateFolder, and the folder-dialog handlers at
   *  app.ts:6388-6413: rename / archive / restore with their exact copy and
   *  their exact state effects (archive jumps to the archived tab, restore
   *  lands on the folder and re-saves the selection). */
  async function renameFolder(folderId: string, name: string): Promise<void> {
    if (folderNames.value.has(folderId)) return;
    folderNames.value.set(folderId, name);
    try {
      const updated = await api().updateFolder(folderId, { name });
      const patch = updated ?? { name };
      listEdits?.folders.set(folderId, patch);
      activeFolders.value = activeFolders.value.map((folder) => folder.id === folderId ? { ...folder, ...patch } : folder);
      archivedFolders.value = archivedFolders.value.map((folder) => folder.id === folderId ? { ...folder, ...patch } : folder);
      lastNotice.value = LIBRARY_COPY.folderNameUpdated;
    } finally {
      folderNames.value.delete(folderId);
    }
  }

  async function archiveFolder(folder: FolderListItem, isCurrent?: () => boolean): Promise<boolean> {
    if (!await confirmFn(LIBRARY_COPY.archiveFolderConfirm(folder.name), {
      title: "封存資料夾？", label: "封存資料夾",
    }) || isCurrent?.() === false) return false;
    await api().updateFolder(folder.id, { archived: true });
    archived.value = true;
    currentFolderId.value = null;
    await runRefresh();
    lastNotice.value = LIBRARY_COPY.folderArchived;
    return true;
  }

  async function restoreFolder(folder: FolderListItem): Promise<void> {
    await api().updateFolder(folder.id, { archived: false });
    archived.value = false;
    currentFolderId.value = folder.id;
    saveLibrarySelection();
    await runRefresh();
    lastNotice.value = LIBRARY_COPY.folderRestored;
  }

  /** app.ts:1508-1520 deleteFolder (permanent, archived folders only). */
  async function deleteFolder(folder: FolderListItem, isCurrent?: () => boolean): Promise<boolean> {
    const { id, archived, libraryRevision } = folder;
    if (!archived || libraryRevision === undefined) throw new Error("無法確認資料夾版本，請重新整理影片庫。");
    const scope = folderScopeText(folder);
    if (!await confirmFn(LIBRARY_COPY.deleteFolderConfirm(folder.name, scope), {
      title: "永久刪除資料夾？", label: "永久刪除", destructive: true,
    }) || isCurrent?.() === false) return false;
    const result: FolderDeleteResultInfo = await api().deleteFolder(id, libraryRevision);
    if (currentFolderId.value === id) currentFolderId.value = null;
    await runRefresh();
    lastNotice.value = LIBRARY_COPY.folderDeleted(result.name, result.videoCount);
    return true;
  }

  function takeNotice(): string {
    const notice = lastNotice.value;
    lastNotice.value = "";
    return notice;
  }

  function takeLastError(): string {
    const message = lastError.value;
    lastError.value = "";
    return message;
  }

  /* ── selection + ordering (app.ts:1538-1644, :1768-1816) ────────────── */

  function toggleVideoSelection(videoId: string): void {
    const next = new Set(selectedIds.value);
    if (next.has(videoId)) next.delete(videoId);
    else next.add(videoId);
    selectedIds.value = next;
  }

  function clearVideoSelection(): void {
    selectedIds.value = new Set();
  }

  /** app.ts:1629-1644 moveSelectedVideos (cross-folder batch move). */
  async function moveSelectedVideos(folderId: string): Promise<void> {
    const ids = visibleSelection.value;
    if (mutating.value || !ids.length
      || !activeFolders.value.some((folder) => folder.id === folderId && !folder.archived)) return;
    mutating.value = true;
    try {
      await api().moveVideos(ids, folderId);
      selectedIds.value = new Set();
      await runRefresh(undefined, { saveProgress: false });
      lastNotice.value = LIBRARY_COPY.videoMoved;
    } finally {
      mutating.value = false;
    }
  }

  /** app.ts:1582-1595 undoLibraryMove (409 → refetch, no share re-grant). */
  async function undoMove(undoId: string): Promise<void> {
    if (mutating.value) return;
    mutating.value = true;
    try {
      await api().undoMove(undoId);
      selectedIds.value = new Set();
      await runRefresh(undefined, { saveProgress: false });
      lastNotice.value = LIBRARY_COPY.moveUndone;
    } catch (cause) {
      if (httpStatusOf(cause) === 409) {
        await runRefresh(undefined, { saveProgress: false }).catch(() => {});
      }
      throw cause;
    } finally {
      mutating.value = false;
    }
  }

  /** app.ts:1597-1627 reorderFolderVideo (drag or ↑↓, optimistic-lock order). */
  async function reorderVideo(videoId: string, targetId: string): Promise<void> {
    if (!canReorder.value || videoId === targetId) return;
    const folderId = currentFolderId.value;
    if (!folderId) return;
    const previous = folderOrder.value;
    const revision = folderOrderRevision.value;
    const order = [...previous];
    const from = order.indexOf(videoId);
    const to = order.indexOf(targetId);
    if (from < 0 || to < 0) return;
    order.splice(from, 1);
    order.splice(to, 0, videoId);
    orderGeneration += 1;
    savingOrderFolderId.value = folderId;
    folderOrder.value = order;
    let orderConflict = false;
    try {
      let saved: string[] | void;
      try {
        saved = await api().putFolderOrder(folderId, order, revision);
      } catch (cause) {
        orderConflict = httpStatusOf(cause) === 409;
        if (folderOrderFolderId.value === folderId) {
          folderOrder.value = previous;
          if (orderConflict || isTransientFailure(cause)) folderOrderRevision.value = null;
        }
        throw cause;
      }
      if (currentFolderId.value === folderId) {
        folderOrder.value = saved ?? order;
        folderOrderFolderId.value = folderId;
        folderOrderRevision.value = null;
      }
      lastNotice.value = LIBRARY_COPY.orderSaved;
    } finally {
      const currentFolder = currentFolderId.value;
      if (currentFolder === folderId && folderOrderRevision.value === null) {
        await loadFolderOrder(currentFolder).catch(parkError);
      }
      savingOrderFolderId.value = null;
      if (orderConflict) void runRefresh(undefined, { listOnly: true }).catch(parkError);
    }
  }

  /** app.ts:1597 ordering target for the ↑/↓ controls (visible-list relative). */
  function reorderNeighbor(videoId: string, direction: -1 | 1): string | null {
    const index = videoPositions.value.get(videoId);
    return index === undefined ? null : orderedVideos.value[index + direction]?.id ?? null;
  }

  /* ── video updates (app.ts:4396-4408, :5689-5695, :6240-6248) ───────── */

  /** app.ts:4396-4408 updateVideo. */
  async function updateVideo(values: VideoUpdateValues, videoId = currentVideo.value?.id): Promise<void> {
    if (!videoId) return;
    if (videoEdits.value.has(videoId)) throw new Error("正在儲存這部影片，請稍後再試。");
    const video = currentVideo.value?.id === videoId
      ? currentVideo.value : videos.value.find((item) => item.id === videoId);
    const preview: VideoMetadata = {};
    if (values.title !== undefined) {
      preview.title = values.title;
      if (video?.title !== values.title) preview.translatedTitle = null;
    }
    if (values.favorite !== undefined) preview.favorite = values.favorite;
    if (values.tags !== undefined) preview.tags = values.tags;
    videoEdits.value.set(videoId, preview);
    try {
      const updated = await api().updateVideo(videoId, values);
      const patch: VideoMetadata = {};
      if (values.title !== undefined) {
        patch.title = updated.title;
        patch.translatedTitle = updated.translatedTitle;
      }
      if (values.favorite !== undefined) patch.favorite = updated.favorite;
      if (values.tags !== undefined) patch.tags = updated.tags;
      if (values.folderId !== undefined) patch.folderId = updated.folderId;
      if (values.durationMs !== undefined) patch.durationMs = updated.durationMs;
      if (values.lastPlayedMs !== undefined) patch.lastPlayedMs = updated.lastPlayedMs;
      const detailPatch: VideoDetailEdit = { ...patch };
      if (values.folderId !== undefined) detailPatch.folderArchived = updated.folderArchived;
      if (values.settings !== undefined) detailPatch.settings = updated.settings;
      if (listEdits) listEdits.videos.set(videoId, { ...listEdits.videos.get(videoId), ...patch });
      for (const edit of detailEdits.get(videoId) ?? []) Object.assign(edit, detailPatch);
      if (currentVideo.value?.id === videoId) currentVideo.value = { ...currentVideo.value, ...detailPatch };
      videos.value = videos.value.map((video) => (video.id === videoId ? { ...video, ...patch } : video));
    } finally {
      videoEdits.value.delete(videoId);
    }
    if (values.tags !== undefined) {
      const queryTags = tags.value;
      const target = archived.value ? archivedTagOptions : activeTagOptions;
      const keepExisting = Boolean(search.value.trim() || queryTags.length);
      target.value = mergeTagOptions([
        ...(keepExisting ? target.value : []),
        ...queryTags,
        ...videos.value.flatMap((video) => video.tags),
        ...(currentVideo.value ? currentVideo.value.tags : []),
      ]);
    }
  }

  /** 校正項目處理完一處，清單上的待確認數量就跟著更新，不必重抓整份清單。 */
  function setProofreadingOpen(videoId: string, open: number): void {
    const listed = videos.value.find((item) => item.id === videoId);
    if (listed) listed.proofreadingOpen = open;
  }

  /** app.ts:5689-5695 toggleFavorite. */
  async function toggleFavorite(): Promise<void> {
    const video = currentVideo.value;
    if (!video || videoEdits.value.has(video.id)) return;
    await updateVideo({ favorite: !video.favorite });
    lastNotice.value = video.favorite ? LIBRARY_COPY.favoriteRemoved : LIBRARY_COPY.favoriteAdded;
  }

  /** app.ts:6240-6248 — single-video cross-folder move. */
  async function moveCurrentVideoToFolder(folderId: string): Promise<void> {
    const video = currentVideo.value;
    if (!video || !folderId || folderId === video.folderId || videoEdits.value.has(video.id)) return;
    const currentBrowsing = browsingRevision;
    await updateVideo({ folderId }, video.id);
    if (currentBrowsing === browsingRevision) {
      currentFolderId.value = folderId;
      saveLibrarySelection();
    }
    void runRefresh(undefined, { listOnly: true }).catch(parkError);
    lastNotice.value = LIBRARY_COPY.videoFolderMoved;
  }

  /* ── L09 protect flows: delete / source replace ─────────────────────── */

  interface ProtectOptions {
    /** Called once the server mutation succeeded, before the reload (L09). */
    beforeReload?: () => void;
  }

  /** app.ts:6538-6550 deleteVideoButton + L09 draft/upload guard. */
  async function deleteCurrentVideo(options: ProtectOptions = {}): Promise<void> {
    const video = currentVideo.value;
    if (!video) return;
    const generation = openGeneration;
    if (guardActive()) {
      if (!await confirmFn(LIBRARY_COPY.draftDeleteConfirm, {
        title: "放棄編修草稿？", label: "放棄變更", destructive: true,
      })) return;
    }
    if (generation !== openGeneration || !isViewingVideo(video.id)) return;
    if (!await confirmFn(LIBRARY_COPY.deleteVideoConfirm(video.title), {
      title: "刪除影片？", label: "刪除影片", destructive: true,
    }) || generation !== openGeneration || !isViewingVideo(video.id)) return;
    await api().deleteVideo(video.id);
    if (isViewingVideo(video.id)) {
      options.beforeReload?.();
      clearCurrentVideo();
    }
    await refreshInBackground();
    lastNotice.value = LIBRARY_COPY.videoDeleted;
  }

  /** app.ts:6249-6256 refetchVideoButton + L09 draft/upload guard. */
  async function refetchCurrentVideo(options: ProtectOptions = {}): Promise<void> {
    const video = currentVideo.value;
    if (!video || !video.sourceUrl) return;
    const generation = openGeneration;
    const { id, sourceUrl, currentSubtitleRevision, mediaKey } = video;
    const targetUnchanged = (): boolean => generation === openGeneration && isViewingVideo(id)
      && currentVideo.value?.sourceUrl === sourceUrl && currentVideo.value?.currentSubtitleRevision === currentSubtitleRevision
      && currentVideo.value?.mediaKey === mediaKey;
    if (guardActive()) {
      if (!await confirmFn(LIBRARY_COPY.draftReplaceConfirm, {
        title: "放棄編修草稿？", label: "放棄變更", destructive: true,
      })) return;
    }
    if (!targetUnchanged()) return;
    if (!await confirmFn(LIBRARY_COPY.refetchConfirm, {
      title: "重新取得影片？", label: "重新取得", destructive: true,
    }) || !targetUnchanged()) return;
    const result = await api().refetchVideo(id);
    if (isViewingVideo(id)) options.beforeReload?.();
    await refreshInBackground(result.id, () => false);
    lastNotice.value = LIBRARY_COPY.videoRefetched;
  }

  /* ── editor/upload guard probes (L09; editors/W08 register their own) ── */

  const guardProbes = new Map<string | symbol, { kind: GuardKind; probe: () => boolean }>();

  function registerGuardProbe(id: string | symbol, probe: () => boolean, kind: GuardKind = "draft"): () => void {
    guardProbes.set(id, { kind, probe });
    return () => {
      guardProbes.delete(id);
    };
  }

  function guardActive(kind?: GuardKind): boolean {
    for (const guard of guardProbes.values()) {
      if ((!kind || kind === guard.kind) && guard.probe()) return true;
    }
    return false;
  }

  return {
    // state
    activeFolders,
    archivedFolders,
    archived,
    currentFolderId,
    browsedFolderId,
    search,
    tags,
    availableTags,
    videos,
    libraryTotal,
    folderOrder,
    folderOrderRevision,
    folderOrderFolderId,
    moveUndos,
    selectedIds,
    currentVideo,
    displayedVideo,
    pendingVideoId,
    pendingVideo,
    videoEdits,
    savingOrder,
    mutating,
    status,
    loaded,
    errorMessage,
    lastNotice,
    lastError,
    // derived
    folders,
    libraryFilterActive,
    visibleVideos,
    canReorder,
    activeMoveUndos,
    selectionCount,
    isCompleted,
    // seams
    setClient,
    setConfirm,
    registerGuardProbe,
    guardActive,
    takeNotice,
    takeLastError,
    // persistence + hash
    saveLibrarySelection,
    readLibrarySelection,
    showVideoInAddressBar,
    currentHashVideoId,
    // actions
    refresh: runRefresh,
    refreshAfterJob,
    captureUploadRefresh,
    openVideo,
    goHome,
    savePlaybackPosition: playbackProgress.save,
    clearCurrentVideo,
    openFromHash,
    handleHashChange,
    bootstrap,
    setSearch,
    flushSearch,
    toggleTagFilter,
    clearTagFilters,
    setArchivedTab,
    selectFolder,
    folderScopeText,
    createFolder,
    renameFolder,
    archiveFolder,
    restoreFolder,
    deleteFolder,
    toggleVideoSelection,
    clearVideoSelection,
    moveSelectedVideos,
    undoMove,
    reorderVideo,
    reorderNeighbor,
    updateVideo,
    toggleFavorite,
    setProofreadingOpen,
    moveCurrentVideoToFolder,
    deleteCurrentVideo,
    refetchCurrentVideo,
  };
});
