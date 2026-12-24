<script setup lang="ts">
/**
 * 逐字稿分頁：跟著播放走，點一句就跳到那一句。
 *
 * 改字、確認疑點與看校正報告都在同一個面板裡完成，影片不會被蓋住。逐字稿本身
 * 一直留著（v-show），所以看完報告回來仍在原本的位置。
 */
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import type { ProofreadingItemInfo } from "../../api/proofreading";
import { clockLabel } from "../../core/format";
import { safeGet, safeSet, windowStorage } from "../../core/storage";
import { useCaptionsStore } from "../../stores/captions";
import { useProofreadingStore } from "../../stores/proofreading";
import CorrectionStartDialog from "./CorrectionStartDialog.vue";
import ProofreadingReport from "./ProofreadingReport.vue";
import ReviewWizard from "./ReviewWizard.vue";
import TranscriptRowEditor from "./TranscriptRowEditor.vue";
import TranscriptStatus from "./TranscriptStatus.vue";
import {
  buildTranscriptRows,
  currentRowIndex,
  filterRows,
  hasTranslations,
  markMatches,
  proofreadPieces,
  TRANSCRIPT_MODES,
  type TextPiece,
  type TranscriptMode,
  type TranscriptRow,
  type TranscriptSource,
} from "./transcript";

const props = defineProps<{
  active: boolean;
  /** 面板排在播放器下方（手機、窄視窗）：狀態列跟著內容捲動，留更多空間給文字。 */
  stacked: boolean;
}>();
const emit = defineEmits<{ "open-panel": [id: string] }>();

const MODE_KEY = "vidora:transcript-mode";
/** 前後多播一點，聽得到句子的開頭與結尾。 */
const CLIP_MARGIN_MS = 300;

const captions = useCaptionsStore();
const proofreading = useProofreadingStore();
const storage = windowStorage("local");

type PaneView = "transcript" | "review" | "report";
const view = ref<PaneView>("transcript");
/** 從逐字稿的記號點進來時，直接落在那一處。 */
const focusItem = ref("");
/** 從報告進去看小疑問時，確認精靈只列那些。 */
const minorOnly = ref(false);
const correcting = ref(false);

/* ── 內容 ───────────────────────────────────────────────────────────── */

const source = computed<TranscriptSource>(() => ({
  segments: captions.segments,
  cues: captions.translationCues,
  segmentClock: captions.playbackSegment,
  cueClock: captions.playbackCue,
}));
const translated = computed(() => hasTranslations(source.value));

function storedMode(): TranscriptMode {
  const saved = safeGet(storage, MODE_KEY);
  return TRANSCRIPT_MODES.find((entry) => entry.id === saved)?.id ?? "bilingual";
}
const chosenMode = ref<TranscriptMode>(storedMode());
const mode = computed<TranscriptMode>({
  get: () => !translated.value ? "original" : captions.chineseOnly ? "translated" : chosenMode.value,
  set: (value) => {
    chosenMode.value = value;
    safeSet(storage, MODE_KEY, value);
  },
});

const query = ref("");
const searching = computed(() => query.value.trim() !== "");
const rows = computed(() => buildTranscriptRows(mode.value, source.value));
const visibleRows = computed(() => filterRows(rows.value, query.value));
const currentId = computed(() => rows.value[currentRowIndex(rows.value, captions.playheadMs)]?.id ?? "");
/** 整份清單只佔一個 Tab 停駐點，其餘用方向鍵走。 */
const stopId = computed(() =>
  visibleRows.value.some((row) => row.id === currentId.value) ? currentId.value : visibleRows.value[0]?.id ?? "");

const editingId = ref("");
/** 每一列的按鈕只在用得到時才畫出來，一小時的影片也不會多出幾千個元素。 */
const pointedId = ref("");

function point(event: Event): void {
  if (!(event.target instanceof Element)) return;
  pointedId.value = event.target.closest<HTMLElement>("[data-row-id]")?.dataset.rowId ?? "";
}

function pieces(row: TranscriptRow): TextPiece[] {
  return searching.value
    ? markMatches(row.source, query.value, "hit")
    : proofreadPieces(row.source, proofreading.marks.get(row.segmentId));
}

function translationPieces(row: TranscriptRow): TextPiece[] {
  return markMatches(row.translation, query.value, "hit");
}

function speakerFor(index: number): string {
  const speaker = visibleRows.value[index].speaker;
  return index > 0 && visibleRows.value[index - 1].speaker === speaker ? "" : speaker;
}

function markTitle(row: TranscriptRow, piece: TextPiece): string {
  const item = proofreading.marks.get(row.segmentId);
  if (piece.mark === "doubt") return item?.reason ? `等你確認：${item.reason}` : "等你確認";
  return piece.was ? `校正前是「${piece.was}」` : "校正時補上的字";
}

/* ── 播放 ───────────────────────────────────────────────────────────── */

function seek(row: TranscriptRow): void {
  following.value = true;
  captions.requestSeek(row.startMs);
}

function listen(row: TranscriptRow): void {
  captions.requestClip(Math.max(0, row.startMs - CLIP_MARGIN_MS), row.endMs + CLIP_MARGIN_MS);
}

function onRowClick(event: MouseEvent, row: TranscriptRow): void {
  if (editingId.value === row.id || !(event.target instanceof Element)) return;
  if (event.target.closest("button, a, form, [role=button]")) return;
  // 選取文字時不要跳播。
  if (window.getSelection()?.toString()) return;
  seek(row);
}

/* ── 跟著播放捲動 ───────────────────────────────────────────────────── */

const scroller = ref<HTMLElement | null>(null);
/** 使用者自己捲動就先不跟，直到按「回到目前位置」或點了某一句。 */
const following = ref(true);
let frame = 0;

function rowElement(id: string): HTMLElement | null {
  return id ? scroller.value?.querySelector<HTMLElement>(`[data-row-id="${CSS.escape(id)}"]`) ?? null : null;
}

/**
 * 把這一列放到畫面上方三分之一處。遠處的列還沒排版，高度只是估計值，
 * 所以跳過去之後再量一次，最多三次。
 */
function reveal(id: string, force: boolean, attempt = 0): void {
  const box = scroller.value;
  const row = rowElement(id);
  if (!box || !row) return;
  const view = box.getBoundingClientRect();
  if (view.height === 0) return;
  const offset = row.getBoundingClientRect().top - view.top;
  if (!force && offset >= 0 && offset <= view.height * 0.7) return;
  const distance = offset - view.height * 0.3;
  const far = Math.abs(distance) > view.height * 2;
  // 近距離用 CSS 的平滑捲動（減少動態時會關掉），遠距離直接到位。
  box.scrollBy?.({ top: distance, behavior: far ? "instant" : "auto" });
  if (far && attempt < 3) {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => reveal(id, true, attempt + 1));
  }
}

const readingTranscript = computed(() => props.active && view.value === "transcript");

async function follow(force: boolean): Promise<void> {
  await nextTick();
  if (!readingTranscript.value || !following.value || searching.value || editingId.value) return;
  reveal(currentId.value, force);
}

watch(currentId, () => void follow(false));
watch([readingTranscript, mode, () => props.stacked], () => void follow(true));
watch(searching, (now) => {
  if (!now) void follow(true);
});

function pauseFollowing(): void {
  if (currentId.value) following.value = false;
}

function onScrollerPointerdown(event: PointerEvent): void {
  // 直接按在捲軸上：事件目標是捲動區本身，而不是裡面的內容。
  if (event.target === scroller.value) pauseFollowing();
}

function returnToCurrent(): void {
  following.value = true;
  reveal(currentId.value, true);
}

onBeforeUnmount(() => cancelAnimationFrame(frame));

/* ── 鍵盤 ───────────────────────────────────────────────────────────── */

const PAGE_KEYS = new Set(["PageUp", "PageDown"]);

function onListKeydown(event: KeyboardEvent): void {
  if (!(event.target instanceof HTMLElement) || event.target.closest("form")) return;
  if (PAGE_KEYS.has(event.key)) pauseFollowing();
  if (event.metaKey || event.ctrlKey || event.altKey) return;
  const row = event.target.closest<HTMLElement>("[data-row-id]");
  const list = row?.parentElement;
  if (!row || !list) return;
  // role=button 的校對記號要能用鍵盤按下。
  if ((event.key === "Enter" || event.key === " ") && event.target.getAttribute("role") === "button") {
    event.preventDefault();
    event.stopPropagation();
    event.target.click();
    return;
  }
  const next = event.key === "ArrowDown" ? row.nextElementSibling
    : event.key === "ArrowUp" ? row.previousElementSibling
      : event.key === "Home" ? list.firstElementChild
        : event.key === "End" ? list.lastElementChild
          : null;
  if (next instanceof HTMLElement) {
    event.preventDefault();
    event.stopPropagation();
    pauseFollowing();
    next.querySelector<HTMLElement>(".tx-time")?.focus({ preventScroll: true });
    next.scrollIntoView?.({ block: "nearest" });
    return;
  }
  if (event.key !== "ArrowRight" && event.key !== "ArrowLeft") return;
  const stops = Array.from(row.querySelectorAll<HTMLElement>("button, [role=button]"));
  const target = stops[stops.indexOf(event.target) + (event.key === "ArrowRight" ? 1 : -1)];
  event.preventDefault();
  event.stopPropagation();
  target?.focus({ preventScroll: true });
}

/* ── 校對 ───────────────────────────────────────────────────────────── */

function openMark(row: TranscriptRow): void {
  const item = proofreading.marks.get(row.segmentId);
  if (item) show(item.kind === "change" ? "report" : "review", item);
}

function show(next: PaneView, item?: ProofreadingItemInfo, minor = false): void {
  focusItem.value = item?.id ?? "";
  minorOnly.value = minor;
  view.value = next;
}

async function backToTranscript(): Promise<void> {
  view.value = "transcript";
  focusItem.value = "";
  await nextTick();
  // 回到剛才的地方，鍵盤使用者不會掉到頁面開頭。
  (rowElement(stopId.value)?.querySelector<HTMLElement>(".tx-time") ?? scroller.value)?.focus({ preventScroll: true });
}

async function closeEditor(row: TranscriptRow): Promise<void> {
  editingId.value = "";
  await nextTick();
  rowElement(row.id)?.querySelector<HTMLElement>(".tx-time")?.focus({ preventScroll: true });
}

watch(() => captions.videoId, () => {
  view.value = "transcript";
  focusItem.value = "";
  query.value = "";
  editingId.value = "";
  correcting.value = false;
  following.value = true;
  if (scroller.value) scroller.value.scrollTop = 0;
  if (proofreading.reviewRequest !== captions.videoId) proofreading.requestReview("");
});

// 從首頁按「確認」進來：這部影片的報告一讀到就直接開始。
watch(() => captions.videoId !== "" && proofreading.reviewRequest === captions.videoId
  && proofreading.videoId === captions.videoId && proofreading.state !== null && !proofreading.loading, (ready) => {
  if (!ready) return;
  proofreading.requestReview("");
  if (proofreading.open > 0) show("review");
}, { immediate: true });
</script>

<template>
  <div class="tx-pane">
    <div v-show="view === 'transcript'" class="tx-view">
      <template v-if="captions.segments.length">
        <div class="tx-toolbar">
          <label class="study-search">
            <UiIcon name="search" />
            <input v-model="query" type="search" placeholder="搜尋逐字稿" aria-label="搜尋逐字稿" autocomplete="off">
          </label>
          <select v-if="translated && !captions.chineseOnly" v-model="mode" class="tx-mode" aria-label="逐字稿顯示語言">
            <option v-for="entry in TRANSCRIPT_MODES" :key="entry.id" :value="entry.id">{{ entry.label }}</option>
          </select>
        </div>
        <TranscriptStatus v-if="!stacked" @review="show('review')" @report="show('report')" @correct="correcting = true" />
        <p v-if="searching" class="tx-found" role="status">{{ visibleRows.length ? `找到 ${visibleRows.length} 句` : "找不到符合的句子" }}</p>
        <div
          ref="scroller"
          class="tx-scroll"
          tabindex="-1"
          data-testid="transcript-scroller"
          @wheel.passive="pauseFollowing"
          @touchmove.passive="pauseFollowing"
          @pointerdown="onScrollerPointerdown"
          @keydown="onListKeydown"
        >
          <TranscriptStatus v-if="stacked" @review="show('review')" @report="show('report')" @correct="correcting = true" />
          <ol class="tx-list" aria-label="逐字稿" @pointerover="point" @focusin="point">
            <li
              v-for="(row, index) in visibleRows"
              :key="row.id"
              v-memo="[row, row.id === currentId, row.id === stopId, row.id === pointedId, proofreading.marks.get(row.segmentId), editingId === row.id, query, speakerFor(index)]"
              class="tx-row"
              :class="{ 'is-current': row.id === currentId, 'is-editing': editingId === row.id }"
              :aria-current="row.id === currentId ? 'true' : undefined"
              :data-row-id="row.id"
              @click="onRowClick($event, row)"
            >
              <button class="tx-time" type="button" :tabindex="row.id === stopId ? 0 : -1" :aria-label="`從 ${clockLabel(row.startMs)} 播放`" @click="seek(row)">{{ clockLabel(row.startMs) }}</button>
              <TranscriptRowEditor v-if="editingId === row.id" :row="row" @close="closeEditor(row)" />
              <div v-else class="tx-text">
                <span v-if="speakerFor(index)" class="tx-speaker">{{ speakerFor(index) }}</span>
                <p v-if="row.source" class="tx-source"><template v-for="(piece, at) in pieces(row)" :key="at"><mark v-if="piece.mark === 'hit'">{{ piece.text }}</mark><span v-else-if="piece.mark" class="proof-mark" :class="[`is-${piece.mark}`, { 'is-gap': !piece.text }]" role="button" tabindex="-1" :title="markTitle(row, piece)" @click="openMark(row)">{{ piece.text }}</span><template v-else>{{ piece.text }}</template></template></p>
                <p v-if="row.translation" class="tx-translation"><template v-for="(piece, at) in translationPieces(row)" :key="at"><mark v-if="piece.mark">{{ piece.text }}</mark><template v-else>{{ piece.text }}</template></template></p>
              </div>
              <div v-if="editingId !== row.id && (row.id === pointedId || row.id === currentId || row.id === stopId)" class="tx-actions">
                <button class="tx-listen" type="button" :tabindex="row.id === stopId ? 0 : -1" aria-label="聽這句" title="只聽這句" @click="listen(row)"><UiIcon name="volume" /></button>
                <button v-if="row.segmentId" type="button" :tabindex="row.id === stopId ? 0 : -1" aria-label="編輯這句" title="編輯這句" @click="editingId = row.id"><UiIcon name="pencil" /></button>
              </div>
            </li>
          </ol>
        </div>
        <button v-if="!following && currentId && !searching" class="tx-return" type="button" data-testid="return-to-current" @click="returnToCurrent">
          <UiIcon name="arrow-down" />回到目前位置
        </button>
      </template>
      <div v-else class="study-empty">
        <h3>這部影片還沒有逐字稿</h3>
        <p>轉錄完成後會自動出現在這裡。也可以到「更多」裡匯入字幕檔或重新轉錄。</p>
        <button class="outline-button" type="button" @click="emit('open-panel', 'jobs')">查看處理工作</button>
      </div>
    </div>
    <ReviewWizard v-if="view === 'review'" :start-id="focusItem" :minor="minorOnly" @close="backToTranscript" @report="show('report')" />
    <ProofreadingReport v-else-if="view === 'report'" :focus-id="focusItem" @close="backToTranscript" @review="show('review', undefined, $event)" @correct="correcting = true" />
    <CorrectionStartDialog :open="correcting" @close="correcting = false" />
  </div>
</template>
