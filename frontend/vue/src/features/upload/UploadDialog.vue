<script setup lang="ts">
/**
 * UploadDialog — 「新增影片」對話框 (app.ts:2292-2508 + static/index.html:343-423,
 * F01–F06, F10).
 *
 * Legacy `#videoUrlDialog` verbatim: two tabs (影片網址 → ImportDialog, 上傳
 * 檔案 below), the shared 語音語言設定 picker and the 取消 footer. The dialog
 * is only a viewport onto the app-level upload service (§5.1): closing it —
 * or unmounting anything — never cancels or restarts a transfer (F04). The
 * submit button mirrors the legacy copy and gates (`正在上傳 N%…`,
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
import { computed, ref, watch, type PropType } from "vue";
import ReviewRounds from "../jobs/ReviewRounds.vue";
import BaseDialog from "../../components/BaseDialog.vue";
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
  languageCatalogue,
  languageLabel,
  languageChoiceOf,
  languageOptionLabel,
  maxLanguageCandidates,
  validateLanguageSelection,
} from "./language";
import {
  inspectUploadFile,
  selectedFileLabel,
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
const currentTaskId = ref<string | null>(null);
const targetId = ref<string | null>(null);
const folderPreference = ref<string | null>(null);
const reviewRounds = ref(DEFAULT_REVIEW_ROUNDS);
const importPending = ref(false);
const languageMode = ref<"auto" | "fixed" | "candidates">("auto");
const languageIds = ref<string[]>([]);
const primaryLanguageId = ref("");
const catalogue = ref<LanguageCatalogueInfo | null>(null);

/* ── config-derived (app.ts state.config) ───────────────────────────────── */

const maxUploadBytes = computed(() =>
  session.capabilities?.maxUploadBytes || 2 * 1024 ** 3);
const autoProcess = computed(() =>
  Boolean(session.capabilities?.aiAvailable && session.capabilities?.transcriptionAvailable));
const languageOptions = computed(() => languageCatalogue(catalogue.value));
const maxCandidates = computed(() => maxLanguageCandidates(catalogue.value));
const languageNote = computed(() =>
  // Legacy renderLanguagePicker note for the import picker (app.ts:4914-4921):
  // only the candidates hint ever shows here.
  languageMode.value === "candidates"
    ? "候選模式會請供應商自動偵測，再核對結果是否落在候選清單內。"
    : "");
const folderOptions = computed(() => folderSelectOptions(library.activeFolders));
const foldersPending = computed(() => library.status === "loading" && folderOptions.value.length === 0);
const uploadFolderId = computed({
  get: () => resolveActiveFolderId(folderOptions.value, folderPreference.value),
  set: (id: string | null) => { folderPreference.value = id; },
});
const languageSelectDisabled = computed(() =>
  importPending.value || languageMode.value === "auto");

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
  taskActive.value ? `正在上傳 ${currentTask.value?.progressPercent ?? 0}%…` : "上傳並開始處理");

/* ── language picker (app.ts:4932-4977 import half) ─────────────────────── */

function onLanguageModeChange(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  const mode = target.value;
  languageMode.value = mode === "fixed" || mode === "candidates" ? mode : "auto";
  // languageSelectionFrom("import"): fixed takes the select, candidates keep
  // their ids, auto clears (app.ts:4932-4943).
  if (languageMode.value === "fixed") languageIds.value = [primaryLanguageId.value];
  else if (languageMode.value === "auto") languageIds.value = [];
}

function onLanguageSelectChange(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  primaryLanguageId.value = target.value;
  if (languageMode.value === "fixed") languageIds.value = [target.value];
}

function addLanguageCandidate(): void {
  if (importPending.value) return;
  const chosen = primaryLanguageId.value;
  if (!chosen) return;
  const ids = languageIds.value;
  const label = languageLabel(catalogue.value, chosen);
  if (ids.includes(chosen)) {
    toast.show("error", `${label}已在候選清單中`);
    return;
  }
  if (ids.length >= maxCandidates.value) {
    toast.show("error", `候選語言最多 ${maxCandidates.value} 種`);
    return;
  }
  languageMode.value = "candidates";
  languageIds.value = [...ids, chosen];
}

function removeLanguageCandidate(languageId: string): void {
  if (importPending.value) return;
  languageIds.value = languageIds.value.filter((item) => item !== languageId);
}

async function loadCatalogue(): Promise<void> {
  try {
    catalogue.value = await api.getLanguages();
  } catch {
    // app.ts:6818-6820: the built-in short list keeps the picker usable.
    catalogue.value = null;
  }
  const options = languageOptions.value;
  if (!primaryLanguageId.value && options.length) primaryLanguageId.value = options[0].id;
}

/* ── tabs (app.ts:2497-2506 switchAddVideoTab) ──────────────────────────── */

function switchTab(tab: "url" | "file", focus = true): void {
  activeTab.value = tab;
  if (!focus) return;
  const id = tab === "url" ? "videoUrlInput" : "chooseUploadFileButton";
  document.getElementById(id)?.focus();
}

/* ── upload flow (app.ts:2292-2496 uploadVideo) ─────────────────────────── */

function onFileChange(event: Event): void {
  const target = event.target;
  if (target instanceof HTMLInputElement) selectedFile.value = target.files?.[0] ?? null;
}

function pickFile(): void {
  document.getElementById("videoFileInput")?.click();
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
  selectedFile.value = null;
  reviewRounds.value = DEFAULT_REVIEW_ROUNDS;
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

    <details class="add-video-language">
      <summary>語音語言設定<span class="summary-hint">依需要調整，預設為自動偵測</span></summary>
      <label class="language-select-label" for="importLanguageMode">影片語言
        <select
          id="importLanguageMode"
          aria-label="語音語言模式"
          :value="languageMode"
          :disabled="importPending"
          @change="onLanguageModeChange"
        >
          <option value="auto">自動偵測</option>
          <option value="fixed">指定單一語言</option>
          <option value="candidates">候選語言</option>
        </select>
      </label>
      <label class="language-select-label" for="transcriptionLanguageSelect">語言
        <select
          id="transcriptionLanguageSelect"
          aria-label="語音轉錄語言"
          :value="primaryLanguageId"
          :disabled="languageSelectDisabled"
          @change="onLanguageSelectChange"
        >
          <option v-for="entry in languageOptions" :key="entry.id" :value="entry.id">{{ languageOptionLabel(entry) }}</option>
        </select>
      </label>
      <div class="processing-language-action" id="importLanguageCandidateRow" :hidden="languageMode !== 'candidates'">
        <span>候選語言</span>
        <span class="tag-chips" id="importLanguageCandidateList">
          <span v-for="languageId in languageIds" :key="languageId" class="tag-chip">
            <span>{{ languageLabel(catalogue, languageId) }}</span>
            <button
              type="button"
              class="tag-remove"
              :disabled="importPending"
              :aria-label="`移除候選語言 ${languageLabel(catalogue, languageId)}`"
              @click="removeLanguageCandidate(languageId)"
            >×</button>
          </span>
        </span>
        <button
          id="addImportLanguageCandidateButton"
          type="button"
          class="text-button"
          :disabled="importPending"
          @click="addLanguageCandidate"
        >加入此語言</button>
      </div>
      <p id="importLanguageNote" class="processing-language-note" :hidden="!languageNote">{{ languageNote }}</p>
    </details>

    <ImportDialog
      :hidden="activeTab !== 'url'"
      :active="props.open && activeTab === 'url'"
      :language-mode="languageMode"
      :language-ids="languageIds"
      :catalogue="catalogue"
      :max-candidates="maxCandidates"
      :initial-folder-id="folderPreference ?? ''"
      :folders-pending="foldersPending"
      :client="props.client"
      @pending-change="importPending = $event"
      @close-request="emit('close')"
    />

    <section class="add-video-panel" id="fileUploadPanel" role="tabpanel" aria-labelledby="fileUploadTab" :hidden="activeTab !== 'file'">
      <form id="fileUploadForm" @submit.prevent="submitUpload">
        <input
          id="videoFileInput"
          type="file"
          accept="video/mp4,video/quicktime,video/webm,video/x-matroska,.mp4,.mov,.webm,.mkv,.avi,.mpg,.mp3,.m4a,.wav"
          hidden
          @change="onFileChange"
        >
        <button class="upload-dropzone" id="chooseUploadFileButton" type="button" @click="pickFile">
          <span class="dropzone-icon"><svg class="icon" aria-hidden="true" focusable="false"><use href="#i-upload"/></svg></span>
          <strong>選擇影片或音檔</strong>
          <small id="selectedFileName">{{ selectedFileLabel(selectedFile) }}</small>
        </button>
        <label for="uploadFolderSelect">儲存到資料夾</label>
        <select id="uploadFolderSelect" v-model="uploadFolderId" :disabled="taskActive || foldersPending">
          <option v-for="folder in folderOptions" :key="folder.id" :value="folder.id">{{ folder.name }}</option>
        </select>
        <ReviewRounds v-if="autoProcess" v-model="reviewRounds" subject="翻譯與摘要" :disabled="taskActive" />
        <p class="upload-limit-note">檔案上限 2 GB，影片長度不設上限。支援 MP3、M4A、WAV 音檔，已設定 AI 時會自動轉錄、翻譯並產生摘要。</p>
        <div class="url-import-status" id="uploadStatus" role="status" :hidden="!statusText">{{ statusText }}</div>
        <button class="small-primary" id="uploadVideoButton" type="submit" :disabled="uploadDisabled">
          {{ uploadButtonLabel }}
        </button>
      </form>
    </section>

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
