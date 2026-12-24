<script setup lang="ts">
import { computed, ref, watch } from "vue";
import {
  CAPTION_EXPORT_LANGUAGE_OPTIONS,
  captionExportLanguage,
  captionsExportFilename,
  captionsExportPath,
  triggerDownload,
  videoBundlePath,
  type BundleKind,
  type CaptionExportLanguage,
} from "./download";

const props = defineProps<{ videoId: string; defaultLanguage: CaptionExportLanguage; chineseOnly?: boolean }>();
const language = ref<CaptionExportLanguage>(props.defaultLanguage);
const format = ref("vtt");
const bundleKind = ref<BundleKind>("all");
const bundleHref = computed(() => videoBundlePath(props.videoId, bundleKind.value));
const formats = [
  { value: "vtt", label: "WebVTT" },
  { value: "srt", label: "SRT" },
  { value: "ass", label: "ASS" },
  { value: "json", label: "JSON" },
];

watch(() => props.defaultLanguage, (value) => { language.value = value; });
watch(() => props.videoId, () => {
  language.value = props.defaultLanguage;
  format.value = "vtt";
  bundleKind.value = "all";
});

function downloadCaptions(): void {
  if (!props.videoId) return;
  const outputLanguage = captionExportLanguage(language.value, props.defaultLanguage);
  triggerDownload(
    captionsExportPath(props.videoId, format.value, outputLanguage),
    captionsExportFilename(outputLanguage, format.value),
  );
}
</script>

<template>
  <div v-if="videoId" class="video-download-options">
    <a class="outline-button" :href="videoBundlePath(videoId, 'captions')" data-testid="download-caption-zip">下載全部字幕（ZIP）</a>
    <span class="caption-zip-description">{{ chineseOnly ? "包含" : "原文、中文、雙語各含" }} SRT、VTT、ASS，另附可回匯的 JSON。</span>
    <details>
      <summary>另存單一字幕檔</summary>
      <form class="video-download-row" aria-label="匯出字幕" @submit.prevent="downloadCaptions">
        <label v-if="!chineseOnly">輸出語言
          <select v-model="language" data-testid="export-language-select">
            <option v-for="option in CAPTION_EXPORT_LANGUAGE_OPTIONS" :key="option.value" :value="option.value">{{ option.label }}</option>
          </select>
        </label>
        <label>字幕格式
          <select v-model="format" data-testid="export-format-select">
            <option v-for="option in formats" :key="option.value" :value="option.value">{{ option.label }}</option>
          </select>
        </label>
        <button class="outline-button" type="submit">下載單檔</button>
      </form>
    </details>
    <div class="video-download-row">
      <label>資料包內容
        <select v-model="bundleKind" data-testid="bundle-kind-select">
          <option value="all">摘要、簡介、逐字稿與字幕</option>
          <option value="text">僅文字</option>
          <option value="captions">僅字幕</option>
        </select>
      </label>
      <a class="outline-button" :href="bundleHref" data-testid="download-bundle">下載 ZIP</a>
    </div>
  </div>
</template>

<style scoped>
.video-download-options {
  display: grid;
  gap: var(--sp-3);
  padding: var(--sp-3);
  border: 1px solid var(--line);
  border-radius: var(--r-md);
  background: var(--sunken);
}

.caption-zip-description, .video-download-options summary {
  font-size: var(--fs-13);
  color: var(--text-2);
}

.video-download-options summary {
  cursor: pointer;
  margin-bottom: var(--sp-2);
}

.video-download-row {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--sp-2);
}

.video-download-row label {
  display: grid;
  gap: var(--sp-1);
  flex: 1 1 100px;
  min-width: 0;
  color: var(--text-2);
  font-size: var(--fs-13);
}

.video-download-row select {
  width: 100%;
  min-width: 0;
}

.video-download-options .outline-button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: var(--h-control);
  text-decoration: none;
}

@media (pointer: coarse), (max-width: 720px) {
  .video-download-options summary,
  .video-download-row select,
  .video-download-options .outline-button {
    min-height: 44px;
  }
}
</style>
