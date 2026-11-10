<script setup lang="ts">
/**
 * ShareCaptionBar — share.html:130-140 (the viewer caption mode/format bar,
 * S10/X26).
 *
 * Mode segments (無/中文/雙語) and the VTT/ASS presentation toggle are the
 * viewer's own display preferences; changes go through the X26-scoped
 * preference store (per share×video) and never touch the owner's data
 * (share.ts:802-811). The owner's *content* editor is intentionally not part
 * of this page — this bar only switches presentation.
 */
import type { CaptionPreferenceStore } from "./captionPreferences";
import { SHARE_VIEWER_COPY } from "./viewerCopy";

const props = defineProps<{
  prefs: CaptionPreferenceStore;
  visible: boolean;
}>();
const emit = defineEmits<{
  "mode-change": [mode: string];
  "format-change": [format: string];
}>();

const MODES: readonly { value: string; label: string }[] = [
  { value: "none", label: SHARE_VIEWER_COPY.captionNone },
  { value: "translated", label: SHARE_VIEWER_COPY.captionTranslated },
  { value: "bilingual", label: SHARE_VIEWER_COPY.captionBilingual },
];

function selectMode(mode: string): void {
  emit("mode-change", mode);
}

function toggleFormat(): void {
  emit("format-change", props.prefs.format() === "ass" ? "vtt" : "ass");
}
</script>

<template>
  <div class="caption-bar" :hidden="!props.visible" data-testid="share-caption-bar">
    <span class="caption-bar-label">{{ SHARE_VIEWER_COPY.captionModeLabel }}</span>
    <div class="caption-mode-segments" role="group" :aria-label="SHARE_VIEWER_COPY.captionModeLabel">
      <button
        v-for="mode in MODES"
        :key="mode.value"
        class="caption-mode-button"
        type="button"
        :data-share-caption-mode="mode.value"
        :aria-pressed="props.prefs.mode() === mode.value ? 'true' : 'false'"
        data-testid="share-caption-mode"
        @click="selectMode(mode.value)"
      >{{ mode.label }}</button>
    </div>
    <button
      class="chip-button format-button"
      type="button"
      :title="SHARE_VIEWER_COPY.captionFormatTitle"
      data-testid="share-caption-format"
      @click="toggleFormat()"
    >{{ props.prefs.format().toUpperCase() }}</button>
  </div>
</template>
