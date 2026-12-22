<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import UiIcon from "../../components/UiIcon.vue";
import { errorPresentation, isApiError } from "../../api/errors";
import { useSessionStore } from "../../stores/session";
import AskAnswerBody from "./AskAnswerBody.vue";
import { readPromptReview, readReviewInvitations, savePromptVote, type PromptChoice, type PromptReview, type PromptReviewInvitation } from "./promptReviewApi";

const session = useSessionStore();
const eligibleEmail = computed(() => session.info?.askPromptReviewsAvailable && session.info.authenticated ? session.info.email : null);
const invitations = ref<PromptReviewInvitation[]>([]);
const open = ref(false);
const review = ref<PromptReview | null>(null);
const index = ref(0);
const item = computed(() => review.value?.cases[index.value]);
const votes = computed(() => review.value?.cases.filter((question) => question.choice).length ?? 0);
const choice = ref<PromptChoice | "">("");
const reason = ref("");
const heading = ref<HTMLElement | null>(null);
const error = ref("");
const status = ref("");
const loading = ref(false);
const saving = ref(false);
let invitationsRequest: AbortController | undefined;
let reviewRequest: AbortController | undefined;

const choices = [
  { id: "a", label: "回答 A" },
  { id: "b", label: "回答 B" },
  { id: "tie", label: "平手" },
] as const;

function unavailable(cause: unknown): boolean {
  return isApiError(cause) && cause.kind === "http" && [401, 403, 404].includes(cause.status);
}

async function refreshInvitations(): Promise<void> {
  invitationsRequest?.abort();
  const email = eligibleEmail.value;
  if (!email) return;
  const request = new AbortController();
  invitationsRequest = request;
  try {
    const found = await readReviewInvitations(request.signal);
    if (request.signal.aborted || email !== eligibleEmail.value) return;
    invitations.value = found;
    if (review.value && !found.some((round) => round.id === review.value?.id)) {
      review.value = null;
      error.value = "這輪評選目前無法使用。";
    }
  } catch (cause) {
    if (!request.signal.aborted && unavailable(cause)) {
      const wasReviewing = review.value !== null;
      invitations.value = [];
      review.value = null;
      if (wasReviewing) error.value = "這輪評選目前無法使用。";
    }
  }
}

function setQuestion(next: number): void {
  index.value = next;
  choice.value = item.value?.choice ?? "";
  reason.value = item.value?.reason ?? "";
  status.value = item.value?.choice ? "已儲存選擇" : "";
  error.value = "";
  void nextTick(() => heading.value?.focus());
}

async function select(id: string): Promise<void> {
  reviewRequest?.abort();
  const request = new AbortController();
  reviewRequest = request;
  error.value = "";
  loading.value = true;
  try {
    const result = await readPromptReview(id, request.signal);
    if (request.signal.aborted || !invitations.value.some((round) => round.id === id)) return;
    review.value = result;
    const firstUnanswered = result.cases.findIndex((question) => !question.choice);
    setQuestion(Math.max(0, firstUnanswered));
  } catch (cause) {
    if (!request.signal.aborted) {
      error.value = errorPresentation(cause).message;
      if (unavailable(cause)) void refreshInvitations();
    }
  } finally {
    if (!request.signal.aborted) loading.value = false;
  }
}

async function save(): Promise<void> {
  const round = review.value;
  const question = item.value;
  const selected = choice.value;
  const comment = reason.value.trim();
  if (!round || !question || !selected || saving.value || Array.from(comment).length > 1000) return;
  saving.value = true;
  status.value = "";
  error.value = "";
  try {
    await savePromptVote(round.id, question.id, selected, comment);
    if (review.value !== round) return;
    question.choice = selected;
    question.reason = comment;
    reason.value = comment;
    status.value = "已儲存選擇";
  } catch (cause) {
    if (review.value !== round) return;
    error.value = errorPresentation(cause).message;
    if (unavailable(cause)) {
      review.value = null;
      void refreshInvitations();
    }
  } finally {
    saving.value = false;
  }
}

function close(): void {
  reviewRequest?.abort();
  loading.value = false;
  open.value = false;
  review.value = null;
  error.value = "";
  void refreshInvitations();
}

watch(eligibleEmail, () => {
  invitations.value = [];
  close();
}, { immediate: true });
onMounted(() => window.addEventListener("focus", refreshInvitations));
onBeforeUnmount(() => {
  window.removeEventListener("focus", refreshInvitations);
  invitationsRequest?.abort();
  reviewRequest?.abort();
});
</script>

<template>
  <button v-if="invitations.length" type="button" class="session-action" @click="open = true"><UiIcon name="sparkles" /><span>Ask AI 回答評選</span></button>
  <BaseDialog :open="open" label="Ask AI 回答評選" panel-class="prompt-review-dialog" @request-close="close">
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="loading" role="status">正在載入評選…</p>
    <template v-else-if="review && item">
      <div class="review-toolbar">
        <button type="button" :disabled="saving" @click="review = null; error = ''; refreshInvitations()">返回評選列表</button>
        <span>第 {{ index + 1 }}／{{ review.cases.length }} 題 · 已評選 {{ votes }} 題</span>
      </div>
      <h3 ref="heading" tabindex="-1">{{ item.question }}</h3>
      <details>
        <summary>查看題目逐字稿與前文</summary>
        <p class="review-transcript">{{ item.transcript }}</p>
        <p v-for="(turn, position) in item.history" :key="position">{{ turn.role === "assistant" ? "Ask AI" : "使用者" }}：{{ turn.content }}</p>
      </details>
      <div class="review-answers">
        <section>
          <h4>回答 A</h4>
          <AskAnswerBody :content="item.a || '這個回答沒有可顯示的內容。'" :duration-ms="-1" />
        </section>
        <section>
          <h4>回答 B</h4>
          <AskAnswerBody :content="item.b || '這個回答沒有可顯示的內容。'" :duration-ms="-1" />
        </section>
      </div>
      <form @submit.prevent="save">
        <fieldset :disabled="saving">
          <legend>你偏好哪個回答？</legend>
          <div class="review-choices">
            <label v-for="option in choices" :key="option.id">
              <input v-model="choice" type="radio" name="prompt-review-choice" :value="option.id" @change="status = ''">
              {{ option.label }}
            </label>
          </div>
          <label class="review-reason">
            理由（選填）
            <textarea v-model="reason" maxlength="1000" rows="2" @input="status = ''"></textarea>
          </label>
        </fieldset>
        <div class="review-toolbar">
          <button type="submit" :disabled="!choice || saving">{{ saving ? '正在儲存…' : '儲存選擇' }}</button>
          <span v-if="status" role="status">{{ status }}</span>
        </div>
      </form>
      <div class="review-toolbar">
        <button type="button" :disabled="index === 0 || saving" @click="setQuestion(index - 1)">上一題</button>
        <button type="button" :disabled="index + 1 === review.cases.length || saving" @click="setQuestion(index + 1)">下一題</button>
      </div>
    </template>
    <ul v-else-if="invitations.length" class="review-list">
      <li v-for="round in invitations" :key="round.id">
        <button type="button" @click="select(round.id)">
          {{ round.created_at.slice(0, 10) }} 的評選 · 已評選 {{ round.votes }} 題
        </button>
      </li>
    </ul>
    <p v-else>目前沒有可參與的評選。</p>
  </BaseDialog>
</template>

<style scoped>
:global(.vidora-dialog.prompt-review-dialog) {
  width: min(58rem, 100%);
  max-height: calc(100dvh - 2rem);
}
.review-list { display: grid; gap: .6rem; padding-inline-start: 1.4rem; }
.review-toolbar, .review-choices { display: flex; gap: .65rem; align-items: center; flex-wrap: wrap; margin-block: .75rem; }
.review-toolbar button, .review-list button { min-block-size: 2.75rem; padding: .45rem .8rem; }
.review-answers { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 19rem), 1fr)); gap: .75rem; margin-block: 1rem; }
.review-answers section { min-width: 0; padding: .8rem; border: 1px solid var(--line, currentColor); border-radius: .65rem; overflow-wrap: anywhere; }
.review-answers h4 { margin: 0 0 .5rem; }
.review-transcript { white-space: pre-wrap; }
.review-choices label { display: inline-flex; align-items: center; gap: .4rem; min-block-size: 2.75rem; }
.review-reason { display: grid; gap: .35rem; }
.review-reason textarea { box-sizing: border-box; width: 100%; font: inherit; font-size: max(1rem, 1em); }
.review-answers :deep(pre) { max-width: 100%; overflow-x: auto; }
fieldset { margin: 0; border: none; padding: 0; }
summary { cursor: pointer; }
</style>
