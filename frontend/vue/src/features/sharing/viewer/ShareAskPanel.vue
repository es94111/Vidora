<script setup lang="ts">
/* eslint-disable vue/no-mutating-props -- `model` is the share-scoped ask
   service (its refs are owned state, like a store), not declarative data. */
/**
 * ShareAskPanel — 影片學習助理 for the share viewer (share.html:161-198,
 * share.ts:1795-2287; S08/S11, Q01-Q12).
 *
 * A viewer-side wrapper (X07: the workspace ask store is never instantiated
 * here): the conversation model is the share-scoped shareAskState, the answer
 * rendering reuses the W10 parse model, and the wire copy is the legacy guest
 * copy verbatim. The four generic starters never call the AI (Q01), waiting
 * is animation-only (V03), answers keep the model name without usage counts
 * (V03), and no retention/management wording appears (AGENTS.md).
 */
import { computed, ref } from "vue";
import { safeLinkTarget } from "../../reading/readingMarkdown";
import type { ShareAskModel, ShareAskTurnView } from "./shareAskState";
import ShareAskMessage from "./ShareAskMessage.vue";
import { listDurationLabel, SHARE_ASK_SUGGESTIONS, SHARE_VIEWER_COPY } from "./viewerCopy";

const props = defineProps<{
  model: ShareAskModel;
  durationMs: number;
  /** Dock tab visibility (legacy `#shareAsk.hidden`); the panel stays mounted. */
  visible?: boolean;
}>();
const emit = defineEmits<{ seek: [milliseconds: number] }>();

const questionRef = ref<HTMLTextAreaElement | null>(null);

/** share.ts:1929-1962 — assistive mirrors of the latest response's sources. */
const answerSources = computed(() => {
  const turn = [...props.model.turns.value].reverse().find((entry) => entry.role === "assistant" && !entry.pending && !entry.local);
  return (turn?.sources ?? []).slice(0, 8).map((source) => {
    const startMs = Math.max(0, Number(source.startMs) || 0);
    const label = String(source.translatedText || source.sourceText || "").replace(/\s+/g, " ").trim().slice(0, 110);
    return { startMs, label: `${listDurationLabel(startMs)} · ${label || SHARE_VIEWER_COPY.askSourceFallback}` };
  });
});

const answerWebSources = computed(() => {
  const turn = [...props.model.turns.value].reverse().find((entry) => entry.role === "assistant" && !entry.pending && !entry.local);
  return (turn?.webSources ?? []).slice(0, 8).flatMap((source) => {
    const target = safeLinkTarget(source.url);
    if (!target) return [];
    return [{ href: target, title: String(source.title || target).replace(/\s+/g, " ").trim().slice(0, 120) }];
  });
});

function submitForm(): void {
  const question = props.model.compose.value;
  props.model.compose.value = "";
  if (!question.trim()) {
    questionRef.value?.focus();
    return;
  }
  void props.model.submit(question);
}

/** share.ts:2263-2268 — a starter sends its question directly (Q01). */
function submitSuggestion(question: string): void {
  void props.model.submit(question);
}

/** share.ts:2310-2335 — the question field's keyboard contract (G20/Q03). */
function onQuestionKeydown(event: KeyboardEvent): void {
  if (event.isComposing || event.keyCode === 229) return;
  if (event.key === "Enter" && !event.shiftKey) {
    event.preventDefault();
    submitForm();
    return;
  }
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    if (props.model.busy.value) void props.model.stop();
    else {
      props.model.compose.value = "";
      props.model.resetPromptWalk(questionRef.value);
    }
    return;
  }
  const walks = (key: string): boolean =>
    (key === "ArrowUp" || key === "ArrowDown")
    && !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey
    && props.model.canMoveCaret(questionRef.value);
  if (walks(event.key)) {
    event.preventDefault();
    props.model.recallPrompt(event.key === "ArrowUp" ? -1 : 1, questionRef.value);
  }
}

function onCopy(turn: ShareAskTurnView): void {
  void props.model.copyTurn(turn);
}

defineExpose({ questionRef });
</script>

<template>
  <section
    class="assistant-card card share-ask"
    :class="{ 'has-conversation': model.hasExchange.value }"
    :hidden="props.visible === false"
    role="tabpanel"
    aria-labelledby="shareAskTitle"
    aria-describedby="shareAskQuota"
    data-testid="share-ask-panel"
  >
    <div class="assistant-heading">
      <h2 id="shareAskTitle">{{ SHARE_VIEWER_COPY.askHeading }}</h2>
      <span class="ai-badge">{{ SHARE_VIEWER_COPY.askBadge }}</span>
      <button
        id="shareAskClear"
        class="text-button assistant-clear"
        type="button"
        :aria-label="SHARE_VIEWER_COPY.askClearAria"
        :title="SHARE_VIEWER_COPY.askClearAria"
        :disabled="model.clearDisabled.value"
        data-testid="share-ask-clear"
        @click="model.clearHistory()"
      >{{ SHARE_VIEWER_COPY.askClear }}</button>
    </div>
    <p id="shareAskQuota" class="share-ask-quota" role="status" aria-live="polite" data-testid="share-ask-quota">{{ model.quotaLine.value }}</p>
    <!-- The legacy memory line stays empty by product decision (AGENTS.md):
         no viewer-facing sentence about retained questions is ever rendered. -->
    <p class="share-ask-memory" role="status" aria-live="polite"></p>
    <div class="assistant-intro-block" :hidden="model.hasExchange.value" data-testid="share-ask-intro">
      <div class="suggestion-chips" data-testid="share-ask-suggestions">
        <button
          v-for="suggestion in SHARE_ASK_SUGGESTIONS"
          :key="suggestion.question"
          type="button"
          :data-question="suggestion.question"
          :disabled="model.submitDisabled.value"
          data-testid="share-ask-suggestion"
          @click="submitSuggestion(suggestion.question)"
        >{{ suggestion.label }}</button>
      </div>
    </div>
    <div
      class="chat-messages"
      role="log"
      :aria-label="SHARE_VIEWER_COPY.askHistoryAria"
      aria-live="polite"
      data-testid="share-ask-messages"
    >
      <ShareAskMessage
        v-for="(turn, index) in model.turns.value"
        :key="index"
        :turn="turn"
        :duration-ms="durationMs"
        @seek="emit('seek', $event)"
        @copy="onCopy"
      />
    </div>
    <form class="ask-form" data-testid="share-ask-form" @submit.prevent="submitForm">
      <label class="sr-only" for="shareAskQuestion">{{ SHARE_VIEWER_COPY.askQuestionAria }}</label>
      <textarea
        id="shareAskQuestion"
        ref="questionRef"
        v-model="model.compose.value"
        maxlength="2000"
        rows="2"
        required
        :placeholder="SHARE_VIEWER_COPY.askQuestionPlaceholder"
        :disabled="model.busy.value"
        data-testid="share-ask-input"
        @keydown="onQuestionKeydown"
        @input="model.resetPromptWalk(questionRef)"
      ></textarea>
      <div class="ask-context-controls">
        <label class="toggle-chip">
          <input
            id="shareAskIncludeFrame"
            v-model="model.includeFrame.value"
            type="checkbox"
            :disabled="model.includeFrameDisabled.value"
            :title="model.includeFrameTitle.value"
            data-testid="share-ask-include-frame"
            @change="model.toggleIncludeFrame()"
          ><span>{{ SHARE_VIEWER_COPY.askIncludeFrame }}</span>
        </label>
        <button
          id="shareAskCapture"
          type="button"
          :title="SHARE_VIEWER_COPY.askCaptureTitle"
          :disabled="model.captureDisabled.value"
          data-testid="share-ask-capture"
          @click="model.capturePinnedFrame()"
        >{{ SHARE_VIEWER_COPY.askCapture }}</button>
        <label class="toggle-chip" :hidden="!model.webSearchAvailable.value">
          <input
            id="shareAskWebSearch"
            v-model="model.webSearch.value"
            type="checkbox"
            :title="model.webSearchTitle.value"
            data-testid="share-ask-web-search"
          ><span>{{ SHARE_VIEWER_COPY.askWebSearch }}</span>
        </label>
        <button
          id="shareAskTime"
          class="ask-time-badge"
          type="button"
          :disabled="!model.timeBadge.value.pinned"
          :title="model.timeBadge.value.title"
          data-testid="share-ask-time"
        >{{ model.timeBadge.value.text }}</button>
      </div>
      <div class="ask-frame-attachment" :hidden="!model.framePreview.value" data-testid="share-ask-frame">
        <img class="ask-frame-preview" :src="model.framePreview.value ?? undefined" :alt="SHARE_VIEWER_COPY.askFramePreviewAria">
        <span class="ask-frame-caption">{{ SHARE_VIEWER_COPY.askFramePreviewAria }}</span>
        <button
          id="shareAskFrameRemove"
          type="button"
          :aria-label="SHARE_VIEWER_COPY.askFrameRemove"
          :title="SHARE_VIEWER_COPY.askFrameRemove"
          data-testid="share-ask-frame-remove"
          @click="model.removeFrame()"
        ><svg class="icon" aria-hidden="true"><use href="#i-close"/></svg></button>
      </div>
      <div class="ask-bottom">
        <button
          id="shareAskStop"
          class="stop-generation-button"
          type="button"
          :hidden="!model.busy.value"
          :aria-label="SHARE_VIEWER_COPY.askStopAria"
          data-testid="share-ask-stop"
          @click="model.stop()"
        >{{ SHARE_VIEWER_COPY.askStop }}</button>
        <button
          id="shareAskSubmit"
          type="submit"
          :disabled="model.submitDisabled.value"
          :aria-label="SHARE_VIEWER_COPY.askSubmitAria"
          data-testid="share-ask-submit"
        ><svg class="icon" aria-hidden="true"><use href="#i-send"/></svg></button>
      </div>
    </form>
    <!-- share.html:197-198 — the assistive source mirrors of the latest
         response (share.ts renderAskSources/renderAskWebSources). -->
    <ul class="share-ask-sources sr-only" :aria-label="SHARE_VIEWER_COPY.askSourcesAria">
      <li v-for="row in answerSources" :key="row.startMs">
        <button type="button" class="share-ask-source" @click="emit('seek', row.startMs)">{{ row.label }}</button>
      </li>
    </ul>
    <ul class="share-ask-sources share-ask-web-sources sr-only" :aria-label="SHARE_VIEWER_COPY.askWebSourcesAria" :hidden="!answerWebSources.length">
      <li v-for="link in answerWebSources" :key="link.href">
        <a class="share-ask-web-source" :href="link.href" target="_blank" rel="noopener noreferrer">{{ link.title }}</a>
      </li>
    </ul>
    <p
      class="share-ask-notice"
      role="status"
      aria-live="polite"
      :hidden="!model.noticeText.value"
      data-testid="share-ask-notice"
    >{{ model.noticeText.value }}</p>
  </section>
</template>
