<script setup lang="ts">
/**
 * ReadingPanel — 摘要與逐字稿（W09, E09, C11）.
 *
 * DOM/copy mirror `#readingDialog` (index.html:423-431) and app.ts:4189-4275:
 * the title 「{片名}｜摘要與逐字稿」, the staleness note (E09 — content
 * generated on an older subtitle revision always says so, and invalid 完整總結
 * formats are excluded with their own line), 複製內容 / 生成摘要 actions, the
 * kind tabs (fixed order, unavailable ones disabled) and the rendered body.
 *
 * The download/export entries live here (C11): 下載／匯出字幕 uses the *layout*
 * language default (never the playback preference) and the 內嵌字幕副本／背景
 * 輸出字幕影片 menu opens CaptionOutputDialog with the language/format picks.
 */
import { computed, onMounted, ref, watch } from "vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { useReadingStore } from "../../stores/reading";
import { useSessionStore } from "../../stores/session";
import { useLibraryStore } from "../../stores/library";
import { videoTitleText } from "../library/labels";
import {
  CAPTION_EXPORT_LANGUAGE_OPTIONS,
  captionExportLanguage,
  captionsExportFilename,
  captionsExportPath,
  triggerDownload,
  videoBundlePath,
  type CaptionExportLanguage,
} from "../jobs/download";
import BaseDialog from "../../components/BaseDialog.vue";
import CaptionOutputDialog from "./CaptionOutputDialog.vue";
import { parseReadingBlocks, type InlineNode } from "./readingMarkdown";
import { READING_SPEECH_RATES, readingSpeechText, useReadingSpeech } from "./readingSpeech";
import {
  CAPTION_OUTPUT_MODES,
  READING_COPY,
  READING_KINDS,
  readingKindUsesMarkdown,
  readingTitle,
} from "./readingDocs";

const reading = useReadingStore();
const captions = useCaptionsStore();
const session = useSessionStore();
const library = useLibraryStore();
const toast = useToast();

const outputOpen = ref(false);
const outputMode = ref<"embed" | "export">("embed");

const title = computed(() => readingTitle(videoTitleText(library.currentVideo)));
const documentsByKind = computed(() => new Map(reading.documents.map((item) => [item.kind, item])));
/** app.ts:4241-4243 — only documents the server returned become tabs. */
const visibleKinds = computed(() => READING_KINDS.filter((kind) => documentsByKind.value.has(kind)));
const blocks = computed(() => parseReadingBlocks(
  reading.activeBody,
  readingKindUsesMarkdown(reading.activeKind),
));
const speechText = computed(() => readingSpeechText(
  reading.activeBody,
  readingKindUsesMarkdown(reading.activeKind),
));
const speechKind = computed(() => reading.activeKind);
const speechScope = computed(() => reading.videoId);
const {
  supported: speechSupported,
  voices: speechVoices,
  voiceURI: speechVoiceURI,
  rate: speechRate,
  state: speechState,
  textLanguage: speechTextLanguage,
  canSpeak: speechCanSpeak,
  isActive: speechActive,
  statusText: speechStatusText,
  start: startSpeech,
  pause: pauseSpeech,
  resume: resumeSpeech,
  stop: stopSpeech,
  setVoice: setSpeechVoice,
  setRate: setSpeechRate,
} = useReadingSpeech(speechText, speechKind, speechScope);

function onSpeechVoiceChange(event: Event): void {
  const target = event.target;
  if (target instanceof HTMLSelectElement) setSpeechVoice(target.value);
}

function onSpeechRateChange(event: Event): void {
  const target = event.target;
  if (target instanceof HTMLSelectElement) setSpeechRate(Number(target.value));
}

/** app.ts:4257-4262 — generate needs subtitles + the AI key. */
const canGenerate = computed(() =>
  Boolean(captions.segments.length && session.capabilities?.aiAvailable));
const generateTitle = computed(() =>
  session.capabilities?.aiAvailable ? READING_COPY.generateTitle : "請先設定 AI 服務金鑰（VIDORA_CHAT_API_KEY 或 OPENAI_API_KEY）");

function inlinePieces(node: InlineNode): string[] {
  return node.kind === "text" ? node.text.split("\n") : [node.text];
}

onMounted(() => {
  // Opening the panel reads the products; it never triggers AI (C12 sibling).
  void reading.loadReading();
});

// A video switch (implicit ones too — upload auto-open, hashchange) wipes the
// store on attach, so the open panel must repopulate itself, not go blank.
watch(() => reading.videoId, (videoId) => {
  if (videoId) void reading.loadReading();
});

function selectKind(kind: string): void {
  reading.selectKind(kind);
}

async function copyBody(): Promise<void> {
  await reading.copyActiveBody();
}

function generate(): void {
  void reading.generateReading().catch((cause: unknown) => {
    toast.show("error", cause instanceof Error ? cause.message : String(cause));
  });
}

/* ── downloads / exports (app.ts:3915-3923 + the W08 seam) ────────────── */

/**
 * W08 留白⑤: the 版面語言選單. The menu lands on the layout-language default
 * (`outputLanguageDefault` → `exportLanguageDefault`, app.ts:1105-1107) and
 * follows its changes; the playback preference never feeds it (C11).
 */
const exportLanguageDefault = computed(() => reading.outputLanguageDefault());
const exportLanguageChoice = ref<CaptionExportLanguage>("bilingual");
watch(exportLanguageDefault, (value) => {
  exportLanguageChoice.value = value;
}, { immediate: true });

function onExportLanguageChange(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  exportLanguageChoice.value = captionExportLanguage(target.value, exportLanguageDefault.value);
}

const EXPORT_FORMATS: ReadonlyArray<{ value: string; label: string }> = [
  { value: "vtt", label: "雙語 WebVTT" },
  { value: "srt", label: "雙語 SRT" },
  { value: "ass", label: "雙語 ASS" },
  { value: "json", label: "字幕 JSON" },
];

function downloadExport(format: string): void {
  const videoId = captions.videoId;
  if (!videoId) return;
  const language = exportLanguageChoice.value;
  triggerDownload(
    captionsExportPath(videoId, format, language),
    captionsExportFilename(language, format),
  );
}

function openOutput(mode: "embed" | "export"): void {
  const video = library.currentVideo;
  if (!video?.hasMedia) {
    toast.show("error", "請先上傳影片");
    return;
  }
  if (!captions.segments.length) {
    toast.show("error", "請先匯入或轉錄字幕");
    return;
  }
  outputMode.value = mode;
  outputOpen.value = true;
}

function bundleHref(kind: "all" | "text" | "captions"): string {
  return captions.videoId ? videoBundlePath(captions.videoId, kind) : "#";
}
</script>

<template>
  <section class="reading-panel" data-testid="reading-panel">
    <div class="reading-dialog-header">
      <div><h2 id="readingTitle">{{ title }}</h2></div>
    </div>
    <p v-if="reading.statusText" class="reading-status" data-testid="reading-status">{{ reading.statusText }}</p>
    <div class="reading-dialog-actions">
      <button class="outline-button" type="button" :disabled="!reading.activeBody" @click="copyBody">{{ READING_COPY.copy }}</button>
      <button class="small-primary" type="button" :disabled="!canGenerate" :title="generateTitle" data-testid="reading-generate" @click="generate">
        {{ READING_COPY.generate }}
      </button>
    </div>
    <section class="reading-speech" role="group" aria-label="語音朗讀" data-testid="reading-speech">
      <div class="reading-speech-toolbar">
        <div class="reading-speech-actions">
          <button
            class="small-primary"
            type="button"
            data-testid="reading-speech-toggle"
            :disabled="!speechCanSpeak"
            @click="speechState === 'speaking' ? pauseSpeech() : speechState === 'paused' ? resumeSpeech() : startSpeech()"
          >{{ speechState === "speaking" ? "暫停" : speechState === "paused" ? "繼續朗讀" : "開始朗讀" }}</button>
          <button class="outline-button" type="button" data-testid="reading-speech-stop" :disabled="!speechActive" @click="stopSpeech">停止</button>
        </div>
        <p class="reading-speech-status" role="status" aria-live="polite" data-testid="reading-speech-status">{{ speechStatusText }}</p>
      </div>
      <div v-if="speechSupported" class="reading-speech-options">
        <label class="reading-speech-option" for="readingSpeechVoice">
          <span>語音</span>
          <select id="readingSpeechVoice" data-testid="reading-speech-voice" :value="speechVoiceURI" :disabled="speechActive || !speechCanSpeak" @change="onSpeechVoiceChange">
            <option value="">自動（{{ speechTextLanguage }}）</option>
            <option v-for="voice in speechVoices" :key="voice.voiceURI" :value="voice.voiceURI">{{ voice.name }}（{{ voice.lang }}）</option>
          </select>
        </label>
        <label class="reading-speech-option" for="readingSpeechRate">
          <span>速度</span>
          <select id="readingSpeechRate" data-testid="reading-speech-rate" :value="speechRate" :disabled="speechActive || !speechCanSpeak" @change="onSpeechRateChange">
            <option v-for="value in READING_SPEECH_RATES" :key="value" :value="value">{{ value }}×</option>
          </select>
        </label>
      </div>
    </section>
    <nav class="reading-tabs" aria-label="摘要與逐字稿類型" role="tablist">
      <button
        v-for="kind in visibleKinds"
        :key="kind"
        type="button"
        class="reading-tab"
        :class="{ active: reading.activeKind === kind }"
        role="tab"
        :aria-selected="reading.activeKind === kind ? 'true' : 'false'"
        :disabled="!documentsByKind.get(kind)?.available"
        @click="selectKind(kind)"
      >{{ documentsByKind.get(kind)?.title || kind }}</button>
    </nav>
    <article class="reading-content" aria-live="polite" data-testid="reading-content">
      <p v-if="reading.loading">{{ READING_COPY.loading }}</p>
      <template v-else-if="!blocks.length">{{ READING_COPY.emptyBody }}</template>
      <template v-else>
        <template v-for="(block, index) in blocks" :key="index">
          <pre v-if="block.kind === 'code'"><code :class="block.language ? `language-${block.language}` : undefined">{{ block.body }}</code></pre>
          <hr v-else-if="block.kind === 'rule'">
          <component
            :is="`h${block.level}`"
            v-else-if="block.kind === 'heading'"
          ><template v-for="(node, nodeIndex) in block.inline" :key="nodeIndex"><a v-if="node.kind === 'link'" :href="node.href" target="_blank" rel="noopener noreferrer">{{ node.text }}</a><code v-else-if="node.kind === 'code'">{{ node.text }}</code><strong v-else-if="node.kind === 'strong'">{{ node.text }}</strong><em v-else-if="node.kind === 'em'">{{ node.text }}</em><template v-else>{{ node.text }}</template></template></component>
          <blockquote v-else-if="block.kind === 'quote'"><template v-for="(node, nodeIndex) in block.inline" :key="nodeIndex">{{ node.text }}</template></blockquote>
          <component
            :is="block.ordered ? 'ol' : 'ul'"
            v-else-if="block.kind === 'list'"
          >
            <li v-for="(item, itemIndex) in block.items" :key="itemIndex" :style="{ '--list-indent': String(block.indent) }">
              <template v-for="(node, nodeIndex) in item" :key="nodeIndex"><a v-if="node.kind === 'link'" :href="node.href" target="_blank" rel="noopener noreferrer">{{ node.text }}</a><code v-else-if="node.kind === 'code'">{{ node.text }}</code><strong v-else-if="node.kind === 'strong'">{{ node.text }}</strong><em v-else-if="node.kind === 'em'">{{ node.text }}</em><template v-else>{{ node.text }}</template></template>
            </li>
          </component>
          <p v-else>
            <template v-for="(node, nodeIndex) in block.inline" :key="nodeIndex"><template v-for="(piece, pieceIndex) in inlinePieces(node)" :key="`${nodeIndex}-${pieceIndex}`"><br v-if="pieceIndex > 0"><a v-if="node.kind === 'link'" :href="node.href" target="_blank" rel="noopener noreferrer">{{ piece }}</a><code v-else-if="node.kind === 'code'">{{ piece }}</code><strong v-else-if="node.kind === 'strong'">{{ piece }}</strong><em v-else-if="node.kind === 'em'">{{ piece }}</em><template v-else>{{ piece }}</template></template></template>
          </p>
        </template>
      </template>
    </article>

    <!-- 下載／匯出入口 (C11) -->
    <div class="reading-exports" role="group" aria-label="下載與匯出">
      <button class="text-button" type="button" data-testid="reading-export-menu-button">匯出字幕</button>
      <ul class="reading-export-menu" data-testid="reading-export-menu">
        <li class="reading-export-language">
          <label for="readingExportLanguageSelect">輸出語言
            <select
              id="readingExportLanguageSelect"
              data-testid="reading-export-language-select"
              :value="exportLanguageChoice"
              @change="onExportLanguageChange"
            >
              <option
                v-for="option in CAPTION_EXPORT_LANGUAGE_OPTIONS"
                :key="option.value"
                :value="option.value"
              >{{ option.label }}</option>
            </select>
          </label>
        </li>
        <li v-for="item in EXPORT_FORMATS" :key="item.value">
          <button class="text-button" type="button" :data-format="item.value" @click="downloadExport(item.value)">{{ item.label }}</button>
        </li>
      </ul>
      <button class="text-button" type="button" data-testid="open-caption-output-embed" @click="openOutput('embed')">
        {{ CAPTION_OUTPUT_MODES.embed.title }}
      </button>
      <button class="text-button" type="button" data-testid="open-caption-output-export" @click="openOutput('export')">
        {{ CAPTION_OUTPUT_MODES.export.title }}
      </button>
      <a class="text-button" :href="bundleHref('all')">下載摘要、簡介與逐字稿（含字幕）</a>
      <a class="text-button" :href="bundleHref('text')">只下載文字 ZIP</a>
      <a class="text-button" :href="bundleHref('captions')">只下載字幕 ZIP</a>
    </div>

    <BaseDialog :open="outputOpen" :label="CAPTION_OUTPUT_MODES[outputMode].title" @request-close="outputOpen = false">
      <CaptionOutputDialog :open="outputOpen" :mode="outputMode" @close="outputOpen = false" />
    </BaseDialog>
  </section>
</template>

<style scoped>
.reading-speech {
  display: grid;
  gap: var(--sp-2);
  margin: 0 0 var(--sp-3);
  padding: var(--sp-3);
  border: 1px solid var(--line);
  border-radius: var(--r-md);
  background: var(--panel);
}

.reading-speech-toolbar,
.reading-speech-actions {
  display: flex;
  align-items: center;
  gap: var(--sp-2);
}

.reading-speech-toolbar {
  justify-content: space-between;
}

.reading-speech-status {
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-13);
  line-height: 1.5;
}

.reading-speech-options {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-3);
}

.reading-speech-option {
  display: grid;
  gap: var(--sp-1);
  min-width: 0;
  color: var(--text-2);
  font-size: var(--fs-12);
}

.reading-speech-option select {
  width: 100%;
  min-width: 0;
  min-height: var(--h-control-sm);
  padding: 0 var(--sp-2);
  border: 1px solid var(--line);
  border-radius: var(--r-md);
  background: var(--field);
  color: var(--text);
  font: inherit;
  font-size: var(--fs-13);
}

.reading-speech-option select:disabled {
  color: var(--text-disabled);
  cursor: not-allowed;
}

@media (max-width: 520px) {
  .reading-speech-toolbar {
    align-items: flex-start;
    flex-direction: column;
  }
}
</style>
