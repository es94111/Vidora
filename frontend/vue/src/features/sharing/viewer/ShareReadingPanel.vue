<script setup lang="ts">
/**
 * ShareReadingPanel — read-only 摘要／閱讀產物 panel (capability-gated).
 *
 * The share API publishes reading products only when the share carries them
 * (`view.reading`); with the current Go share routes no such capability is
 * advertised, so this panel stays closed until one is — the capability flag
 * is the authorization source and the backend still rejects direct calls
 * (S08/X24). Display semantics reuse the W09 reading display layer verbatim
 * (kind order, Markdown subset, staleness note); there is no generate/edit/
 * export entry here — viewers are read-only.
 */
import { computed, ref } from "vue";
import type { ReadingInfo } from "../../../api/types";
import { parseReadingBlocks, type InlineNode } from "../../reading/readingMarkdown";
import { readingKindUsesMarkdown, readingStatusText, READING_KINDS } from "../../reading/readingDocs";

const props = defineProps<{ reading: ReadingInfo | null; visible?: boolean }>();
const activeKind = ref("");

const availableKinds = computed(() => {
  const reading = props.reading;
  if (!reading) return new Map<string, string>();
  const titles = new Map<string, string>();
  for (const document of reading.documents) {
    if (document.available) titles.set(document.kind, document.title || document.kind);
  }
  return titles;
});

const visibleKinds = computed(() =>
  READING_KINDS.filter((kind) => availableKinds.value.has(kind)));

/** app.ts:4235-4240 — the active tab falls back to the first available one. */
const currentKind = computed(() => {
  const kinds = visibleKinds.value;
  if (!kinds.length) return "";
  return kinds.some((kind) => kind === activeKind.value) ? activeKind.value : kinds[0];
});

const currentTitle = computed(() => availableKinds.value.get(currentKind.value) ?? currentKind.value);

const currentBody = computed(() =>
  props.reading?.documents.find((item) => item.kind === currentKind.value)?.body ?? "");

const blocks = computed(() =>
  parseReadingBlocks(currentBody.value, readingKindUsesMarkdown(currentKind.value)));

const statusNote = computed(() => readingStatusText(props.reading));

function pieces(node: InlineNode): string[] {
  return node.kind === "text" ? node.text.split("\n") : [node.text];
}
</script>

<template>
  <section
    v-if="props.reading"
    class="assistant-card card share-reading-panel"
    :hidden="props.visible === false"
    role="tabpanel"
    data-testid="share-reading-panel"
  >
    <div class="assistant-heading">
      <h2>{{ currentTitle }}</h2>
    </div>
    <p v-if="statusNote" class="chat-notice" role="status" data-testid="share-reading-status">{{ statusNote }}</p>
    <div class="dock-tabs" role="tablist" aria-label="閱讀分類">
      <button
        v-for="kind in visibleKinds"
        :key="kind"
        type="button"
        role="tab"
        :aria-selected="kind === currentKind ? 'true' : 'false'"
        data-testid="share-reading-tab"
        @click="activeKind = kind"
      >{{ availableKinds.get(kind) ?? kind }}</button>
    </div>
    <div class="chat-messages" data-testid="share-reading-body">
      <template v-for="(block, index) in blocks" :key="index">
        <pre v-if="block.kind === 'code'"><code>{{ block.body }}</code></pre>
        <hr v-else-if="block.kind === 'rule'">
        <component :is="`h${block.level}`" v-else-if="block.kind === 'heading'">
          <template v-for="(node, nodeIndex) in block.inline" :key="nodeIndex"><template v-for="(piece, pieceIndex) in pieces(node)" :key="`${nodeIndex}-${pieceIndex}`"><br v-if="pieceIndex > 0"><template v-else>{{ piece }}</template></template></template>
        </component>
        <blockquote v-else-if="block.kind === 'quote'">
          <template v-for="(node, nodeIndex) in block.inline" :key="nodeIndex"><template v-for="(piece, pieceIndex) in pieces(node)" :key="`${nodeIndex}-${pieceIndex}`"><br v-if="pieceIndex > 0"><template v-else>{{ piece }}</template></template></template>
        </blockquote>
        <component :is="block.ordered ? 'ol' : 'ul'" v-else-if="block.kind === 'list'">
          <li v-for="(item, itemIndex) in block.items" :key="itemIndex">
            <template v-for="(node, nodeIndex) in item" :key="nodeIndex"><template v-for="(piece, pieceIndex) in pieces(node)" :key="`${nodeIndex}-${pieceIndex}`"><br v-if="pieceIndex > 0"><template v-else>{{ piece }}</template></template></template>
          </li>
        </component>
        <p v-else>
          <template v-for="(node, nodeIndex) in block.inline" :key="nodeIndex"><template v-for="(piece, pieceIndex) in pieces(node)" :key="`${nodeIndex}-${pieceIndex}`"><br v-if="pieceIndex > 0"><template v-else>{{ piece }}</template></template></template>
        </p>
      </template>
    </div>
  </section>
</template>
