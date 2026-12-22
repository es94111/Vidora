<script setup lang="ts">
/**
 * JobCenterPanel — 「處理工作」面板（W08, J01–J05, §1.4.10）.
 *
 * 進行中的工作放最上面、附進度條；結束的工作收成一行，先列最近幾筆。
 * Status/step/progress/elapsed, log downloads, cancel/retry and the
 * key-missing note keep the legacy contract (app.ts:5339-5504). Per §1.4.10
 * background processing is never shown above the player.
 *
 * Polling has exactly one owner (J01/J03): the scoped `usePoller` below ticks
 * `GET /api/jobs` every 3s (legacy `openJobCenter`, app.ts:5339-5344) while
 * this panel is mounted. Hidden tabs skip the fetch and flush once on return
 * (legacy `setVisibleInterval`, app.ts:3096-3110), and unmount stops the loop
 * for good — no timer survives the panel (J03). The elapsed MM:SS ticker only
 * advances local text (app.ts:5323-5330); it never refetches.
 *
 * Rows keep the legacy actions verbatim (app.ts:5422-5492): 開啟影片, 下載
 * 輸出檔, 開啟字幕副本, 檢視候選譯文 (needs the P6 compare dialog — rendered
 * only when its opener is provided), 下載日誌, 取消, 重試. Repeat clicks cannot
 * queue duplicate actions (J02) and every outcome is re-read from the server
 * state machine (X29).
 */
import { computed, onBeforeUnmount, onMounted, ref, type PropType } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import { usePoller } from "../../composables/usePoller";
import { useTimezone } from "../../composables/useTimezone";
import { useToast } from "../../composables/useToast";
import { useJobsStore } from "../../stores/jobs";
import { useLibraryStore } from "../../stores/library";
import type { JobDetailInfo } from "../../api/types";
import { jobLogPath, jobOutputPath } from "../jobs/download";
import {
  isJobTerminal,
  jobDetailText,
  jobLoadErrorText,
  jobStatusText,
  jobSummaryText,
  jobTitleText,
} from "../jobs/jobText";

const props = defineProps({
  /**
   * P6 seam: opens the translation-compare dialog for `translate_preview`
   * checkpoints. Without it that single action stays hidden instead of
   * pretending the compare UI exists.
   */
  translationPreviewOpener: {
    type: Function as PropType<((videoId: string, previewId: string) => void) | null>,
    default: null,
  },
});

const emit = defineEmits<{ close: [] }>();

/** 結束的工作先列這麼多筆；更早的要看再展開。 */
const RECENT_COUNT = 10;

const jobs = useJobsStore();
const library = useLibraryStore();
const toast = useToast();
const timezone = useTimezone();

const showEarlier = ref(false);
const groups = computed(() => {
  const active = jobs.jobs.filter((job) => !isJobTerminal(job.status));
  const finished = jobs.jobs.filter((job) => isJobTerminal(job.status));
  const shown = showEarlier.value ? finished : finished.slice(0, RECENT_COUNT);
  return [
    { id: "active", title: "進行中", rows: active, hidden: 0 },
    { id: "finished", title: "已結束", rows: shown, hidden: finished.length - shown.length },
  ].filter((group) => group.rows.length > 0);
});

const STATUS_ICONS: Readonly<Record<string, string>> = { queued: "clock", running: "activity", completed: "check", failed: "alert", cancelled: "x" };

function rowText(job: JobDetailInfo): string {
  if (!isJobTerminal(job.status)) return jobDetailText(job, now.value);
  return jobSummaryText(job, job.finishedAt ? timezone.formatRelative(job.finishedAt, now.value) : "");
}

/** Display clock: MM:SS labels tick without refetching (app.ts:5323-5330). */
const now = ref(Date.now());

function translationPreviewIdOf(job: JobDetailInfo): string | null {
  return job.kind === "translate_preview" && job.status === "completed"
    ? job.checkpoint?.translationPreviewId ?? null
    : null;
}

const poller = usePoller(
  async () => {
    // Legacy visible-intervals never fetch while the tab is hidden (J03).
    if (document.hidden) return;
    await jobs.refresh();
  },
  { intervalMs: 3000, immediate: true },
);

function onVisibilityChange(): void {
  // Returning to the tab flushes one refresh at once (app.ts:3104-3106).
  if (!document.hidden) void jobs.refresh();
}

let elapsedTimer: ReturnType<typeof setInterval> | null = null;

onMounted(() => {
  document.addEventListener("visibilitychange", onVisibilityChange);
  elapsedTimer = setInterval(() => {
    now.value = Date.now();
  }, 1000);
  poller.start();
});

onBeforeUnmount(() => {
  document.removeEventListener("visibilitychange", onVisibilityChange);
  if (elapsedTimer !== null) clearInterval(elapsedTimer);
  elapsedTimer = null;
  // usePoller's scope disposal stops the loop and aborts the tick in flight.
  poller.stop();
});

/** Legacy openVideo actions (app.ts:5425-5430, :5444-5461) close the center first. */
function openVideoFromJob(videoId: string): void {
  emit("close");
  void library.openVideo(videoId).catch((cause: unknown) => {
    toast.show("error", cause instanceof Error ? cause.message : String(cause));
  });
}

function openTranslationPreview(job: JobDetailInfo): void {
  const previewId = translationPreviewIdOf(job);
  const opener = props.translationPreviewOpener;
  if (!previewId || !opener) return;
  emit("close");
  opener(job.videoId, previewId);
}

function runAction(job: JobDetailInfo, action: "cancel" | "retry"): void {
  if (jobs.isActionPending(job.id)) return;
  void jobs.runAction(job.id, action);
}

function isActionPending(jobId: string): boolean {
  return jobs.isActionPending(jobId);
}
</script>

<template>
  <div class="job-center-panel" data-testid="job-center-panel">
    <p id="jobCenterNote" class="job-center-note" :class="{ 'is-error': jobs.loadError }" data-testid="job-center-note">
      {{ jobs.loadError ? jobLoadErrorText(jobs.loadError) : jobs.note }}
    </p>
    <p v-if="jobs.jobs.length === 0" class="job-center-empty">目前沒有工作紀錄。</p>
    <section v-for="group in groups" :key="group.id" class="job-group" :aria-labelledby="`jobGroup-${group.id}`" :data-testid="`jobs-${group.id}`">
      <h3 :id="`jobGroup-${group.id}`">{{ group.title }}<span class="count-pill">{{ group.rows.length + group.hidden }}</span></h3>
      <ul>
        <li v-for="job in group.rows" :key="job.id" class="job-row" :class="job.status" :data-job-id="job.id">
          <UiIcon :name="STATUS_ICONS[job.status] ?? 'activity'" />
          <div class="job-row-head">
            <span class="job-row-title" :title="jobTitleText(job)">{{ jobTitleText(job) }}</span>
            <span class="job-row-status">{{ jobStatusText(job) }}</span>
          </div>
          <span
            v-if="group.id === 'active'"
            class="job-progress"
            role="progressbar"
            :aria-label="`「${jobTitleText(job)}」的進度`"
            aria-valuemin="0"
            aria-valuemax="100"
            :aria-valuenow="job.progress"
          ><span :style="{ transform: `scaleX(${job.progress / 100})` }" /></span>
          <p class="job-row-detail">{{ rowText(job) }}</p>
          <div class="job-row-actions">
            <button
              v-if="job.status === 'failed' || job.status === 'cancelled'"
              class="text-button"
              type="button"
              :disabled="isActionPending(job.id)"
              @click="runAction(job, 'retry')"
            >{{ isActionPending(job.id) ? '正在重試…' : '重試' }}</button>
            <button
              v-if="job.videoTitle"
              class="text-button"
              type="button"
              @click="openVideoFromJob(job.videoId)"
            >開啟影片</button>
            <a
              v-if="job.resultAssetId && job.videoId"
              class="text-button"
              :href="jobOutputPath(job.videoId, job.resultAssetId)"
            >下載輸出檔</a>
            <button
              v-if="job.kind === 'embed' && job.checkpoint?.embedVideo"
              class="text-button"
              type="button"
              @click="openVideoFromJob(job.checkpoint.embedVideo)"
            >開啟字幕副本</button>
            <button
              v-if="translationPreviewIdOf(job) && props.translationPreviewOpener"
              class="text-button"
              type="button"
              @click="openTranslationPreview(job)"
            >檢視候選譯文</button>
            <a class="text-button" :href="jobLogPath(job.id)">下載日誌</a>
            <button
              v-if="job.status === 'queued' || job.status === 'running'"
              class="text-button"
              type="button"
              :disabled="isActionPending(job.id)"
              @click="runAction(job, 'cancel')"
            >{{ isActionPending(job.id) ? '正在送出取消…' : '取消' }}</button>
          </div>
        </li>
      </ul>
      <button v-if="group.hidden > 0" class="text-button job-group-more" type="button" @click="showEarlier = true">顯示更早的 {{ group.hidden }} 筆</button>
    </section>
  </div>
</template>

<style scoped>
.job-center-panel {
  display: grid;
  gap: var(--sp-5);
}

.job-center-note {
  color: var(--text-2);
  font-size: var(--fs-14);
  line-height: 1.6;
}

.job-center-note.is-error {
  color: var(--danger-ink);
}

.job-group h3 {
  display: flex;
  align-items: center;
  gap: var(--sp-2);
  font-size: var(--fs-14);
  font-weight: 650;
}

.job-group ul {
  margin: 0;
  padding: 0;
  list-style: none;
}

.job-row {
  display: grid;
  grid-template-columns: 18px minmax(0, 1fr);
  column-gap: var(--sp-3);
  padding: var(--sp-3) 0;
  border: 0;
  border-radius: 0;
  background: transparent;
}

.job-row + .job-row {
  border-top: 1px solid var(--line-soft);
}

.job-row > .icon {
  width: 18px;
  height: 18px;
  margin-top: 1px;
  color: var(--text-3);
}

.job-row.running > .icon {
  color: var(--accent-ink);
}

.job-row.completed > .icon {
  color: var(--ok-ink);
}

.job-row.failed > .icon {
  color: var(--danger-ink);
}

.job-row > :not(.icon) {
  grid-column: 2;
}

.job-row-detail {
  margin-top: 6px;
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}

.job-row-status {
  flex: none;
  color: var(--text-2);
}

.job-row-actions {
  gap: 0 var(--sp-4);
  margin-top: var(--sp-1);
}

.job-row-actions .text-button,
.job-group-more {
  padding: 0;
}
</style>

