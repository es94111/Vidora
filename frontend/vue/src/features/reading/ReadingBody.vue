<script setup lang="ts">
/** 把閱讀文件的 Markdown 子集排成段落；閱讀面板與學習面板的摘要共用。 */
import { computed } from "vue";
import { parseReadingBlocks, type InlineNode } from "./readingMarkdown";

const props = defineProps<{ body: string; markdown: boolean }>();
const blocks = computed(() => parseReadingBlocks(props.body, props.markdown));

function inlinePieces(node: InlineNode): string[] {
  return node.kind === "text" ? node.text.split("\n") : [node.text];
}
</script>

<template>
  <template v-for="(block, index) in blocks" :key="index">
    <pre v-if="block.kind === 'code'"><code :class="block.language ? `language-${block.language}` : undefined">{{ block.body }}</code></pre>
    <hr v-else-if="block.kind === 'rule'">
    <component
      :is="`h${block.level}`"
      v-else-if="block.kind === 'heading'"
    ><template v-for="(node, nodeIndex) in block.inline" :key="nodeIndex"><a v-if="node.kind === 'link'" :href="node.href" target="_blank" rel="noopener noreferrer">{{ node.text }}</a><code v-else-if="node.kind === 'code'">{{ node.text }}</code><strong v-else-if="node.kind === 'strong'">{{ node.text }}</strong><em v-else-if="node.kind === 'em'">{{ node.text }}</em><template v-else>{{ node.text }}</template></template></component>
    <blockquote v-else-if="block.kind === 'quote'"><template v-for="(node, nodeIndex) in block.inline" :key="nodeIndex">{{ node.text }}</template></blockquote>
    <component
      :is="block.ordered ? 'ol' : 'ul'"
      v-else-if="block.kind === 'list'"
    >
      <li v-for="(item, itemIndex) in block.items" :key="itemIndex" :style="{ '--list-indent': String(block.indent) }">
        <template v-for="(node, nodeIndex) in item" :key="nodeIndex"><a v-if="node.kind === 'link'" :href="node.href" target="_blank" rel="noopener noreferrer">{{ node.text }}</a><code v-else-if="node.kind === 'code'">{{ node.text }}</code><strong v-else-if="node.kind === 'strong'">{{ node.text }}</strong><em v-else-if="node.kind === 'em'">{{ node.text }}</em><template v-else>{{ node.text }}</template></template>
      </li>
    </component>
    <p v-else>
      <template v-for="(node, nodeIndex) in block.inline" :key="nodeIndex"><template v-for="(piece, pieceIndex) in inlinePieces(node)" :key="`${nodeIndex}-${pieceIndex}`"><br v-if="pieceIndex > 0"><a v-if="node.kind === 'link'" :href="node.href" target="_blank" rel="noopener noreferrer">{{ piece }}</a><code v-else-if="node.kind === 'code'">{{ piece }}</code><strong v-else-if="node.kind === 'strong'">{{ piece }}</strong><em v-else-if="node.kind === 'em'">{{ piece }}</em><template v-else>{{ piece }}</template></template></template>
    </p>
  </template>
</template>
