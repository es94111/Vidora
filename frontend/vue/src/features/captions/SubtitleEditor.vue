<script setup lang="ts">
/**
 * SubtitleEditor — 字幕編輯（W09, E01/E03/E04/E05/E06/E07, C10）.
 *
 * DOM/copy mirror the legacy `#subtitleEditorDialog` (index.html:433-465) and
 * app.ts:2879-3255: segment rows with inline 原文/譯文 correction
 * (合併上一段／合併下一段／刪除本段 while a row is open), the 譯文字幕 list
 * with text/time editing and merge/split, search with `<mark>` highlighting, the
 * import (ASS/SRT/WebVTT/JSON/plain — C10) and 自動轉錄 empty-state actions,
 * and the toolbar 切成短句／批次校正／版本 entries.
 *
 * Hard rules:
 * - Every save carries the editor's base revision and a 409 keeps the draft,
 *   offering 讀取遠端／比較／重試 (X12/E02/E06) — never auto-overwrite.
 * - Cue rows key by the server's cue id (stable keys, G11/E04).
 * - Dirty guard (E05): unsaved inline edits register a library guard probe so
 *   switching videos/deleting asks first and only clears on confirmation.
 * - Late responses never repaint after a video switch (L07/X10 — the store
 *   drops them; this component additionally ignores stale form submits).
 */
import { DEFAULT_REVIEW_ROUNDS } from "../../core/review";
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { useLibraryStore } from "../../stores/library";
import { useSessionStore } from "../../stores/session";
import { clockLabel } from "../../core/format";
import type { SubtitleSegmentInfo, TranslationCueInfo } from "../../api/types";
import CorrectionPasses from "../jobs/CorrectionPasses.vue";
import ReviewRounds from "../jobs/ReviewRounds.vue";
import { useCorrectionPasses } from "../jobs/quality";
import BaseDialog from "../../components/BaseDialog.vue";
import UiIcon from "../../components/UiIcon.vue";
import BatchEditDialog from "./BatchEditDialog.vue";
import RevisionDialog from "./RevisionDialog.vue";
import SaveConflictBar from "./SaveConflictBar.vue";
import {
  AI_KEY_HINT,
  TRANSCRIPTION_KEY_HINT,
  normaliseLanguageSelection,
  validateLanguageSelection,
} from "./glossary";
import { describeSaveFailure, failureMessage, type SaveFailureView } from "./conflict";
import { REPROCESS_COPY, runVideoProcessing } from "./reprocess";
import { useJobsStore } from "../../stores/jobs";
import { useWorkspaceConfirm } from "../workspace/confirmation";
import {
  CUE_DELETE_CONFIRM,
  canSplitCue,
  cueMatchesQuery,
  deleteCueOperation,
  formatCueSeconds,
  mergeCueOperation,
  parseCueSeconds,
  segmentMatchesQuery,
  translationSplitIndex,
  validateCueTime,
  validateSplitAt,
} from "./subtitleEditor";

const captions = useCaptionsStore();
const library = useLibraryStore();
const session = useSessionStore();
const jobs = useJobsStore();
const toast = useToast();
const confirmAction = useWorkspaceConfirm();

/* ── search (legacy debounced(renderTranscript, 200)) ─────────────────── */

const reviewRounds = ref(DEFAULT_REVIEW_ROUNDS);
const { passes: correctionPasses, resetPasses } = useCorrectionPasses();
watch(() => captions.videoId, () => {
  reviewRounds.value = DEFAULT_REVIEW_ROUNDS;
  resetPasses();
});
const query = ref("");
const shownQuery = ref("");
let searchTimer: ReturnType<typeof setTimeout> | null = null;

watch(query, (value) => {
  if (searchTimer !== null) clearTimeout(searchTimer);
  searchTimer = setTimeout(() => {
    searchTimer = null;
    shownQuery.value = value;
  }, 200);
});

onBeforeUnmount(() => {
  if (searchTimer !== null) clearTimeout(searchTimer);
});

const segments = computed(() => captions.segments);
const cues = computed(() => captions.translationCues);
const hasCues = computed(() => cues.value.length > 0);
const sourceTextById = computed(() => captions.sourceTextById);

const filteredSegments = computed<readonly SubtitleSegmentInfo[]>(() => {
  const needle = shownQuery.value;
  if (!needle.trim()) return segments.value;
  return segments.value.filter((segment) => segmentMatchesQuery(segment, hasCues.value, needle));
});

const filteredCues = computed<readonly TranslationCueInfo[]>(() => {
  const needle = shownQuery.value;
  const matches = !needle.trim()
    ? cues.value
    : cues.value.filter((cue) => cueMatchesQuery(cue, sourceTextById.value, needle));
  return matches;
});

/** 有獨立譯文時分成兩頁，一次只看一份清單；數字是目前符合搜尋的句數。中文影片只有一份字幕。 */
const tabbed = computed(() => hasCues.value && !captions.chineseOnly);
const chosenView = ref<"source" | "translation">("source");
const view = computed(() => tabbed.value ? chosenView.value : hasCues.value ? "translation" : "source");
const views = computed(() => [
  { id: "source" as const, label: "原文", count: filteredSegments.value.length },
  { id: "translation" as const, label: "譯文", count: filteredCues.value.length },
]);

/* ── inline edit state (the draft; cleared only on save/discard) ──────── */

const editingSegmentId = ref<string | null>(null);
const editingTranslationCueId = ref<string | null>(null);
const splittingTranslationCueId = ref<string | null>(null);

const sourceDraft = ref("");
const translationDraft = ref("");
const cueTextDraft = ref("");
const cueStartDraft = ref("");
const cueEndDraft = ref("");
const splitFirstDraft = ref("");
const splitSecondDraft = ref("");
const splitAtDraft = ref("");
const inlineFailure = ref<SaveFailureView | null>(null);
const cueFailure = ref<SaveFailureView | null>(null);
/** Cue-op (merge/delete) failures retry as the SAME op on the SAME base —
 *  never via saveSegment, which writes a different endpoint (matrix retry). */
const cueOpsFailure = ref<SaveFailureView | null>(null);
let cueOpsRetry: (() => void) | null = null;
const busy = ref(false);

const dirty = computed(() =>
  editingSegmentId.value !== null || editingTranslationCueId.value !== null
  || splittingTranslationCueId.value !== null || Boolean(batchRef.value?.isDirty()));

function clearDrafts(): void {
  editingSegmentId.value = null;
  editingTranslationCueId.value = null;
  splittingTranslationCueId.value = null;
  sourceDraft.value = "";
  translationDraft.value = "";
  cueTextDraft.value = "";
  cueStartDraft.value = "";
  cueEndDraft.value = "";
  splitFirstDraft.value = "";
  splitSecondDraft.value = "";
  splitAtDraft.value = "";
  inlineFailure.value = null;
  cueFailure.value = null;
}

/* ── E05 dirty guard ──────────────────────────────────────────────────── */

let unregisterGuard: (() => void) | null = null;
unregisterGuard = library.registerGuardProbe("subtitle-editor", () => dirty.value);
onBeforeUnmount(() => {
  unregisterGuard?.();
  unregisterGuard = null;
});

/* ── rows ─────────────────────────────────────────────────────────────── */

function segmentAt(position: number): SubtitleSegmentInfo | null {
  return segments.value[position] ?? null;
}

/** app.ts:3143-3151 — missing-translation placeholder from the engine. */
function translationText(segment: SubtitleSegmentInfo): string {
  if (hasCues.value || captions.chineseOnly) return "";
  return segment.translatedText || (segment.sourceText ? "（尚未翻譯）" : "");
}

function playbackRange(cue: TranslationCueInfo): string {
  const playing = captions.playbackCue(cue);
  return `${clockLabel(playing.startMs)}–${clockLabel(playing.endMs)}`;
}

function seekSource(sourceId: string): void {
  const source = captions.segmentById.get(sourceId);
  if (source) captions.requestSeek(captions.playbackStart(source));
}

/** 這個視窗會蓋住影片，所以只播放這一句的聲音，播完就停。 */
function playRow({ startMs, endMs }: { startMs: number; endMs: number }): void {
  captions.requestClip(startMs, endMs);
}

/** 打開一句就把游標放進文字框；存好後回到那一句的編輯鈕，不會跳回最上面。 */
const root = ref<HTMLElement | null>(null);
let opener: HTMLElement | null = null;

async function focusDraft(event?: Event): Promise<void> {
  if (event?.currentTarget instanceof HTMLElement) opener = event.currentTarget;
  await nextTick();
  root.value?.querySelector<HTMLElement>(".is-editing textarea")?.focus({ preventScroll: true });
}

async function closeDraft(): Promise<void> {
  clearDrafts();
  await nextTick();
  if (opener?.isConnected) opener.focus({ preventScroll: true });
}

/** Esc 收起還沒改過的草稿；改過的交給視窗去問要不要放棄。 */
function onDraftKeydown(event: KeyboardEvent, changed: boolean, save: () => Promise<void>): void {
  if (event.isComposing) return;
  if (event.key === "Escape" && !changed) {
    event.preventDefault();
    event.stopPropagation();
    void closeDraft();
  } else if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
    event.preventDefault();
    void save();
  }
}

/* ── segment edit (app.ts:3160-3255) ──────────────────────────────────── */

function editSegment(segment: SubtitleSegmentInfo, event?: Event): void {
  if (editingSegmentId.value === segment.id) {
    clearDrafts();
    return;
  }
  clearDrafts();
  editingSegmentId.value = segment.id;
  sourceDraft.value = segment.sourceText;
  translationDraft.value = segment.translatedText;
  void focusDraft(event);
}

function segmentChanged(segment: SubtitleSegmentInfo): boolean {
  return sourceDraft.value !== segment.sourceText || translationDraft.value !== segment.translatedText;
}

async function saveSegment(segment: SubtitleSegmentInfo): Promise<void> {
  if (busy.value) return;
  busy.value = true;
  inlineFailure.value = null;
  const sourceWasEdited = sourceDraft.value !== segment.sourceText;
  const body: { sourceText: string; translatedText?: string } = { sourceText: sourceDraft.value };
  if (!hasCues.value && !captions.chineseOnly) body.translatedText = translationDraft.value;
  try {
    const result = await captions.saveSegment(segment.id, body);
    void closeDraft();
    toast.show(
      "success",
      sourceWasEdited && result.translationCleared
        ? "字幕校正已儲存；原文已變更，舊譯文已清除，請重新翻譯"
        : "字幕校正已儲存",
    );
  } catch (cause) {
    // X12/E06: the textareas keep every character; only the failure shows.
    inlineFailure.value = describeSaveFailure(cause);
  } finally {
    busy.value = false;
  }
}

function segmentPosition(segment: SubtitleSegmentInfo): number {
  return segments.value.findIndex((item) => item.id === segment.id);
}

function mergeSegmentWith(segment: SubtitleSegmentInfo, direction: "previous" | "next"): void {
  const index = segmentPosition(segment);
  const target = direction === "previous" ? segmentAt(index - 1) : segmentAt(index + 1);
  if (!target) return;
  const operation = direction === "previous"
    ? mergeCueOperation(target.id, segment.id)
    : mergeCueOperation(segment.id, target.id);
  void applyCueOperations([operation], direction === "previous" ? "已合併上一段" : "已合併下一段");
}

async function deleteSegment(segment: SubtitleSegmentInfo): Promise<void> {
  const videoId = captions.videoId;
  const revision = captions.baseRevision;
  if (!await confirmAction(CUE_DELETE_CONFIRM, {
    title: "刪除這段字幕？", label: "刪除字幕", destructive: true,
  })) return;
  if (captions.videoId !== videoId || captions.baseRevision !== revision) return;
  await applyCueOperations([deleteCueOperation(segment.id)], "已刪除本段");
}

/** app.ts:4598-4638 `applyCueOperations` — one revision per call (E04). */
async function applyCueOperations(
  operations: Parameters<typeof captions.putSubtitles>[0],
  description: string,
): Promise<void> {
  if (busy.value) return;
  busy.value = true;
  inlineFailure.value = null;
  cueOpsFailure.value = null;
  cueOpsRetry = null;
  try {
    const result = await captions.putSubtitles(operations);
    if (!result.applied) {
      toast.show("success", "沒有需要變更的內容");
      return;
    }
    clearDrafts();
    toast.show("success", `${description}：${result.summary}（修訂 r${result.revision}，可從「版本」對照）`);
  } catch (cause) {
    cueOpsFailure.value = describeSaveFailure(cause);
    cueOpsRetry = () => { void applyCueOperations(operations, description); };
  } finally {
    busy.value = false;
  }
}

function retryCueOps(): void {
  cueOpsRetry?.();
}

/* ── translation cue edit (app.ts:2958-3095) ──────────────────────────── */

function cueOpen(cue: TranslationCueInfo): boolean {
  return editingTranslationCueId.value === cue.id || splittingTranslationCueId.value === cue.id;
}

function editCue(cue: TranslationCueInfo, event?: Event): void {
  if (cueOpen(cue)) {
    clearDrafts();
    return;
  }
  clearDrafts();
  editingTranslationCueId.value = cue.id;
  cueTextDraft.value = cue.text;
  cueStartDraft.value = formatCueSeconds(cue.startMs);
  cueEndDraft.value = formatCueSeconds(cue.endMs);
  void focusDraft(event);
}

function cueChanged(cue: TranslationCueInfo): boolean {
  return cueTextDraft.value !== cue.text || cueStartDraft.value !== formatCueSeconds(cue.startMs)
    || cueEndDraft.value !== formatCueSeconds(cue.endMs);
}

async function saveCue(cue: TranslationCueInfo): Promise<void> {
  if (busy.value) return;
  const startMs = parseCueSeconds(cueStartDraft.value);
  const endMs = parseCueSeconds(cueEndDraft.value);
  const invalid = validateCueTime(startMs, endMs);
  if (invalid) {
    cueFailure.value = { kind: "validation", message: invalid, remoteRevision: null, showActions: false };
    return;
  }
  busy.value = true;
  cueFailure.value = null;
  try {
    await captions.updateTranslationCue(cue.id, { startMs, endMs, text: cueTextDraft.value });
    void closeDraft();
    toast.show("success", "譯文字幕已儲存");
  } catch (cause) {
    cueFailure.value = describeSaveFailure(cause);
  } finally {
    busy.value = false;
  }
}

function mergeCueWith(cue: TranslationCueInfo, position: number, direction: "previous" | "next"): void {
  // The adjacency pair must come from the CLICKED row (legacy app.ts:2944-2950
  // computed it per rendered row) — never from whichever cue happens to be
  // open in the inline editor, or two unrelated cues get merged.
  const list = editingTranslationCueId.value ? cues.value : filteredCues.value;
  const index = list.findIndex((item) => item.id === cue.id);
  const fallback = index >= 0 ? index : position;
  const target = direction === "previous" ? list[fallback - 1] ?? null : list[fallback + 1] ?? null;
  if (!cue || !target) return;
  void applyCueMutation(
    () => captions.mergeTranslationCues(direction === "previous" ? [target.id, cue.id] : [cue.id, target.id]),
    "已合併譯文字幕",
  );
}

function startSplit(cue: TranslationCueInfo): void {
  clearDrafts();
  splittingTranslationCueId.value = cue.id;
  const splitIndex = translationSplitIndex(cue.text);
  splitFirstDraft.value = cue.text.slice(0, splitIndex);
  splitSecondDraft.value = cue.text.slice(splitIndex);
  splitAtDraft.value = ((cue.startMs + cue.endMs) / 2000).toFixed(3);
  void focusDraft();
}

async function saveSplit(cue: TranslationCueInfo): Promise<void> {
  if (busy.value) return;
  const splitAt = Math.round(Number(splitAtDraft.value) * 1000);
  const invalid = validateSplitAt(cue.startMs, cue.endMs, splitAt);
  if (invalid) {
    cueFailure.value = { kind: "validation", message: invalid, remoteRevision: null, showActions: false };
    return;
  }
  busy.value = true;
  cueFailure.value = null;
  try {
    await captions.splitTranslationCue(cue.id, {
      firstText: splitFirstDraft.value,
      secondText: splitSecondDraft.value,
      splitAtMs: splitAt,
    });
    clearDrafts();
    toast.show("success", "已拆分譯文字幕");
  } catch (cause) {
    cueFailure.value = describeSaveFailure(cause);
  } finally {
    busy.value = false;
  }
}

/** app.ts:2879-2889 `subtitleCueMutation` — success copy verbatim.
 *  Failures share the cue-op channel (visible bar outside the row forms) so
 *  重試 re-invokes THIS mutation — never the open editor's save — and the
 *  failure is never silent with no editor open (E06/S02). */
async function applyCueMutation(action: () => Promise<void>, message: string): Promise<void> {
  if (busy.value) return;
  busy.value = true;
  cueOpsFailure.value = null;
  cueOpsRetry = null;
  try {
    await action();
    clearDrafts();
    toast.show("success", message);
  } catch (cause) {
    cueOpsFailure.value = describeSaveFailure(cause);
    cueOpsRetry = () => { void applyCueMutation(action, message); };
  } finally {
    busy.value = false;
  }
}

function cueSourceLabel(cue: TranslationCueInfo, sourceId: string): { text: string; title: string; disabled: boolean } {
  const source = captions.segmentById.get(sourceId);
  const startMs = source ? captions.playbackStart(source) : captions.playbackCue(cue).startMs;
  const excerpt = source?.sourceText || `原文片段 ${sourceId}`;
  const range = cue.sourceWordRanges.find((item) => item.segmentId === sourceId);
  return {
    text: `${clockLabel(startMs)} · ${excerpt.slice(0, 26)}${excerpt.length > 26 ? "…" : ""}${range ? `（詞 ${range.wordStart + 1}–${range.wordEnd + 1}）` : ""}`,
    title: source?.sourceText || "來源字幕已不存在",
    disabled: !source,
  };
}

/* ── toolbar actions ──────────────────────────────────────────────────── */

const batchOpen = ref(false);
const batchRef = ref<{ isDirty: () => boolean; discardDraft: () => void } | null>(null);
const revisionOpen = ref(false);
const revisionMode = ref<"list" | "compare">("list");
const fileInput = ref<HTMLInputElement | null>(null);

/** app.ts:4693-4728 `splitLongCues` (confirm copy verbatim). */
function splitLong(): void {
  void (async () => {
    try {
      await captions.runSplitLong((message) => confirmAction(message, {
        title: "切成短句？", label: "切成短句",
      }));
    } catch (cause) {
      toast.show("error", failureMessage(cause));
    }
  })();
}

/** app.ts:2838-2855 `importTranscript` (C10 — an error never breaks subtitles). */
async function importFile(event: Event): Promise<void> {
  const target = event.target;
  if (!(target instanceof HTMLInputElement)) return;
  const file = target.files?.[0] ?? null;
  if (!file || !captions.videoId) return;
  try {
    const text = await file.text();
    const count = await captions.importTranscript(text, file.name);
    toast.show("success", `已匯入 ${count} 個字幕片段`);
    // app.ts:2852 — refresh the subtitle content explicitly: the attach
    // watcher is keyed on id/mediaKey, so the refetched detail alone would
    // leave the imported data stranded (reloadSubtitles keeps drafts and
    // moves baseRevision to the server's).
    await library.refresh(captions.videoId).catch(() => undefined);
    await captions.reloadSubtitles().catch(() => undefined);
    void captions.autoFillMissingTranslations();
  } catch (cause) {
    toast.show("error", failureMessage(cause));
  } finally {
    target.value = "";
  }
}

const processingRequest = ref<"transcribe" | "reprocess" | null>(null);

/** app.ts:3430-3444 `runTranscription` (guards + notices verbatim). */
function transcribe(): void {
  void (async () => {
    if (processingRequest.value) return;
    const video = library.currentVideo;
    if (!video?.hasMedia) {
      toast.show("error", "請先上傳影片");
      return;
    }
    if (!session.capabilities?.transcriptionAvailable) {
      toast.show("error", TRANSCRIPTION_KEY_HINT);
      return;
    }
    const selection = validateLanguageSelection(normaliseLanguageSelection(
      captions.language ?? { mode: "auto", ids: [], detected: null, detectedLabel: null, mismatch: false },
    ));
    if ("error" in selection) {
      toast.show("error", selection.error);
      return;
    }
    processingRequest.value = "transcribe";
    try {
      await captions.startVideoJob("transcribe", {
        language_selection: selection,
        review_rounds: reviewRounds.value,
        correction_passes: correctionPasses.value,
      }, "");
      toast.show("success", session.capabilities?.aiAvailable
        ? "已排入背景轉錄；轉錄、AI 校正與後續處理的進度可在「處理工作」查看"
        : "已排入背景轉錄；完成後字幕會自動更新，可關閉頁面稍後回來");
    } catch (cause) {
      toast.show("error", failureMessage(cause));
    } finally {
      processingRequest.value = null;
    }
  })();
}

/** app.ts:3446-3456 `runTranslation` (候選翻譯 job start). */
function retranslate(): void {
  void (async () => {
    const video = library.currentVideo;
    if (!video || !segments.value.length) return;
    if (!session.capabilities?.aiAvailable) {
      toast.show("error", AI_KEY_HINT);
      return;
    }
    try {
      await captions.startVideoJob("translate_preview", { review_rounds: reviewRounds.value }, "");
      toast.show("success", "已在背景產生候選翻譯；完成後可逐段比較，再選擇是否套用");
    } catch (cause) {
      toast.show("error", failureMessage(cause));
    }
  })();
}

/** 統一譯法: one consistency pass over the translated cues (術語表 + 全片一致). */
function unifyTerms(): void {
  void (async () => {
    const video = library.currentVideo;
    if (!video || !segments.value.length) return;
    if (!session.capabilities?.aiAvailable) {
      toast.show("error", AI_KEY_HINT);
      return;
    }
    try {
      await captions.startVideoJob("unify_terms", {}, "");
      toast.show("success", "已在背景統一譯法；完成後字幕會自動更新，舊譯文會存為字幕修訂版本");
    } catch (cause) {
      toast.show("error", failureMessage(cause));
    }
  })();
}

/** 補翻缺漏: translate only the segments still marked「（尚未翻譯）」. */
const missingTranslationCount = computed(() => captions.missingTranslationCount);

function fillMissingTranslations(): void {
  void (async () => {
    const video = library.currentVideo;
    if (!video || !missingTranslationCount.value) return;
    if (!video.hasMedia) {
      toast.show("error", "請先上傳影片");
      return;
    }
    if (!session.capabilities?.aiAvailable) {
      toast.show("error", AI_KEY_HINT);
      return;
    }
    const count = missingTranslationCount.value;
    try {
      if (await captions.autoFillMissingTranslations({ manual: true })) {
        toast.show("success", `已在背景補翻 ${count} 段尚未翻譯的字幕；既有譯文保持不變`);
      }
    } catch (cause) {
      toast.show("error", failureMessage(cause));
    }
  })();
}

/* ── 重新執行全流程 (P6 留白④, app.ts:5670-5683) ───────────────────────── */

/** app.ts:5506-5517 `renderProcessingStatus` gates + titles, verbatim. */
const reprocessActive = computed(() =>
  jobs.activeJobs.some((job) => job.videoId === captions.videoId));
const reprocessDisabled = computed(() => {
  const video = library.currentVideo;
  return processingRequest.value !== null || !video?.hasMedia
    || !session.capabilities?.aiAvailable
    || !session.capabilities?.transcriptionAvailable
    || reprocessActive.value;
});
const reprocessTitle = computed(() => {
  if (!session.capabilities?.transcriptionAvailable) return REPROCESS_COPY.transcriptionKeyHint;
  if (!session.capabilities?.aiAvailable) return REPROCESS_COPY.aiKeyHint;
  return reprocessActive.value ? REPROCESS_COPY.activeTitle : REPROCESS_COPY.readyTitle;
});

/** app.ts:5670-5683 `startVideoProcessing` through the shared flow module. */
async function reprocessAll(): Promise<void> {
  if (processingRequest.value) return;
  const videoId = captions.videoId;
  const revision = captions.baseRevision;
  processingRequest.value = "reprocess";
  try {
    await runVideoProcessing({
      hasMedia: Boolean(library.currentVideo?.hasMedia),
      transcriptionAvailable: Boolean(session.capabilities?.transcriptionAvailable),
      aiAvailable: Boolean(session.capabilities?.aiAvailable),
      hasSegments: segments.value.length > 0,
      language: captions.language ?? null,
      confirm: (message) => confirmAction(message, {
        title: "重新處理影片？", label: "重新處理", destructive: true,
      }),
      isCurrent: () => captions.videoId === videoId && captions.baseRevision === revision,
      notify: (message, isError) => toast.show(isError ? "error" : "success", message),
      start: async (selection) => {
        await captions.startVideoProcessing(selection, reviewRounds.value, correctionPasses.value);
      },
    });
  } finally {
    processingRequest.value = null;
  }
}

/* ── 409 recovery (X12/E02) ───────────────────────────────────────────── */

/** 讀取遠端: refresh segments/base; the inline drafts survive (X12). */
async function reloadRemote(): Promise<void> {
  try {
    await captions.reloadSubtitles();
    toast.show("success", `已重新載入字幕（修訂 r${captions.baseRevision ?? 0}），播放與對話不會被重設`);
    inlineFailure.value = null;
    cueFailure.value = null;
  } catch (cause) {
    toast.show("error", failureMessage(cause));
  }
}

function openCompare(): void {
  revisionMode.value = "compare";
  revisionOpen.value = true;
}

function openBatch(): void {
  batchOpen.value = true;
}

function openRevisions(): void {
  revisionMode.value = "list";
  revisionOpen.value = true;
}

function closeNested(): void {
  batchOpen.value = false;
  revisionOpen.value = false;
}

defineExpose({
  isDirty: () => dirty.value,
  discardDraft: () => {
    clearDrafts();
    batchRef.value?.discardDraft();
  },
});
</script>

<template>
  <section ref="root" class="subtitle-editor" data-testid="subtitle-editor">
    <SaveConflictBar
      v-if="cueOpsFailure"
      :failure="cueOpsFailure"
      @reload="reloadRemote"
      @compare="openCompare"
      @retry="retryCueOps"
    />
    <div v-if="segments.length" class="transcript-tools">
      <label class="search-box"><UiIcon name="search" /><input v-model="query" type="search" placeholder="搜尋字幕" aria-label="搜尋字幕"></label>
      <button class="outline-button" type="button" title="把長字幕依句子切成短句" @click="splitLong">切成短句</button>
      <button class="outline-button" type="button" title="用尋找與取代一次改全部字幕" @click="openBatch">批次校正</button>
      <button class="outline-button" type="button" title="比較或還原先前的字幕" @click="openRevisions">版本</button>
    </div>

    <div v-if="segments.length === 0" class="transcript-empty" data-testid="transcript-empty">
      <UiIcon name="file-text" />
      <strong>這部影片還沒有字幕</strong>
      <span>可以讓 AI 聽寫，或匯入 ASS、SRT、WebVTT、JSON 與純文字檔</span>
      <div class="empty-actions">
        <button class="small-primary" type="button" title="需要設定語音辨識服務" :disabled="processingRequest !== null"
          :aria-busy="processingRequest === 'transcribe' ? 'true' : undefined"
          @click="transcribe">{{ processingRequest === "transcribe" ? "正在送出轉錄…" : "自動轉錄" }}</button>
        <button class="outline-button" type="button" @click="fileInput?.click()">匯入字幕</button>
      </div>
    </div>

    <!-- P6 留白④ wired: 重新執行全流程 (index.html:177, app.ts:5670). -->
    <details class="editor-reprocess" :open="segments.length === 0">
      <summary>{{ segments.length ? "重新處理" : "處理設定" }}<UiIcon name="chevron-down" /></summary>
      <div class="processing-settings" role="group" aria-label="處理設定">
        <CorrectionPasses v-model="correctionPasses" :disabled="processingRequest !== null" />
        <ReviewRounds v-model="reviewRounds" :subject="captions.chineseOnly ? '摘要' : '翻譯與摘要'" :disabled="processingRequest !== null" />
      </div>
      <div class="editor-reprocess-actions">
        <button
          class="outline-button"
          type="button"
          data-testid="reprocess-video-button"
          :disabled="reprocessDisabled"
          :title="reprocessTitle"
          @click="reprocessAll"
        >{{ processingRequest === "reprocess" ? "正在送出…" : library.currentVideo?.playerMedia?.playback?.background && segments.length === 0 ? "開始處理" : captions.chineseOnly ? REPROCESS_COPY.chineseButton : REPROCESS_COPY.button }}</button>
        <template v-if="segments.length">
          <button v-if="!captions.chineseOnly" class="outline-button" type="button" title="先產生候選譯文供逐段比較" @click="retranslate">重新翻譯（先比較）</button>
          <button
            v-if="!captions.chineseOnly"
            class="outline-button"
            type="button"
            data-testid="unify-terms-button"
            title="統一全片同一詞彙的譯法（依術語表）"
            @click="unifyTerms"
          >統一譯法</button>
        </template>
      </div>
    </details>
    <input
      ref="fileInput"
      type="file"
      hidden
      accept=".ass,.ssa,.srt,.vtt,.txt,.json,text/vtt,text/plain,application/json"
      @change="importFile"
    >

    <div v-if="tabbed" class="editor-views" role="tablist" aria-label="字幕種類">
      <button
        v-for="entry in views"
        :id="`editorTab-${entry.id}`"
        :key="entry.id"
        type="button"
        role="tab"
        :aria-selected="view === entry.id ? 'true' : 'false'"
        :aria-controls="`editorPane-${entry.id}`"
        @click="chosenView = entry.id"
      >{{ entry.label }}<span class="count-pill">{{ entry.count }}</span></button>
    </div>

    <div
      id="editorPane-source"
      class="transcript-list"
      data-testid="transcript-list"
      :role="tabbed ? 'tabpanel' : undefined"
      :aria-labelledby="tabbed ? 'editorTab-source' : undefined"
      :hidden="view !== 'source'"
    >
      <article
        v-for="segment in filteredSegments"
        :key="segment.id"
        class="transcript-row"
        :class="{ 'is-editing': editingSegmentId === segment.id }"
        :data-segment-id="segment.id"
      >
        <button class="transcript-time" type="button" @click="seekSource(segment.id)">{{ clockLabel(captions.playbackStart(segment)) }}</button>
        <div class="transcript-copy">
          <template v-if="editingSegmentId !== segment.id">
            <p>{{ segment.sourceText }}</p>
            <p
              v-if="translationText(segment)"
              class="translation"
              :class="{ 'missing-translation': !segment.translatedText && hasCues === false }"
            >{{ translationText(segment) }}</p>
          </template>
          <form
            v-else
            class="transcript-editor"
            @submit.prevent="saveSegment(segment)"
            @keydown="onDraftKeydown($event, segmentChanged(segment), () => saveSegment(segment))"
          >
            <textarea v-model="sourceDraft" :aria-label="captions.chineseOnly ? '字幕' : '原文字幕'"></textarea>
            <textarea
              v-if="!hasCues && !captions.chineseOnly"
              v-model="translationDraft"
              aria-label="繁體中文翻譯"
              placeholder="繁體中文翻譯（選填）"
            ></textarea>
            <div class="transcript-editor-actions">
              <button
                class="text-button"
                type="button"
                :disabled="segmentPosition(segment) <= 0"
                @click="mergeSegmentWith(segment, 'previous')"
              >合併上一段</button>
              <button
                class="text-button"
                type="button"
                :disabled="segmentPosition(segment) >= segments.length - 1"
                @click="mergeSegmentWith(segment, 'next')"
              >合併下一段</button>
              <button class="text-button is-danger" type="button" @click="deleteSegment(segment)">刪除本段</button>
              <button class="small-primary" type="submit" :disabled="busy">儲存校正</button>
            </div>
            <SaveConflictBar
              v-if="inlineFailure"
              :failure="inlineFailure"
              @reload="reloadRemote"
              @compare="openCompare"
              @retry="saveSegment(segment)"
            />
          </form>
        </div>
        <div class="transcript-row-actions">
          <button v-if="captions.hasMedia" class="icon-button" type="button" aria-label="播放這一句" title="播放這一句" @click="playRow(captions.playbackSegment(segment))"><UiIcon name="volume" /></button>
          <button
            class="icon-button"
            type="button"
            :aria-label="editingSegmentId === segment.id ? '取消編輯' : '編輯這一句'"
            :title="editingSegmentId === segment.id ? '取消編輯' : '編輯這一句'"
            :aria-expanded="editingSegmentId === segment.id ? 'true' : 'false'"
            @click="editSegment(segment, $event)"
          ><UiIcon :name="editingSegmentId === segment.id ? 'x' : 'pencil'" /></button>
        </div>
      </article>
      <div v-if="shownQuery && filteredSegments.length === 0" class="transcript-empty">沒有符合的字幕</div>
    </div>

    <section
      v-if="hasCues"
      id="editorPane-translation"
      class="translation-cues-section"
      :role="tabbed ? 'tabpanel' : undefined"
      :aria-labelledby="tabbed ? 'editorTab-translation' : undefined"
      :hidden="view !== 'translation'"
    >
      <p v-if="tabbed" class="field-note">譯文的時間與分段可以和原文不同，在這裡調整不會改到原文。</p>
      <div v-if="shownQuery && filteredCues.length === 0" class="transcript-empty">沒有符合的字幕</div>
      <div class="translation-cue-list">
        <article
          v-for="(cue, index) in filteredCues"
          :key="cue.id"
          class="transcript-row translation-cue-row"
          :class="{ 'is-editing': cueOpen(cue) }"
          :data-cue-id="cue.id"
        >
          <button class="transcript-time translation-cue-time" type="button" @click="captions.requestSeek(captions.playbackCue(cue).startMs)">{{ playbackRange(cue) }}</button>
          <div class="transcript-copy">
            <p v-if="!cueOpen(cue)">{{ cue.text }}</p>
            <form
              v-if="editingTranslationCueId === cue.id"
              class="transcript-editor"
              @submit.prevent="saveCue(cue)"
              @keydown="onDraftKeydown($event, cueChanged(cue), () => saveCue(cue))"
            >
              <textarea v-model="cueTextDraft" required :aria-label="tabbed ? '譯文' : '字幕'"></textarea>
              <div class="cue-times">
                <label>開始（秒）<input v-model="cueStartDraft" type="number" min="0" step="0.001"></label>
                <label>結束（秒）<input v-model="cueEndDraft" type="number" min="0" step="0.001"></label>
              </div>
              <div class="transcript-editor-actions">
                <button class="text-button" type="button" :disabled="index === 0 || Boolean(shownQuery)" @click="mergeCueWith(cue, index, 'previous')">合併上一段</button>
                <button class="text-button" type="button" :disabled="index >= filteredCues.length - 1 || Boolean(shownQuery)" @click="mergeCueWith(cue, index, 'next')">合併下一段</button>
                <button class="text-button" type="button" :disabled="!canSplitCue(cue) || Boolean(shownQuery)" @click="startSplit(cue)">拆成兩段</button>
                <button class="small-primary" type="submit" :disabled="busy">{{ tabbed ? "儲存譯文" : "儲存校正" }}</button>
              </div>
              <SaveConflictBar
                v-if="cueFailure"
                :failure="cueFailure"
                @reload="reloadRemote"
                @compare="openCompare"
                @retry="saveCue(cue)"
              />
            </form>
            <form
              v-if="splittingTranslationCueId === cue.id"
              class="transcript-editor"
              @submit.prevent="saveSplit(cue)"
              @keydown="onDraftKeydown($event, true, () => saveSplit(cue))"
            >
              <textarea v-model="splitFirstDraft" required aria-label="第一段譯文"></textarea>
              <textarea v-model="splitSecondDraft" required aria-label="第二段譯文"></textarea>
              <div class="cue-times">
                <label>第二段開始（秒）<input
                  v-model="splitAtDraft"
                  type="number"
                  :min="String((cue.startMs + 1) / 1000)"
                  :max="String((cue.endMs - 1) / 1000)"
                  step="0.001"
                ></label>
              </div>
              <div class="transcript-editor-actions">
                <button class="small-primary" type="submit" :disabled="busy">確認拆分</button>
              </div>
              <SaveConflictBar
                v-if="cueFailure && splittingTranslationCueId === cue.id"
                :failure="cueFailure"
                @reload="reloadRemote"
                @compare="openCompare"
                @retry="saveSplit(cue)"
              />
            </form>
            <div v-if="tabbed" class="translation-cue-sources">
              <template v-if="cue.sourceSegmentIds.length">
                <button
                  v-for="sourceId in cue.sourceSegmentIds"
                  :key="sourceId"
                  class="translation-cue-source"
                  type="button"
                  :title="cueSourceLabel(cue, sourceId).title"
                  :disabled="cueSourceLabel(cue, sourceId).disabled"
                  @click="seekSource(sourceId)"
                >{{ cueSourceLabel(cue, sourceId).text }}</button>
              </template>
              <span v-else>沒有對應的原文</span>
            </div>
          </div>
          <div class="transcript-row-actions">
            <button v-if="captions.hasMedia" class="icon-button" type="button" aria-label="播放這一句" title="播放這一句" @click="playRow(captions.playbackCue(cue))"><UiIcon name="volume" /></button>
            <button
              class="icon-button"
              type="button"
              :aria-label="cueOpen(cue) ? '取消編輯' : '編輯這一句'"
              :title="cueOpen(cue) ? '取消編輯' : '編輯這一句'"
              :aria-expanded="cueOpen(cue) ? 'true' : 'false'"
              @click="editCue(cue, $event)"
            ><UiIcon :name="cueOpen(cue) ? 'x' : 'pencil'" /></button>
          </div>
        </article>
      </div>
    </section>

    <div v-if="segments.length" class="transcript-footer" data-testid="transcript-footer">
      <span>字幕時間會對應影片原始時間軸</span>
      <button
        v-if="missingTranslationCount"
        class="text-button"
        type="button"
        data-testid="fill-missing-translations"
        title="只翻譯尚未翻譯的段落，保留既有譯文"
        @click="fillMissingTranslations"
      >補翻缺漏（{{ missingTranslationCount }} 段）</button>
    </div>

    <BaseDialog :open="batchOpen" label="批次校正字幕" @request-close="closeNested">
      <BatchEditDialog ref="batchRef" :open="batchOpen" @compare="openCompare" @close="closeNested" />
    </BaseDialog>
    <BaseDialog :open="revisionOpen" :label="revisionMode === 'compare' ? '字幕版本比較' : '字幕版本'" @request-close="closeNested">
      <RevisionDialog :open="revisionOpen" :mode="revisionMode" />
    </BaseDialog>
  </section>
</template>
