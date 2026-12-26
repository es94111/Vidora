<script setup lang="ts">
/**
 * ImportDialog — 單網址／播放清單匯入 (app.ts:2500-2830, F07/F08).
 *
 * The legacy `#urlImportPanel` flow verbatim:
 * - `POST /api/videos/import-url` with `{ url, folder_id, language_selection,
 *    import_mode? }` — `import_mode` only for YouTube playlist URLs
 *    (app.ts:2758-2765);
 * - a playlist answer renders the preview selection (ImportPlaylistDialog):
 *   nothing is downloaded and **no job exists** until 匯入所選影片 confirms the
 *   checked ids through `POST /api/videos/import-url/confirm` (F07);
 * - 取消選擇 and stale previews POST `/api/videos/import-url/cancel` with the
 *   `preview_id` (app.ts:2590-2607, :2697-2705) — a changed URL discards the
 *   old preview with the legacy copy;
 * - invalid URLs, unavailable playlist entries and failed downloads surface
 *   the server message with a 重試匯入 submit (F08) — the list never stays
 *   permanently busy.
 *
 * This component is rendered inside the shared 「新增影片」 dialog and
 * remounts fresh per dialog open (the BaseDialog body only exists while the
 * dialog is open), so its request tokens and preview state reset exactly like
 * `showUrlImportDialog` (app.ts:2708-2737).
 */
import { localDownload, localResolutions, publicYouTubeVideo } from "../../../../src/local-youtube";
import { DEFAULT_REVIEW_ROUNDS } from "../../core/review";
import { computed, onBeforeUnmount, ref, watch, type PropType } from "vue";
import {
  createWorkspaceClient,
  type PlaylistImportInput,
  type UrlImportInput,
  type WorkspaceImportApi,
} from "../../api/clients/workspace";
import type {
  ImportResolutionChoice,
  LanguageCatalogueInfo,
  LanguageChoice,
  PlaylistPreviewInfo,
  UrlImportResultInfo,
} from "../../api/types";
import { useToast } from "../../composables/useToast";
import { isApiError } from "../../api/errors";
import { useLibraryStore } from "../../stores/library";
import { useSessionStore } from "../../stores/session";
import {
  DEFAULT_MAX_CANDIDATES,
  languageChoiceOf,
  languageChoiceSummary,
  validateLanguageSelection,
} from "../upload/language";
import { folderSelectOptions, resolveActiveFolderId } from "../upload/folderTarget";
import CorrectionPasses from "../jobs/CorrectionPasses.vue";
import ReviewRounds from "../jobs/ReviewRounds.vue";
import { useCorrectionPasses } from "../jobs/quality";
import ImportPlaylistDialog from "./ImportPlaylistDialog.vue";
import ImportResolutionDialog from "./ImportResolutionDialog.vue";
import {
  buildPlaylistRows,
  confirmationOptionsText,
  matchesPlaylistSearch,
  youtubeImportChoices,
} from "./playlistPreview";

const props = defineProps({
  active: { type: Boolean, default: true },
  allowFileFallback: { type: Boolean, default: true },
  /** 影片語言由對話框共用一份，欄位從 `language` slot 放進這張表單。 */
  languageMode: { type: String, default: "auto" },
  languageIds: { type: Array as PropType<readonly string[]>, default: () => [] },
  catalogue: { type: Object as PropType<LanguageCatalogueInfo | null>, default: null },
  maxCandidates: { type: Number, default: DEFAULT_MAX_CANDIDATES },
  /** app.ts:2717 — both folder selects open on the active folder. */
  initialFolderId: { type: String, default: "" },
  foldersPending: { type: Boolean, default: false },
  /** Test seam; production uses the shared workspace client. */
  client: { type: Object as PropType<WorkspaceImportApi | null>, default: null },
});

const emit = defineEmits<{
  /** Legacy `setPlaylistConfirmationPending` drives the frame's close guard. */
  "pending-change": [pending: boolean];
  /** Legacy `#videoUrlDialog.close()` on a finished import. */
  "close-request": [];
  "use-file": [settings: { file?: File; folderId: string | null; reviewRounds: number; correctionPasses: number }];
}>();

defineSlots<{ language?: () => unknown }>();

const library = useLibraryStore();
const session = useSessionStore();
const toast = useToast();
const api = props.client ?? createWorkspaceClient();

/* ── request state (app.ts state.playlistPreviewRequest*) ───────────────── */
let previewRequestToken = 0;
let previewRequestUrl = "";

/* ── form state ─────────────────────────────────────────────────────────── */
const reviewRounds = ref(DEFAULT_REVIEW_ROUNDS);
const { passes: correctionPasses } = useCorrectionPasses();
/** 設定還沒讀到時先顯示；確定沒有 AI 服務才收起來，因為選了也不會用到。 */
const canProcess = computed(() => !session.capabilities
  || Boolean(session.capabilities.aiAvailable && session.capabilities.transcriptionAvailable));
const urlInput = ref("");
const modeSelect = ref<"playlist" | "single">("playlist");
const folderPreference = ref<string | null>(props.initialFolderId);
const statusText = ref("");
const verificationRequired = ref(false);
const offerFile = computed(() => verificationRequired.value && props.allowFileFallback);

function showSourceError(cause: unknown): void {
  statusText.value = errorMessage(cause);
  verificationRequired.value = isApiError(cause) && cause.kind === "http"
    && cause.status === 422 && cause.envelope.code === "youtube_verification_required";
}

function clearSourceError(): void {
  if (verificationRequired.value) statusText.value = "";
  verificationRequired.value = false;
}

const submitDisabled = ref(false);
const submitHidden = ref(false);
const submitLabel = ref("匯入影片");
const pending = ref(false);
const preview = ref<PlaylistPreviewInfo | null>(null);
const selectedIds = ref<string[]>([]);
const searchQuery = ref("");
const resolutionRequest = ref<
  { kind: "video" | "local"; input: UrlImportInput; shortEdges: number[] } | { kind: "playlist"; input: PlaylistImportInput } | null
>(null);
let resolutionLookup: AbortController | null = null;
let failedPlaylistConfirmation: PlaylistImportInput | null = null;

function dismissResolution(): void {
  resolutionRequest.value = null;
  if (!resolutionLookup) return;
  resolutionLookup.abort();
  resolutionLookup = null;
  submitDisabled.value = false;
  statusText.value = "";
}

watch(() => props.active, (active) => {
  if (!active) { dismissResolution(); processYouTube.value = false; }
});

const choices = computed(() => youtubeImportChoices(urlInput.value.trim()));
const processYouTube = ref(false);
const singleYouTube = computed(() => props.active
  && !preview.value && (!choices.value.playlist || modeSelect.value === "single")
  && !!publicYouTubeVideo(urlInput.value.trim()));
const canDownloadLocally = computed(() => props.allowFileFallback && singleYouTube.value);
const downloadOnly = computed(() => singleYouTube.value && !(canProcess.value && processYouTube.value));
const modeChoiceVisible = computed(() => choices.value.single);
const folderOptions = computed(() => folderSelectOptions(library.activeFolders));
const urlFolderId = computed({
  get: () => resolveActiveFolderId(folderOptions.value, folderPreference.value),
  set: (id: string | null) => { folderPreference.value = id; },
});
const languageSelection = computed<LanguageChoice>(() =>
  languageChoiceOf(props.languageMode, props.languageIds));
const confirmationNote = computed(() => {
  if (!preview.value) return "";
  const folder = folderOptions.value.find((item) => item.id === urlFolderId.value);
  return confirmationOptionsText(
    folder?.name ?? null,
    languageChoiceSummary(props.catalogue, languageSelection.value),
  );
});

function errorMessage(cause: unknown): string {
  if (isApiError(cause)) return cause.message;
  return cause instanceof Error ? cause.message : String(cause);
}

function setPending(next: boolean): void {
  if (pending.value === next) return;
  pending.value = next;
  emit("pending-change", next);
}

/** app.ts:4992-4997 checkedLanguageSelection for the import picker. */
function checkedSelection(): LanguageChoice | null {
  try {
    return validateLanguageSelection(languageSelection.value, props.maxCandidates);
  } catch (cause) {
    toast.show("error", errorMessage(cause));
    return null;
  }
}

/** app.ts:2519-2527 updateUrlImportModeChoice. */
function updateUrlImportModeChoice(): void {
  if (!choices.value.single) modeSelect.value = "playlist";
  if (!preview.value) {
    submitLabel.value = choices.value.playlist && modeSelect.value !== "single"
      ? "預覽播放清單"
      : singleYouTube.value ? "選擇畫質並下載到影片庫" : "匯入影片";
  }
}

function resetPlaylistImportPanel(): void {
  failedPlaylistConfirmation = null;
  preview.value = null;
  selectedIds.value = [];
  searchQuery.value = "";
  submitHidden.value = false;
  submitDisabled.value = false;
  updateUrlImportModeChoice();
  setPending(false);
}

/** app.ts:2590-2607 discardPlaylistImportPreview. */
function discardPreview(message = ""): void {
  dismissResolution();
  const current = preview.value;
  previewRequestToken += 1;
  previewRequestUrl = "";
  resetPlaylistImportPanel();
  if (current?.previewId) {
    void api.cancelImportPreview(current.previewId).catch(() => undefined);
  }
  if (message) statusText.value = message;
}

/** app.ts:2697-2705 cancelStalePlaylistPreview (errors stay silent). */
function cancelStalePreview(previewId: string): void {
  if (!previewId) return;
  void api.cancelImportPreview(previewId).catch(() => undefined);
}

function renderPlaylistImportPreview(result: UrlImportResultInfo): void {
  preview.value = result;
  selectedIds.value = [];
  searchQuery.value = "";
  submitHidden.value = true;
  statusText.value = "";
  setPending(false);
}

/* ── event handlers (app.ts:6034-6066) ──────────────────────────────────── */

function onUrlInput(): void {
  processYouTube.value = false;
  clearSourceError();
  dismissResolution();
  const value = urlInput.value.trim();
  if (previewRequestUrl && value !== previewRequestUrl) {
    discardPreview("播放清單網址已變更，舊預覽已取消；請重新預覽。");
  }
  updateUrlImportModeChoice();
}

function onModeChange(): void {
  processYouTube.value = false;
  clearSourceError();
  dismissResolution();
  if (preview.value || previewRequestUrl) discardPreview();
  updateUrlImportModeChoice();
}

function onToggleEntry(id: string, checked: boolean): void {
  if (pending.value) return;
  selectedIds.value = checked
    ? [...selectedIds.value, id]
    : selectedIds.value.filter((item) => item !== id);
}

function onSelectAllVisible(): void {
  if (pending.value || !preview.value) return;
  const add = buildPlaylistRows(preview.value)
    .filter((row) => row.selectable && matchesPlaylistSearch(row, searchQuery.value))
    .map((row) => row.id)
    .filter((id) => !selectedIds.value.includes(id));
  selectedIds.value = [...selectedIds.value, ...add];
}

function onDeselectAll(): void {
  if (pending.value) return;
  selectedIds.value = [];
}

/* ── flows (app.ts:2739-2830) ───────────────────────────────────────────── */

async function importVideoFromUrl(input: UrlImportInput): Promise<void> {
  const { url, importMode } = input;
  const potentialPlaylist = importMode === "playlist";
  const requestToken = ++previewRequestToken;
  previewRequestUrl = potentialPlaylist ? url : "";
  submitDisabled.value = true;
  submitLabel.value = potentialPlaylist ? "正在讀取播放清單…" : "正在加入…";
  statusText.value = potentialPlaylist
    ? "正在讀取播放清單項目；此步驟不會建立影片或背景工作。"
    : input.autoProcess === false ? "正在加入影片庫，下載會在背景執行。" : "正在加入影片；下載與後續處理會在背景執行。";
  try {
    const result = await api.importUrl(input);
    if (result.previewId) {
      // A superseded preview is cancelled server-side, never rendered late.
      if (requestToken !== previewRequestToken
          || previewRequestUrl !== url
          || urlInput.value.trim() !== url) {
        cancelStalePreview(result.previewId);
        return;
      }
      renderPlaylistImportPreview(result);
      return;
    }
    if (!result.video) throw new Error("伺服器沒有確認影片匯入，請先重新整理影片庫。");
    const isCurrent = props.active && requestToken === previewRequestToken;
    if (isCurrent) emit("close-request");
    const preferredId = isCurrent ? result.video.id : library.currentVideo?.id;
    await library.refresh(preferredId, { saveProgress: false });
    toast.show("success", input.autoProcess === false ? "已開始下載到影片庫，不會啟動 AI。" : "影片已加入清單，背景下載與處理已開始");
  } catch (cause) {
    if (requestToken !== previewRequestToken) return;
    showSourceError(cause);
    submitDisabled.value = false;
    submitLabel.value = "重試匯入";
  }
}

async function confirmSelection(input: PlaylistImportInput): Promise<void> {
  const { previewId, selectedIds: ids } = input;
  if (preview.value?.previewId !== previewId) return;
  const requestToken = previewRequestToken;
  failedPlaylistConfirmation = null;
  setPending(true);
  statusText.value = `正在建立 ${ids.length} 部所選影片的背景工作…`;
  try {
    const result = await api.confirmImportPreview(input);
    if (requestToken !== previewRequestToken || preview.value?.previewId !== previewId) return;
    const videos = result.videos;
    previewRequestToken += 1;
    previewRequestUrl = "";
    resetPlaylistImportPanel();
    emit("close-request");
    if (videos.length) await library.refresh(videos[0].id, { saveProgress: false });
    const count = result.importedCount || videos.length;
    const skipped = result.skippedCount || 0;
    const message = [`已加入 ${count} 部所選影片，背景下載與處理已開始`];
    if (skipped) message.push(`${skipped} 個無法提供的播放清單項目已略過`);
    toast.show("success", message.join("；"));
  } catch (cause) {
    if (requestToken !== previewRequestToken || preview.value?.previewId !== previewId) return;
    statusText.value = errorMessage(cause);
    if (isApiError(cause) && (cause.kind !== "http" || cause.status >= 500) && cause.kind !== "cancelled") {
      failedPlaylistConfirmation = input;
      statusText.value += " 重試時會保留這次選擇的解析度。";
    }
    setPending(false);
  }
}

async function readSourceResolutions(input: UrlImportInput, local: boolean): Promise<void> {
  const lookup = new AbortController();
  resolutionLookup = lookup;
  submitDisabled.value = true;
  statusText.value = local ? "正在使用這台電腦讀取解析度…" : "正在讀取可下載的解析度…";
  try {
    const shortEdges = local ? await localResolutions(input.url, lookup.signal)
      : await api.getSourceResolutions(input.url, input.importMode === "single", lookup.signal);
    if (resolutionLookup !== lookup || !props.active) return;
    const selection = local ? languageSelection.value : input.autoProcess === false ? input.languageSelection : checkedSelection();
    if (!selection) return;
    statusText.value = "";
    resolutionRequest.value = {
      kind: local ? "local" : "video",
      input: { ...input, folderId: urlFolderId.value, languageSelection: selection },
      shortEdges,
    };
  } catch (cause) {
    if (resolutionLookup !== lookup || !props.active) return;
    showSourceError(cause);
    if (!local) submitLabel.value = "重試讀取解析度";
  } finally {
    if (resolutionLookup === lookup) {
      resolutionLookup = null;
      submitDisabled.value = false;
    }
  }
}

async function getLocalFile(input: UrlImportInput, resolution: ImportResolutionChoice): Promise<void> {
  if (!canDownloadLocally.value || input.url !== urlInput.value.trim()) return;
  const lookup = new AbortController();
  resolutionLookup = lookup;
  submitDisabled.value = true;
  statusText.value = "正在用這台電腦下載影片，完成後請確認上傳。";
  try {
    const file = await localDownload(input.url, typeof resolution === "number" ? resolution : 0,
      session.capabilities?.maxUploadBytes || 0, lookup.signal);
    if (resolutionLookup !== lookup || !canDownloadLocally.value) return;
    statusText.value = "";
    emit("use-file", { file, folderId: urlFolderId.value, reviewRounds: reviewRounds.value, correctionPasses: correctionPasses.value });
  } catch (cause) {
    if (resolutionLookup === lookup) showSourceError(cause);
  } finally {
    if (resolutionLookup === lookup) {
      resolutionLookup = null;
      submitDisabled.value = false;
    }
  }
}

function onSubmit(local = false): void {
  if (local && !canDownloadLocally.value) return;
  const url = urlInput.value.trim();
  if (!props.active || props.foldersPending || !url || submitDisabled.value || pending.value || preview.value || resolutionRequest.value) return;
  const selection = local ? languageSelection.value : downloadOnly.value ? languageChoiceOf("auto", []) : checkedSelection();
  if (!selection) return;
  clearSourceError();
  const currentChoices = youtubeImportChoices(url);
  const importMode = currentChoices.single && modeSelect.value === "single" ? "single" : "playlist";
  const input: UrlImportInput = {
    url,
    folderId: urlFolderId.value,
    languageSelection: selection,
    reviewRounds: reviewRounds.value,
    correctionPasses: correctionPasses.value,
    ...(singleYouTube.value && !local ? { autoProcess: !downloadOnly.value } : {}),
    ...(currentChoices.playlist ? { importMode } : {}),
  };
  if (input.importMode === "playlist") {
    void importVideoFromUrl(input);
  } else {
    void readSourceResolutions(input, local);
  }
}

function selectPlaylistResolution(): void {
  const previewId = preview.value?.previewId;
  if (!props.active || props.foldersPending || !previewId || selectedIds.value.length === 0 || pending.value || resolutionRequest.value) return;
  const selection = checkedSelection();
  if (!selection) return;
  const input: PlaylistImportInput = {
    previewId,
    selectedIds: [...selectedIds.value],
    folderId: urlFolderId.value,
    languageSelection: selection,
    reviewRounds: reviewRounds.value,
    correctionPasses: correctionPasses.value,
  };
  const retry = failedPlaylistConfirmation;
  if (retry && retry.previewId === previewId && retry.folderId === input.folderId
      && retry.reviewRounds === input.reviewRounds
      && retry.correctionPasses === input.correctionPasses
      && retry.selectedIds.length === input.selectedIds.length
      && retry.selectedIds.every((id) => input.selectedIds.includes(id))
      && retry.languageSelection.mode === selection.mode
      && retry.languageSelection.ids.join(",") === selection.ids.join(",")) {
    void confirmSelection(retry);
    return;
  }
  resolutionRequest.value = { kind: "playlist", input };
}

function chooseResolution(resolution: ImportResolutionChoice): void {
  const request = resolutionRequest.value;
  if (!request || !props.active) return;
  dismissResolution();
  if (request.kind === "local") {
    void getLocalFile(request.input, resolution);
  } else if (request.kind === "video") {
    const quality = typeof resolution === "number" ? { downloadShortEdge: resolution } : { downloadResolution: resolution };
    void importVideoFromUrl({ ...request.input, ...quality });
  } else if (request.kind === "playlist" && typeof resolution === "string") {
    void confirmSelection({ ...request.input, downloadResolution: resolution });
  }
}

// Legacy `#videoUrlDialog` close handler (app.ts:6029-6032): leaving with a
// live preview cancels it server-side; a plain close just invalidates tokens.
onBeforeUnmount(() => {
  dismissResolution();
  if (preview.value || previewRequestUrl) discardPreview();
  else previewRequestToken += 1;
});
</script>

<template>
  <section class="add-video-panel" id="urlImportPanel" role="tabpanel" aria-labelledby="urlImportTab">
    <form id="videoUrlForm" @submit.prevent="onSubmit()">
      <label for="videoUrlInput">影片或播放清單的網址</label>
      <input
        id="videoUrlInput"
        v-model="urlInput"
        type="url"
        maxlength="2048"
        placeholder="https://"
        autocomplete="url"
        required
        aria-describedby="videoUrlHint"
        :disabled="pending"
        @input="onUrlInput"
      >
      <p id="videoUrlHint" class="field-note">支援 YouTube 影片與播放清單、Google Drive 分享連結，以及多數公開的影片網頁。播放清單會先列出影片讓你挑選，確認後才開始下載。</p>
      <div id="urlImportModeChoice" :hidden="!modeChoiceVisible">
        <label for="urlImportModeSelect">此網址同時包含影片與播放清單，要匯入哪一種？</label>
        <select id="urlImportModeSelect" v-model="modeSelect" :disabled="pending" @change="onModeChange">
          <option value="playlist">預覽播放清單，再選擇要匯入的影片</option>
          <option value="single">只匯入目前這一部影片</option>
        </select>
      </div>
      <label for="urlImportFolderSelect">儲存到資料夾</label>
      <select id="urlImportFolderSelect" v-model="urlFolderId" :disabled="pending || foldersPending">
        <option v-for="folder in folderOptions" :key="folder.id" :value="folder.id">{{ folder.name }}</option>
      </select>
      <p v-if="singleYouTube" class="field-note">Vidora 會在背景下載到影片庫，可關閉網頁。請只下載有權使用的公開影片。</p>
      <label v-if="singleYouTube && canProcess">
        <input id="processServerYouTube" v-model="processYouTube" type="checkbox" :disabled="submitDisabled || pending || !!resolutionRequest">
        下載後啟動 AI 轉錄、翻譯與摘要（可能產生費用）
      </label>
      <div v-if="canProcess && !downloadOnly" class="processing-settings" role="group" aria-label="處理設定">
        <CorrectionPasses v-model="correctionPasses" :disabled="pending || !!resolutionRequest" />
        <ReviewRounds v-model="reviewRounds" subject="翻譯與摘要" :disabled="pending || !!resolutionRequest" />
        <slot name="language" />
      </div>
      <div class="url-import-status" id="urlImportStatus" role="status" :hidden="!statusText">{{ statusText }}</div>
      <button
        v-if="offerFile"
        id="useImportFileButton"
        type="button"
        class="small-primary"
        @click="emit('use-file', { folderId: urlFolderId, reviewRounds, correctionPasses })"
      >改用檔案上傳</button>
      <button
        id="submitUrlImportButton"
        :class="offerFile ? 'outline-button' : 'small-primary'"
        type="submit"
        :hidden="submitHidden"
        :disabled="submitDisabled || pending || foldersPending"
      >{{ submitLabel }}</button>
      <details v-if="canDownloadLocally" :open="offerFile">
        <summary>改用本機下載工具</summary>
        <button
          id="localYouTubeButton"
          type="button"
          class="outline-button"
          :disabled="submitDisabled || pending || foldersPending"
          @click="onSubmit(true)"
        >用這台電腦下載 YouTube 影片</button>
        <p class="field-note">僅供已安裝 Vidora 本機下載工具的電腦使用，下載後需另行確認上傳。</p>
      </details>
    </form>
    <ImportPlaylistDialog
      v-if="preview"
      :preview="preview"
      :selected-ids="selectedIds"
      :search-query="searchQuery"
      :pending="pending"
      :confirmation-note="confirmationNote"
      @toggle-entry="onToggleEntry"
      @select-all-visible="onSelectAllVisible"
      @deselect-all="onDeselectAll"
      @update:search-query="searchQuery = $event"
      @confirm="selectPlaylistResolution"
      @cancel-preview="discardPreview('已取消播放清單匯入；尚未建立影片或背景工作。')"
    />
    <ImportResolutionDialog
      v-if="resolutionRequest && props.active"
      :short-edges="resolutionRequest.kind === 'playlist' ? null : resolutionRequest.shortEdges"
      :local="resolutionRequest.kind === 'local'"
      @choose="chooseResolution"
      @cancel="dismissResolution"
    />
  </section>
</template>
