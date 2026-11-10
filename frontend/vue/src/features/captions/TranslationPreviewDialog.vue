<script setup lang="ts">
/**
 * TranslationPreviewDialog — 候選字幕翻譯比較／套用（P6 留白③）.
 *
 * The legacy `#translationPreviewDialog` flow verbatim (index.html:539-550 +
 * app.ts:3458-3533), reached through the JobCenterPanel
 * `translationPreviewOpener` seam (the 檢視候選譯文 action):
 *
 * - the candidate is read from `GET /api/videos/{id}/translation-previews/
 *   {previewId}` and rendered as the three-column 比較 rows (原文／目前譯文／
 *   候選譯文) with the legacy empty fallbacks;
 * - only 套用候選並建立新版本 writes (`POST …/apply`); 保留目前字幕 (略過)
 *   closes without touching subtitles;
 * - conflict semantics follow the revision contract (X12/E02): a rejected
 *   apply keeps the comparison on screen (the candidate IS the draft), re-reads
 *   the remote preview (a moved revision shows as `stale` and can no longer be
 *   applied), never auto-overwrites, and when even the re-read fails the
 *   actionable apply error stays in the open dialog;
 * - a result for another video/generation is dropped before render (X10).
 */
import { computed, ref, watch, type PropType } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { formatTime } from "../../core/format";
import {
  createWorkspaceClient,
  type WorkspaceSubtitleApi,
} from "../../api/clients/workspace";
import type { TranslationPreviewInfo, TranslationPreviewItemInfo } from "../../api/types";
import { useLibraryStore } from "../../stores/library";
import { useCaptionsStore } from "../../stores/captions";
import { useToast } from "../../composables/useToast";
import { failureMessage } from "./conflict";

type TranslationPreviewClient = Pick<
  WorkspaceSubtitleApi,
  "getTranslationPreview" | "applyTranslationPreview"
>;

const props = defineProps({
  open: { type: Boolean, default: false },
  videoId: { type: String, default: "" },
  previewId: { type: String, default: "" },
  /** Test seam; production uses the shared workspace client. */
  client: { type: Object as PropType<TranslationPreviewClient | null>, default: null },
});

const emit = defineEmits<{ close: []; applied: [] }>();

const library = useLibraryStore();
const captions = useCaptionsStore();
const toast = useToast();
const api: TranslationPreviewClient = props.client ?? createWorkspaceClient();

const preview = ref<TranslationPreviewInfo | null>(null);
const statusText = ref("");
const busy = ref(false);
let generation = 0;

/* ── legacy copy verbatim (index.html:539-549, app.ts:3472-3482) ───────── */

const PREVIEW_COPY = {
  subtitle: "逐段比較原文、目前譯文與候選譯文；只有按下套用才會建立新字幕版本。",
  emptyText: "（空白）",
  emptyCurrent: "（目前沒有譯文）",
  applying: "正在檢查字幕修訂並套用候選譯文…",
  applyButton: "套用候選並建立新版本",
  skipButton: "保留目前字幕",
  appliedNotice: "候選譯文已套用，原字幕已保留為可回復版本",
  loadFailure: (message: string): string => `候選翻譯無法載入：${message}`,
  stale: (baseRevision: number): string =>
    `這份候選是根據字幕修訂 r${baseRevision} 產生；目前字幕已更新，為保護新修改，不能套用。`,
  fresh: (baseRevision: number, count: number): string =>
    `候選根據字幕修訂 r${baseRevision} 產生，共 ${count} 段。檢視完成後可套用，套用會保留目前字幕版本。`,
} as const;

interface PreviewColumn {
  label: string;
  text: string;
}

interface PreviewRow {
  time: string;
  columns: readonly PreviewColumn[];
}

/** app.ts:3458-3477 `renderTranslationPreview` rows (fallbacks verbatim). */
function previewRow(item: TranslationPreviewItemInfo): PreviewRow {
  return {
    time: `${formatTime(item.startMs)} – ${formatTime(item.endMs)}`,
    columns: [
      { label: "原文", text: item.sourceText || PREVIEW_COPY.emptyText },
      { label: "目前譯文", text: item.currentText || PREVIEW_COPY.emptyCurrent },
      { label: "候選譯文", text: item.candidateText || PREVIEW_COPY.emptyText },
    ],
  };
}

const rows = computed<readonly PreviewRow[]>(() =>
  (preview.value?.items ?? []).map(previewRow));

/** app.ts:3482-3483 — the apply gate: not stale and non-empty. */
const canApply = computed(() =>
  Boolean(preview.value && !preview.value.stale && preview.value.items.length > 0));

function failureText(cause: unknown): string {
  return failureMessage(cause);
}

/** app.ts:3458-3483 renderTranslationPreview — rows + status + apply gate. */
function renderPreview(next: TranslationPreviewInfo): void {
  preview.value = next;
  statusText.value = next.stale
    ? PREVIEW_COPY.stale(next.baseRevision)
    : PREVIEW_COPY.fresh(next.baseRevision, next.items.length);
}

async function load(): Promise<void> {
  const forVideoId = props.videoId;
  const forPreviewId = props.previewId;
  if (!forVideoId || !forPreviewId) return;
  const run = ++generation;
  try {
    const result = await api.getTranslationPreview(forVideoId, forPreviewId);
    // X10/app.ts:3499-3502: a late result never repaints another video.
    if (run !== generation || props.videoId !== forVideoId || !props.open) return;
    renderPreview(result);
  } catch (cause) {
    if (run !== generation) return;
    toast.show("error", PREVIEW_COPY.loadFailure(failureText(cause)));
  }
}

/** app.ts:3509-3533 `applyTranslationPreview` (409 keeps the candidate). */
async function apply(): Promise<void> {
  const current = preview.value;
  if (!current || current.stale || busy.value) return;
  // app.ts:3510 — the preview belongs to the video still on screen.
  if (current.videoId !== props.videoId) return;
  busy.value = true;
  statusText.value = PREVIEW_COPY.applying;
  try {
    await api.applyTranslationPreview(current.videoId, current.id);
    emit("close");
    emit("applied");
    preview.value = null;
    // app.ts:3520 `refreshVideos(videoId, { saveProgress: false })`.
    await library.refresh(current.videoId, { saveProgress: false }).catch(() => undefined);
    void captions.reloadSubtitles().catch(() => undefined);
    toast.show("success", PREVIEW_COPY.appliedNotice);
  } catch (cause) {
    // X12/E02: keep the comparison (the candidate is the draft) and re-read
    // the remote preview; only a failed re-read leaves the error as the status.
    statusText.value = failureText(cause);
    try {
      const result = await api.getTranslationPreview(current.videoId, current.id);
      renderPreview(result);
    } catch { /* Keep the actionable apply error in the open dialog. */ }
  } finally {
    busy.value = false;
  }
}

watch(
  () => [props.open, props.videoId, props.previewId] as const,
  ([open]) => {
    if (!open) return;
    void load();
  },
  { immediate: true },
);
</script>

<template>
  <BaseDialog
    :open="props.open"
    label="候選字幕翻譯"
    class="translation-preview-dialog"
    @request-close="emit('close')"
  >
    <p class="translation-preview-subtitle">{{ PREVIEW_COPY.subtitle }}</p>
    <p class="batch-status" role="status" aria-live="polite" data-testid="translation-preview-status">
      {{ statusText }}
    </p>
    <div class="translation-preview-list" role="list" data-testid="translation-preview-list">
      <div
        v-for="(row, index) in rows"
        :key="index"
        class="translation-preview-row"
        role="listitem"
      >
        <div class="translation-preview-time">{{ row.time }}</div>
        <div class="translation-preview-columns">
          <div v-for="column in row.columns" :key="column.label" class="translation-preview-column">
            <strong>{{ column.label }}</strong>
            <p>{{ column.text }}</p>
          </div>
        </div>
      </div>
    </div>
    <template #footer>
      <div class="folder-dialog-actions">
        <button
          class="outline-button"
          type="button"
          data-testid="translation-preview-skip"
          @click="emit('close')"
        >{{ PREVIEW_COPY.skipButton }}</button>
        <button
          class="primary-button"
          type="button"
          data-testid="translation-preview-apply"
          :disabled="busy || !canApply"
          @click="apply"
        >{{ PREVIEW_COPY.applyButton }}</button>
      </div>
    </template>
  </BaseDialog>
</template>
