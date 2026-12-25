<script setup lang="ts">
/**
 * ShareAskMessage — one viewer chat row (share.ts:1793-1853 `appendAskMessage`).
 *
 * Legacy rendering rules verbatim:
 * - waiting shows the dot animation only — never text (V03/§1.4.9);
 * - the answer keeps its Markdown and the model name; usage counts never
 *   render (V03, share.ts:1845-1849);
 * - sources are seek buttons labelled `${time} · ${text}` and web sources
 *   only become links for absolute http(s) targets (Q11, share.ts:1702-1705).
 */
import { computed } from "vue";
import { safeLinkTarget } from "../../reading/readingMarkdown";
import { shareAskModelLine } from "../types";
import type { ShareAskTurnView } from "./shareAskState";
import ShareAskAnswerBody from "./ShareAskAnswerBody.vue";
import { listDurationLabel, SHARE_VIEWER_COPY } from "./viewerCopy";

const props = defineProps<{ turn: ShareAskTurnView; durationMs: number }>();
const emit = defineEmits<{
  seek: [milliseconds: number];
  copy: [turn: ShareAskTurnView];
}>();

const roleLabel = computed(() => {
  if (props.turn.role === "user") return SHARE_VIEWER_COPY.askRoleUser;
  return props.turn.pending ? SHARE_VIEWER_COPY.askRolePending : SHARE_VIEWER_COPY.askRoleAssistant;
});

const sourceRows = computed(() =>
  props.turn.sources.slice(0, 8).map((source) => {
    const startMs = Math.max(0, Number(source.startMs) || 0);
    const text = String(source.translatedText || source.sourceText || "").replace(/\s+/g, " ").trim().slice(0, 110);
    return { startMs, label: `${listDurationLabel(startMs)} · ${text || SHARE_VIEWER_COPY.askSourceFallback}` };
  }));

const webLinks = computed(() =>
  props.turn.webSources.slice(0, 8).flatMap((source) => {
    const target = safeLinkTarget(source.url);
    if (!target) return [];
    return [{ href: target, title: String(source.title || target).replace(/\s+/g, " ").trim().slice(0, 120) }];
  }));

const modelLine = computed(() => shareAskModelLine(props.turn.metadata));
</script>

<template>
  <div
    class="chat-message"
    :class="[turn.role, { pending: turn.pending }]"
    data-testid="share-chat-message"
  >
    <span class="sr-only">{{ roleLabel }}</span>
    <template v-if="turn.pending">
      <!-- V03/§1.4.9: waiting is the dot animation and nothing else. -->
      <span class="ask-typing" aria-hidden="true" data-testid="share-ask-typing"><span></span><span></span><span></span></span>
    </template>
    <template v-else>
      <template v-if="turn.role === 'user'">
        <div class="chat-bubble share-ask-text">
          <figure v-if="turn.frameDataUrl" class="share-ask-frame">
            <img class="share-ask-frame-image" :src="turn.frameDataUrl" :alt="SHARE_VIEWER_COPY.askFramePreviewAria">
            <figcaption class="ask-frame-caption">{{ SHARE_VIEWER_COPY.askFramePreviewAria }}</figcaption>
          </figure>
          <div>{{ turn.content }}</div>
        </div>
      </template>
      <template v-else>
        <ShareAskAnswerBody :content="turn.content" :duration-ms="durationMs" @seek="emit('seek', $event)" />
        <button
          type="button"
          class="chat-copy-button"
          :aria-label="SHARE_VIEWER_COPY.askCopyAria"
          data-testid="share-ask-copy"
          @click="emit('copy', turn)"
        >{{ SHARE_VIEWER_COPY.askCopy }}</button>
        <div v-if="sourceRows.length" class="source-list">
          <span class="source-list-label">{{ SHARE_VIEWER_COPY.askSourcesLabel }}</span>
          <button
            v-for="row in sourceRows"
            :key="row.startMs"
            type="button"
            class="source-link"
            data-testid="share-ask-source"
            @click="emit('seek', row.startMs)"
          >{{ row.label }}</button>
        </div>
        <div v-if="webLinks.length" class="source-list web-source-list">
          <span class="source-list-label">{{ SHARE_VIEWER_COPY.askWebSourcesLabel }}</span>
          <a
            v-for="link in webLinks"
            :key="link.href"
            class="source-link"
            :href="link.href"
            target="_blank"
            rel="noopener noreferrer"
            data-testid="share-ask-web-source"
          >{{ link.title }}</a>
        </div>
        <div v-if="modelLine" class="chat-usage" data-testid="share-ask-model">{{ modelLine }}</div>
      </template>
    </template>
  </div>
</template>
