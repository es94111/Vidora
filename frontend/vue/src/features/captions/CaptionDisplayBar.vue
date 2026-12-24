<script setup lang="ts">
import { computed } from "vue";
import { CAPTION_FORMAT_BUTTON_TITLE, CAPTION_MODE_LABELS, CAPTION_MODE_OPTIONS, type CaptionModeOption } from "./captionSettings";

const props = withDefaults(defineProps<{
  mode: string;
  format: string;
  /** 中文影片只有一種字幕，沒有「雙語」可選。 */
  chineseOnly?: boolean;
  formatTitle?: string;
  styleExpanded?: boolean;
  styleControls?: string;
}>(), {
  formatTitle: CAPTION_FORMAT_BUTTON_TITLE,
  styleExpanded: undefined,
});

const emit = defineEmits<{
  "mode-change": [mode: CaptionModeOption];
  "format-change": [format: "vtt" | "ass"];
  "open-style": [event: MouseEvent];
}>();

const options = computed(() => CAPTION_MODE_OPTIONS.filter((option) => option !== "bilingual" || !props.chineseOnly));
</script>

<template>
  <div class="caption-bar caption-display-bar">
    <span class="caption-bar-label" aria-hidden="true">字幕</span>
    <div class="caption-mode-segments" role="group" aria-label="字幕顯示">
      <button
        v-for="option in options"
        :key="option"
        class="caption-mode-button"
        type="button"
        :data-caption-mode="option"
        :aria-pressed="mode === option"
        @click="emit('mode-change', option)"
      >{{ CAPTION_MODE_LABELS[option] }}</button>
    </div>
    <div class="caption-display-actions">
      <slot />
      <button
        class="chip-button format-button"
        type="button"
        :title="formatTitle"
        :aria-label="`${format.toUpperCase()}，${formatTitle}`"
        data-testid="caption-display-format"
        @click="emit('format-change', format === 'ass' ? 'vtt' : 'ass')"
      >{{ format.toUpperCase() }}</button>
      <button
        class="chip-button caption-style-button"
        type="button"
        :aria-haspopup="styleControls ? undefined : 'dialog'"
        :aria-expanded="styleExpanded"
        :aria-controls="styleControls"
        @click="emit('open-style', $event)"
      >字幕樣式</button>
    </div>
  </div>
</template>
