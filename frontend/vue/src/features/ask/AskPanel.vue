<script setup lang="ts">
/**
 * AskPanel — 影片學習助理 (W10, 計畫 P6-8/P6-9, §5.1).
 *
 * DOM, copy and flow semantics mirror the legacy `#assistantCard`
 * (static/index.html:286-319) + app.ts Ask segments, mapped 1:1:
 * - the four generic starters are hardcoded (index.html:296-299) — showing
 *   them never calls the AI (§1.4.9/Q01); a chip sends its question directly,
 *   exactly once (app.ts:6519-6521);
 * - the intro + starters step aside once there is an exchange and never
 *   return while it lasts (V02, app.ts:3575-3582 `updateAskPanelDensity`);
 * - waiting renders the dot animation only — no text prompt (V03);
 * - answers keep the model name and never show usage counts (V03);
 * - the panel switch never rebuilds the player (§5.1): seek/frame work goes
 *   through the ask store's player seam wired in PlayerStagePanel.
 */
import { computed, nextTick, onMounted, ref } from "vue";
import { useToast } from "../../composables/useToast";
import { useAskStore } from "../../stores/ask";
import AskMessage from "./AskMessage.vue";
import AskSnapshotPreview from "./AskSnapshotPreview.vue";
import { caretCanMove, isImeComposing } from "./askKeyboard";
import {
  ASK_COPY,
  ASK_MESSAGES,
  ASK_PROMPT_TEMPLATES,
  ASK_SUGGESTIONS,
  TIME_BADGE_RESET_TITLE,
  WEB_SEARCH_UNAVAILABLE,
  captureFrameTitle,
  includeFrameTitle,
  webSearchTitle,
} from "./askCopy";
import { saveBlobDownload } from "../jobs/download";
import { askMarkdownFilename, buildAskMarkdown } from "./askMarkdown";

const emit = defineEmits<{ (event: "request-close"): void }>();
const ask = useAskStore();
const toast = useToast();
const questionRef = ref<HTMLTextAreaElement | null>(null);
const templateTriggerRef = ref<HTMLButtonElement | null>(null);
const templateMenuRef = ref<HTMLDivElement | null>(null);
const templateMenuOpen = ref(false);
const hasExportableHistory = computed(() =>
  ask.history.some((message) => message.role === "user" || message.role === "assistant"));

onMounted(() => {
  // Opening the panel focuses the question field (app.ts:5757).
  questionRef.value?.focus({ preventScroll: true });
});

/** app.ts:6512-6517 `#askForm` submit — the text clears, then it sends once. */
function submitForm(): void {
  const question = ask.compose;
  ask.compose = "";
  void ask.ask(question);
}

/** app.ts:6519-6521 — a starter chip sends its question directly (Q01). */
function submitSuggestion(question: string): void {
  void ask.ask(question);
}

async function clearChat(): Promise<void> {
  await ask.clearConversation();
}

function requestClose(): void {
  templateMenuOpen.value = false;
  emit("request-close");
}

function exportConversation(): void {
  if (!hasExportableHistory.value) return;
  const markdown = buildAskMarkdown(ask.history);
  if (!markdown) return;

  saveBlobDownload(new Blob([markdown], { type: "text/markdown;charset=utf-8" }), askMarkdownFilename());
}

function focusTemplate(index: number): void {
  const items = templateMenuRef.value?.querySelectorAll<HTMLButtonElement>("[role='menuitem']");
  if (!items?.length) return;
  const selected = (index + items.length) % items.length;
  items[selected]?.focus({ preventScroll: true });
}

function openTemplateMenu(index = 0): void {
  templateMenuOpen.value = true;
  void nextTick(() => focusTemplate(index));
}

function closeTemplateMenu(returnFocus = false): void {
  templateMenuOpen.value = false;
  if (returnFocus) void nextTick(() => templateTriggerRef.value?.focus({ preventScroll: true }));
}

function leaveTemplateMenu(backward: boolean): void {
  closeTemplateMenu();
  void nextTick(() => {
    const form = questionRef.value?.form;
    if (!form) return;
    const controls = Array.from(form.querySelectorAll<HTMLElement>("button, input, textarea, select, [tabindex]"))
      .filter((control) => !control.hasAttribute("disabled") && !control.hidden && control.tabIndex >= 0);
    const triggerIndex = controls.findIndex((control) => control === templateTriggerRef.value);
    controls[triggerIndex + (backward ? -1 : 1)]?.focus({ preventScroll: true });
  });
}

function onTemplateTriggerKeydown(event: KeyboardEvent): void {
  if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
  event.preventDefault();
  openTemplateMenu(event.key === "ArrowUp" ? ASK_PROMPT_TEMPLATES.length - 1 : 0);
}

function onTemplateMenuKeydown(event: KeyboardEvent): void {
  const items = templateMenuRef.value?.querySelectorAll<HTMLButtonElement>("[role='menuitem']");
  const activeIndex = items ? Array.from(items).findIndex((item) => item === document.activeElement) : -1;
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    closeTemplateMenu(true);
  } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    event.preventDefault();
    event.stopPropagation();
    focusTemplate(activeIndex + (event.key === "ArrowDown" ? 1 : -1));
  } else if (event.key === "Home" || event.key === "End") {
    event.preventDefault();
    event.stopPropagation();
    focusTemplate(event.key === "Home" ? 0 : ASK_PROMPT_TEMPLATES.length - 1);
  } else if (event.key === "Tab") {
    event.preventDefault();
    event.stopPropagation();
    leaveTemplateMenu(event.shiftKey);
  }
}

function insertPromptTemplate(prompt: string): void {
  ask.compose = `${ask.compose}${ask.compose ? "\n\n" : ""}${prompt}`;
  ask.resetPromptWalk();
  closeTemplateMenu();
  void nextTick(() => {
    const input = questionRef.value;
    if (!input) return;
    input.focus({ preventScroll: true });
    input.setSelectionRange(input.value.length, input.value.length);
  });
}

function onCaptureFrame(): void {
  try {
    ask.capturePinnedFrame();
  } catch (cause) {
    toast.show("error", cause instanceof Error ? cause.message : String(cause));
  }
}

/** app.ts:6156-6158 — re-arming the auto-frame releases an unshown moment. */
function onIncludeFrameChange(): void {
  if (ask.includeFrame && !ask.currentSnapshot()) ask.clearFixedTime();
}

function onTimeBadgeClick(): void {
  const fixed = ask.timeBadge.fixedTimeMs;
  // app.ts:6159-6162 — only a fixed moment can be jumped back to.
  if (fixed !== null) ask.seekToMs(fixed);
}

function restoreCaret(): void {
  void nextTick(() => {
    const input = questionRef.value;
    if (input && input.setSelectionRange) input.setSelectionRange(input.value.length, input.value.length);
  });
}

/** app.ts:6435-6464 — the question field's keyboard contract (G20/Q03). */
function onQuestionKeydown(event: KeyboardEvent): void {
  // While a Chinese input method is composing, every key belongs to it.
  if (isImeComposing(event)) return;
  if (event.key === "Enter" && !event.shiftKey) {
    event.preventDefault();
    submitForm();
    return;
  }
  if (event.key === "Escape") {
    event.preventDefault();
    // In the question field Esc keeps its own meaning (app.ts:6227-6231):
    // stop the generation, or clear the draft — never close the panel.
    event.stopPropagation();
    if (ask.generating) void ask.stopGeneration();
    else {
      ask.compose = "";
      ask.resetPromptWalk();
    }
    return;
  }
  const input = questionRef.value;
  if (!input) return;
  const walks = (key: string): boolean =>
    (key === "ArrowUp" || key === "ArrowDown")
    && !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey
    && caretCanMove(input);
  if (walks(event.key)) {
    event.preventDefault();
    ask.recallPrompt(event.key === "ArrowUp" ? -1 : 1);
    restoreCaret();
  }
}
</script>

<template>
  <section class="assistant-card card workspace-ask-panel" data-testid="ask-panel">
    <div class="assistant-heading">
      <div class="ask-title-group">
        <h2>{{ ASK_COPY.heading }}</h2>
        <span class="ai-badge">AI</span>
      </div>
      <div class="ask-header-actions">
        <button
          type="button"
          :disabled="!hasExportableHistory"
          aria-label="下載對話 Markdown"
          title="下載對話 Markdown"
          data-testid="ask-export"
          @click="exportConversation"
        >
          <svg class="icon" viewBox="0 0 24 24" aria-hidden="true" focusable="false"><path d="M12 3v11m0 0 4-4m-4 4-4-4M5 15v5h14v-5"/></svg>
        </button>
        <button
          id="clearChatButton"
          type="button"
          :aria-label="ASK_COPY.clearAria"
          :title="ASK_COPY.clearAria"
          data-testid="ask-clear"
          @click="clearChat"
        >
          <svg class="icon" viewBox="0 0 24 24" aria-hidden="true" focusable="false"><path d="M4 7h16M10 11v6m4-6v6M6 7l1 13h10l1-13M9 7V4h6v3"/></svg>
        </button>
        <button
          type="button"
          aria-label="關閉 Ask AI 面板"
          title="關閉 Ask AI 面板"
          data-testid="ask-close"
          @click="requestClose"
        >
          <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-x"/></svg>
        </button>
      </div>
    </div>

    <!-- V02: the introduction and the four generic starters step aside once
         there is an exchange, and do not return while it lasts. -->
    <div class="assistant-intro-block" :hidden="ask.hasExchange" data-testid="ask-intro">
      <p class="assistant-intro">{{ ASK_COPY.intro }}</p>
      <div class="suggestion-label">{{ ASK_COPY.suggestionLabel }}</div>
      <div class="suggestion-chips" data-testid="ask-suggestions">
        <button
          v-for="suggestion in ASK_SUGGESTIONS"
          :key="suggestion.question"
          type="button"
          :data-question="suggestion.question"
          :disabled="ask.generating"
          data-testid="ask-suggestion"
          @click="submitSuggestion(suggestion.question)"
        >{{ suggestion.label }}</button>
      </div>
    </div>

    <div id="chatMessages" class="chat-messages" aria-live="polite" data-testid="ask-messages">
      <div v-if="ask.historyState === 'failed'" class="assistant-welcome">
        <span aria-hidden="true">✳</span>
        <p>{{ ASK_MESSAGES.loadFailed }}</p>
        <button type="button" class="chat-retry-button" @click="ask.loadHistory()">{{ ASK_COPY.reload }}</button>
      </div>
      <div v-else-if="!ask.hasExchange && !ask.hasTranscript" class="assistant-welcome">
        <span aria-hidden="true">✳</span>
        <p>{{ ASK_MESSAGES.needSubtitles }}</p>
      </div>
      <template v-else>
        <AskMessage v-for="message in ask.messages" :key="message.id" :message="message" />
      </template>
    </div>

    <form class="ask-form" data-testid="ask-form" @submit.prevent="submitForm">
      <textarea
        id="questionInput"
        ref="questionRef"
        v-model="ask.compose"
        rows="2"
        :placeholder="ASK_COPY.questionPlaceholder"
        :aria-label="ASK_COPY.questionAria"
        :disabled="ask.generating"
        data-testid="ask-input"
        @keydown="onQuestionKeydown"
        @input="ask.resetPromptWalk()"
      ></textarea>
      <div class="ask-context-controls">
        <div class="ask-template-wrap">
          <button
            ref="templateTriggerRef"
            class="ask-template-trigger"
            type="button"
            aria-haspopup="menu"
            aria-controls="askPromptTemplateMenu"
            :aria-expanded="templateMenuOpen"
            :disabled="ask.generating"
            data-testid="ask-template-trigger"
            @click="templateMenuOpen ? closeTemplateMenu() : openTemplateMenu()"
            @keydown="onTemplateTriggerKeydown"
          >
            <span>提問範本</span>
            <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-chevron-down"/></svg>
          </button>
          <div
            v-if="templateMenuOpen"
            id="askPromptTemplateMenu"
            ref="templateMenuRef"
            class="ask-template-menu"
            role="menu"
            aria-label="影片學習提問範本"
            data-testid="ask-template-menu"
            @keydown="onTemplateMenuKeydown"
          >
            <button
              v-for="template in ASK_PROMPT_TEMPLATES"
              :key="template.label"
              type="button"
              role="menuitem"
              data-testid="ask-template-item"
              @click="insertPromptTemplate(template.prompt)"
            >{{ template.label }}</button>
          </div>
        </div>
        <label class="toggle-chip">
          <input
            id="includeFrameInput"
            v-model="ask.includeFrame"
            type="checkbox"
            :disabled="ask.frameControlDisabled"
            :title="includeFrameTitle(ask.visionAvailable)"
            data-testid="include-frame"
            @change="onIncludeFrameChange"
          >
          <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-camera"/></svg>
          <span>{{ ASK_COPY.includeFrame }}</span>
        </label>
        <button
          id="refreshFrameButton"
          type="button"
          :disabled="ask.frameControlDisabled"
          :title="captureFrameTitle(ask.visionAvailable)"
          data-testid="capture-frame"
          @click="onCaptureFrame"
        >{{ ASK_COPY.captureFrame }}</button>
        <label class="toggle-chip">
          <input
            id="googleSearchInput"
            v-model="ask.webSearch"
            type="checkbox"
            :disabled="!ask.webSearchAvailable"
            :title="webSearchTitle(ask.webSearchAvailable, ask.webSearchLabel)"
            aria-describedby="googleSearchStatus"
            data-testid="web-search"
          >
          <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-globe"/></svg>
          <span>{{ ASK_COPY.webSearch }}</span>
        </label>
        <button
          id="askTimeBadge"
          class="ask-time-badge"
          type="button"
          :disabled="!ask.timeBadge.fixed"
          :title="ask.timeBadge.title"
          data-testid="ask-time-badge"
          @click="onTimeBadgeClick"
        >{{ ask.timeBadge.text }}</button>
        <button
          id="askResetTimeButton"
          class="ask-time-badge"
          type="button"
          :hidden="!ask.timeBadge.fixed"
          :title="TIME_BADGE_RESET_TITLE"
          data-testid="ask-reset-time"
          @click="ask.clearFixedTime()"
        >{{ ASK_COPY.followPlay }}</button>
      </div>
      <p
        id="googleSearchStatus"
        class="google-search-status"
        role="status"
        :hidden="ask.webSearchAvailable"
        :title="ask.webSearchAvailable ? '' : WEB_SEARCH_UNAVAILABLE"
      >{{ ask.webSearchAvailable ? "" : WEB_SEARCH_UNAVAILABLE }}</p>
      <AskSnapshotPreview
        v-if="ask.snapshot"
        :snapshot="ask.snapshot"
        @remove="ask.clearSnapshot()"
      />
      <div class="ask-bottom">
        <button
          id="stopGenerationButton"
          class="stop-generation-button"
          type="button"
          :hidden="!ask.generating"
          :aria-label="ASK_COPY.stopAria"
          data-testid="ask-stop"
          @click="ask.stopGeneration()"
        >{{ ASK_COPY.stop }}</button>
        <button type="submit" :disabled="ask.generating" :aria-label="ASK_COPY.submitAria" data-testid="ask-submit">
          <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-arrow-up"/></svg>
        </button>
      </div>
    </form>
    <div class="privacy-note"><span aria-hidden="true">⌁</span> {{ ASK_COPY.privacyNote }}</div>
  </section>
</template>

<style src="./ask-panel.css"></style>
