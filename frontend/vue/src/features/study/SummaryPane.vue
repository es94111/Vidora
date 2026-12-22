<script setup lang="ts">
/** 摘要分頁：邊看影片邊讀重點。朗讀、匯出與其他格式仍在「閱讀模式」。 */
import { computed, ref, watch } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { useJobsStore } from "../../stores/jobs";
import { useReadingStore } from "../../stores/reading";
import { useSessionStore } from "../../stores/session";
import { failureMessage } from "../captions/conflict";
import ReadingBody from "../reading/ReadingBody.vue";

const props = defineProps<{ active: boolean }>();
const emit = defineEmits<{ "open-panel": [id: string] }>();

const SECTIONS = [
  { id: "intro", label: "簡介" },
  { id: "summary", label: "重點" },
  { id: "summary_full", label: "完整總結" },
] as const;
type Section = (typeof SECTIONS)[number]["id"];

const captions = useCaptionsStore();
const jobs = useJobsStore();
const reading = useReadingStore();
const session = useSessionStore();
const toast = useToast();

const wanted = ref<Section>("summary");
const wantsOriginal = ref(false);
const starting = ref(false);
const loadedFor = ref("");

function bodyOf(section: Section, language: "zh" | "original"): string {
  const found = reading.documents.find((item) => item.kind === `${section}_${language}`);
  return found?.available && !found.formatError ? found.body.trim() : "";
}

const sections = computed(() => SECTIONS.filter((entry) => bodyOf(entry.id, "zh") || bodyOf(entry.id, "original")));
const section = computed<Section | null>(() =>
  sections.value.find((entry) => entry.id === wanted.value)?.id ?? sections.value[0]?.id ?? null);
/** 原文與中文內容不同時才需要切換。 */
const hasBoth = computed(() => {
  const now = section.value;
  if (!now) return false;
  const zh = bodyOf(now, "zh");
  const original = bodyOf(now, "original");
  return zh !== "" && original !== "" && zh !== original;
});
const body = computed(() => {
  const now = section.value;
  if (!now) return "";
  const zh = bodyOf(now, "zh");
  const original = bodyOf(now, "original");
  return wantsOriginal.value ? original || zh : zh || original;
});

const summarizing = computed(() =>
  jobs.activeJobs.some((job) => job.videoId === captions.videoId && (job.kind === "summarize" || job.kind === "pipeline")));

watch([() => props.active, () => reading.videoId], () => {
  if (!props.active || !reading.videoId || loadedFor.value === reading.videoId) return;
  loadedFor.value = reading.videoId;
  void reading.loadReading();
}, { immediate: true });

async function generate(): Promise<void> {
  if (starting.value) return;
  if (!session.capabilities?.aiAvailable) {
    toast.show("error", "網站還沒有設定 AI 服務，請聯絡管理員。");
    return;
  }
  starting.value = true;
  try {
    await reading.generateReading();
    toast.show("success", "已開始整理摘要，完成後會自動出現");
    await jobs.refreshActive();
  } catch (cause) {
    toast.show("error", failureMessage(cause));
  } finally {
    starting.value = false;
  }
}

async function copy(): Promise<void> {
  try {
    await navigator.clipboard.writeText(body.value);
    toast.show("success", "已複製");
  } catch {
    toast.show("error", "瀏覽器沒有開放剪貼簿，請手動選取複製。");
  }
}
</script>

<template>
  <div class="sm-pane">
    <template v-if="section">
      <div class="sm-toolbar">
        <div class="study-segments" role="group" aria-label="摘要長度">
          <button v-for="entry in sections" :key="entry.id" type="button" :aria-pressed="entry.id === section" @click="wanted = entry.id">{{ entry.label }}</button>
        </div>
        <button v-if="hasBoth" class="text-button" type="button" @click="wantsOriginal = !wantsOriginal">{{ wantsOriginal ? "看中文" : "看原文" }}</button>
      </div>
      <div class="sm-scroll">
        <p v-if="reading.reading?.needsUpdate" class="study-banner" role="status">
          <span>字幕更新過，這份摘要是用舊版字幕寫的。</span>
          <button class="text-button" type="button" :disabled="starting || summarizing" @click="generate">{{ summarizing ? "整理中" : "重新整理摘要" }}</button>
        </p>
        <article class="sm-body" data-testid="summary-body"><ReadingBody :body="body" markdown /></article>
        <div class="sm-actions">
          <button class="text-button" type="button" @click="copy"><UiIcon name="copy" />複製</button>
          <button class="text-button" type="button" @click="emit('open-panel', 'reading')"><UiIcon name="maximize" />放大閱讀、朗讀與匯出</button>
        </div>
      </div>
    </template>
    <div v-else-if="reading.loading" class="study-empty" role="status"><p>正在讀取摘要</p></div>
    <div v-else class="study-empty">
      <h3>{{ summarizing ? "正在整理摘要" : "還沒有摘要" }}</h3>
      <p v-if="summarizing">完成後會自動出現在這裡，可以先繼續看影片。</p>
      <p v-else-if="captions.segments.length">AI 會依逐字稿寫出簡介、重點與完整總結。</p>
      <p v-else>有逐字稿之後就能整理摘要。</p>
      <button v-if="captions.segments.length && !summarizing" class="small-primary" type="button" :disabled="starting" @click="generate">生成摘要</button>
    </div>
  </div>
</template>
