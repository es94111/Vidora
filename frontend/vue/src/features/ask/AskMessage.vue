<script setup lang="ts">
/**
 * AskMessage — one chat row (W10, §5.1 MessageList; app.ts:3593-3701
 * `addChatMessage` / `updateChatContext` / `addPendingMessage`).
 *
 * Rendering rules kept verbatim:
 * - the answer keeps its Markdown, copy round-trips it (app.ts:3612-3615);
 * - the turn shows the frame it carried and nothing else — times, modes and
 *   revisions stay out of the visible text (app.ts:3580-3584);
 * - only a captured data image renders as a thumbnail (Q11, app.ts:3586);
 * - the model name stays, token counts never render (V03, app.ts:3534-3537);
 * - waiting shows animated dots only — no text (V03/§1.4.9).
 */
import { computed, onBeforeUnmount, ref } from "vue";
import { useAskStore } from "../../stores/ask";
import { formatTime } from "../../core/format";
import { safeLinkTarget } from "../reading/readingMarkdown";
import AskAnswerBody from "./AskAnswerBody.vue";
import { ASK_COPY } from "./askCopy";
import type { AskMessageView } from "./types";

const props = defineProps<{ message: AskMessageView }>();
const ask = useAskStore();

const copied = ref(false);
let copiedTimer: ReturnType<typeof setTimeout> | null = null;

onBeforeUnmount(() => {
  if (copiedTimer) clearTimeout(copiedTimer);
});

/** app.ts:3658 — `${formatTime(start_ms)} · ${translated_text || source_text}`. */
function sourceLabel(startMs: number, translated: string, source: string): string {
  return `${formatTime(startMs)} · ${translated || source}`;
}

/** Q11: only an absolute http(s) address becomes a clickable source (app.ts:3941-3946). */
const webLinks = computed(() =>
  props.message.webSources.map((item) => ({ title: item.title, href: safeLinkTarget(item.url) })));

async function copy(): Promise<void> {
  const ok = await ask.copyMessage(props.message);
  if (!ok) return;
  // app.ts:3552-3555 — the button says 已複製, then returns to 複製.
  copied.value = true;
  if (copiedTimer) clearTimeout(copiedTimer);
  copiedTimer = setTimeout(() => {
    copied.value = false;
  }, 1500);
}
</script>

<template>
  <div
    class="chat-message"
    :class="[message.role, { pending: message.pending }]"
    :data-message-id="message.id"
    data-testid="chat-message"
  >
    <template v-if="message.pending">
      <!-- V03/§1.4.9: waiting is the existing dot animation and nothing else. -->
      <span class="ask-typing" aria-hidden="true" data-testid="ask-typing"><span></span><span></span><span></span></span>
    </template>
    <template v-else>
      <AskAnswerBody
        v-if="message.role === 'assistant'"
        :content="message.content"
        :duration-ms="ask.durationMs"
      />
      <template v-else>{{ message.content }}</template>
      <button
        v-if="message.role === 'assistant'"
        type="button"
        class="chat-copy-button"
        :aria-label="ASK_COPY.copyAria"
        @click="copy"
      >{{ copied ? ASK_COPY.copied : ASK_COPY.copy }}</button>
      <div v-if="message.context.frameThumbnail" class="chat-context-content">
        <img class="chat-frame-thumbnail" :src="message.context.frameThumbnail" :alt="ASK_COPY.frameAlt">
      </div>
      <div v-if="message.notice" class="chat-notice">{{ message.notice }}</div>
      <button
        v-if="message.retryQuestion"
        type="button"
        class="chat-retry-button"
        data-testid="chat-retry"
        @click="ask.ask(message.retryQuestion)"
      >{{ ASK_COPY.retry }}</button>
      <div v-if="message.sources.length" class="source-list">
        <span class="source-list-label">{{ ASK_COPY.sourcesLabel }}</span>
        <button
          v-for="(source, index) in message.sources"
          :key="index"
          type="button"
          class="source-link"
          data-testid="chat-source"
          @click="ask.seekToMs(source.startMs)"
        >{{ sourceLabel(source.startMs, source.translatedText, source.sourceText) }}</button>
      </div>
      <div v-if="webLinks.length" class="source-list web-source-list">
        <span class="source-list-label">{{ ASK_COPY.webSourcesLabel }}</span>
        <template v-for="(link, index) in webLinks" :key="index">
          <a
            v-if="link.href"
            class="source-link"
            :href="link.href"
            target="_blank"
            rel="noopener noreferrer"
            data-testid="chat-web-source"
          >{{ link.title }}</a>
          <!-- A javascript:/data: address stays visible text (Q11). -->
          <span v-else class="source-link" data-testid="chat-web-source-unsafe">{{ link.title }}</span>
        </template>
      </div>
      <div v-if="message.modelId" class="chat-usage" data-testid="chat-model">{{ message.modelId }}</div>
    </template>
  </div>
</template>
