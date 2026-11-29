<script setup lang="ts">
import BaseDialog from "./BaseDialog.vue";

defineOptions({ inheritAttrs: false });
defineProps<{ open: boolean }>();
const emit = defineEmits<{ close: []; "request-close": [] }>();

function close(): void {
  emit("close");
  emit("request-close");
}
</script>

<template>
  <BaseDialog :open="open" label="功能載入失敗" @request-close="close">
    <p role="alert">請重新整理頁面後再試。</p>
  </BaseDialog>
</template>
