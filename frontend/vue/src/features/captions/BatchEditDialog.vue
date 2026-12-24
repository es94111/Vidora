<script setup lang="ts">
/**
 * BatchEditDialog — 批次校正字幕（W09, E03/E06/X12）.
 *
 * DOM/copy mirror the legacy `#batchEditDialog` (index.html:467-492) exactly.
 * Search/replace runs *server-side* through one operations payload that is
 * built identically for preview and apply (E03「預覽與套用一致」,
 * app.ts:4462-4486/:4544-4596): an invalid regex is caught before any request
 * (nothing is written), the literal `\N` clean-up is never a regex (E08), and
 * the limit only ships when > 0.
 *
 * 409 recovery (X12/E02): the form IS the draft and is never cleared — the
 * conflict bar offers 讀取遠端 / 比較 / 重試. 422 keeps the input and shows the
 * server's validation message; 500/斷線 offer 重試 without claiming success
 * (E06).
 */
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { useLibraryStore } from "../../stores/library";
import { formatTime } from "../../core/format";
import type { SubtitleBatchPreviewInfo, SubtitleSegmentInfo } from "../../api/types";
import type { SubtitleOperation } from "../../api/clients/workspace";
import SaveConflictBar from "./SaveConflictBar.vue";
import { describeSaveFailure, failureMessage, type SaveFailureView } from "./conflict";
import {
  BATCH_FIELD_OPTIONS,
  batchBaseStatus,
  batchOperationsOrError,
  compileBatchPattern,
  emptyBatchForm,
  type BatchFormState,
} from "./subtitleEditor";

const props = defineProps<{ open: boolean }>();
const emit = defineEmits<{ close: []; compare: [] }>();

const captions = useCaptionsStore();
const library = useLibraryStore();
const toast = useToast();

const form = ref<BatchFormState>(emptyBatchForm());
const status = ref("");
const previewTitle = ref("");
const previewRows = ref<readonly SubtitleSegmentInfo[]>([]);
const failure = ref<SaveFailureView | null>(null);
/** Which operation produced `failure` — 重試 must re-invoke exactly that one. */
const failedOp = ref<"preview" | "apply" | null>(null);
const busy = ref(false);
const findInput = ref<HTMLInputElement | null>(null);

const dirty = computed(() =>
  form.value.find !== "" || form.value.replace !== "" || form.value.caseSensitive
  || form.value.regex || form.value.stripLineBreaks || (Number(form.value.limit || 0) > 0));

function resetDraft(): void {
  form.value = emptyBatchForm();
  status.value = "";
  previewTitle.value = "";
  previewRows.value = [];
  failure.value = null;
}

// E05 dirty guard: the draft keeps the switch/delete flows asking first.
let unregisterGuard: (() => void) | null = null;
watch(
  () => props.open,
  (open) => {
    if (open) {
      unregisterGuard ??= library.registerGuardProbe("subtitle-batch-edit", () => dirty.value);
      status.value = batchBaseStatus(captions.baseRevision ?? 0);
      previewRows.value = [];
      previewTitle.value = "";
      failure.value = null;
      findInput.value?.focus();
    }
  },
  { immediate: true },
);

/** app.ts:4492-4518 `renderBatchPreview` (max 20 rows, verbatim copy). */
function renderBatchPreview(result: Pick<SubtitleBatchPreviewInfo, "segments"> | null, title: string): void {
  previewTitle.value = title;
  previewRows.value = (result?.segments ?? []).slice(0, 20);
}

function previewText(segment: SubtitleSegmentInfo): string {
  return [segment.sourceText, segment.translatedText].filter(Boolean).join(" / ") || "（空白字幕）";
}

/** Shared gate for preview + apply (E03): same ops, same validation. */
function buildOperations(): SubtitleOperation[] | null {
  const required = batchOperationsOrError(form.value);
  if ("error" in required) {
    status.value = required.error;
    return null;
  }
  const compiled = compileBatchPattern(form.value.find, form.value.regex);
  if ("error" in compiled) {
    // Invalid regex: an error and nothing written (E03).
    status.value = compiled.error;
    return null;
  }
  return required.operations;
}

async function previewBatch(): Promise<void> {
  if (busy.value) return;
  failure.value = null;
  failedOp.value = null;
  const operations = buildOperations();
  if (!operations) return;
  busy.value = true;
  try {
    const result = await captions.previewSubtitles(operations);
    renderBatchPreview(result, result.summary || "沒有需要變更的內容。");
    status.value = result.conflict
      ? `字幕已被其他分頁更新（目前 r${result.revision ?? 0}），套用前請重新載入。`
      : `預覽完成：${result.summary || "沒有需要變更的內容。"}`;
  } catch (cause) {
    failure.value = describeSaveFailure(cause);
    failedOp.value = "preview"; // retry must re-run the READ, never the write (E03)
    status.value = failure.value.kind === "conflict" ? "" : failureMessage(cause);
  } finally {
    busy.value = false;
  }
}

/** 重試 re-invokes whichever operation failed: a preview retry must never
 *  escalate into the bulk write (只有套用才寫入, E03). */
function retryFailed(): void {
  if (failedOp.value === "preview") void previewBatch();
  else void applyBatch();
}

async function applyBatch(): Promise<void> {
  if (busy.value) return;
  failure.value = null;
  failedOp.value = null;
  const operations = buildOperations();
  if (!operations) return;
  busy.value = true;
  try {
    const result = await captions.putSubtitles(operations);
    if (!result.applied) {
      status.value = "沒有需要變更的內容。";
      return;
    }
    renderBatchPreview({ segments: result.segments }, `已套用：${result.summary}`);
    status.value = `已建立修訂 r${result.revision}，舊版本仍保留在「版本」清單。`;
    toast.show("success", `批次校正完成：${result.summary}`);
  } catch (cause) {
    failure.value = describeSaveFailure(cause);
    failedOp.value = "apply";
    status.value = failure.value.kind === "conflict" ? "" : failureMessage(cause);
  } finally {
    busy.value = false;
  }
}

/** X12 讀取遠端: refresh the segments/base only — the form draft survives. */
async function reloadRemote(): Promise<void> {
  try {
    await captions.reloadSubtitles();
    toast.show("success", `已重新載入字幕（修訂 r${captions.baseRevision ?? 0}），播放與對話不會被重設`);
    status.value = batchBaseStatus(captions.baseRevision ?? 0);
    failure.value = null;
  } catch (cause) {
    status.value = failureMessage(cause);
  }
}

onBeforeUnmount(() => {
  unregisterGuard?.();
  unregisterGuard = null;
});

defineExpose({
  isDirty: () => dirty.value,
  discardDraft: () => {
    resetDraft();
    unregisterGuard?.();
    unregisterGuard = null;
  },
});
</script>

<template>
  <form class="batch-form" data-testid="batch-edit-dialog" @submit.prevent="applyBatch">
    <div class="batch-grid">
      <label for="batchFind">搜尋<input id="batchFind" ref="findInput" v-model="form.find" type="text" placeholder="Vidora" autocomplete="off" @keydown.enter.prevent="previewBatch"></label>
      <label for="batchReplace">取代為<input id="batchReplace" v-model="form.replace" type="text" placeholder="維多拉" autocomplete="off"></label>
      <label v-if="!captions.chineseOnly" for="batchField">範圍
        <select id="batchField" v-model="form.field">
          <option v-for="option in BATCH_FIELD_OPTIONS" :key="option.value" :value="option.value">{{ option.label }}</option>
        </select>
      </label>
      <label for="batchLimit">取代次數上限<input id="batchLimit" v-model="form.limit" type="number" min="0" max="5000" step="1"></label>
    </div>
    <div class="batch-options">
      <label><input id="batchCaseSensitive" v-model="form.caseSensitive" type="checkbox"> 區分大小寫</label>
      <label><input id="batchRegex" v-model="form.regex" type="checkbox"> 使用正規表示式</label>
      <label><input id="batchStripLineBreaks" v-model="form.stripLineBreaks" type="checkbox"> 移除字面 \N</label>
    </div>
    <p class="batch-hint" id="batchEditHint">逐句編輯器的每一段都可合併上一段／下一段或刪除，合併會保留來源片段。</p>
    <p class="batch-status" data-testid="batch-edit-status">{{ status }}</p>
    <SaveConflictBar
      v-if="failure"
      :failure="failure"
      @reload="reloadRemote"
      @compare="emit('compare')"
      @retry="retryFailed"
    />
    <div class="job-center-list" role="list" data-testid="batch-preview-list">
      <p v-if="previewTitle" class="batch-preview-heading">{{ previewTitle }}</p>
      <div v-for="segment in previewRows" :key="segment.id" class="batch-preview-row" role="listitem">
        <span class="batch-preview-time">{{ formatTime(segment.startMs) }}</span>
        <span class="batch-preview-text">{{ previewText(segment) }}</span>
      </div>
      <p v-if="previewTitle && previewRows.length === 0" class="job-center-empty">這個版本沒有字幕內容。</p>
    </div>
    <div class="folder-dialog-actions">
      <button class="outline-button" type="button" data-testid="preview-batch" @click="previewBatch">預覽</button>
      <button class="primary-button" type="submit" :disabled="busy">套用並建立新版本</button>
    </div>
  </form>
</template>
