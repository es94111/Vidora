<script setup lang="ts">
/**
 * RevisionDialog — 字幕版本與修訂比較（W09, E04/E07）.
 *
 * DOM/copy mirror the legacy `#revisionDialog` (index.html:534-542) and
 * app.ts:4761-4834: the list shows `r{n} · {label}` + `{count} 段 · 相對時間`,
 * 「檢視內容」 renders the kept revision *read-only* with the legacy hint
 * 「這是保留的舊版本內容，僅供對照；要回復請用批次校正重新套用。」
 *
 * E07: everything loaded here is comparison data only. It never becomes the
 * editable base (`stores/captions.ts baseRevision` stays untouched), so a
 * later save can never overwrite history by accident (X12). The `compare`
 * mode additionally diffs the draft's base revision against the server's
 * current one for a 409 (X12「比較」).
 */
import { computed, ref, watch } from "vue";
import { useCaptionsStore } from "../../stores/captions";
import { formatTime } from "../../core/format";
import { formatRelativeDate } from "../../core/time";
import { failureMessage } from "./conflict";
import {
  REVISION_COMPARE_HINT,
  revisionCompareTitle,
  revisionLabel,
} from "./subtitleEditor";
import type { SubtitleRevisionDetailInfo, SubtitleRevisionInfo } from "../../api/types";

const props = defineProps<{
  open: boolean;
  /** `list` = the legacy 版本 dialog; `compare` = the 409 base-vs-remote view. */
  mode?: "list" | "compare";
}>();

const captions = useCaptionsStore();
const status = ref("");
const viewed = ref<SubtitleRevisionDetailInfo | null>(null);
const busy = ref(false);

const comparison = computed(() => captions.comparison);

/** app.ts:4761-4774 `openRevisions` — list load + the scope line. */
async function loadList(): Promise<void> {
  busy.value = true;
  try {
    await captions.loadRevisions();
    status.value = "";
  } catch (cause) {
    status.value = failureMessage(cause);
  } finally {
    busy.value = false;
  }
}

watch(
  () => props.open,
  async (open) => {
    if (!open) {
      viewed.value = null;
      return;
    }
    viewed.value = null;
    status.value = "";
    if (props.mode === "compare") {
      status.value = "正在取得比較資料…";
      busy.value = true;
      try {
        await captions.loadComparison();
        status.value = "";
      } catch (cause) {
        status.value = failureMessage(cause);
      } finally {
        busy.value = false;
      }
      return;
    }
    await loadList();
  },
  { immediate: true },
);

function currentLine(): string {
  const current = captions.revisionsCurrent ?? 0;
  const count = captions.revisions.length;
  return count
    ? `目前修訂 r${current}，共保留 ${count} 個版本`
    : `目前修訂 r${current}`;
}

function revisionMeta(revision: SubtitleRevisionInfo): string {
  return `${revision.segmentCount} 段 · ${formatRelativeDate(revision.createdAt)}`;
}

/** app.ts:4812-4834 `viewRevision` — read-only compare material (E07). */
async function viewRevision(revision: SubtitleRevisionInfo): Promise<void> {
  busy.value = true;
  try {
    const detail = await captions.loadRevisionDetail(revision.id);
    if (!detail) {
      status.value = "找不到這個字幕版本";
      return;
    }
    viewed.value = detail;
    status.value = REVISION_COMPARE_HINT;
  } catch (cause) {
    status.value = failureMessage(cause);
  } finally {
    busy.value = false;
  }
}

function rowText(segment: { sourceText: string; translatedText: string }): string {
  return [segment.sourceText, segment.translatedText].filter(Boolean).join(" / ") || "（空白字幕）";
}
</script>

<template>
  <div class="revision-panel" data-testid="revision-dialog">
    <p class="folder-dialog-scope" data-testid="revision-current">
      {{ props.mode === "compare" ? `你的編輯基準 r${captions.baseRevision ?? 0}` : currentLine() }}
    </p>
    <p v-if="status" class="batch-status" role="status" data-testid="revision-status">{{ status }}</p>

    <!-- compare mode (409「比較」): base vs remote, both read-only (E07) -->
    <template v-if="props.mode === 'compare' && comparison">
      <div class="revision-compare" data-testid="revision-compare">
        <section v-if="comparison.base" class="revision-compare-column" data-testid="compare-base">
          <strong>r{{ comparison.base.revision }} · {{ revisionLabel(comparison.base) }}（你的編輯基準）</strong>
          <div v-for="segment in comparison.base.segments" :key="segment.id" class="batch-preview-row">
            <span class="batch-preview-time">{{ formatTime(segment.startMs) }}</span>
            <span class="batch-preview-text">{{ rowText(segment) }}</span>
          </div>
        </section>
        <section v-if="comparison.remote" class="revision-compare-column" data-testid="compare-remote">
          <strong>r{{ comparison.remote.revision }} · {{ revisionLabel(comparison.remote) }}（遠端目前）</strong>
          <div v-for="segment in comparison.remote.segments" :key="segment.id" class="batch-preview-row">
            <span class="batch-preview-time">{{ formatTime(segment.startMs) }}</span>
            <span class="batch-preview-text">{{ rowText(segment) }}</span>
          </div>
        </section>
      </div>
    </template>

    <!-- read-only revision content (app.ts viewRevision) -->
    <template v-else-if="viewed">
      <p class="batch-preview-heading">{{ revisionCompareTitle(viewed) }}（唯讀）</p>
      <div class="job-center-list" role="list" data-testid="revision-detail">
        <div v-for="segment in viewed.segments" :key="segment.id" class="batch-preview-row" role="listitem">
          <span class="batch-preview-time">{{ formatTime(segment.startMs) }}</span>
          <span class="batch-preview-text">{{ rowText(segment) }}</span>
        </div>
        <p v-if="viewed.segments.length === 0" class="job-center-empty">這個版本沒有字幕內容。</p>
      </div>
    </template>

    <!-- list mode -->
    <template v-else>
      <div class="job-center-list" role="list" data-testid="revision-list">
        <p v-if="captions.revisions.length === 0" class="job-center-empty">還沒有保留的字幕版本。</p>
        <article v-for="revision in captions.revisions" :key="revision.id" class="job-row" role="listitem">
          <div class="job-row-head">
            <span class="job-row-title">r{{ revision.revision }} · {{ revisionLabel(revision) }}</span>
            <span class="job-row-status">{{ revisionMeta(revision) }}</span>
          </div>
          <div class="job-row-actions">
            <button type="button" class="text-button" @click="viewRevision(revision)">檢視內容</button>
          </div>
        </article>
      </div>
    </template>
  </div>
</template>
