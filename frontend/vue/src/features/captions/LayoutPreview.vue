<script setup lang="ts">
/**
 * LayoutPreview — 智慧換行與斷行（W09, C09）.
 *
 * DOM/copy mirror the legacy `#subtitleLayoutDialog` (index.html:494-521) and
 * app.ts:2152-2263/:1160-1189. Behaviour contract (C09):
 * - 預覽 writes nothing; only 套用排版 persists (and 回復上一版 creates a new
 *   version — never an in-place rewrite).
 * - A preview is bound to its source/subtitle revision: once the subtitles or
 *   the source change, the stale preview is dropped (stores/captions.ts
 *   `clearLayoutPreview`) and 套用 answers「請先預覽字幕排版。」
 * - The summary/preview rows keep the legacy copy: `字幕 N`, `原文：…`,
 *   `繁中：…`, and the warnings line still says the content is complete.
 */
import { computed, ref, watch } from "vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import type { CaptionsLayoutItem } from "../../adapters/classicEngines";
import type { SubtitleLayoutPolicyInfo } from "../../api/types";
import { describeSaveFailure, failureMessage, type SaveFailureView } from "./conflict";
import SaveConflictBar from "./SaveConflictBar.vue";

const props = defineProps<{ open: boolean }>();

const captions = useCaptionsStore();
const toast = useToast();

const maxWidth = ref("640");
const maxLines = ref("2");
const maxTotalLines = ref("4");
const languageMode = ref("bilingual");
const keepManualBreaks = ref(true);
const protectFormatTags = ref(true);
const status = ref("");
const busy = ref(false);
const failure = ref<SaveFailureView | null>(null);

const preview = computed(() => captions.layoutPreview);

function formPolicy(): SubtitleLayoutPolicyInfo {
  const width = Number(maxWidth.value || 640);
  const lines = Number(maxLines.value || 2);
  const total = Number(maxTotalLines.value || 4);
  return {
    maxWidth: Number.isFinite(width) ? width : 640,
    maxLines: Number.isFinite(lines) ? lines : 2,
    maxTotalLines: Number.isFinite(total) ? total : 4,
    keepManualBreaks: keepManualBreaks.value,
    protectFormatTags: protectFormatTags.value,
  };
}

function formInput(): { policy: SubtitleLayoutPolicyInfo; languageMode: string } {
  return { policy: formPolicy(), languageMode: languageMode.value || "bilingual" };
}

watch(
  () => props.open,
  (open) => {
    if (!open) return;
    // app.ts:2257-2262 openSubtitleLayoutDialog: the preview starts empty and
    // the status explains that 預覽 never edits the caption text or times.
    captions.clearLayoutPreview();
    failure.value = null;
    status.value = "先按預覽，系統不會修改字幕原文或時間。";
  },
  { immediate: true },
);

/** app.ts:1130-1136 `explicitSubtitleLines` (nested `lines` fallback). */
function explicitLines(cue: CaptionsLayoutItem, language: "source" | "translated"): string[] {
  const direct: unknown = language === "source" ? cue.source_lines : cue.translated_lines;
  const detail = cue[language];
  const nested = detail && typeof detail === "object" ? (detail as { lines?: unknown }).lines : undefined;
  const lines = Array.isArray(direct) ? direct : nested;
  return Array.isArray(lines) ? lines.map((line) => String(line ?? "")) : [];
}

const previewRows = computed(() => {
  const state = preview.value;
  if (!state) return [];
  const rows = state.view.preview?.layouts?.length ? state.view.preview.layouts : state.view.layouts;
  return rows.map((cue, index) => ({ cue, index }));
});

const previewLanguage = computed(() =>
  preview.value?.view.preview?.languageMode ?? preview.value?.view.languageMode ?? "bilingual");

const summaryText = computed(() => {
  const state = preview.value;
  if (!state) return "";
  const rows = previewRows.value;
  const warnings = [...state.view.warnings, ...state.view.reasons];
  const languageLabel = previewLanguage.value === "original" ? "原文"
    : previewLanguage.value === "translated" ? "繁中" : "雙語";
  return `${rows.length} 個字幕片段 · ${languageLabel} · ${warnings.length ? `有 ${warnings.length} 個閱讀提示，仍保留完整內容` : "未發現排版警告"}`;
});

async function runPreview(): Promise<void> {
  if (busy.value) return;
  failure.value = null;
  busy.value = true;
  status.value = "正在計算符合閱讀習慣的換行…";
  try {
    await captions.previewLayout(formInput());
    status.value = "預覽完成；確認後按「套用排版」。";
  } catch (cause) {
    failure.value = describeSaveFailure(cause);
    status.value = failureMessage(cause);
    toast.show("error", failureMessage(cause));
  } finally {
    busy.value = false;
  }
}

/** app.ts:2196-2221 `applySubtitleLayout` — the only writing path (C09). */
async function runApply(): Promise<void> {
  if (busy.value) return;
  if (!preview.value) {
    toast.show("error", "請先預覽字幕排版。");
    return;
  }
  failure.value = null;
  busy.value = true;
  status.value = "正在套用排版…";
  try {
    await captions.applyLayout(formInput());
    status.value = "已套用；字幕文字與時間軸未變更。";
    toast.show("success", "智慧換行已套用");
  } catch (cause) {
    failure.value = describeSaveFailure(cause);
    status.value = failureMessage(cause);
    toast.show("error", failureMessage(cause));
  } finally {
    busy.value = false;
  }
}

async function runRestore(): Promise<void> {
  if (busy.value) return;
  const layout = captions.previousLayout();
  if (!layout) {
    toast.show("error", "目前沒有可回復的字幕排版");
    return;
  }
  failure.value = null;
  busy.value = true;
  status.value = "正在回復字幕排版…";
  try {
    await captions.restoreLayout(layout);
    status.value = "已建立回復排版的新版本。";
    toast.show("success", "已回復上一個字幕排版版本");
  } catch (cause) {
    failure.value = describeSaveFailure(cause);
    status.value = failureMessage(cause);
    toast.show("error", failureMessage(cause));
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <form class="batch-form subtitle-layout-form" data-testid="layout-preview" @submit.prevent="runApply">
    <div class="subtitle-layout-grid">
      <label for="subtitleLayoutMaxWidth">可用寬度<input id="subtitleLayoutMaxWidth" v-model="maxWidth" type="number" min="80" max="4000" step="1"></label>
      <label for="subtitleLayoutMaxLines">每語最多行數<input id="subtitleLayoutMaxLines" v-model="maxLines" type="number" min="1" max="6" step="1"></label>
      <label for="subtitleLayoutMaxTotalLines">雙語最多總行數<input id="subtitleLayoutMaxTotalLines" v-model="maxTotalLines" type="number" min="1" max="8" step="1"></label>
      <label for="subtitleLayoutMode">排版語言
        <select id="subtitleLayoutMode" v-model="languageMode">
          <option value="bilingual">原文＋繁中</option>
          <option value="original">只排原文</option>
          <option value="translated">只排繁中</option>
        </select>
      </label>
    </div>
    <div class="subtitle-layout-options">
      <label><input id="subtitleLayoutKeepManual" v-model="keepManualBreaks" type="checkbox"> 保留人工換行</label>
      <label><input id="subtitleLayoutProtectTags" v-model="protectFormatTags" type="checkbox"> 保護格式標籤與完整詞組</label>
    </div>
    <p class="batch-status" role="status" aria-live="polite" data-testid="layout-status">{{ status }}</p>
    <SaveConflictBar
      v-if="failure"
      :failure="failure"
      :can-compare="false"
      @reload="runPreview"
      @retry="runApply"
    />
    <div v-if="preview" class="subtitle-layout-summary" data-testid="layout-summary">{{ summaryText }}</div>
    <div class="subtitle-layout-preview" role="list" data-testid="layout-preview-list">
      <div v-for="row in previewRows" :key="`${row.cue.cue_id ?? row.cue.id ?? row.cue.ordinal ?? row.index}`" class="subtitle-layout-preview-item" role="listitem">
        <strong>字幕 {{ row.cue.ordinal ?? row.index + 1 }}</strong>
        <pre v-if="previewLanguage !== 'translated' && explicitLines(row.cue, 'source').length">原文：{{ explicitLines(row.cue, "source").join("\n") }}</pre>
        <pre v-if="previewLanguage !== 'original' && explicitLines(row.cue, 'translated').length">繁中：{{ explicitLines(row.cue, "translated").join("\n") }}</pre>
      </div>
    </div>
    <div class="folder-dialog-actions">
      <button class="outline-button" type="button" :disabled="busy" @click="runPreview">預覽</button>
      <button class="outline-button" type="button" :disabled="busy" @click="runRestore">回復上一版</button>
      <button class="primary-button" type="submit" :disabled="busy">套用排版</button>
    </div>
  </form>
</template>
