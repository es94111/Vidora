<script setup lang="ts">
/**
 * ShareAskInlineNodes — viewer-side inline answer runs (Q02/Q11).
 *
 * Renders the shared W10 parse model (features/ask/askAnswer.ts) without the
 * workspace ask store (X07): a moment inside the shared video becomes a seek
 * button through an emit, code/emphasis keep their text as text, and only an
 * absolute http(s) link is a link. Model text is never markup (no `v-html`).
 */
import type { AskInlineNode } from "../../ask/askAnswer";

const props = defineProps<{ nodes: readonly AskInlineNode[]; durationMs: number }>();
const emit = defineEmits<{ seek: [milliseconds: number] }>();
</script>

<template>
  <template v-for="(node, index) in props.nodes" :key="index">
    <template v-if="node.kind === 'text'">
      <template v-for="(piece, pieceIndex) in node.text.split('\n')" :key="`${index}-${pieceIndex}`">
        <br v-if="pieceIndex > 0">
        <template v-else>{{ piece }}</template>
      </template>
    </template>
    <button
      v-else-if="node.kind === 'timestamp'"
      type="button"
      class="share-ask-timestamp"
      :title="`跳到 ${node.text}`"
      :aria-label="`跳到影片的 ${node.text}`"
      data-testid="share-ask-timestamp"
      @click="emit('seek', node.ms)"
    >{{ node.text }}</button>
    <a v-else-if="node.kind === 'link'" :href="node.href" target="_blank" rel="noopener noreferrer">{{ node.text }}</a>
    <code v-else-if="node.kind === 'code'">{{ node.text }}</code>
    <strong v-else-if="node.kind === 'strong'">{{ node.text }}</strong>
    <em v-else>{{ node.text }}</em>
  </template>
</template>
