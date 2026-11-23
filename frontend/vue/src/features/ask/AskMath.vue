<script setup lang="ts">
import { ref, watchPostEffect } from "vue";

const props = defineProps<{ tex: string; source: string; display?: boolean }>();
const target = ref<HTMLElement>();

watchPostEffect((onCleanup) => {
  const element = target.value;
  const { tex, source, display } = props;
  if (!element) return;
  element.textContent = source;
  if (typeof MathMLElement === "undefined") return;

  let current = true;
  onCleanup(() => { current = false; });
  async function typeset(element: HTMLElement) {
    try {
      const { default: katex } = await import("katex");
      if (!current) return;
      katex.render(tex, element, {
        output: "mathml",
        displayMode: display,
        trust: false,
        throwOnError: true,
        maxSize: 20,
      });
    } catch {
      if (current) element.textContent = source;
    }
  }
  void typeset(element);
});
</script>

<template>
  <div v-if="display" ref="target" class="ask-math ask-math--display" tabindex="0"></div>
  <span v-else ref="target" class="ask-math"></span>
</template>

<style scoped>
.ask-math {
  white-space: pre-wrap;
  max-inline-size: 100%;
  overflow-x: auto;
}

span.ask-math {
  display: inline-block;
  vertical-align: middle;
}

.ask-math--display {
  margin-block: 0.6em;
  padding-block: 0.2em;
}

.ask-math--display :deep(.katex) {
  display: block;
  inline-size: max-content;
  min-inline-size: 100%;
}
</style>
