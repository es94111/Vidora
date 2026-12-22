<script setup lang="ts">
/** 逐字稿上方的一行狀態：現在最值得做的一件事，沒有就不佔空間。 */
import { computed } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { useJobsStore } from "../../stores/jobs";
import { useProofreadingStore } from "../../stores/proofreading";
import { useSessionStore } from "../../stores/session";
import { failureMessage } from "../captions/conflict";
import { repairedCount } from "./proofreadingText";

const emit = defineEmits<{ review: []; report: []; correct: [] }>();

const captions = useCaptionsStore();
const jobs = useJobsStore();
const proofreading = useProofreadingStore();
const session = useSessionStore();
const toast = useToast();

const aiReady = computed(() => session.capabilities?.aiAvailable === true);
const busy = computed(() => jobs.activeJobs.some((job) => job.videoId === captions.videoId));
const report = computed(() => proofreading.report);
const summary = computed(() => {
  const repaired = repairedCount(proofreading.changes);
  const rounds = report.value?.rounds.length ?? 0;
  return repaired > 0 ? `AI 校正 ${rounds} 輪，修正 ${repaired} 句` : `AI 校正 ${rounds} 輪，沒有需要修正的字`;
});
const missing = computed(() => aiReady.value && captions.hasMedia ? captions.missingTranslationCount : 0);
const canCorrect = computed(() => aiReady.value && proofreading.state !== null && report.value === null);
const visible = computed(() =>
  Boolean(report.value || proofreading.loadError || canCorrect.value || missing.value));

async function fillTranslations(): Promise<void> {
  const count = missing.value;
  try {
    if (await captions.autoFillMissingTranslations({ manual: true })) {
      toast.show("success", `已開始補上 ${count} 段譯文，既有譯文不會變動`);
      await jobs.refreshActive();
    }
  } catch (cause) {
    toast.show("error", failureMessage(cause));
  }
}
</script>

<template>
  <div v-if="visible" class="tx-status" data-testid="transcript-status">
    <div v-if="proofreading.loadError" class="tx-status-row">
      <span>讀不到校正報告</span>
      <button class="text-button" type="button" @click="proofreading.load()">重新讀取</button>
    </div>
    <div v-else-if="proofreading.open > 0" class="tx-status-row is-waiting">
      <UiIcon name="alert" />
      <span>還有 {{ proofreading.open }} 處等你確認</span>
      <button class="text-button" type="button" data-testid="open-report" @click="emit('report')">校正報告</button>
      <button class="small-primary" type="button" data-testid="start-review" @click="emit('review')">開始確認</button>
    </div>
    <div v-else-if="report" class="tx-status-row">
      <UiIcon name="check" />
      <span>{{ summary }}</span>
      <button class="text-button" type="button" data-testid="open-report" @click="emit('report')">校正報告</button>
    </div>
    <div v-else-if="canCorrect" class="tx-status-row">
      <span>這份逐字稿還沒有經過 AI 校正</span>
      <button
        class="text-button"
        type="button"
        data-testid="offer-correction"
        :disabled="busy"
        :title="busy ? '請等這部影片目前的工作完成' : undefined"
        @click="emit('correct')"
      >開始校正</button>
    </div>
    <div v-if="missing" class="tx-status-row">
      <span>{{ missing }} 段沒有譯文</span>
      <button
        class="text-button"
        type="button"
        data-testid="fill-translations"
        :disabled="busy"
        :title="busy ? '請等這部影片目前的工作完成' : undefined"
        @click="fillTranslations"
      >補上譯文</button>
    </div>
  </div>
</template>
