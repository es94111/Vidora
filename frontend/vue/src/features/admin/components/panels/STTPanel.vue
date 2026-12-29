<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { payloadOf, usePanelContext } from "../../panel";
import { can } from "../../sections";
import type { ReviewStatus, Sample, SampleList, STTLibrary } from "../../stt";

const { store, ui, errorMessage, notify } = usePanelContext();
const initial = computed(() => payloadOf(store.sectionResult, "stt"));
const page = ref<STTLibrary | null>(null);
const library = computed(() => page.value ?? initial.value);
const offset = ref(0);
const search = ref("");
const selected = ref("");
const detail = ref<SampleList | null>(null);
const active = ref<Sample | null>(null);
const audio = ref<HTMLAudioElement | null>(null);
const played = ref(false);
let listening = "";
const draft = ref("");
const canApprove = computed(() => played.value && /[\p{L}\p{N}]/u.test(draft.value) && !draft.value.includes("<|"));
const language = ref("zh");
const initialLanguage = ref("zh");
const filter = ref<ReviewStatus | "all">("pending");
const error = ref("");
const loading = ref(false);
const saving = ref(false);
let request: AbortController | undefined;
const labels = { pending: "待核對", approved: "已確認", rejected: "已排除", all: "全部" };
const languages = { zh: "中文", en: "英文", ja: "日文", ko: "韓文", de: "德文", fr: "法文", es: "西班牙文", it: "義大利文", nl: "荷蘭文", pl: "波蘭文", pt: "葡萄牙文", vi: "越南文", ar: "阿拉伯文", el: "希臘文" };
const samples = computed(() => detail.value?.samples ?? []);
const visible = computed(() => samples.value.filter((s) => filter.value === "all" || s.review.status === filter.value));
const approved = computed(() => samples.value.filter((s) => s.review.status === "approved").length);
const pending = computed(() => samples.value.filter((s) => s.review.status === "pending").length);
const draftOf = (line: Sample) => line.review.text || line.hint;
const dirty = computed(() => !!active.value && (draft.value !== draftOf(active.value) || initialLanguage.value !== language.value));
const enabled = computed(() => can(store.session, "settings.write") && !saving.value);
const time = (ms: number) => Math.floor(ms / 60000) + ":" + ((ms % 60000) / 1000).toFixed(1).padStart(4, "0");

watch(dirty, (value) => { store.guards.formDirty = value; });
async function discardGuard(): Promise<boolean> {
  if (saving.value) return false;
  return !dirty.value || ui.confirm.confirm("放棄未儲存的聽寫？", "切換後會失去這句的修改。", "放棄修改", true);
}
defineExpose({ discardGuard });
onBeforeUnmount(() => { request?.abort(); audio.value?.pause(); store.guards.formDirty = false; });

function focusLine(line?: Sample): void {
  audio.value?.pause();
  listening = "";
  active.value = line ?? null;
  draft.value = line ? draftOf(line) : "";
  language.value = line?.review.language || language.value;
  initialLanguage.value = language.value;
  played.value = false;
  error.value = "";
}
async function selectLine(line: Sample): Promise<void> {
  if (line.id !== active.value?.id && await discardGuard()) focusLine(line);
}
async function load(id: string, start = 0): Promise<void> {
  request?.abort();
  const controller = new AbortController();
  request = controller;
  loading.value = true;
  focusLine();
  detail.value = null;
  selected.value = id;
  try {
    if (id) {
      const result = await ui.api.stt.samples(id, controller.signal);
      if (controller.signal.aborted) return;
      detail.value = result;
      filter.value = pending.value ? "pending" : "all";
      focusLine(visible.value[0]);
    } else {
      const result = await ui.api.stt.library(start, search.value.trim(), controller.signal);
      if (controller.signal.aborted) return;
      page.value = result;
      offset.value = start;
    }
  } catch (cause) {
    if (!controller.signal.aborted) error.value = errorMessage(cause);
  } finally {
    if (!controller.signal.aborted) loading.value = false;
  }
}
async function changePage(start: number): Promise<void> {
  if (await discardGuard()) await load("", start);
}
async function reloadSamples(): Promise<void> {
  if (selected.value && await discardGuard()) await load(selected.value);
}
async function changeVideo(event: Event): Promise<void> {
  const select = event.target;
  if (!(select instanceof HTMLSelectElement)) return;
  const id = select.value;
  select.value = selected.value;
  if (await discardGuard()) await load(id);
}
async function changeFilter(event: Event): Promise<void> {
  const select = event.target;
  if (!(select instanceof HTMLSelectElement)) return;
  const next = select.value;
  select.value = filter.value;
  if ((next === "pending" || next === "approved" || next === "rejected" || next === "all") && await discardGuard()) {
    filter.value = next;
    focusLine(visible.value[0]);
  }
}

async function play(): Promise<void> {
  if (!audio.value || !active.value) return;
  error.value = "";
  const line = active.value;
  try {
    listening = line.id;
    audio.value.currentTime = line.start_ms / 1000;
    await audio.value.play();
  } catch {
    if (active.value?.id === line.id) {
      listening = "";
      error.value = "無法播放這段錄音，請確認原片與瀏覽器支援的格式。";
    }
  }
}
function limitPlayback(): void {
  const player = audio.value;
  const line = active.value;
  if (!player || !line || listening !== line.id) return;
  const end = line.end_ms / 1000;
  if (!player.ended && player.currentTime < end) return;
  listening = "";
  player.pause();
  // A seek to the last frame is not a complete listen.
  const spans = player.played;
  for (let i = 0; i < spans.length; i++) {
    if (spans.start(i) <= line.start_ms / 1000 + 0.1 && spans.end(i) >= end - 0.1) {
      played.value = true;
      return;
    }
  }
  if (!played.value) error.value = "請從「重播這句」聽完整段後再確認。";
}
async function save(status: ReviewStatus): Promise<void> {
  const line = active.value;
  if (!line || !enabled.value || (status === "approved" && !canApprove.value)) return;
  saving.value = true;
  error.value = "";
  const index = visible.value.indexOf(line);
  try {
    const next = await ui.api.stt.review(selected.value, {
      id: line.id, revision: line.review.revision, status, text: draft.value.trim(), language: language.value,
    });
    if (next.id !== line.id) throw new Error("儲存回應與句子不符，請重新整理。");
    line.review = next;
    const advance = filter.value === "all" || filter.value === status;
    focusLine(visible.value[index + (advance ? 1 : 0)] ?? visible.value[0]);
    notify(status === "pending" ? "已保留草稿，未加入訓練資料。" : labels[status] + "這句。");
  } catch (cause) { error.value = errorMessage(cause); }
  finally { saving.value = false; }
}
</script>

<template>
  <section v-if="library" class="panel stt">
    <div class="line">
      <strong>{{ library.local ? "本機 MLX 已設定" : "尚未指定本機 MLX" }}</strong>
      <span>{{ library.model }}</span>
      <a href="#services">AI 服務設定</a>
    </div>
    <details v-if="!library.local">
      <summary>如何使用 Cohere Transcribe 2</summary>
      <p>在 Mac 啟動本機服務，再到 AI 服務新增 OpenAI 相容的語音轉錄服務。輸入 Mac 的內網網址和專用金鑰，將預設模型設為 <code>mlx-community/cohere-transcribe-2.0-bf16</code>。選用後不會切換到雲端備援。</p>
    </details>
    <form class="line" @submit.prevent="changePage(0)">
      <input v-model="search" type="search" aria-label="搜尋自己的影片" placeholder="搜尋自己的影片" />
      <button class="button secondary" :disabled="loading || saving">搜尋</button>
      <button v-if="offset" type="button" class="button secondary" @click="changePage(offset - 100)">上一頁</button>
      <button v-if="library.more" type="button" class="button secondary" @click="changePage(offset + 100)">下一頁</button>
    </form>
    <label>來源影片
      <select :value="selected" :disabled="saving" @change="changeVideo">
        <option value="" disabled>選擇有字幕與原音的影片</option>
        <option v-for="video in library.videos" :key="video.id" :value="video.id">{{ video.title }}</option>
      </select>
    </label>
    <p v-if="loading" role="status">讀取中…</p>
    <p v-else-if="!library.videos.length">這一頁沒有同時保留原片與字幕的影片。</p>
    <p v-if="error" class="form-error" role="alert">{{ error }} <button v-if="selected" class="button secondary" :disabled="saving || loading" @click="reloadSamples">重新載入句子</button></p>
    <template v-if="detail">
      <div class="line">
        <strong>{{ samples.length }} 句</strong>
        <span>{{ pending }} 待核對 · {{ approved }} 已確認 · {{ samples.length - pending - approved }} 已排除</span>
        <a v-if="approved && !saving && !dirty" class="button primary" :href="'/api/admin/stt/export?video_id=' + encodeURIComponent(selected)" download>匯出 {{ approved }} 句 ZIP</a>
      </div>
      <p>{{ detail.raw ? "原始 STT · " + detail.model : "舊片只保留現有字幕，文字可能已經校正。" }} 篩選 4 到 30 秒、至少 16 個字元（不含標點與空白）的長句。換人或停頓超過 0.9 秒就分開。</p>
      <div class="desk">
        <div class="queue">
          <select aria-label="篩選核對狀態" :value="filter" :disabled="saving" @change="changeFilter">
            <option v-for="(name, key) of labels" :key="key" :value="key">{{ name }}</option>
          </select>
          <div class="scroll">
            <button v-for="line of visible" :key="line.id" type="button" :aria-pressed="line.id === active?.id" :disabled="saving" @click="selectLine(line)">
              <b>{{ time(line.start_ms) }} · {{ labels[line.review.status] }}</b>
              <span>{{ line.hint }}</span>
            </button>
          </div>
        </div>
        <article v-if="active">
          <div class="line">
            <h2>{{ time(active.start_ms) }} – {{ time(active.end_ms) }}</h2>
            <span v-if="active.speaker">講者 {{ active.speaker }}</span>
            <button type="button" class="button secondary" @click="play">重播這句</button>
          </div>
          <audio ref="audio" :key="selected" :src="'/media/' + encodeURIComponent(selected)" controls preload="metadata" @timeupdate="limitPlayback" @ended="limitPlayback" />
          <h3>{{ detail.raw ? "原始逐字稿" : "字幕參考" }}</h3>
          <blockquote>{{ active.hint }}</blockquote>
          <label>錄音語言
            <select v-model="language" :disabled="saving">
              <option v-for="(name, code) of languages" :key="code" :value="code">{{ name }}</option>
            </select>
          </label>
          <label>人工逐字稿
            <textarea v-model="draft" rows="4" maxlength="2000" :disabled="saving" />
          </label>
          <p>先按「重播這句」聽完整段，保留嗯、呃、重複和改口。遇到截斷、重疊或聽不清楚的句子，請排除。只確認有權用於訓練的錄音。</p>
          <div class="line">
            <button class="button primary" :disabled="!enabled || !canApprove" @click="save('approved')">已聽完，確認逐字稿</button>
            <button class="button secondary" :disabled="!enabled" @click="save('pending')">{{ active.review.status === "pending" ? "儲存草稿" : "移回待核對" }}</button>
            <button class="button secondary" :disabled="!enabled" @click="save('rejected')">排除這句</button>
          </div>
        </article>
        <p v-else>{{ samples.length ? "這個狀態沒有其他句子，可切換篩選查看已處理的句子。" : "這部影片沒有符合條件的長句。" }}</p>
      </div>
      <p>匯出內容為 16 kHz 單聲道 WAV 與逐字稿清單。每部影片一包，訓練和驗證請選不同影片。</p>
    </template>
  </section>
</template>

<style scoped>
.stt, article { display: grid; gap: 16px; min-width: 0; align-content: start; }
.stt { padding: 20px; overflow-wrap: anywhere; }
.line { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.line input { flex: 1 1 180px; min-width: 0; }
.stt p, .stt h2, .stt h3, blockquote { margin: 0; }
.stt p, .line span { color: var(--text-2); }
.stt label { display: grid; gap: 6px; font-weight: 600; min-width: 0; }
.stt select, textarea, audio { width: 100%; min-width: 0; }
.stt textarea { font: inherit; line-height: 1.65; resize: vertical; padding: 12px; }
.desk { display: grid; grid-template-columns: minmax(200px, 31%) minmax(0, 1fr); gap: 24px; }
.queue { min-width: 0; }
.scroll { display: grid; grid-template-columns: minmax(0, 1fr); gap: 6px; max-height: 540px; overflow: auto; margin-top: 8px; }
.scroll button { display: grid; grid-template-columns: minmax(0, 1fr); text-align: left; gap: 4px; padding: 10px; min-width: 0; background: var(--surface); border: 1px solid var(--line); border-radius: 8px; color: var(--text); }
.scroll span { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.scroll button[aria-pressed=true] { border-color: var(--accent-line); background: var(--accent-soft); }
.scroll b { color: var(--accent-ink); font-variant-numeric: tabular-nums; }
blockquote { border-inline-start: 3px solid var(--accent-line); padding-inline: 14px; line-height: 1.8; }
@media(max-width: 780px) { .desk { grid-template-columns: minmax(0, 1fr); } .scroll { max-height: 155px; } .stt { padding: 14px; } }
</style>
