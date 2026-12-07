<script setup lang="ts">
import { ref, watch } from "vue";
import { mountReadingVoiceSettings } from "../../../../src/reading-voice-settings";
import BaseDialog from "../../components/BaseDialog.vue";

const props = defineProps<{ open: boolean }>();
const emit = defineEmits<{ "request-close": [] }>();
const container = ref<HTMLElement | null>(null);

watch([() => props.open, container], ([open, root], _, onCleanup) => {
  if (!open || !root) return;
  const controller = new AbortController();
  onCleanup(() => controller.abort());
  mountReadingVoiceSettings(root, controller.signal);
}, { flush: "post" });
</script>

<template>
  <BaseDialog :open="open" label="設定" @request-close="emit('request-close')">
    <div ref="container"></div>
  </BaseDialog>
</template>

<style src="../../../../../static/reading-voice-settings.css"></style>
