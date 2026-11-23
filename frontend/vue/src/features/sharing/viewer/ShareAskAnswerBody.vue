<script setup lang="ts">
/**
 * ShareAskAnswerBody — viewer-side answer renderer (share.ts:1513-1610
 * `renderAnswerBlocks`, Q02/Q11).
 *
 * Same controlled block model as the W10 panel (askAnswer.ts): fenced code,
 * h3+ headings, rules, quotes, lists, paragraphs, and MathML formulas.
 * Moment buttons inside the answer
 * jump through the shared player seam.
 */
import { computed } from "vue";
import { parseAnswerBlocks } from "../../ask/askAnswer";
import AskMath from "../../ask/AskMath.vue";
import ShareAskInlineNodes from "./ShareAskInlineNodes.vue";

const props = defineProps<{ content: string; durationMs: number }>();
const emit = defineEmits<{ seek: [milliseconds: number] }>();

const blocks = computed(() => parseAnswerBlocks(props.content, props.durationMs));
</script>

<template>
  <div class="chat-answer share-ask-rich" data-testid="share-ask-answer">
    <template v-for="(block, index) in blocks" :key="index">
      <pre v-if="block.kind === 'code'"><code :class="block.language ? `language-${block.language}` : undefined">{{ block.body }}</code></pre>
      <AskMath v-else-if="block.kind === 'math'" :tex="block.tex" :source="block.text" display />
      <hr v-else-if="block.kind === 'rule'">
      <component :is="`h${block.level}`" v-else-if="block.kind === 'heading'">
        <ShareAskInlineNodes :nodes="block.inline" :duration-ms="props.durationMs" @seek="emit('seek', $event)" />
      </component>
      <blockquote v-else-if="block.kind === 'quote'"><ShareAskInlineNodes :nodes="block.inline" :duration-ms="props.durationMs" @seek="emit('seek', $event)" /></blockquote>
      <component :is="block.ordered ? 'ol' : 'ul'" v-else-if="block.kind === 'list'">
        <li
          v-for="(item, itemIndex) in block.items"
          :key="itemIndex"
          :style="{ '--list-indent': String(block.indent) }"
        ><ShareAskInlineNodes :nodes="item" :duration-ms="props.durationMs" @seek="emit('seek', $event)" /></li>
      </component>
      <p v-else><ShareAskInlineNodes :nodes="block.inline" :duration-ms="props.durationMs" @seek="emit('seek', $event)" /></p>
    </template>
  </div>
</template>
