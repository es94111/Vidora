<script setup lang="ts">
/**
 * AskAnswerBody — the safe answer renderer (W10, Q02/Q11).
 *
 * Structural port of app.ts `renderReadingInto(body, content, true,
 * { timestamps: true })` (app.ts:3597-3612, :4094-4188): the same Markdown
 * subset (fenced code, h3+ headings, rules, quotes, lists, paragraphs).
 * Formula nodes are rendered separately as MathML.
 */
import { computed } from "vue";
import { parseAnswerBlocks } from "./askAnswer";
import AskInlineNodes from "./AskInlineNodes.vue";
import AskMath from "./AskMath.vue";

const props = defineProps<{
  content: string;
  /** Used to keep moment buttons inside the video (app.ts:3958-3961). */
  durationMs: number;
}>();

const blocks = computed(() => parseAnswerBlocks(props.content, props.durationMs));
</script>

<template>
  <div class="chat-answer" data-testid="ask-answer">
    <template v-for="(block, index) in blocks" :key="index">
      <pre v-if="block.kind === 'code'"><code :class="block.language ? `language-${block.language}` : undefined">{{ block.body }}</code></pre>
      <AskMath v-else-if="block.kind === 'math'" :tex="block.tex" :source="block.text" display />
      <hr v-else-if="block.kind === 'rule'">
      <component :is="`h${block.level}`" v-else-if="block.kind === 'heading'">
        <AskInlineNodes :nodes="block.inline" />
      </component>
      <blockquote v-else-if="block.kind === 'quote'"><AskInlineNodes :nodes="block.inline" /></blockquote>
      <component
        :is="block.ordered ? 'ol' : 'ul'"
        v-else-if="block.kind === 'list'"
      >
        <li
          v-for="(item, itemIndex) in block.items"
          :key="itemIndex"
          :style="{ '--list-indent': String(block.indent) }"
        ><AskInlineNodes :nodes="item" /></li>
      </component>
      <p v-else><AskInlineNodes :nodes="block.inline" /></p>
    </template>
  </div>
</template>
