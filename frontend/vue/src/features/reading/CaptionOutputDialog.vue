<script setup lang="ts">
/**
 * CaptionOutputDialog — 內嵌字幕副本／背景輸出字幕影片（W09, C11）.
 *
 * DOM/copy mirror `#captionOutputDialog` (index.html:523-540) and
 * app.ts:5582-5669. C11 contract:
 * - the language menu offers 原文／中文／雙語 and its *default* is the layout
 *   language (app.ts:5587-5589) — changing the playback preference
 *   (caption_mode) never changes this output default;
 * - the format menu only lists formats the container can hold (MKV →
 *   SRT/WebVTT/ASS; MP4/M4V/MOV → SRT) and the note explains any fallback;
 * - queuing is a background job (retryable from 處理工作, C11「快照可重試」)
 *   and a failed submit keeps the selections for another attempt.
 */
import { computed, ref, watch } from "vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { useReadingStore } from "../../stores/reading";
import {
  CAPTION_FORMAT_LABELS,
  CAPTION_LANGUAGE_LABELS,
  CAPTION_OUTPUT_MODES,
  captionFormatSupport,
  captionOutputNote,
  captionOutputQueuedNotice,
  captionOutputUnsupportedNotice,
  defaultOutputFormat,
} from "./readingDocs";

const props = defineProps<{
  open: boolean;
  mode: "embed" | "export";
}>();

const emit = defineEmits<{ close: [] }>();

const captions = useCaptionsStore();
const reading = useReadingStore();
const toast = useToast();

const language = ref("bilingual");
const format = ref("srt");
const busy = ref(false);

const modeCopy = computed(() => CAPTION_OUTPUT_MODES[props.mode]);
const support = computed(() => captionFormatSupport(reading.currentFilename()));

const note = computed(() => captionOutputNote(
  reading.currentFilename(),
  format.value,
  reading.outputCaptionMode(),
  props.mode,
));

watch(
  () => props.open,
  (open) => {
    if (!open) return;
    // app.ts:5591-5598 — defaults come from the layout language + container.
    language.value = reading.outputLanguageDefault();
    format.value = defaultOutputFormat(reading.currentFilename(), captions.settings.captionFormat);
    busy.value = false;
  },
  { immediate: true },
);

/** app.ts:5663-5668 `submitCaptionOutput` — one job, then close (X29). */
async function submit(): Promise<void> {
  if (busy.value) return;
  if (!support.value.formats.includes(format.value)) {
    toast.show("error", captionOutputUnsupportedNotice(support.value.formats));
    return;
  }
  busy.value = true;
  try {
    const queued = await reading.queueCaptionOutput(props.mode, format.value, language.value, support.value.formats);
    if (queued) {
      toast.show("success", captionOutputQueuedNotice(props.mode, language.value, format.value));
      emit("close");
    }
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <form class="batch-form caption-output-form" data-testid="caption-output-dialog" @submit.prevent="submit">
    <div class="batch-grid">
      <label v-if="!captions.chineseOnly" for="captionOutputLanguage">輸出語言
        <select id="captionOutputLanguage" v-model="language">
          <option value="original">{{ CAPTION_LANGUAGE_LABELS.original }}</option>
          <option value="translated">{{ CAPTION_LANGUAGE_LABELS.translated }}</option>
          <option value="bilingual">{{ CAPTION_LANGUAGE_LABELS.bilingual }}</option>
        </select>
      </label>
      <label for="captionOutputFormat">輸出格式
        <select id="captionOutputFormat" v-model="format" :disabled="!support.formats.length">
          <option v-for="value in support.formats" :key="value" :value="value">{{ CAPTION_FORMAT_LABELS[value] || value }}</option>
        </select>
      </label>
    </div>
    <p class="batch-status" data-testid="caption-output-note">{{ note }}</p>
    <div class="folder-dialog-actions">
      <button class="outline-button" type="button" @click="emit('close')">取消</button>
      <button class="primary-button" type="submit" :disabled="busy || !support.formats.length" data-testid="caption-output-submit">
        {{ modeCopy.submit }}
      </button>
    </div>
  </form>
</template>
