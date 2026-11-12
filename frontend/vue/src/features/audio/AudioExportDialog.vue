<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { usePoller } from "../../composables/usePoller";
import type { JobInfo } from "../../api/types";
import {
  AUDIO_EXPORT_FORMATS,
  audioExportAssetPath,
  type AudioExportClient,
  type AudioExportFormat,
} from "./audioExport";

const props = defineProps<{
  open: boolean;
  videoId: string;
  client: AudioExportClient;
}>();

const emit = defineEmits<{ "request-close": [] }>();

const format = ref<AudioExportFormat>("mp3");
const job = ref<JobInfo | null>(null);
const submitting = ref(false);
const requestError = ref("");
const pollingError = ref("");
let generation = 0;
let requestController: AbortController | null = null;

function terminal(status: string): boolean {
  return status === "completed" || status === "failed" || status === "cancelled";
}

function errorText(error: unknown): string {
  if (typeof error === "object" && error !== null && "message" in error) {
    const message = (error as { message?: unknown }).message;
    if (typeof message === "string" && message.trim()) return message;
  }
  return "目前無法啟動或更新音訊匯出，請稍後再試。";
}

let poller: ReturnType<typeof usePoller>;
poller = usePoller(async (signal) => {
  const current = job.value;
  if (!current || terminal(current.status)) {
    poller.stop();
    return;
  }
  const currentGeneration = generation;
  const latest = await props.client.getJob(current.id, signal);
  if (currentGeneration !== generation) return;
  if (!latest || latest.id !== current.id) {
    pollingError.value = "無法確認這次匯出工作的狀態，請到處理工作查看。";
    poller.stop();
    return;
  }
  job.value = latest;
  if (terminal(latest.status)) poller.stop();
}, {
  intervalMs: 1200,
  immediate: false,
  onError: (error) => {
    pollingError.value = errorText(error);
    poller.stop();
  },
});

const outputHref = computed(() => {
  const assetId = job.value?.status === "completed" ? job.value.resultAssetId : null;
  return assetId ? audioExportAssetPath(props.videoId, assetId) : "";
});
const progressLabel = computed(() => {
  if (!job.value) return "";
  if (job.value.status === "queued") return "等待音訊匯出開始";
  if (job.value.status === "running") return job.value.step || "正在匯出音訊";
  if (job.value.status === "completed") return outputHref.value ? "音訊匯出完成" : "工作完成，但沒有可下載的輸出檔案";
  if (job.value.status === "failed") return job.value.error || "音訊匯出失敗";
  if (job.value.status === "cancelled") return "音訊匯出工作已取消";
  return "正在檢查音訊匯出工作";
});

function trackJob(next: JobInfo): void {
  job.value = next;
  pollingError.value = "";
  if (!terminal(next.status)) poller.start();
}

watch(() => [props.open, props.videoId] as const, ([open, videoId]) => {
  generation += 1;
  const currentGeneration = generation;
  poller.stop();
  requestController?.abort();
  requestController = null;
  submitting.value = false;
  requestError.value = "";
  pollingError.value = "";
  job.value = null;
  if (!open || !videoId) return;
  void props.client.getLatestVideoJob(videoId).then((current) => {
    if (currentGeneration !== generation || !props.open) return;
    if (current?.kind === "audio-export") trackJob(current);
  }).catch((error: unknown) => {
    if (currentGeneration === generation && props.open) requestError.value = errorText(error);
  });
}, { immediate: true });

async function startExport(): Promise<void> {
  if (submitting.value || job.value && !terminal(job.value.status)) return;
  generation += 1;
  const currentGeneration = generation;
  poller.stop();
  submitting.value = true;
  requestError.value = "";
  pollingError.value = "";
  job.value = null;
  const controller = new AbortController();
  requestController = controller;
  try {
    const started = await props.client.start(props.videoId, format.value, controller.signal);
    if (currentGeneration !== generation || !props.open) return;
    trackJob(started);
  } catch (error) {
    if (!controller.signal.aborted && currentGeneration === generation) requestError.value = errorText(error);
  } finally {
    if (requestController === controller) requestController = null;
    if (currentGeneration === generation) submitting.value = false;
  }
}

onBeforeUnmount(() => {
  generation += 1;
  requestController?.abort();
  poller.stop();
});
</script>

<template>
  <BaseDialog :open="open" label="匯出音訊" @request-close="emit('request-close')">
    <div class="audio-export-dialog">
      <p>從影片的現有音訊軌建立可下載的音訊檔。</p>
      <fieldset class="audio-export-formats" :disabled="submitting || Boolean(job && !terminal(job.status))">
        <legend>輸出格式</legend>
        <label v-for="option in AUDIO_EXPORT_FORMATS" :key="option.value" class="audio-export-option">
          <input v-model="format" type="radio" name="audio-export-format" :value="option.value">
          <span>
            <strong>{{ option.label }}</strong>
            <small>{{ option.description }}</small>
          </span>
        </label>
      </fieldset>
      <p v-if="job" class="audio-export-status" data-testid="audio-export-status" aria-live="polite">
        {{ progressLabel }}<template v-if="job.status === 'running' || job.status === 'queued'">（{{ job.progress }}%）</template>
      </p>
      <progress
        v-if="job && (job.status === 'running' || job.status === 'queued')"
        class="audio-export-progress"
        data-testid="audio-export-progress"
        :value="job.progress"
        max="100"
        :aria-label="progressLabel"
      />
      <p v-if="job?.status === 'failed' && job.error" class="audio-export-error" role="alert">{{ job.error }}</p>
      <p v-if="requestError" class="audio-export-error" role="alert">{{ requestError }}</p>
      <p v-if="pollingError" class="audio-export-error" role="alert">{{ pollingError }}</p>
      <a
        v-if="outputHref"
        class="audio-export-download primary-button"
        data-testid="audio-export-download"
        :href="outputHref"
      >下載音訊檔</a>
      <div class="audio-export-actions">
        <button
          type="button"
          class="primary-button"
          data-testid="audio-export-start"
          :disabled="submitting || Boolean(job && !terminal(job.status))"
          @click="startExport"
        >{{ submitting ? "正在送出…" : job?.status === "failed" || job?.status === "cancelled" ? "重新匯出" : "開始匯出" }}</button>
        <button type="button" class="outline-button" @click="emit('request-close')">關閉</button>
      </div>
    </div>
  </BaseDialog>
</template>

<style scoped>
.audio-export-dialog {
  display: grid;
  gap: 1rem;
  min-width: min(28rem, 72vw);
}

.audio-export-dialog p {
  margin: 0;
}

.audio-export-formats {
  display: grid;
  gap: 0.65rem;
  margin: 0;
  padding: 0.85rem;
  border: 1px solid var(--line);
  border-radius: 0.65rem;
}

.audio-export-option {
  display: flex;
  align-items: flex-start;
  gap: 0.65rem;
  cursor: pointer;
}

.audio-export-option span {
  display: grid;
  gap: 0.15rem;
}

.audio-export-option small {
  color: var(--text-2);
}

.audio-export-status {
  font-weight: 600;
}

.audio-export-progress {
  width: 100%;
}

.audio-export-error {
  color: var(--danger-ink);
}

.audio-export-download {
  width: fit-content;
}

.audio-export-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 0.6rem;
  margin-top: 0.5rem;
}
</style>
