<script setup lang="ts">
/**
 * 確認精靈：把 AI 拿不定主意的地方一處一處問清楚。
 *
 * 每張卡片只有一個問題，附上前後句、那幾秒的錄音與建議寫法。決定完自動換下一處，
 * 隨時可以略過或復原；清單永遠以伺服器的待確認項目為準，所以在別處改過字幕也不會
 * 問到已經不存在的句子。
 */
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import { useToast } from "../../composables/useToast";
import type { ProofreadingDecisionInput, ProofreadingItemInfo } from "../../api/proofreading";
import { useCaptionsStore } from "../../stores/captions";
import { useJobsStore } from "../../stores/jobs";
import { useLibraryStore } from "../../stores/library";
import { useProofreadingStore } from "../../stores/proofreading";
import { failureMessage } from "../captions/conflict";
import { decisionNotice, questionFor } from "./proofreadingText";
import { clockLabel } from "../../core/format";
import { placesByName, proofreadPieces } from "./transcript";

const props = defineProps<{ startId: string; minor?: boolean }>();
const emit = defineEmits<{ close: []; report: [] }>();

const CLIP_MARGIN_MS = 400;
/** 人名出現很多次時，先列前幾處就夠判斷。 */
const PLACES_SHOWN = 3;

const captions = useCaptionsStore();
const jobs = useJobsStore();
const library = useLibraryStore();
const proofreading = useProofreadingStore();
const toast = useToast();

const index = ref(0);
const decided = ref(0);
const waiting = computed(() => props.minor ? proofreading.minor : proofreading.waiting);
const item = computed<ProofreadingItemInfo | null>(() => waiting.value[index.value] ?? null);
const total = computed(() => decided.value + waiting.value.length);

const editing = ref(false);
const draft = ref("");
/** 同樣的寫法全片一起改；加入 AI 校正辭典，供日後校正參考。 */
const everywhere = ref(true);
const remember = ref(false);
const error = ref("");
const notice = ref("");
const allPlaces = ref(false);
const saving = computed(() => proofreading.savingId !== "");

const root = ref<HTMLElement | null>(null);
const question = ref<HTMLElement | null>(null);

const isName = computed(() => item.value?.kind === "name");
/** 同一個名字出現過的每一種寫法；只有一種時為空，沒有得選。 */
const spellings = computed(() => item.value?.spellings.length ? [item.value.quote, ...item.value.spellings] : []);
const draftBase = computed(() => !item.value ? "" : isName.value ? item.value.quote : item.value.text);
const dirty = computed(() => editing.value && draft.value.trim() !== draftBase.value.trim());

const unregister = library.registerGuardProbe("review-wizard", () => dirty.value || saving.value);
onBeforeUnmount(unregister);

/* ── 這一處的前後文 ─────────────────────────────────────────────────── */

const position = computed(() => captions.segments.findIndex((segment) => segment.id === item.value?.segmentIds[0]));
const before = computed(() => captions.segments[position.value - 1]?.sourceText ?? "");
const after = computed(() => position.value >= 0 ? captions.segments[position.value + 1]?.sourceText ?? "" : "");
const currentPieces = computed(() => item.value ? proofreadPieces(item.value.text, item.value) : []);
const places = computed(() => {
  if (!item.value || !isName.value) return [];
  return placesByName(item.value.segmentIds
    .map((id) => captions.segmentById.get(id))
    .filter((segment) => segment !== undefined), spellings.value);
});
const shownPlaces = computed(() => allPlaces.value ? places.value : places.value.slice(0, PLACES_SHOWN));

function listen(startMs: number, endMs: number): void {
  captions.requestClip(Math.max(0, startMs - CLIP_MARGIN_MS), endMs + CLIP_MARGIN_MS);
}

function listenItem(): void {
  const segment = captions.segmentById.get(item.value?.segmentIds[0] ?? "");
  if (segment) {
    const clock = captions.playbackSegment(segment);
    listen(clock.startMs, clock.endMs);
  } else if (item.value) {
    listen(item.value.startMs, item.value.endMs);
  }
}

/* ── 卡片 ───────────────────────────────────────────────────────────── */

function resetCard(): void {
  editing.value = false;
  error.value = "";
  allPlaces.value = false;
  everywhere.value = true;
  // 名字的另一種寫法在別的影片可能是普通的字，不預設套用到之後的影片。
  remember.value = isName.value && spellings.value.length === 0;
  draft.value = draftBase.value;
}

async function focusCard(): Promise<void> {
  await nextTick();
  question.value?.focus({ preventScroll: true });
}

onMounted(() => {
  const start = waiting.value.findIndex((entry) => entry.id === props.startId);
  index.value = Math.max(0, start);
  resetCard();
  void focusCard();
});

watch(() => item.value?.id, (id, previous) => {
  if (id === previous) return;
  resetCard();
  void focusCard();
});

function step(offset: number): void {
  if (saving.value) return;
  notice.value = "";
  index.value = Math.min(waiting.value.length, Math.max(0, index.value + offset));
}

function startEdit(): void {
  if (!item.value || saving.value) return;
  editing.value = true;
  // 自己改寫時，其他句子不一定也適用，預設只改這一處；人名則一定全片一致。
  everywhere.value = false;
  draft.value = item.value.kind === "doubt" && item.value.suggestion ? item.value.suggestion : draftBase.value;
  void nextTick(() => {
    const field = root.value?.querySelector<HTMLTextAreaElement | HTMLInputElement>("[data-draft]");
    field?.focus({ preventScroll: true });
    if (isName.value) field?.select();
  });
}

function cancelEdit(): void {
  resetCard();
  void focusCard();
}

/* ── 決定 ───────────────────────────────────────────────────────────── */

async function decide(input: ProofreadingDecisionInput): Promise<void> {
  const now = item.value;
  if (!now || saving.value) return;
  error.value = "";
  try {
    const result = await proofreading.decide(now, input);
    if (!result) return;
    decided.value += 1;
    notice.value = decisionNotice(input.action, result);
    if (index.value > waiting.value.length) index.value = waiting.value.length;
  } catch (cause) {
    error.value = failureMessage(cause);
  }
}

/** 主要按鈕：有建議就採用，沒有建議就代表目前這樣寫是對的。 */
function confirm(): void {
  const now = item.value;
  if (!now) return;
  if (now.kind === "doubt" && now.suggestion) {
    void decide({ action: "accept", everywhere: now.elsewhere > 0 && everywhere.value, remember: remember.value });
  } else {
    void decide({ action: "keep" });
  }
}

function keep(): void {
  void decide({ action: "keep" });
}

/** 選定名字的一種寫法，其他寫法全片一起改。 */
function choose(name: string): void {
  void decide(name === item.value?.quote
    ? { action: "keep", remember: remember.value }
    : { action: "edit", text: name, everywhere: false, remember: remember.value });
}

function submitDraft(): void {
  const text = draft.value.trim();
  if (!text) {
    error.value = "請輸入正確的文字。";
    return;
  }
  if (text === draftBase.value.trim()) {
    if (spellings.value.length > 0) choose(text);
    else keep();
    return;
  }
  void decide({ action: "edit", text, everywhere: !isName.value && everywhere.value, remember: remember.value });
}

async function undo(): Promise<void> {
  const known = new Set(waiting.value.map((entry) => entry.id));
  error.value = "";
  try {
    await proofreading.undo();
    decided.value = Math.max(0, decided.value - 1);
    notice.value = "已復原";
    const back = waiting.value.findIndex((entry) => !known.has(entry.id));
    if (back >= 0) index.value = back;
    void focusCard();
  } catch (cause) {
    error.value = failureMessage(cause);
  }
}

/* ── 快捷鍵 ─────────────────────────────────────────────────────────── */

const SHORTCUTS: Readonly<Record<string, () => void>> = {
  a: confirm,
  k: keep,
  e: startEdit,
  p: listenItem,
  s: () => step(1),
  z: () => void undo(),
};

function onKeydown(event: KeyboardEvent): void {
  if (event.isComposing || event.metaKey || event.ctrlKey || event.altKey) return;
  const typing = event.target instanceof HTMLElement && event.target.matches("input, textarea, select");
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    if (editing.value) cancelEdit();
    else emit("close");
    return;
  }
  if (typing) return;
  const key = event.key.toLowerCase();
  const chosen = spellings.value[Number(key) - 1];
  if (chosen && !editing.value) {
    event.preventDefault();
    event.stopPropagation();
    choose(chosen);
    return;
  }
  if (!(key in SHORTCUTS) || (key === "k" && !item.value?.suggestion) || (key === "z" && !proofreading.canUndo)
    || (key === "a" && spellings.value.length > 0)) return;
  event.preventDefault();
  // 播放器也用單鍵快捷鍵，在這裡處理過就不要再觸發一次。
  event.stopPropagation();
  SHORTCUTS[key]();
}

/* ── 全部看完 ───────────────────────────────────────────────────────── */

const missing = computed(() => captions.hasMedia ? captions.missingTranslationCount : 0);
const translating = ref(false);

async function updateTranslations(): Promise<void> {
  translating.value = true;
  try {
    if (await captions.autoFillMissingTranslations({ manual: true })) {
      toast.show("success", "已開始更新譯文，完成後會自動出現");
      await jobs.refreshActive();
    }
  } catch (cause) {
    toast.show("error", failureMessage(cause));
  } finally {
    translating.value = false;
  }
}
</script>

<template>
  <section ref="root" class="rv-wizard" aria-label="確認校正" data-testid="review-wizard" @keydown="onKeydown">
    <header class="study-subhead">
      <button class="study-back" type="button" @click="emit('close')"><UiIcon name="arrow-left" />逐字稿</button>
      <span v-if="item" class="rv-count">第 {{ decided + index + 1 }} 處，共 {{ total }} 處</span>
    </header>
    <div class="rv-progress" role="presentation"><span :style="{ transform: `scaleX(${total ? decided / total : 1})` }"></span></div>

    <div v-if="item" class="rv-body">
      <h3 ref="question" class="rv-question" tabindex="-1">{{ questionFor(item) }}</h3>

      <template v-if="isName">
        <ul class="rv-places" aria-label="出現的地方">
          <li v-for="segment in shownPlaces" :key="segment.id">
            <button type="button" class="rv-listen" :aria-label="`聽 ${clockLabel(captions.playbackStart(segment))} 這句`" @click="listen(captions.playbackSegment(segment).startMs, captions.playbackSegment(segment).endMs)"><UiIcon name="volume" /><span>{{ clockLabel(captions.playbackStart(segment)) }}</span></button>
            <p><template v-for="(piece, at) in proofreadPieces(segment.sourceText, item)" :key="at"><span v-if="piece.mark" class="proof-mark is-doubt">{{ piece.text }}</span><template v-else>{{ piece.text }}</template></template></p>
          </li>
        </ul>
        <button v-if="places.length > PLACES_SHOWN && !allPlaces" class="text-button" type="button" @click="allPlaces = true">再看另外 {{ places.length - PLACES_SHOWN }} 處</button>
      </template>

      <template v-else>
        <div class="rv-context">
          <p v-if="before" class="rv-around">{{ before }}</p>
          <p class="rv-now"><template v-for="(piece, at) in currentPieces" :key="at"><span v-if="piece.mark" class="proof-mark is-doubt">{{ piece.text }}</span><template v-else>{{ piece.text }}</template></template></p>
          <p v-if="after" class="rv-around">{{ after }}</p>
        </div>
        <button class="outline-button rv-play" type="button" title="聽這句（P）" @click="listenItem"><UiIcon name="volume" />聽 {{ clockLabel(item.startMs) }} 這句</button>
        <div v-if="item.suggestion && !editing" class="rv-suggestion">
          <span class="rv-label">建議</span>
          <p><template v-for="(part, at) in item.parts" :key="at"><template v-if="part.changed"><del v-if="part.was">{{ part.was }}</del><ins v-if="part.text">{{ part.text }}</ins></template><template v-else>{{ part.text }}</template></template></p>
        </div>
        <dl v-if="item.reason || item.heard" class="rv-evidence">
          <template v-if="item.reason"><dt>理由</dt><dd>{{ item.reason }}</dd></template>
          <template v-if="item.heard"><dt>重聽結果</dt><dd>{{ item.heard }}</dd></template>
        </dl>
      </template>
      <p v-if="spellings.length" class="study-note">{{ item.guess ? item.reason : "讀音分不出哪個才對。選一個，全片會一起改。" }}</p>
      <p v-else-if="isName && item.reason" class="study-note">{{ item.reason }}</p>

      <form v-if="editing" class="rv-edit" @submit.prevent="submitDraft">
        <label>
          <span>{{ isName ? "正確的寫法" : "正確的句子" }}</span>
          <input v-if="isName" v-model="draft" data-draft type="text" maxlength="200" autocomplete="off" :disabled="saving">
          <textarea v-else v-model="draft" data-draft rows="3" maxlength="10000" :disabled="saving"></textarea>
        </label>
        <label v-if="!isName" class="study-check"><input v-model="everywhere" type="checkbox" :disabled="saving"><span>這支影片其他同樣的寫法也一起改</span></label>
        <label v-if="!item.guess" class="study-check"><input v-model="remember" type="checkbox" :disabled="saving"><span>加入 AI 校正辭典，供日後校正參考</span></label>
        <div class="rv-actions">
          <button class="small-primary" type="submit" :disabled="saving">{{ item.guess ? "改成這個詞" : isName ? "全片改成這個寫法" : "儲存" }}</button>
          <button class="outline-button" type="button" :disabled="saving" @click="cancelEdit">取消</button>
        </div>
      </form>

      <template v-else-if="spellings.length">
        <div class="rv-actions" role="group" aria-label="選擇正確的寫法">
          <button v-for="(name, at) in spellings" :key="name" class="outline-button rv-spelling" type="button" :data-spelling="name" :title="`快捷鍵 ${at + 1}`" :disabled="saving" @click="choose(name)">{{ name }}</button>
        </div>
        <div v-if="!item.guess" class="rv-options">
          <label class="study-check"><input v-model="remember" type="checkbox" :disabled="saving"><span>加入 AI 校正辭典，供日後校正參考</span></label>
        </div>
        <button class="text-button" type="button" data-testid="review-edit" title="快捷鍵 E" :disabled="saving" @click="startEdit">都不對，自己改</button>
      </template>

      <template v-else>
        <div v-if="item.suggestion" class="rv-options">
          <label v-if="item.elsewhere > 0" class="study-check"><input v-model="everywhere" type="checkbox" :disabled="saving"><span>這支影片另外 {{ item.elsewhere }} 處也一起改</span></label>
          <label class="study-check"><input v-model="remember" type="checkbox" :disabled="saving"><span>加入 AI 校正辭典，供日後校正參考</span></label>
        </div>
        <div class="rv-actions">
          <button class="small-primary" type="button" data-testid="review-confirm" title="快捷鍵 A" :disabled="saving" @click="confirm">{{ item.suggestion ? "採用建議" : isName ? "寫對了" : "這樣沒錯" }}</button>
          <button v-if="item.suggestion" class="outline-button" type="button" data-testid="review-keep" title="快捷鍵 K" :disabled="saving" @click="keep">維持原文</button>
          <button class="outline-button" type="button" data-testid="review-edit" title="快捷鍵 E" :disabled="saving" @click="startEdit">{{ isName ? "改寫法" : "自己改" }}</button>
        </div>
      </template>
      <p v-if="error" class="study-error" role="alert">{{ error }}</p>
    </div>

    <div v-else class="study-empty">
      <h3 ref="question" tabindex="-1">{{ waiting.length ? `還有 ${waiting.length} 處沒有${minor ? "看" : "確認"}` : minor ? "小疑問都看完了" : "都確認完了" }}</h3>
      <p v-if="waiting.length">略過的地方會留著，之後再回來看也可以。</p>
      <p v-else-if="missing">改過的句子有 {{ missing }} 段需要重新翻譯。</p>
      <p v-else>逐字稿已經是你確認過的版本。</p>
      <div class="rv-actions">
        <button v-if="waiting.length" class="small-primary" type="button" @click="index = 0">從頭再看一次</button>
        <button v-else-if="missing" class="small-primary" type="button" data-testid="review-translate" :disabled="translating" @click="updateTranslations">更新譯文</button>
        <button class="outline-button" type="button" @click="emit('report')">看校正報告</button>
        <button class="outline-button" type="button" @click="emit('close')">回到逐字稿</button>
      </div>
    </div>

    <footer class="rv-footer">
      <p class="rv-notice" role="status">{{ notice }}</p>
      <button v-if="proofreading.canUndo" class="text-button" type="button" data-testid="review-undo" title="快捷鍵 Z" @click="undo"><UiIcon name="undo" />復原</button>
      <span class="rv-spacer"></span>
      <template v-if="item">
        <button class="text-button" type="button" :disabled="index === 0 || saving" @click="step(-1)">上一處</button>
        <button class="text-button" type="button" data-testid="review-skip" title="快捷鍵 S" :disabled="saving" @click="step(1)">略過</button>
      </template>
    </footer>
  </section>
</template>
