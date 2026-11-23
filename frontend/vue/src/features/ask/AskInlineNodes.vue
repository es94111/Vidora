<script setup lang="ts">
/**
 * Inline run of an answer line (W10, Q02/Q11) — renders the controlled
 * AskInlineNode model with text interpolation and a MathML component, and turns
 * in-text moments into seek buttons (app.ts:3968-3982 `appendTimestampNode`).
 */
import { useAskStore } from "../../stores/ask";
import { timestampAriaLabel, timestampTitle } from "./askCopy";
import type { AskInlineNode } from "./askAnswer";
import AskMath from "./AskMath.vue";

const props = defineProps<{ nodes: readonly AskInlineNode[] }>();
const ask = useAskStore();

/** A single newline inside a paragraph is a line break (app.ts:4077-4080). */
function textPieces(text: string): string[] {
  return text.split("\n");
}
</script>

<template>
  <template v-for="(node, index) in props.nodes" :key="index">
    <template v-if="node.kind === 'text'">
      <template v-for="(piece, pieceIndex) in textPieces(node.text)" :key="`${index}-${pieceIndex}`">
        <br v-if="pieceIndex > 0">
        {{ piece }}
      </template>
    </template>
    <AskMath v-else-if="node.kind === 'math'" :tex="node.tex" :source="node.text" />
    <button
      v-else-if="node.kind === 'timestamp'"
      type="button"
      class="inline-timestamp"
      :title="timestampTitle(node.ms)"
      :aria-label="timestampAriaLabel(node.text)"
      @click="ask.seekToMs(node.ms)"
    >{{ node.text }}</button>
    <a v-else-if="node.kind === 'link'" :href="node.href" target="_blank" rel="noopener noreferrer">{{ node.text }}</a>
    <!-- Code keeps its text as it is: a timestamp inside code is not a moment. -->
    <code v-else-if="node.kind === 'code'">{{ node.text }}</code>
    <strong v-else-if="node.kind === 'strong'">{{ node.text }}</strong>
    <em v-else>{{ node.text }}</em>
  </template>
</template>
