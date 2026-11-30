<script setup lang="ts">
import BaseDialog from "./BaseDialog.vue";

defineOptions({ inheritAttrs: false });
defineProps<{ open: boolean; loading?: boolean }>();
const emit = defineEmits<{ close: []; "request-close": []; "dismiss-pointerdown": [event: PointerEvent] }>();

function close(): void {
  emit("close");
  emit("request-close");
}
</script>

<template>
  <BaseDialog
    :open="open"
    :label="loading ? '功能載入中' : '功能載入失敗'"
    @dismiss-pointerdown="emit('dismiss-pointerdown', $event)"
    @request-close="close"
  >
    <p v-if="!loading" role="alert">請重新整理頁面後再試。</p>
  </BaseDialog>
</template>
