<script setup lang="ts">
/** 工作區圖示。名稱對應 IconSprite 裡的 `i-<名稱>`；一律是裝飾，文字或 aria-label 由外層提供。 */
defineProps<{ name: string }>();
</script>

<template>
  <svg class="icon" aria-hidden="true" focusable="false"><use :href="`#i-${name}`"/></svg>
</template>
