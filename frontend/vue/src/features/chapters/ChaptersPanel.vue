<script setup lang="ts">
/**
 * ChaptersPanel — 影片小節（W09, C12-C14, E10）.
 *
 * DOM/copy mirror the classic engine's panel (chapters.ts:211-300) and
 * index.html:322: 影片小節 heading, AI 生成小節／重新生成 (with the
 *「成功前保留現有內容」confirmation), the generation job strip with 停止生成,
 * 上一節／下一節／編修小節／重新載入, and the chapter list with seek rows.
 *
 * Hard rules:
 * - Opening this panel only GETs `/chapters` — generation is never triggered
 *   by mounting/opening (C12), and a failed/cancelled generation keeps the
 *   old chapters (the store replaces state only from a fresh GET).
 * - `needs_update` renders the legacy staleness line and manual edits never
 *   erase it (C14 — the marker is server state).
 * - Each save uses this editor's own `expected_revision` (E10) and a 409
 *   keeps the draft (ChapterEditor + SaveConflictBar).
 */
import { computed, onMounted, ref, watch } from "vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { useChaptersStore } from "../../stores/chapters";
import { useSessionStore } from "../../stores/session";
import ChapterEditor from "./ChapterEditor.vue";
import {
  CHAPTER_PANEL_COPY,
  chapterRowTime,
  chapterRowTitle,
} from "./chapterDraft";

const store = useChaptersStore();
const captions = useCaptionsStore();
const session = useSessionStore();
const toast = useToast();

const confirming = ref(false);
const editing = ref(false);
const currentIndex = ref(-1);

const chapters = computed(() => store.chapters);
const durationMs = computed(() => captions.durationMs || chapters.value[chapters.value.length - 1]?.endMs || 0);

/** chapters.ts:3291 `canGenerate` — subtitles + AI key both required (C12). */
const canGenerate = computed(() =>
  Boolean(session.capabilities?.aiAvailable && captions.segments.length > 0));

function onGenerate(): void {
  // With existing chapters the engine asked first (chapters.ts:219-222).
  if (chapters.value.length) {
    confirming.value = true;
    return;
  }
  void runGenerate(false);
}

async function runGenerate(overwrite: boolean): Promise<void> {
  confirming.value = false;
  try {
    await store.generate(overwrite);
  } catch (cause) {
    toast.show("error", cause instanceof Error ? cause.message : String(cause));
  }
}

function jobText(): string {
  const job = store.job;
  if (!job) return "";
  return job.step || (job.status === "queued" ? CHAPTER_PANEL_COPY.queued : CHAPTER_PANEL_COPY.running);
}

const jobActive = computed(() => store.job !== null && ["queued", "running"].includes(store.job.status));

/** chapters.ts:82-107 `updateCurrent` — index lookup only (no DOM churn). */
watch(
  () => [store.playheadMs, chapters.value],
  () => {
    const now = Math.round(store.playheadMs);
    const list = chapters.value;
    const active = list.findIndex((item, index) => now >= item.startMs
      && (now < item.endMs || (index === list.length - 1 && now === item.endMs)));
    currentIndex.value = active;
  },
  { immediate: true },
);

function seek(milliseconds: number): void {
  store.requestSeek(milliseconds);
}

function seekChapter(index: number): void {
  const item = chapters.value[index];
  if (item) seek(item.startMs);
}

function stepChapter(delta: -1 | 1): void {
  seekChapter(currentIndex.value + delta);
}

function startEdit(): void {
  editing.value = true;
}

onMounted(() => {
  // C12: the first open only loads; nothing AI-side runs here.
  void store.load();
});

defineExpose({
  isDirty: () => editing.value,
  discardDraft: () => {
    editing.value = false;
    confirming.value = false;
  },
});
</script>

<template>
  <section class="chapters-panel" data-testid="chapters-panel">
    <div class="chapter-heading">
      <h2>{{ CHAPTER_PANEL_COPY.heading }}</h2>
      <button
        v-if="!editing"
        class="outline-button"
        type="button"
        data-chapter-action="generate"
        :disabled="!store.videoId || !store.data || store.loading || store.running || !canGenerate"
        @click="onGenerate"
      >{{ chapters.length ? CHAPTER_PANEL_COPY.regenerate : CHAPTER_PANEL_COPY.generate }}</button>
    </div>

    <p v-if="store.notice" class="chapter-status" role="status" aria-live="polite" data-testid="chapters-status">{{ store.notice }}</p>
    <p v-if="store.needsUpdate" class="chapter-stale" data-testid="chapters-stale">{{ CHAPTER_PANEL_COPY.stale }}</p>
    <p v-if="store.videoId && !canGenerate" class="chapter-help">{{ CHAPTER_PANEL_COPY.needsPreparation }}</p>

    <div v-if="confirming" class="chapter-confirmation" data-testid="chapters-confirm">
      <p>{{ CHAPTER_PANEL_COPY.regenerateConfirm }}</p>
      <button class="outline-button" type="button" data-chapter-action="confirm-generate" @click="runGenerate(true)">
        {{ CHAPTER_PANEL_COPY.confirmGenerate }}
      </button>
      <button class="outline-button" type="button" data-chapter-action="keep" @click="confirming = false">
        {{ CHAPTER_PANEL_COPY.keep }}
      </button>
    </div>

    <div v-if="jobActive" class="chapter-progress" data-testid="chapters-progress">
      <p>{{ jobText() }}</p>
      <button class="outline-button" type="button" data-chapter-action="cancel-job" :disabled="store.saving" @click="store.cancelJob()">
        {{ CHAPTER_PANEL_COPY.cancelJob }}
      </button>
    </div>

    <ChapterEditor
      v-if="editing"
      :initial="chapters"
      :duration-ms="durationMs"
      @close="editing = false"
    />

    <template v-else>
      <p v-if="chapters.length === 0" class="chapter-help" data-testid="chapters-empty">
        {{ store.loading ? CHAPTER_PANEL_COPY.loading : CHAPTER_PANEL_COPY.empty }}
      </p>
      <template v-else>
        <div class="chapter-actions">
          <button class="outline-button" type="button" data-chapter-action="previous" :disabled="currentIndex <= 0" @click="stepChapter(-1)">
            {{ CHAPTER_PANEL_COPY.previous }}
          </button>
          <button class="outline-button" type="button" data-chapter-action="next" :disabled="chapters.length === 0 || currentIndex >= chapters.length - 1" @click="stepChapter(1)">
            {{ CHAPTER_PANEL_COPY.next }}
          </button>
          <button
            v-if="!store.running && !store.loading"
            class="outline-button"
            type="button"
            data-chapter-action="edit"
            @click="startEdit"
          >{{ CHAPTER_PANEL_COPY.edit }}</button>
        </div>
        <ol class="chapter-list" data-testid="chapter-list">
          <li
            v-for="(item, index) in chapters"
            :key="item.id ?? `chapter-${index}`"
            class="chapter-item"
            :class="{ 'is-current': index === currentIndex }"
          >
            <button class="chapter-seek" type="button" :aria-current="index === currentIndex ? 'true' : undefined" @click="seekChapter(index)">
              <span class="chapter-title">{{ chapterRowTitle(index, item.title) }}</span>
              <span class="chapter-time">{{ chapterRowTime(item.startMs, item.endMs) }}</span>
            </button>
            <ul v-if="item.points.length" class="chapter-points">
              <li v-for="point in item.points" :key="point">{{ point }}</li>
            </ul>
          </li>
        </ol>
      </template>
      <button
        v-if="!editing"
        class="outline-button"
        type="button"
        data-chapter-action="reload"
        :disabled="store.loading || store.running"
        @click="store.load()"
      >{{ CHAPTER_PANEL_COPY.reload }}</button>
    </template>
  </section>
</template>
