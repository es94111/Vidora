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
import { DEFAULT_REVIEW_ROUNDS } from "../../core/review";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import {
  CLOUD_READING_VOICES,
  ELEVENLABS_VOICE_LOAD_ERROR,
  READING_VOICE_LOAD_ERROR,
  READING_VOICE_SETTINGS_CHANGED,
  availableReadingVoice,
  createReadingAudio,
  elevenLabsDefaultLabel,
  isCloudReadingVoice,
  loadReadingVoices,
  readingAudioActive,
  readingAudioBusy,
  readingAudioLabel,
  type CloudReadingStatus,
  type CloudReadingVoice,
  type CloudVoiceOption,
} from "../../../../src/reading-audio";
import { createSavedSpeechSession, savedSpeechPresentation, type SavedSpeechState } from "../../../../src/reading-saved-audio";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { useReadingStore } from "../../stores/reading";
import { useSessionStore } from "../../stores/session";
import { useLibraryStore } from "../../stores/library";
import { videoTitleText } from "../library/labels";
import VideoDownloadOptions from "../jobs/VideoDownloadOptions.vue";
import ReviewRounds from "../jobs/ReviewRounds.vue";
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

const reviewRounds = ref(DEFAULT_REVIEW_ROUNDS);
const outputOpen = ref(false);
const outputMode = ref<"embed" | "export">("embed");
const downloadOpen = ref(false);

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

const speechVoiceProvider = ref<"browser" | CloudReadingVoice>("browser");
const cloudProviders = computed(() => (reading.reading?.speechProviders ?? []).filter(isCloudReadingVoice));
const hasVoiceChoices = computed(() => reading.reading?.speechVoiceChoices === true);
const cloudVoice = ref("");
const elevenLabsVoice = ref("");
const elevenLabsDefault = ref("");
const voiceSettingsVersion = ref(0);
const usesElevenLabs = computed(() => speechVoiceProvider.value === "elevenlabs");
const selectedCloudVoice = computed({
  get: () => usesElevenLabs.value ? elevenLabsVoice.value : cloudVoice.value,
  set: (voice: string) => {
    if (usesElevenLabs.value) elevenLabsVoice.value = voice;
    else cloudVoice.value = voice;
  },
});
const cloudVoices = ref<CloudVoiceOption[]>([]);
const voicesLoading = ref(false);
const voicesNotice = ref("");
const speechRevision = computed(() => documentsByKind.value.get(speechKind.value)?.speechRevision);
const cloudStatus = ref<CloudReadingStatus>({ state: "idle", message: "" });
const savedSupported = computed(() => reading.reading?.savedSpeech === true);
const savedState = ref<SavedSpeechState>({ busy: false, error: "" });
const savedPresentation = computed(() => savedSpeechPresentation(savedState.value));
const savedPlayback = ref(false);
const cloud = createReadingAudio((status) => {
  cloudStatus.value = status;
  if (status.state === "idle") savedPlayback.value = false;
  if (status.state === "error" || status.state === "retry") void savedSpeech.refresh();
});
const savedSpeech = createSavedSpeechSession((status) => { savedState.value = status; }, (target, id) => {
  document.querySelector<HTMLVideoElement>("#videoPlayer")?.pause();
  stopSpeech();
  cloud.start(target, speechRate.value, id);
  savedPlayback.value = true;
});
const usesCloud = computed(() => speechVoiceProvider.value !== "browser");
const usesCloudPlayer = computed(() => usesCloud.value || savedPlayback.value);
const currentSpeechState = computed(() => usesCloudPlayer.value ? cloudStatus.value.state : speechState.value);
const currentSpeechActive = computed(() => usesCloudPlayer.value
  ? readingAudioActive(currentSpeechState.value)
  : speechActive.value);
const currentSpeechAvailable = computed(() => usesCloudPlayer.value
  ? Boolean(speechScope.value && speechRevision.value && speechText.value)
  : speechCanSpeak.value);
const canToggleSpeech = computed(() => savedPlayback.value || (currentSpeechAvailable.value && (
  !usesElevenLabs.value || !voicesLoading.value || currentSpeechActive.value
)));
const showSpeechToggle = computed(() => !savedSupported.value || !usesCloud.value || currentSpeechActive.value);
const cloudNotice = computed(() => {
  const provider = speechVoiceProvider.value;
  if (provider === "browser") return "";
  const label = CLOUD_READING_VOICES[provider];
  return savedSupported.value ? "生成時才會將此文件送至 " + label + "。"
    : "朗讀時會將此文件逐段送至 " + label + "。語音由 AI 生成。";
});
const toggleLabel = computed(() => readingAudioLabel(currentSpeechState.value));
const currentSpeechStatus = computed(() => usesCloudPlayer.value
  ? cloudStatus.value.message || (currentSpeechAvailable.value ? "" : "目前文件沒有可朗讀的文字。")
  : speechStatusText.value);

function toggleSpeech(): void {
  const provider = speechVoiceProvider.value;
  if (currentSpeechState.value === "speaking") {
    if (usesCloudPlayer.value) cloud.pause();
    else pauseSpeech();
  } else if (["paused", "ready", "retry"].includes(currentSpeechState.value)) {
    if (usesCloudPlayer.value) cloud.resume();
    else resumeSpeech();
  } else if (canToggleSpeech.value && !readingAudioBusy(currentSpeechState.value)) {
    document.querySelector<HTMLVideoElement>("#videoPlayer")?.pause();
    if (provider === "browser") startSpeech();
    else if (!savedSupported.value && speechRevision.value) {
      cloud.start({
        videoId: speechScope.value, kind: speechKind.value, provider,
        revision: speechRevision.value,
        voice: hasVoiceChoices.value ? availableReadingVoice(cloudVoices.value, selectedCloudVoice.value) : undefined,
      }, speechRate.value);
    }
  }
}

function stopCurrentSpeech(): void {
  savedSpeech.cancelAutoplay();
  cloud.stop();
  stopSpeech();
}

watch(cloudProviders, (providers) => {
  const provider = speechVoiceProvider.value;
  if (provider !== "browser" && !providers.includes(provider)) speechVoiceProvider.value = "browser";
}, { flush: "sync" });
watch(speechVoiceProvider, stopCurrentSpeech, { flush: "sync" });
watch(() => session.info?.email, () => { elevenLabsVoice.value = ""; });
watch([speechVoiceProvider, speechScope, hasVoiceChoices, voiceSettingsVersion], async ([provider, videoId, supported], _, onCleanup) => {
  cloudVoice.value = "";
  elevenLabsDefault.value = "";
  cloudVoices.value = [];
  voicesLoading.value = false;
  voicesNotice.value = "";
  if (!supported || provider === "browser" || !videoId) return;
  const controller = new AbortController();
  onCleanup(() => controller.abort());
  voicesLoading.value = true;
  try {
    const { voices, notice, defaultVoiceId } = await loadReadingVoices(videoId, provider, controller.signal);
    if (controller.signal.aborted) return;
    cloudVoices.value = voices;
    voicesNotice.value = notice;
    if (provider === "elevenlabs") {
      elevenLabsDefault.value = defaultVoiceId;
      elevenLabsVoice.value = availableReadingVoice(voices, elevenLabsVoice.value);
    }
  } catch {
    if (controller.signal.aborted) return;
    voicesNotice.value = provider === "elevenlabs" ? ELEVENLABS_VOICE_LOAD_ERROR : READING_VOICE_LOAD_ERROR;
  } finally {
    if (!controller.signal.aborted) voicesLoading.value = false;
  }
}, { flush: "sync" });
watch([speechScope, speechKind, speechRevision], cloud.stop, { flush: "sync" });
watch([savedSupported, speechScope, speechKind, speechRevision, speechVoiceProvider, selectedCloudVoice], () => {
  const provider = speechVoiceProvider.value;
  savedSpeech.setTarget(savedSupported.value && speechScope.value && speechKind.value ? {
    videoId: speechScope.value, kind: speechKind.value, revision: speechRevision.value ?? "",
    provider: provider === "browser" ? undefined : provider,
    voice: selectedCloudVoice.value || undefined,
  } : undefined);
}, { immediate: true });
function refreshVoiceSettings(): void {
  if (usesElevenLabs.value) voiceSettingsVersion.value++;
  void savedSpeech.refresh();
}

onMounted(() => {
  window.addEventListener("pagehide", cloud.stop);
  window.addEventListener(READING_VOICE_SETTINGS_CHANGED, refreshVoiceSettings);
});
onBeforeUnmount(() => {
  window.removeEventListener("pagehide", cloud.stop);
  window.removeEventListener(READING_VOICE_SETTINGS_CHANGED, refreshVoiceSettings);
  savedSpeech.setTarget(undefined);
  cloud.stop();
});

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
  reviewRounds.value = DEFAULT_REVIEW_ROUNDS;
  if (videoId) void reading.loadReading();
});

function selectKind(kind: string): void {
  reading.selectKind(kind);
}

async function copyBody(): Promise<void> {
  await reading.copyActiveBody();
}

function generate(): void {
  void reading.generateReading(reviewRounds.value).catch((cause: unknown) => {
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

</script>

<template>
  <section class="reading-panel" data-testid="reading-panel">
    <div class="reading-dialog-header">
      <div><h2 id="readingTitle">{{ title }}</h2></div>
    </div>
    <p v-if="reading.statusText" class="reading-status" data-testid="reading-status">{{ reading.statusText }}</p>
    <ReviewRounds v-model="reviewRounds" subject="簡介與摘要" :disabled="!canGenerate" />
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
            v-if="showSpeechToggle"
            data-testid="reading-speech-toggle"
            :disabled="!canToggleSpeech"
            :aria-disabled="readingAudioBusy(currentSpeechState) ? 'true' : undefined"
            @click="toggleSpeech"
          >{{ toggleLabel }}</button>
          <button class="outline-button" type="button" data-testid="reading-speech-stop" :disabled="!currentSpeechActive" @click="stopCurrentSpeech">停止</button>
        </div>
        <p class="reading-speech-status" role="status" aria-live="polite" data-testid="reading-speech-status">{{ currentSpeechStatus }}</p>
      </div>
      <div v-if="speechSupported || cloudProviders.length" class="reading-speech-options">
        <label v-if="cloudProviders.length" class="reading-speech-option" for="readingSpeechProvider">
          <span>朗讀服務</span>
          <select id="readingSpeechProvider" v-model="speechVoiceProvider" data-testid="reading-speech-provider" :disabled="currentSpeechActive">
            <option value="browser">瀏覽器語音</option>
            <option v-for="provider in cloudProviders" :key="provider" :value="provider">{{ CLOUD_READING_VOICES[provider] }}</option>
          </select>
        </label>
        <label v-if="usesCloud && hasVoiceChoices" class="reading-speech-option" for="readingCloudVoice">
          <span>音色</span>
          <select id="readingCloudVoice" v-model="selectedCloudVoice" data-testid="reading-cloud-voice" :disabled="currentSpeechActive || voicesLoading">
            <option value="">{{ usesElevenLabs ? elevenLabsDefaultLabel(cloudVoices, elevenLabsDefault) : "預設音色" }}</option>
            <option v-for="voice in cloudVoices" :key="voice.id" :value="voice.id">{{ voice.name }}</option>
          </select>
        </label>
        <label v-if="!usesCloud && speechSupported" class="reading-speech-option" for="readingSpeechVoice">
          <span>語音</span>
          <select id="readingSpeechVoice" data-testid="reading-speech-voice" :value="speechVoiceURI" :disabled="speechActive || !speechCanSpeak" @change="onSpeechVoiceChange">
            <option value="">自動（{{ speechTextLanguage }}）</option>
            <option v-for="voice in speechVoices" :key="voice.voiceURI" :value="voice.voiceURI">{{ voice.name }}（{{ voice.lang }}）</option>
          </select>
        </label>
        <label class="reading-speech-option" for="readingSpeechRate">
          <span>速度</span>
          <select id="readingSpeechRate" data-testid="reading-speech-rate" :value="speechRate" :disabled="currentSpeechActive || !currentSpeechAvailable" @change="onSpeechRateChange">
            <option v-for="value in READING_SPEECH_RATES" :key="value" :value="value">{{ value }}×</option>
          </select>
        </label>
      </div>
      <p v-if="usesCloud && (voicesLoading || voicesNotice)" class="reading-speech-status" role="status">
        {{ voicesLoading ? "載入音色…" : voicesNotice }}
      </p>
      <p v-if="cloudNotice" class="reading-speech-status">{{ cloudNotice }}</p>
      <div v-if="savedSupported && speechKind" data-testid="reading-saved-speech">
        <p class="reading-speech-status" role="status">{{ savedPresentation.message }}</p>
        <div v-if="savedPresentation.actions.length" class="reading-speech-actions">
          <button
            v-for="action in savedPresentation.actions"
            :key="action.kind + (action.version?.id ?? '')"
            type="button"
            :class="action.kind === 'play' || action.kind === 'start' ? 'small-primary' : 'outline-button'"
            :disabled="savedState.busy || (voicesLoading && action.kind !== 'play')"
            @click="savedSpeech.dispatch(action)"
          >{{ action.label }}</button>
        </div>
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
      <button
        v-if="captions.videoId"
        class="text-button"
        type="button"
        :aria-expanded="downloadOpen"
        aria-controls="readingDownloadOptions"
        data-testid="reading-export-menu-button"
        @click="downloadOpen = !downloadOpen"
      >字幕與資料包</button>
      <button class="text-button" type="button" data-testid="open-caption-output-embed" @click="openOutput('embed')">
        {{ CAPTION_OUTPUT_MODES.embed.title }}
      </button>
      <button class="text-button" type="button" data-testid="open-caption-output-export" @click="openOutput('export')">
        {{ CAPTION_OUTPUT_MODES.export.title }}
      </button>
    </div>
    <div id="readingDownloadOptions" :hidden="!downloadOpen">
      <VideoDownloadOptions v-if="downloadOpen" :video-id="captions.videoId" :default-language="exportLanguageDefault" />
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

.reading-speech-actions [aria-disabled="true"] {
  opacity: 0.6;
  cursor: wait;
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

.reading-speech-option select,
.reading-speech-option input {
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

.reading-speech-option select:disabled,
.reading-speech-option input:disabled {
  color: var(--text-disabled);
  cursor: not-allowed;
}

.reading-speech-option select {
  min-width: 0;
}

@media (max-width: 520px) {
  .reading-speech-toolbar {
    align-items: flex-start;
    flex-direction: column;
  }
}
</style>
