<script setup lang="ts">
/**
 * ChapterEditor — 小節編修表單（W09, C13, E10）.
 *
 * Ports the classic engine's draft editor (chapters.ts:122-235): per-chapter
 * fieldsets (名稱 / 重點 / 開始 / 結束 with the exact labels), boundary
 * continuity — changing a start updates the previous chapter's end and vice
 * versa (chapters.ts:145-146) — split at the playhead (or the midpoint) and
 * merge with the next chapter, both as draft previews before the save.
 *
 * The save carries this editor's own `expected_revision` (E10) and a 409
 * keeps every keystroke: the conflict strip offers 讀取遠端／比較／重試 and
 * nothing is auto-overwritten (X12/E02). Validation is the engine's `valid()`
 * verbatim (chapterDraft.ts) so legal hand-edited short chapters are never
 * rewritten (C13).
 */
import { computed, onBeforeUnmount, ref } from "vue";
import { useToast } from "../../composables/useToast";
import { useChaptersStore } from "../../stores/chapters";
import { useLibraryStore } from "../../stores/library";
import type { ChapterEntryInfo } from "../../api/types";
import SaveConflictBar from "../captions/SaveConflictBar.vue";
import { describeSaveFailure, failureMessage, CHAPTER_CONFLICT_MESSAGE, type SaveFailureView } from "../captions/conflict";
import {
  CHAPTER_ACTION_LABELS,
  CHAPTER_EDITOR_HELP,
  CHAPTER_FIELD_LABELS,
  chapterTime,
  cloneChapterDraft,
  mergeChapterDraft,
  parseChapterTime,
  parsePoints,
  splitBoundaryFor,
  splitChapterDraft,
  validateChapterDraft,
  MERGE_DRAFT_NOTICE,
  SPLIT_DRAFT_NOTICE,
  TIME_FORMAT_ERROR,
  type ChapterDraftEntry,
} from "./chapterDraft";

const props = defineProps<{
  /** The loaded chapters to edit (cloned immediately — never aliased). */
  initial: readonly ChapterEntryInfo[];
  durationMs: number;
}>();

const emit = defineEmits<{ close: [] }>();

const store = useChaptersStore();
const library = useLibraryStore();
const toast = useToast();

/** E10 比較: the remote copy, shown read-only. Never updates the base. */
const compareRows = ref<readonly ChapterEntryInfo[] | null>(null);

interface DraftRow {
  title: string;
  points: string;
  start: string;
  end: string;
}

const draft = ref<ChapterDraftEntry[]>(cloneChapterDraft(props.initial));
const rows = ref<DraftRow[]>(draft.value.map(toRow));
const status = ref("");
const failure = ref<SaveFailureView | null>(null);
const busy = ref(false);

function toRow(entry: ChapterDraftEntry): DraftRow {
  return {
    title: entry.title,
    points: entry.points.join("\n"),
    start: chapterTime(entry.startMs, true),
    end: chapterTime(entry.endMs, true),
  };
}

const hasDraft = computed(() => draft.value.length > 0);

/** E05 dirty guard: leaving the video while editing asks first (app.ts:2008). */
const unregisterGuard = library.registerGuardProbe("chapter-editor", () => hasDraft.value);
onBeforeUnmount(() => unregisterGuard());

/** chapters.ts:145-146 — boundary continuity while typing. */
function onStartChange(index: number): void {
  const value = parseChapterTime(rows.value[index].start);
  if (!Number.isFinite(value)) return;
  if (rows.value[index - 1]) rows.value[index - 1].end = rows.value[index].start;
  draft.value[index] = { ...draft.value[index], startMs: value };
  if (draft.value[index - 1]) draft.value[index - 1] = { ...draft.value[index - 1], endMs: value };
}

function onEndChange(index: number): void {
  const value = parseChapterTime(rows.value[index].end);
  if (!Number.isFinite(value)) return;
  if (rows.value[index + 1]) rows.value[index + 1].start = rows.value[index].end;
  draft.value[index] = { ...draft.value[index], endMs: value };
  if (draft.value[index + 1]) draft.value[index + 1] = { ...draft.value[index + 1], startMs: value };
}

/** chapters.ts:160-170 `collect` — rows → validated numeric entries. */
function collect(): ChapterDraftEntry[] | { error: string } {
  const list = draft.value.map((entry, index) => {
    const row = rows.value[index];
    return {
      ...entry,
      title: row.title.trim(),
      points: parsePoints(row.points),
      startMs: parseChapterTime(row.start),
      endMs: parseChapterTime(row.end),
    };
  });
  if (list.some((entry) => !Number.isSafeInteger(entry.startMs) || !Number.isSafeInteger(entry.endMs))) {
    return { error: TIME_FORMAT_ERROR };
  }
  return list;
}

/** chapters.ts:171-187 `split` (draft preview). */
function splitAt(index: number): void {
  const collected = collect();
  if ("error" in collected) {
    status.value = collected.error;
    return;
  }
  const item = collected[index];
  const boundary = splitBoundaryFor(item, Math.round(store.playheadMs));
  const next = splitChapterDraft(collected, index, boundary);
  if ("error" in next) {
    status.value = next.error;
    return;
  }
  draft.value = next;
  rows.value = next.map(toRow);
  status.value = SPLIT_DRAFT_NOTICE;
}

/** chapters.ts:188-195 `merge` (draft preview). */
function mergeNext(index: number): void {
  const collected = collect();
  if ("error" in collected) {
    status.value = collected.error;
    return;
  }
  const next = mergeChapterDraft(collected, index);
  if ("error" in next) {
    status.value = next.error;
    return;
  }
  draft.value = next;
  rows.value = next.map(toRow);
  status.value = MERGE_DRAFT_NOTICE;
}

/** chapters.ts:211-233 `saveDraft` with E10 409 recovery. */
async function save(): Promise<void> {
  if (busy.value) return;
  const collected = collect();
  if ("error" in collected) {
    status.value = collected.error;
    return;
  }
  const invalid = validateChapterDraft(collected, props.durationMs, collected[collected.length - 1]?.endMs);
  if (invalid) {
    status.value = invalid;
    return;
  }
  busy.value = true;
  failure.value = null;
  status.value = "";
  try {
    await store.save(collected);
    emit("close");
  } catch (cause) {
    // X12/E10: the draft (rows) is untouched — only the failure is shown.
    failure.value = describeSaveFailure(cause, () => CHAPTER_CONFLICT_MESSAGE);
    status.value = failure.value.kind === "conflict" ? "" : `未儲存：${failureMessage(cause)}`;
  } finally {
    busy.value = false;
  }
}

/** X12 讀取遠端: refresh the list/base; the draft is NOT touched. */
async function reloadRemote(): Promise<void> {
  try {
    await store.load(false);
    toast.show("success", "已重新載入小節（遠端版本）；你的編修仍保留在上方");
    failure.value = null;
  } catch (cause) {
    status.value = failureMessage(cause);
  }
}

/** 比較 is read-only (E10/X12): fetching the remote copy must never adopt its
 *  revision — otherwise 409 → 比較 → 重試 would silently re-base and overwrite
 *  the other tab's edits. Only 讀取遠端 updates the base. */
async function compareRemote(): Promise<void> {
  try {
    const remote = await store.peekRemote();
    compareRows.value = remote?.chapters ?? [];
  } catch (cause) {
    status.value = failureMessage(cause);
  }
}
</script>

<template>
  <form class="chapters-editor" data-testid="chapter-editor" @submit.prevent="save">
    <p class="chapter-help">{{ CHAPTER_EDITOR_HELP }}</p>
    <fieldset v-for="(entry, index) in draft" :key="entry.id ?? `draft-${index}`" class="chapter-editor-item">
      <legend>小節 {{ index + 1 }}</legend>
      <label>{{ CHAPTER_FIELD_LABELS.title }}
        <input v-model="rows[index].title" type="text" maxlength="160" required>
      </label>
      <label>{{ CHAPTER_FIELD_LABELS.points }}
        <textarea v-model="rows[index].points" rows="4" maxlength="2504"></textarea>
      </label>
      <label>{{ CHAPTER_FIELD_LABELS.start }}
        <input
          v-model="rows[index].start"
          type="text"
          :readonly="index === 0"
          @change="onStartChange(index)"
        >
      </label>
      <label>{{ CHAPTER_FIELD_LABELS.end }}
        <input
          v-model="rows[index].end"
          type="text"
          :readonly="index === draft.length - 1"
          @change="onEndChange(index)"
        >
      </label>
      <div class="chapter-actions">
        <button
          class="outline-button"
          type="button"
          :data-chapter-action="`split-${index}`"
          :disabled="busy || entry.endMs - entry.startMs < 2"
          @click="splitAt(index)"
        >{{ CHAPTER_ACTION_LABELS.split }}</button>
        <button
          v-if="index < draft.length - 1"
          class="outline-button"
          type="button"
          :data-chapter-action="`merge-${index}`"
          :disabled="busy"
          @click="mergeNext(index)"
        >{{ CHAPTER_ACTION_LABELS.merge }}</button>
      </div>
    </fieldset>
    <div class="chapter-actions">
      <button class="small-primary" type="submit" :disabled="busy" data-chapter-action="save">
        {{ busy ? CHAPTER_ACTION_LABELS.saving : CHAPTER_ACTION_LABELS.save }}
      </button>
      <button class="outline-button" type="button" data-chapter-action="discard" :disabled="busy" @click="emit('close')">
        {{ CHAPTER_ACTION_LABELS.discard }}
      </button>
    </div>
    <p v-if="status" class="chapter-status" role="status" aria-live="polite" data-testid="chapter-editor-status">{{ status }}</p>
    <SaveConflictBar
      v-if="failure"
      :failure="failure"
      @reload="reloadRemote"
      @compare="compareRemote"
      @retry="save"
    />
    <section v-if="compareRows" class="chapter-compare" data-testid="chapter-compare">
      <strong>遠端版本（僅供對照）</strong>
      <p>以下是伺服器目前的小節；不會更新本表單的基準版本。確認後可選擇「讀取遠端」採用，或保留草稿後重試。</p>
      <ul>
        <li v-for="entry in compareRows" :key="entry.id ?? `${entry.startMs}-${entry.endMs}`">
          {{ chapterTime(entry.startMs) }}–{{ chapterTime(entry.endMs) }} {{ entry.title }}
        </li>
      </ul>
    </section>
  </form>
</template>
