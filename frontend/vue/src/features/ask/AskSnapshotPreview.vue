<script setup lang="ts">
/**
 * AskSnapshotPreview — the pinned frame attachment (W10, X22/Q06,
 * index.html:313-316).
 *
 * Shows the captured image exactly as taken; removing it drops only the
 * picture — the fixed moment survives on its own (app.ts:4343-4348), and the
 * 「跟隨播放」 release lives in the panel's time badge (app.ts:4365-4371).
 */
import { ASK_COPY } from "./askCopy";
import type { AskFrameSnapshot } from "./types";

defineProps<{ snapshot: AskFrameSnapshot }>();
const emit = defineEmits<{ remove: [] }>();
</script>

<template>
  <div class="ask-frame-attachment" data-testid="ask-frame-attachment">
    <img class="ask-frame-preview" :src="snapshot.dataUrl" :alt="ASK_COPY.framePreviewAlt">
    <button
      type="button"
      :aria-label="ASK_COPY.removeFrameAria"
      :title="ASK_COPY.removeFrameAria"
      data-testid="remove-frame-button"
      @click="emit('remove')"
    >
      <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-x"/></svg>
    </button>
  </div>
</template>
