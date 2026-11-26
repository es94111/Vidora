<script setup lang="ts">
/**
 * GlossaryPanel — 詞庫與語言（W09, E08/E10）.
 *
 * Four legacy surfaces in one workspace panel, copy verbatim:
 * - 影片術語 (index.html:267-274, app.ts:3383-3419) — per-video terms.
 * - 翻譯術語 (`#lexiconDialog`, index.html:561-577, app.ts:5033-5120).
 * - 轉錄校正詞庫 (`#correctionLexiconDialog`, index.html:579-600,
 *   app.ts:5122-5282) — rules stay **literal text** (E08): the UI never turns
 *   a rule into a regex; the semantics copy comes from the server docs line.
 * - 語音語言 (index.html:180-188, app.ts:4835-5023).
 *
 * E08/E10 hard rules: unsaved changes are protected (close asks
 *「轉錄校正詞庫有未儲存的變更，要放棄嗎？」and only an explicit discard clears
 * the draft), and a save conflict (409 or any failure) KEEPS the draft — the
 * recovery strip offers 讀取遠端／比較／重試 and nothing auto-overwrites
 * (X12). Each lexicon keeps its own base revision — never a shared one.
 */
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { useLibraryStore } from "../../stores/library";
import { useWorkspaceConfirm } from "../workspace/confirmation";
import type { GlossaryTermInfo, LanguageInfo, LexiconEntryInfo } from "../../api/types";
import SaveConflictBar from "./SaveConflictBar.vue";
import { describeSaveFailure, failureMessage, LEXICON_CONFLICT_MESSAGE, type SaveFailureView } from "./conflict";
import {
  CORRECTION_COPY,
  CORRECTION_EMPTY,
  GLOSSARY_COPY,
  LANGUAGE_CANDIDATE_HINT,
  LANGUAGE_MODE_OPTIONS,
  LEXICON_COPY,
  LEXICON_EMPTY,
  addCorrectionRule,
  addLanguageCandidateOutcome,
  addLexiconEntry,
  buildGlossaryTerm,
  candidateRemoveLabel,
  correctionRemoveLabel,
  correctionStatus,
  glossaryRemoveLabel,
  languageDetectionNote,
  languageLabel,
  languageOptionLabel,
  languageSavedNotice,
  lexiconImportSummary,
  lexiconRemoveLabel,
  lexiconStatus,
  mergeLexiconEntries,
  normaliseLanguageSelection,
  parseGlossaryCSV,
  removedEntryMessage,
  removeLanguageCandidate,
  type GlossaryCSVRow,
} from "./glossary";

const captions = useCaptionsStore();
const library = useLibraryStore();
const toast = useToast();
const confirmAction = useWorkspaceConfirm();

/* ── 影片術語 (app.ts:3383-3419) ─────────────────────────────────────── */

const glossarySource = ref("");
const glossaryTarget = ref("");
const glossary = computed<readonly GlossaryTermInfo[]>(() => captions.settings.glossary);

async function addGlossaryTerm(): Promise<void> {
  const outcome = buildGlossaryTerm(glossarySource.value, glossaryTarget.value);
  if ("error" in outcome) {
    toast.show("error", outcome.error);
    return;
  }
  try {
    await captions.updateGlossary([...glossary.value, outcome]);
    glossarySource.value = "";
    glossaryTarget.value = "";
    toast.show("success", GLOSSARY_COPY.saved);
  } catch (cause) {
    toast.show("error", failureMessage(cause));
  }
}

async function removeGlossaryTerm(index: number): Promise<void> {
  const next = glossary.value.filter((_, position) => position !== index);
  try {
    await captions.updateGlossary(next);
    toast.show("success", GLOSSARY_COPY.saved);
  } catch (cause) {
    toast.show("error", failureMessage(cause));
  }
}

/* ── 翻譯術語 (app.ts:5033-5120) ─────────────────────────────────────── */

const lexiconSource = ref("");
const lexiconTarget = ref("");
const lexiconStatusText = ref("");
const lexiconFailure = ref<SaveFailureView | null>(null);
const lexiconCompare = ref<readonly LexiconEntryInfo[] | null>(null);
const busy = ref(false);

function renderLexiconStatus(message = ""): void {
  lexiconStatusText.value = message || lexiconStatus(
    captions.lexiconDraft,
    captions.lexicon.limit,
    captions.lexicon.maxSourceLength,
  );
}

async function loadLexicon(): Promise<void> {
  busy.value = true;
  try {
    await captions.loadLexicon();
    renderLexiconStatus(LEXICON_COPY.loadDone);
    lexiconFailure.value = null;
    lexiconCompare.value = null;
  } catch (cause) {
    lexiconStatusText.value = `${LEXICON_COPY.loadFailed}${failureMessage(cause)}`;
  } finally {
    busy.value = false;
  }
}

function addLexicon(): void {
  const outcome = addLexiconEntry(
    captions.lexiconDraft,
    lexiconSource.value,
    lexiconTarget.value,
    captions.lexicon.limit,
  );
  if (outcome.kind === "error") {
    toast.show("error", outcome.message);
    return;
  }
  // The store draft is replaced immutably so the rows re-render (G08).
  captions.lexiconDraft = [...captions.lexiconDraft];
  captions.lexiconDirty = true;
  lexiconSource.value = "";
  lexiconTarget.value = "";
  renderLexiconStatus(outcome.message);
}

function removeLexicon(index: number): void {
  const entry = captions.lexiconDraft[index];
  captions.lexiconDraft.splice(index, 1);
  captions.lexiconDraft = [...captions.lexiconDraft];
  captions.lexiconDirty = true;
  renderLexiconStatus(removedEntryMessage(entry?.source ?? ""));
}

/* ── CSV 匯入（術語庫） ───────────────────────────────────────────────── */

const lexiconImportInput = ref<HTMLInputElement | null>(null);

function pickLexiconCSV(): void {
  lexiconImportInput.value?.click();
}

/** Merge one or more glossary CSVs into the draft; saving stays explicit. */
async function importLexiconCSV(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement;
  const files = Array.from(input.files ?? []);
  input.value = "";
  if (!files.length) return;
  busy.value = true;
  try {
    const rows: GlossaryCSVRow[] = [];
    let parseSkipped = 0;
    for (const file of files) {
      const parsed = parseGlossaryCSV(await file.text());
      rows.push(...parsed.rows);
      parseSkipped += parsed.skipped;
    }
    const merged = mergeLexiconEntries(captions.lexiconDraft, rows, captions.lexicon.limit);
    merged.skipped += parseSkipped;
    captions.lexiconDraft = merged.entries;
    captions.lexiconDirty = true;
    const summary = lexiconImportSummary(merged);
    renderLexiconStatus(summary);
    toast.show("success", summary);
  } catch (cause) {
    toast.show("error", `${LEXICON_COPY.importFailed}${failureMessage(cause)}`);
  } finally {
    busy.value = false;
  }
}

async function saveLexicon(): Promise<void> {
  busy.value = true;
  lexiconFailure.value = null;
  try {
    await captions.saveLexicon();
    renderLexiconStatus(LEXICON_COPY.saved(captions.lexiconDraft.length));
    toast.show("success", LEXICON_COPY.savedNotice);
  } catch (cause) {
    // E08/E10: the draft stays exactly as typed.
    lexiconFailure.value = describeSaveFailure(cause, () => LEXICON_CONFLICT_MESSAGE);
  } finally {
    busy.value = false;
  }
}

/* ── 轉錄校正詞庫 (app.ts:5122-5282) ──────────────────────────────────── */

const correctionSource = ref("");
const correctionTarget = ref("");
const correctionStatusText = ref("");
const correctionFailure = ref<SaveFailureView | null>(null);
const correctionCompare = ref<readonly LexiconEntryInfo[] | null>(null);

function renderCorrectionStatus(message = ""): void {
  correctionStatusText.value = message || correctionStatus(
    captions.correctionDraft,
    captions.correctionLexicon.limit,
    captions.correctionLexicon.maxFieldLength,
  );
}

async function loadCorrection(): Promise<void> {
  busy.value = true;
  try {
    await captions.loadCorrectionLexicon();
    renderCorrectionStatus(CORRECTION_COPY.loadDone);
    correctionFailure.value = null;
    correctionCompare.value = null;
  } catch (cause) {
    correctionStatusText.value = `${CORRECTION_COPY.loadFailed}${failureMessage(cause)}`;
  } finally {
    busy.value = false;
  }
}

function addCorrection(): void {
  const outcome = addCorrectionRule(
    captions.correctionDraft,
    correctionSource.value,
    correctionTarget.value,
    captions.correctionLexicon.limit,
  );
  if (outcome.kind === "error") {
    toast.show("error", outcome.message);
    return;
  }
  captions.correctionDraft = [...captions.correctionDraft];
  captions.correctionDirty = true;
  correctionSource.value = "";
  correctionTarget.value = "";
  renderCorrectionStatus(outcome.message);
}

function editCorrection(entry: LexiconEntryInfo): void {
  correctionSource.value = entry.source;
  correctionTarget.value = entry.target;
  renderCorrectionStatus(`正在編輯「${entry.source}」，按「新增」會用新內容取代。`);
}

function removeCorrection(index: number): void {
  const entry = captions.correctionDraft[index];
  captions.correctionDraft.splice(index, 1);
  captions.correctionDraft = [...captions.correctionDraft];
  captions.correctionDirty = true;
  renderCorrectionStatus(removedEntryMessage(entry?.source ?? ""));
}

async function saveCorrection(): Promise<void> {
  busy.value = true;
  correctionFailure.value = null;
  try {
    await captions.saveCorrectionLexicon();
    renderCorrectionStatus(CORRECTION_COPY.saved(captions.correctionDraft.length));
    toast.show("success", CORRECTION_COPY.savedNotice);
  } catch (cause) {
    // app.ts:5232-5239 — the draft survives every failure (E08).
    correctionFailure.value = describeSaveFailure(cause, () => LEXICON_CONFLICT_MESSAGE);
  } finally {
    busy.value = false;
  }
}

/** 讀取遠端 (E10): refresh the base/remote copy only — the draft survives (X12). */
async function reloadBase(kind: "lexicon" | "correction"): Promise<void> {
  try {
    if (kind === "lexicon") {
      await captions.refreshLexiconBase();
      renderLexiconStatus(LEXICON_COPY.reloaded);
      lexiconFailure.value = null;
      lexiconCompare.value = null;
    } else {
      await captions.refreshCorrectionBase();
      renderCorrectionStatus(CORRECTION_COPY.reloaded);
      correctionFailure.value = null;
      correctionCompare.value = null;
    }
  } catch (cause) {
    if (kind === "lexicon") {
      lexiconStatusText.value = `${LEXICON_COPY.loadFailed}${failureMessage(cause)}`;
    } else {
      renderCorrectionStatus(`${CORRECTION_COPY.loadFailed}${failureMessage(cause)}`);
    }
  }
}

/** 明確的「放棄變更」動作：逐域確認文案，確認後才清草稿 (E08/X12). */
async function discardAndReload(kind: "lexicon" | "correction"): Promise<void> {
  const videoId = captions.videoId;
  const message = kind === "lexicon" ? LEXICON_COPY.dirtyConfirm : CORRECTION_COPY.dirtyConfirm;
  if (!await confirmAction(message, {
    title: "放棄詞庫變更？", label: "放棄變更", destructive: true,
  }) || captions.videoId !== videoId || busy.value) return;
  if (kind === "lexicon") {
    captions.lexiconDirty = false;
    await loadLexicon();
    renderLexiconStatus(LEXICON_COPY.reloaded);
    lexiconFailure.value = null;
    lexiconCompare.value = null;
  } else {
    await captions.discardCorrectionDraft();
    renderCorrectionStatus(CORRECTION_COPY.reloaded);
    correctionFailure.value = null;
    correctionCompare.value = null;
  }
}

/** 比較: fetch the remote copy read-only; the draft never moves (E10). */
async function compareRemote(kind: "lexicon" | "correction"): Promise<void> {
  busy.value = true;
  try {
    if (kind === "lexicon") {
      const remote = await captions.peekLexicon();
      lexiconCompare.value = remote.entries;
    } else {
      const remote = await captions.peekCorrectionLexicon();
      correctionCompare.value = remote.entries;
    }
  } catch (cause) {
    toast.show("error", failureMessage(cause));
  } finally {
    busy.value = false;
  }
}

/* ── 語音語言 (app.ts:4835-5023) ─────────────────────────────────────── */

const languages = ref<readonly LanguageInfo[]>([]);
const languageMode = ref("auto");
const languageChoice = ref("");
const candidateIds = ref<string[]>([]);
const languageNote = ref("");

const maxCandidates = computed(() => captions.languageMaxCandidates || 4);

function syncLanguageUi(): void {
  const selection = normaliseLanguageSelection(
    captions.language ?? { mode: "auto", ids: [], detected: null, detectedLabel: null, mismatch: false },
  );
  languageMode.value = selection.mode;
  candidateIds.value = [...selection.ids];
  if (selection.ids.length) languageChoice.value = selection.ids[0];
  else if (languages.value.length) languageChoice.value = languages.value[0].id;
  const source = captions.language ?? { mode: null, ids: [], detected: null, detectedLabel: null, mismatch: false };
  languageNote.value = languageDetectionNote(
    source,
    selection.mode === "candidates" ? LANGUAGE_CANDIDATE_HINT : "",
  );
}

watch(() => captions.language, () => syncLanguageUi(), { immediate: true });

async function saveLanguage(mode: string, ids: readonly string[]): Promise<void> {
  try {
    await captions.saveLanguageSelection(mode, ids);
    toast.show("success", languageSavedNotice(mode, languages.value, ids));
  } catch (cause) {
    toast.show("error", failureMessage(cause));
    syncLanguageUi();
  }
}

function onLanguageModeChange(): Promise<void> {
  const mode = languageMode.value;
  if (mode === "candidates") {
    const current = [...candidateIds.value];
    if (current.length < 2) {
      const fallback = [languageChoice.value, "en"]
        .filter((value, index, list) => value && list.indexOf(value) === index);
      return saveLanguage("candidates", fallback.slice(0, 2));
    }
  }
  return saveLanguage(mode, mode === "fixed" ? [languageChoice.value].filter(Boolean) : candidateIds.value);
}

function onLanguageChoiceChange(): Promise<void> {
  if (languageMode.value === "fixed") return saveLanguage("fixed", [languageChoice.value].filter(Boolean));
  return Promise.resolve();
}

function addCandidate(): void {
  const outcome = addLanguageCandidateOutcome(
    { mode: languageMode.value, ids: candidateIds.value },
    languageChoice.value,
    languages.value,
    maxCandidates.value,
  );
  if (outcome.message) {
    toast.show("error", outcome.message);
    return;
  }
  void saveLanguage("candidates", outcome.ids);
}

function removeCandidate(languageId: string): void {
  const ids = removeLanguageCandidate({ ids: candidateIds.value }, languageId);
  void saveLanguage(ids.length ? "candidates" : "auto", ids.length ? ids : []);
}

/* ── lifecycle + E05 dirty guard ─────────────────────────────────────── */

watch(
  () => captions.videoId,
  () => {
    lexiconCompare.value = null;
    correctionCompare.value = null;
    syncLanguageUi();
  },
);

const dirty = computed(() => captions.lexiconDirty || captions.correctionDirty);
const unregisterGuard = library.registerGuardProbe("glossary-panel", () => dirty.value);

onMounted(() => {
  void loadLexicon();
  void loadCorrection();
  void captions.loadLanguages().then((catalogue) => {
    languages.value = catalogue;
    syncLanguageUi();
  }).catch(() => undefined);
});

onBeforeUnmount(() => {
  unregisterGuard();
});

defineExpose({
  isDirty: () => dirty.value,
  discardDraft: () => {
    captions.lexiconDirty = false;
    captions.correctionDirty = false;
  },
  loadAll: () => {
    void loadLexicon();
    void loadCorrection();
  },
});
</script>

<template>
  <div class="glossary-panel-host" data-testid="glossary-panel">
    <!-- 影片術語 (index.html:267-274) -->
    <section class="import-card" aria-label="影片術語">
      <strong>影片術語</strong><span>僅套用於這部影片的翻譯。</span>
      <div class="glossary-inputs">
        <input v-model="glossarySource" type="text" :placeholder="GLOSSARY_COPY.sourcePlaceholder" aria-label="術語原文">
        <span aria-hidden="true">→</span>
        <input v-model="glossaryTarget" type="text" :placeholder="GLOSSARY_COPY.targetPlaceholder" aria-label="術語譯名">
        <button type="button" @click="addGlossaryTerm">加入</button>
      </div>
      <div class="glossary-list">
        <span v-for="(term, index) in glossary" :key="`${term.source}\u0000${term.target}`" class="glossary-term">
          {{ term.source }} → {{ term.target }}
          <button type="button" :aria-label="glossaryRemoveLabel(term.source)" @click="removeGlossaryTerm(index)">×</button>
        </span>
      </div>
    </section>

    <!-- 翻譯術語 (index.html:561-577) -->
    <form class="lexicon-form" data-testid="lexicon-form" @submit.prevent="saveLexicon">
      <h3>{{ LEXICON_COPY.title }}</h3>
      <p>{{ LEXICON_COPY.subtitle }}</p>
      <div class="lexicon-add">
        <label>{{ LEXICON_COPY.sourceLabel }}<input v-model="lexiconSource" type="text" maxlength="120" placeholder="Vidora" autocomplete="off"></label>
        <label>{{ LEXICON_COPY.targetLabel }}<input v-model="lexiconTarget" type="text" maxlength="120" placeholder="維多拉" autocomplete="off" @keydown.enter.prevent="addLexicon"></label>
        <button class="outline-button" type="button" @click="addLexicon">{{ LEXICON_COPY.add }}</button>
        <button class="outline-button" type="button" data-testid="lexicon-import-button" @click="pickLexiconCSV">{{ LEXICON_COPY.importCsv }}</button>
        <input
          ref="lexiconImportInput"
          type="file"
          multiple
          accept=".csv,text/csv"
          data-testid="lexicon-import-input"
          :aria-label="LEXICON_COPY.importCsvAria"
          hidden
          @change="importLexiconCSV"
        >
      </div>
      <p class="lexicon-status">{{ lexiconStatusText }}</p>
      <button v-if="captions.lexiconDirty" class="text-button" type="button" @click="discardAndReload('lexicon')">{{ LEXICON_COPY.discard }}</button>
      <SaveConflictBar
        v-if="lexiconFailure"
        :failure="lexiconFailure"
        @reload="reloadBase('lexicon')"
        @compare="compareRemote('lexicon')"
        @retry="saveLexicon"
      />
      <div v-if="lexiconCompare" class="lexicon-compare" data-testid="lexicon-compare">
        <strong>遠端版本（僅供對照）</strong>
        <div v-for="entry in lexiconCompare" :key="`remote-${entry.source}`" class="lexicon-row">
          <span class="lexicon-source">{{ entry.source }}</span>
          <span class="lexicon-target">{{ entry.target }}</span>
        </div>
      </div>
      <div class="lexicon-list" role="list">
        <p v-if="captions.lexiconDraft.length === 0" class="job-center-empty">{{ LEXICON_EMPTY }}</p>
        <div v-for="(entry, index) in captions.lexiconDraft" :key="entry.source" class="lexicon-row" role="listitem">
          <span class="lexicon-source">{{ entry.source }}</span>
          <span class="lexicon-target">{{ entry.target }}</span>
          <button type="button" class="tag-remove" :aria-label="lexiconRemoveLabel(entry.source)" @click="removeLexicon(index)">×</button>
        </div>
      </div>
      <div class="folder-dialog-actions">
        <button class="primary-button" type="submit" :disabled="busy">{{ LEXICON_COPY.save }}</button>
      </div>
    </form>

    <!-- 轉錄校正詞庫 (index.html:579-600) -->
    <form class="lexicon-form" data-testid="correction-lexicon-form" @submit.prevent="saveCorrection">
      <h3>{{ CORRECTION_COPY.title }}</h3>
      <p>{{ CORRECTION_COPY.subtitle }}</p>
      <div class="lexicon-add">
        <label>{{ CORRECTION_COPY.sourceLabel }}<input v-model="correctionSource" type="text" maxlength="120" placeholder="Vidora" autocomplete="off"></label>
        <label>{{ CORRECTION_COPY.targetLabel }}<input v-model="correctionTarget" type="text" maxlength="120" placeholder="維多拉" autocomplete="off" @keydown.enter.prevent="addCorrection"></label>
        <button class="outline-button" type="button" @click="addCorrection">{{ CORRECTION_COPY.add }}</button>
      </div>
      <p class="lexicon-status">{{ correctionStatusText }}</p>
      <SaveConflictBar
        v-if="correctionFailure"
        :failure="correctionFailure"
        @reload="reloadBase('correction')"
        @compare="compareRemote('correction')"
        @retry="saveCorrection"
      />
      <div v-if="correctionCompare" class="lexicon-compare" data-testid="correction-compare">
        <strong>遠端版本（僅供對照）</strong>
        <div v-for="entry in correctionCompare" :key="`remote-${entry.source}`" class="lexicon-row">
          <span class="lexicon-source">{{ entry.source }}</span>
          <span class="lexicon-target">{{ entry.target }}</span>
        </div>
      </div>
      <div class="lexicon-list" role="list">
        <p v-if="captions.correctionDraft.length === 0" class="job-center-empty">{{ CORRECTION_EMPTY }}</p>
        <div v-for="(entry, index) in captions.correctionDraft" :key="entry.source" class="lexicon-row" role="listitem">
          <button type="button" class="lexicon-source correction-rule-edit" title="載入到上方欄位修改" @click="editCorrection(entry)">{{ entry.source }}</button>
          <span class="correction-rule-arrow">→</span>
          <span class="lexicon-target">{{ entry.target }}</span>
          <button type="button" class="tag-remove" :aria-label="correctionRemoveLabel(entry.source)" @click="removeCorrection(index)">×</button>
        </div>
      </div>
      <div class="folder-dialog-actions">
        <button v-if="captions.correctionDirty" class="text-button" type="button" @click="discardAndReload('correction')">{{ CORRECTION_COPY.discard }}</button>
        <button class="primary-button" type="submit" :disabled="busy">{{ CORRECTION_COPY.save }}</button>
      </div>
    </form>

    <!-- 語音語言 (index.html:180-188) -->
    <section class="menu-settings" role="group" aria-label="語音語言">
      <p class="menu-heading">語音語言</p>
      <label class="processing-language-action" for="processingLanguageMode"><span>語音語言模式</span>
        <select id="processingLanguageMode" v-model="languageMode" aria-label="語音語言模式" @change="onLanguageModeChange">
          <option v-for="option in LANGUAGE_MODE_OPTIONS" :key="option.value" :value="option.value">{{ option.label }}</option>
        </select>
      </label>
      <label class="processing-language-action" for="processingLanguageSelect"><span>語言</span>
        <select id="processingLanguageSelect" v-model="languageChoice" aria-label="語音語言" :disabled="languageMode === 'auto'" @change="onLanguageChoiceChange">
          <option v-for="entry in languages" :key="entry.id" :value="entry.id">{{ languageOptionLabel(entry) }}</option>
        </select>
      </label>
      <div v-if="languageMode === 'candidates'" class="processing-language-action">
        <span>候選語言</span>
        <span class="tag-chips">
          <span v-for="languageId in candidateIds" :key="languageId" class="tag-chip">
            <span>{{ languageLabel(languages, languageId) }}</span>
            <button type="button" class="tag-remove" :aria-label="candidateRemoveLabel(languages, languageId)" @click="removeCandidate(languageId)">×</button>
          </span>
        </span>
        <button type="button" class="text-button" @click="addCandidate">加入此語言</button>
      </div>
      <p class="processing-language-note" :hidden="!languageNote">{{ languageNote }}</p>
    </section>
  </div>
</template>
