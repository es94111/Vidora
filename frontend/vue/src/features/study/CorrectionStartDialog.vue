<script setup lang="ts">
/** 對已經有逐字稿的影片開始 AI 校正，不必重新轉錄。 */
import { ref, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { useToast } from "../../composables/useToast";
import { defaultCorrectionPasses, MAX_CORRECTION_PASSES } from "../../core/correction";
import { useCaptionsStore } from "../../stores/captions";
import { useJobsStore } from "../../stores/jobs";
import { useSessionStore } from "../../stores/session";
import { failureMessage } from "../captions/conflict";
import CorrectionPasses from "../jobs/CorrectionPasses.vue";

const props = defineProps<{ open: boolean }>();
const emit = defineEmits<{ close: [] }>();

const captions = useCaptionsStore();
const jobs = useJobsStore();
const session = useSessionStore();
const toast = useToast();

const passes = ref(MAX_CORRECTION_PASSES);
const starting = ref(false);
const error = ref("");

watch(() => props.open, (open) => {
  if (!open) return;
  error.value = "";
  // 網站預設若是「不校正」，在這裡按下開始就代表想校正，改用最高品質。
  passes.value = defaultCorrectionPasses(session.capabilities?.correctionPasses) || MAX_CORRECTION_PASSES;
}, { immediate: true });

async function start(): Promise<void> {
  if (starting.value) return;
  starting.value = true;
  error.value = "";
  try {
    await captions.startVideoJob("ai_correct", { passes: passes.value }, "");
    emit("close");
    toast.show("success", "已開始校正，完成後逐字稿會自動更新");
    await jobs.refreshActive();
  } catch (cause) {
    error.value = failureMessage(cause);
  } finally {
    starting.value = false;
  }
}
</script>

<template>
  <BaseDialog :open="open" label="AI 校正逐字稿" @request-close="emit('close')">
    <div class="correction-start">
      <p>AI 會逐輪找出可能聽錯的字，重聽存疑的片段後再修改。改過的地方都看得到原文，也能逐一改回。</p>
      <CorrectionPasses v-model="passes" :allow-off="false" :disabled="starting" />
      <p class="study-note">{{ captions.chineseOnly ? "" : "改過的句子會重新翻譯。" }}影片越長，需要的時間越久，可以先離開這個頁面。</p>
      <p v-if="error" class="study-error" role="alert">{{ error }}</p>
    </div>
    <template #footer>
      <button class="outline-button" type="button" :disabled="starting" @click="emit('close')">取消</button>
      <button class="small-primary" type="button" data-testid="correction-start" :disabled="starting" @click="start">開始校正</button>
    </template>
  </BaseDialog>
</template>
