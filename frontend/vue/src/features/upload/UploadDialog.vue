<script setup lang="ts">
/**
 * UploadDialog — 「新增影片」對話框 (app.ts:2292-2508 + static/index.html:343-423,
 * F01–F06, F10).
 *
 * Two tabs (影片網址 → ImportDialog, 上傳檔案 below). The processing settings
 * (逐字稿校正、複查、影片語言) sit after the source and the folder in both
 * tabs; the language choice is one shared state, so switching tabs keeps it.
 * A file dropped anywhere on the dialog is picked up by the file tab.
 *
 * The dialog is only a viewport onto the app-level upload service (§5.1):
 * closing it — or unmounting anything — never cancels or restarts a transfer
 * (F04). The submit button keeps the legacy copy and gates (`正在上傳 N%…`,
 * `上傳並開始處理`, F06 prompts); the transfer itself keeps the legacy
 * create/resume/chunk/complete contract (features/upload/service.ts).
 *
 * Deviation mandated by F04/§5.2: legacy blocked closing while uploading
 * (`cancel` event guard, app.ts:6026-6028); here closing is allowed and simply
 * leaves the service running — 真正取消 lives on the UploadProgress rows
 * (abort XHR + DELETE). Closing during the playlist *confirm* is still
 * guarded like legacy.
 */
import { DEFAULT_REVIEW_ROUNDS } from "../../core/review";
import { computed, nextTick, ref, watch, type PropType } from "vue";
import CorrectionPasses from "../jobs/CorrectionPasses.vue";
import ReviewRounds from "../jobs/ReviewRounds.vue";
import { useCorrectionPasses } from "../jobs/quality";
import BaseDialog from "../../components/BaseDialog.vue";
import UiIcon from "../../components/UiIcon.vue";
import {
  createWorkspaceClient,
  type WorkspaceImportApi,
} from "../../api/clients/workspace";
import type { LanguageCatalogueInfo, LanguageChoice } from "../../api/types";
import { useToast } from "../../composables/useToast";
import { useLibraryStore } from "../../stores/library";
import { useSessionStore } from "../../stores/session";
import { useUploadStore, resolveFallbackChunkSize } from "../../stores/upload";
import type { UploadTask } from "./service";
import {
  languageChoiceOf,
  maxLanguageCandidates,
  validateLanguageSelection,
  type LanguageMode,
} from "./language";
import LanguageField from "./LanguageField.vue";
import {
  inspectUploadFile,
  selectedFileLabel,
  uploadLimitText,
} from "./fileValidation";
import { folderSelectOptions, resolveActiveFolderId } from "./folderTarget";
import ImportDialog from "../import/ImportDialog.vue";

const props = defineProps({
  open: { type: Boolean, default: false },
  /** Which tab `showUrlImportDialog` opened on (app.ts:2708, :6071). */
  tab: { type: String as PropType<"url" | "file">, default: "url" },
  /** Media-replace target (legacy `state.uploadTargetId`, app.ts:2711). */
  targetVideoId: { type: String, default: "" },
  /** Test seam; production uses the shared workspace client (languages). */
  client: { type: Object as PropType<WorkspaceImportApi | null>, default: null },
});

const emit = defineEmits<{ close: [] }>();

const library = useLibraryStore();
const session = useSessionStore();
const upload = useUploadStore();
const toast = useToast();
const api = props.client ?? createWorkspaceClient();

/* ── dialog state (reset per open, app.ts:2708-2737 showUrlImportDialog) ── */

const activeTab = ref<"url" | "file">("url");
const selectedFile = ref<File | null>(null);
const localFile = ref(false);
const processLocalFile = ref(false);
const currentTaskId = ref<string | null>(null);
const targetId = ref<string | null>(null);
const folderPreference = ref<string | null>(null);
const reviewRounds = ref(DEFAULT_REVIEW_ROUNDS);
const { passes: correctionPasses, resetPasses } = useCorrectionPasses();
const importPending = ref(false);
const languageMode = ref<LanguageMode>("auto");
const languageIds = ref<readonly string[]>([]);
const catalogue = ref<LanguageCatalogueInfo | null>(null);
const dragging = ref(false);

/* ── config-derived (app.ts state.config) ───────────────────────────────── */

const maxUploadBytes = computed(() =>
  session.capabilities?.maxUploadBytes || 2 * 1024 ** 3);
const processingAvailable = computed(() =>
  Boolean(session.capabilities?.aiAvailable && session.capabilities?.transcriptionAvailable));
const autoProcess = computed(() => processingAvailable.value && (!localFile.value || processLocalFile.value));
const maxCandidates = computed(() => maxLanguageCandidates(catalogue.value));
const limitNote = computed(() => {
  if (localFile.value && !autoProcess.value) return "影片已下載到這台電腦。確認後只會上傳影片，不會啟動 AI。";
  const afterwards = autoProcess.value || session.capabilitiesPending
    ? "音檔支援 MP3、M4A、WAV，上傳後會自動轉錄、翻譯並產生摘要。"
    : "這個網站還沒有設定 AI 服務，上傳後只會儲存影片。";
  return `檔案上限 ${uploadLimitText(maxUploadBytes.value)}，影片長度不設上限。${afterwards}`;
});
const folderOptions = computed(() => folderSelectOptions(library.activeFolders));
const foldersPending = computed(() => library.status === "loading" && folderOptions.value.length === 0);
const uploadFolderId = computed({
  get: () => resolveActiveFolderId(folderOptions.value, folderPreference.value),
  set: (id: string | null) => { folderPreference.value = id; },
});

/* ── file tab display state ─────────────────────────────────────────────── */

const currentTask = computed<UploadTask | null>(() =>
  upload.tasks.find((task) => task.id === currentTaskId.value) ?? null);
const taskActive = computed(() => {
  const phase = currentTask.value?.phase;
  return phase === "queued" || phase === "preparing" || phase === "uploading" || phase === "completing";
});
const fileCheck = computed(() => inspectUploadFile(selectedFile.value, maxUploadBytes.value));
const statusText = computed(() => {
  const task = currentTask.value;
  if (task && task.phase !== "done") {
    return task.phase === "error" ? task.errorMessage : task.statusText;
  }
  return fileCheck.value.error ?? fileCheck.value.hint ?? "";
});
const uploadDisabled = computed(() =>
  !selectedFile.value || fileCheck.value.error !== null || taskActive.value || session.capabilitiesPending
  || (!targetId.value && foldersPending.value));
const uploadButtonLabel = computed(() =>
  taskActive.value ? `正在上傳 ${currentTask.value?.progressPercent ?? 0}%…` : localFile.value && !autoProcess.value ? "只上傳影片" : "上傳並開始處理");

async function loadCatalogue(): Promise<void> {
  try {
    catalogue.value = await api.getLanguages();
  } catch {
    // app.ts:6818-6820: the built-in short list keeps the picker usable.
    catalogue.value = null;
  }
}

/* ── tabs (app.ts:2497-2506 switchAddVideoTab) ──────────────────────────── */

function switchTab(tab: "url" | "file", focus = true): void {
  activeTab.value = tab;
  if (!focus) return;
  const id = tab === "url" ? "videoUrlInput" : "chooseUploadFileButton";
  document.getElementById(id)?.focus();
}

/* ── upload flow (app.ts:2292-2496 uploadVideo) ─────────────────────────── */

function useImportFile(settings: { file?: File; folderId: string | null; reviewRounds: number; correctionPasses: number }): void {
  if (targetId.value || taskActive.value || importPending.value) return;
  if (settings.file) {
    selectedFile.value = settings.file;
    localFile.value = true;
    processLocalFile.value = false;
  }
  uploadFolderId.value = settings.folderId;
  reviewRounds.value = settings.reviewRounds;
  correctionPasses.value = settings.correctionPasses;
  switchTab("file", false);
  void nextTick(() => document.getElementById("chooseUploadFileButton")?.focus());
}

function onFileChange(event: Event): void {
  const target = event.target;
  if (target instanceof HTMLInputElement) {
    localFile.value = false;
    selectedFile.value = target.files?.[0] ?? null;
  }
}

function pickFile(): void {
  document.getElementById("videoFileInput")?.click();
}

/* 沒有攔下拖放的檔案時，瀏覽器會離開這一頁去開啟它。 */
function onDragOver(event: DragEvent): void {
  if (!event.dataTransfer?.types.includes("Files")) return;
  event.preventDefault();
  dragging.value = !taskActive.value && !importPending.value;
}

function onDragLeave(event: DragEvent): void {
  const { currentTarget, relatedTarget } = event;
  if (currentTarget instanceof Node && relatedTarget instanceof Node && currentTarget.contains(relatedTarget)) return;
  dragging.value = false;
}

function onDrop(event: DragEvent): void {
  const files = event.dataTransfer?.files;
  if (!files?.length) return;
  event.preventDefault();
  const accepted = dragging.value;
  dragging.value = false;
  if (!accepted) return;
  localFile.value = false;
  selectedFile.value = files[0];
  if (activeTab.value !== "file") switchTab("file");
  if (files.length > 1) toast.show("success", "一次上傳一部影片，已選擇第一個檔案");
}

function submitUpload(): void {
  const file = selectedFile.value;
  if (!file || uploadDisabled.value) return;
  let selection: LanguageChoice | null = null;
  if (autoProcess.value) {
    // app.ts:2304: an invalid language choice never leaves the page.
    try {
      selection = validateLanguageSelection(
        languageChoiceOf(languageMode.value, languageIds.value),
        maxCandidates.value,
      );
    } catch (cause) {
      toast.show("error", cause instanceof Error ? cause.message : String(cause));
      return;
    }
  }
  const task = upload.enqueue({
    file,
    targetVideoId: targetId.value,
    folderId: uploadFolderId.value,
    autoProcess: autoProcess.value,
    languageSelection: selection,
    reviewRounds: reviewRounds.value,
    correctionPasses: correctionPasses.value,
    fallbackChunkSize: resolveFallbackChunkSize(session.capabilities?.uploadChunkBytes),
  });
  currentTaskId.value = task.id;
}

// Legacy keeps `state.uploadTargetId` after `createVideo` so a re-selected
// file resumes/replaces the same video (app.ts:2316-2318, 2334-2336).
watch(() => currentTask.value?.videoId ?? null, (videoId) => {
  if (videoId && !props.targetVideoId) targetId.value = videoId;
});

// app.ts:2481 — a finished upload closes the dialog (the toast comes from the
// service; closing never cancels anything, F04).
watch(() => currentTask.value?.phase ?? null, (phase) => {
  if (phase === "done") emit("close");
});

/* ── open/reset (app.ts:2708-2737 showUrlImportDialog) ──────────────────── */

watch(() => props.open, (open) => {
  if (!open) return;
  activeTab.value = props.tab === "file" ? "file" : "url";
  localFile.value = false;
  selectedFile.value = null;
  reviewRounds.value = DEFAULT_REVIEW_ROUNDS;
  resetPasses();
  dragging.value = false;
  currentTaskId.value = null;
  targetId.value = props.targetVideoId || null;
  folderPreference.value = library.currentFolderId;
  importPending.value = false;
  // A new import starts from automatic detection, not from the last video.
  languageMode.value = "auto";
  languageIds.value = [];
  void loadCatalogue();
  switchTab(activeTab.value);
}, { immediate: true });

function onRequestClose(): void {
  // Legacy `cancel` guard (app.ts:6026-6028): a confirm in flight blocks the
  // close. Active uploads do NOT (F04 — closing is not cancelling).
  if (importPending.value) return;
  emit("close");
}
</script>

<template>
  <BaseDialog :open="props.open" label="新增影片" @request-close="onRequestClose">
    <div class="add-video" @dragover="onDragOver" @dragleave="onDragLeave" @drop="onDrop">
      <div class="add-video-tabs" role="tablist" aria-label="新增影片方式">
        <button
          id="urlImportTab"
          type="button"
          role="tab"
          :aria-selected="activeTab === 'url' ? 'true' : 'false'"
          aria-controls="urlImportPanel"
          :disabled="importPending"
          @click="switchTab('url')"
        >影片網址</button>
        <button
          id="fileUploadTab"
          type="button"
          role="tab"
          :aria-selected="activeTab === 'file' ? 'true' : 'false'"
          aria-controls="fileUploadPanel"
          :disabled="importPending"
          @click="switchTab('file')"
        >上傳檔案</button>
      </div>

      <ImportDialog
        :hidden="activeTab !== 'url'"
        :active="props.open && activeTab === 'url'"
        :allow-file-fallback="!targetId && !taskActive"
        :language-mode="languageMode"
        :language-ids="languageIds"
        :catalogue="catalogue"
        :max-candidates="maxCandidates"
        :initial-folder-id="folderPreference ?? ''"
        :folders-pending="foldersPending"
        :client="props.client"
        @use-file="useImportFile"
        @pending-change="importPending = $event"
        @close-request="emit('close')"
      >
        <template #language>
          <LanguageField
            v-if="activeTab === 'url'"
            v-model:mode="languageMode"
            v-model:ids="languageIds"
            :catalogue="catalogue"
            :max-candidates="maxCandidates"
            :disabled="importPending"
          />
        </template>
      </ImportDialog>

      <section class="add-video-panel" id="fileUploadPanel" role="tabpanel" aria-labelledby="fileUploadTab" :hidden="activeTab !== 'file'">
        <form id="fileUploadForm" @submit.prevent="submitUpload">
          <input
            id="videoFileInput"
            type="file"
            accept="video/mp4,video/quicktime,video/webm,video/x-matroska,.mp4,.mov,.webm,.mkv,.avi,.mpg,.mp3,.m4a,.wav"
            hidden
            @change="onFileChange"
          >
          <button
            class="upload-dropzone"
            :class="{ 'is-dragging': dragging, 'has-file': selectedFile }"
            id="chooseUploadFileButton"
            type="button"
            :disabled="taskActive"
            @click="pickFile"
          >
            <span class="dropzone-icon"><UiIcon :name="selectedFile ? 'film' : 'upload'" /></span>
            <strong v-if="dragging">放開就會選擇這個檔案</strong>
            <strong v-else-if="selectedFile">已選擇檔案，按一下可以更換</strong>
            <strong v-else>選擇影片或音檔<span class="dropzone-drag">，或拖曳到這裡</span></strong>
            <small id="selectedFileName">{{ selectedFileLabel(selectedFile) }}</small>
          </button>
          <label for="uploadFolderSelect">儲存到資料夾</label>
          <select id="uploadFolderSelect" v-model="uploadFolderId" :disabled="taskActive || foldersPending">
            <option v-for="folder in folderOptions" :key="folder.id" :value="folder.id">{{ folder.name }}</option>
          </select>
          <label v-if="localFile && processingAvailable">
            <input id="processLocalYouTube" v-model="processLocalFile" type="checkbox" :disabled="taskActive">
            上傳後啟動 AI 轉錄、翻譯與摘要（可能產生費用）
          </label>
          <div v-if="autoProcess" class="processing-settings" role="group" aria-label="處理設定">
            <CorrectionPasses v-model="correctionPasses" :disabled="taskActive" />
            <ReviewRounds v-model="reviewRounds" subject="翻譯與摘要" :disabled="taskActive" />
            <LanguageField
              v-if="activeTab === 'file'"
              v-model:mode="languageMode"
              v-model:ids="languageIds"
              :catalogue="catalogue"
              :max-candidates="maxCandidates"
              :disabled="taskActive"
            />
          </div>
          <p class="upload-limit-note">{{ limitNote }}</p>
          <div class="url-import-status" id="uploadStatus" role="status" :hidden="!statusText">{{ statusText }}</div>
          <button class="small-primary" id="uploadVideoButton" type="submit" :disabled="uploadDisabled">
            {{ uploadButtonLabel }}
          </button>
        </form>
      </section>
    </div>

    <template #footer>
      <button
        id="cancelUrlImportButton"
        class="outline-button"
        type="button"
        :disabled="importPending"
        @click="emit('close')"
      >取消</button>
    </template>
  </BaseDialog>
</template>
