<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { useLibraryStore } from "../../stores/library";
import { useWorkspaceConfirm } from "../workspace/confirmation";
import { createFeedbackClient, type ProblemReportReceipt } from "./client";

const props = defineProps<{ open: boolean }>();
const emit = defineEmits<{
  "request-close": [reason: "esc" | "backdrop" | "button" | "submitted"];
  submitted: [receipt: ProblemReportReceipt];
}>();

const library = useLibraryStore();
const confirmAction = useWorkspaceConfirm();
const description = ref("");
const includeVideo = ref(false);
const submitting = ref(false);
const error = ref("");
const success = ref("");
const selectedVideo = computed(() => library.currentVideo);
const canSubmit = computed(() => !submitting.value && description.value.trim().length > 0);
const hasDraft = computed(() => props.open && !success.value && (Boolean(description.value.trim()) || includeVideo.value));
const unregisterGuard = library.registerGuardProbe("problem-report", () => hasDraft.value);
let submissionSequence = 0;
let activeSubmission = 0;
let submissionController: AbortController | null = null;
let openGeneration = 0;

function clearDraft(): void {
  description.value = "";
  includeVideo.value = false;
  error.value = "";
  success.value = "";
}

watch(() => props.open, (open) => {
  openGeneration += 1;
  if (open) {
    error.value = "";
    success.value = "";
  } else if (activeSubmission !== 0) {
    submissionSequence += 1;
    activeSubmission = 0;
    submissionController?.abort();
    submissionController = null;
    submitting.value = false;
  }
});

async function requestClose(reason: "esc" | "backdrop" | "button"): Promise<void> {
  if (submitting.value) return;
  const generation = openGeneration;
  if (hasDraft.value
    && !await confirmAction("這份問題回報還沒送出。", {
      title: "放棄問題回報？", label: "放棄回報", destructive: true,
    })) return;
  if (!props.open || generation !== openGeneration || submitting.value) return;
  clearDraft();
  emit("request-close", reason);
}

async function submit(): Promise<void> {
  if (submitting.value || !props.open) return;
  const text = description.value.trim();
  if (!text) {
    error.value = "請描述遇到的問題。";
    return;
  }
  const operation = ++submissionSequence;
  activeSubmission = operation;
  const controller = new AbortController();
  submissionController = controller;
  const videoId = includeVideo.value ? selectedVideo.value?.id : undefined;
  submitting.value = true;
  error.value = "";
  success.value = "";
  try {
    const receipt = await createFeedbackClient().submit({
      description: text,
      ...(videoId ? { videoId } : {}),
    }, controller.signal);
    if (activeSubmission !== operation || !props.open) return;
    clearDraft();
    success.value = "已收到回報，謝謝你提供資訊。";
    emit("submitted", receipt);
    emit("request-close", "submitted");
  } catch (cause) {
    if (activeSubmission !== operation || !props.open) return;
    error.value = cause instanceof Error ? cause.message : "回報送出失敗，請稍後再試。";
  } finally {
    if (activeSubmission === operation) {
      activeSubmission = 0;
      submissionController = null;
      submitting.value = false;
    }
  }
}

onBeforeUnmount(() => {
  unregisterGuard();
  openGeneration += 1;
  submissionSequence += 1;
  activeSubmission = 0;
  submissionController?.abort();
  submissionController = null;
});
</script>

<template>
  <BaseDialog :open="props.open" label="回報問題" @request-close="requestClose">
    <form class="problem-report" @submit.prevent="submit">
      <p class="problem-report__intro">告訴我們發生了什麼情況；請勿加入密碼或其他機密資訊。</p>
      <label class="problem-report__field">
        <span>問題描述</span>
        <textarea
          v-model="description"
          :disabled="submitting"
          rows="6"
          maxlength="5000"
          required
          data-dialog-autofocus
          placeholder="請描述你遇到的問題，以及重現步驟…"
        />
        <small>{{ description.length.toLocaleString("zh-TW") }} / 5,000</small>
      </label>
      <label v-if="selectedVideo" class="problem-report__context">
        <input v-model="includeVideo" type="checkbox" :disabled="submitting">
        <span>附上目前選取的影片：<strong>{{ selectedVideo.title }}</strong></span>
      </label>
      <p v-if="error" class="problem-report__message problem-report__message--error" role="alert">{{ error }}</p>
      <p v-else-if="success" class="problem-report__message" role="status">{{ success }}</p>
      <footer class="problem-report__actions">
        <button type="button" class="outline-button problem-report__cancel" :disabled="submitting" @click="requestClose('button')">取消</button>
        <button type="submit" class="primary-button problem-report__submit" :disabled="!canSubmit">
          {{ submitting ? "送出中…" : "送出回報" }}
        </button>
      </footer>
    </form>
  </BaseDialog>
</template>

<style scoped>
.problem-report { display: grid; gap: 1rem; }
.problem-report__intro { margin: 0; color: var(--text-2); font-size: 0.9rem; line-height: 1.5; }
.problem-report__field { display: grid; gap: 0.45rem; font-weight: 650; }
.problem-report__field textarea { box-sizing: border-box; width: 100%; min-height: 9rem; resize: vertical; border: 1px solid var(--control-line); border-radius: 0.65rem; background: var(--field); color: var(--text); padding: 0.7rem 0.8rem; font: inherit; font-weight: 400; line-height: 1.5; }
.problem-report__field small { justify-self: end; color: var(--text-2); font-weight: 400; }
.problem-report__context { display: flex; align-items: flex-start; gap: 0.55rem; color: var(--text-2); font-size: 0.88rem; line-height: 1.45; }
.problem-report__context input { margin-top: 0.2rem; accent-color: var(--accent-solid); }
.problem-report__context strong { color: var(--text); font-weight: 650; }
.problem-report__actions { display: flex; justify-content: flex-end; gap: 0.65rem; }
.problem-report__message { margin: 0; color: var(--text-2); font-size: 0.88rem; }
.problem-report__message--error { color: var(--danger-ink); }
</style>
