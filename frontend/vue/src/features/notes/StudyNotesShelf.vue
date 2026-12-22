<script setup lang="ts">
/**
 * 學習筆記：每一則都連到影片的一個時間點，點時間就跳過去。
 *
 * 編輯欄打開在清單裡而不是跳出視窗，寫的時候影片看得到、也可以繼續播。沒存的
 * 內容不會不見：取消、改編另一則或換影片前都會先問。
 */
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import { clockLabel, parseClock } from "../../core/format";
import { useLibraryStore } from "../../stores/library";
import { useStudyNotesStore } from "../../stores/studyNotes";
import { useWorkspaceConfirm } from "../workspace/confirmation";
import type { StudyNote } from "./client";
import StudyNoteEditor from "./StudyNoteEditor.vue";

const library = useLibraryStore();
const notes = useStudyNotesStore();
const confirmAction = useWorkspaceConfirm();

const root = ref<HTMLElement | null>(null);
const editorOpen = ref(false);
/** 正在改哪一則；新增時為 null。 */
const editingId = ref<number | null>(null);
const draftText = ref("");
const draftTime = ref("");
/** 時間欄只顯示到秒；沒有改它就保留原本的毫秒。 */
const draftAnchorMs = ref(0);
const initialText = ref("");
const initialMs = ref(0);
const notice = ref("");
let editorGeneration = 0;

const draftMs = computed(() =>
  draftTime.value.trim() === clockLabel(draftAnchorMs.value) ? draftAnchorMs.value : parseClock(draftTime.value));
const dirty = computed(() => editorOpen.value
  && (draftText.value !== initialText.value || draftMs.value !== initialMs.value));
const guarded = computed(() => dirty.value || notes.saving);
const editorError = computed(() => notice.value || notes.errorMessage);
const canNavigatePrevious = computed(() => notes.sortedNotes.some((note) => note.timestampMs < notes.playheadMs));
const canNavigateNext = computed(() => notes.sortedNotes.some((note) => note.timestampMs > notes.playheadMs));

async function focusIn(selector: string): Promise<void> {
  await nextTick();
  root.value?.querySelector<HTMLElement>(selector)?.focus();
}

function setDraftTime(milliseconds: number): void {
  draftAnchorMs.value = milliseconds;
  draftTime.value = clockLabel(milliseconds);
}

async function openEditor(note: StudyNote | null): Promise<void> {
  if (!notes.videoId || notes.saving) return;
  if (editorOpen.value) {
    if (editingId.value === (note?.id ?? null)) {
      await focusIn("textarea");
      return;
    }
    if (!await requestEditorClose()) return;
  }
  editorGeneration += 1;
  editingId.value = note?.id ?? null;
  initialText.value = draftText.value = note?.text ?? "";
  initialMs.value = note?.timestampMs ?? notes.playheadMs;
  setDraftTime(initialMs.value);
  notice.value = "";
  notes.errorMessage = "";
  editorOpen.value = true;
  await focusIn("textarea");
}

/** 有沒存的內容時先問；真的關上才回傳 true。 */
async function requestEditorClose(): Promise<boolean> {
  if (notes.saving) return false;
  const generation = editorGeneration;
  if (dirty.value && !await confirmAction("筆記內容尚未儲存。", {
    title: "放棄筆記變更？", label: "放棄變更", destructive: true,
  })) return false;
  if (generation !== editorGeneration || notes.saving) return false;
  closeEditor();
  return true;
}

function closeEditor(): void {
  const edited = editingId.value;
  editorGeneration += 1;
  editorOpen.value = false;
  editingId.value = null;
  notice.value = "";
  void focusIn(edited === null ? ".study-notes__add" : `[data-note-id="${edited}"] .study-notes__actions button`);
}

async function saveDraft(): Promise<void> {
  if (!editorOpen.value || notes.saving) return;
  const draftGeneration = editorGeneration;
  notice.value = "";
  const timestampMs = draftMs.value;
  if (timestampMs === null) {
    notice.value = "時間請寫成 1:35 或 1:02:09。";
    return;
  }
  if (draftText.value.trim() === "") {
    notice.value = "請輸入筆記內容。";
    return;
  }
  const saved = await notes.save({ timestampMs, text: draftText.value }, editingId.value);
  if (saved && editorGeneration === draftGeneration && editorOpen.value) closeEditor();
}

async function deleteNote(note: StudyNote): Promise<void> {
  const videoId = notes.videoId;
  if (notes.saving || !await confirmAction(
    `將從目前影片移除 ${clockLabel(note.timestampMs)} 的筆記。`,
    { title: "刪除筆記？", label: "刪除筆記", destructive: true },
  )) return;
  if (notes.saving || notes.videoId !== videoId || !notes.sortedNotes.some(({ id }) => id === note.id)) return;
  if (await notes.remove(note.id)) void focusIn(".study-notes__add");
}

watch(() => library.currentVideo?.id ?? "", (videoId) => {
  if (editorOpen.value) {
    editorGeneration += 1;
    editorOpen.value = false;
    editingId.value = null;
  }
  void notes.load(videoId);
}, { immediate: true });

let unregisterDraftGuard: (() => void) | null = null;
onMounted(() => {
  unregisterDraftGuard = library.registerGuardProbe("study-notes", () => guarded.value);
});
onBeforeUnmount(() => {
  editorGeneration += 1;
  unregisterDraftGuard?.();
  unregisterDraftGuard = null;
  notes.dispose();
});

defineExpose({ addNote: () => openEditor(null) });
</script>

<template>
  <section ref="root" class="study-notes" aria-labelledby="study-notes-title">
    <header class="study-notes__header">
      <h2 id="study-notes-title">學習筆記<span v-if="notes.notes.length" class="count-pill">{{ notes.notes.length }}</span></h2>
      <template v-if="notes.notes.length > 1">
        <button type="button" class="icon-button" :disabled="!canNavigatePrevious" aria-label="跳到上一則筆記" title="跳到上一則筆記" @click="notes.navigatePrevious"><UiIcon name="arrow-up" /></button>
        <button type="button" class="icon-button" :disabled="!canNavigateNext" aria-label="跳到下一則筆記" title="跳到下一則筆記" @click="notes.navigateNext"><UiIcon name="arrow-down" /></button>
      </template>
      <button type="button" class="outline-button study-notes__add" title="在目前的播放位置加一則筆記（N）" :disabled="!notes.videoId || notes.saving" @click="openEditor(null)"><UiIcon name="plus" />新增筆記</button>
    </header>

    <StudyNoteEditor
      v-if="editorOpen && editingId === null"
      v-model:text="draftText"
      v-model:time="draftTime"
      :playhead-ms="notes.playheadMs"
      :saving="notes.saving"
      :error="editorError"
      @save="saveDraft"
      @cancel="requestEditorClose"
      @use-playhead="setDraftTime(notes.playheadMs)"
    />

    <p v-if="notes.status === 'loading'" class="study-notes__state" role="status">正在載入筆記…</p>
    <p v-else-if="notes.status === 'error'" class="study-notes__state study-notes__error" role="alert">
      {{ notes.errorMessage }}
      <button type="button" class="text-button" @click="notes.load(notes.videoId)">重試</button>
    </p>
    <template v-else>
      <ul v-if="notes.notes.length" class="study-notes__list">
        <li v-for="note in notes.sortedNotes" :key="note.id" :data-note-id="note.id">
          <StudyNoteEditor
            v-if="editorOpen && editingId === note.id"
            v-model:text="draftText"
            v-model:time="draftTime"
            :playhead-ms="notes.playheadMs"
            :saving="notes.saving"
            :error="editorError"
            @save="saveDraft"
            @cancel="requestEditorClose"
            @use-playhead="setDraftTime(notes.playheadMs)"
          />
          <div v-else class="study-notes__note">
            <button type="button" class="study-notes__time" :aria-label="`從 ${clockLabel(note.timestampMs)} 播放`" @click="notes.seekToMs(note.timestampMs)">{{ clockLabel(note.timestampMs) }}</button>
            <p class="study-notes__text">{{ note.text }}</p>
            <div class="study-notes__actions">
              <button type="button" class="icon-button" :disabled="notes.saving" aria-label="編輯筆記" title="編輯筆記" @click="openEditor(note)"><UiIcon name="pencil" /></button>
              <button type="button" class="icon-button" :disabled="notes.saving" aria-label="刪除筆記" title="刪除筆記" @click="deleteNote(note)"><UiIcon name="trash" /></button>
            </div>
          </div>
        </li>
      </ul>
      <p v-else-if="notes.videoId && !editorOpen" class="study-notes__state">聽到重點時按「新增筆記」，會記下當時的播放位置，之後點時間就能跳回去。</p>
      <p v-if="notes.errorMessage && !editorOpen" class="study-notes__error" role="alert">{{ notes.errorMessage }}</p>
    </template>
  </section>
</template>

<style scoped>
.study-notes {
  display: grid;
  align-content: start;
  gap: var(--sp-3);
}

.study-notes__header {
  display: flex;
  align-items: center;
  gap: var(--sp-1);
}

.study-notes__header h2 {
  display: flex;
  flex: 1 1 auto;
  align-items: center;
  gap: var(--sp-2);
  min-width: 0;
  font-size: var(--fs-16);
  font-weight: 650;
}

.study-notes__header .icon-button,
.study-notes__actions .icon-button {
  width: 32px;
  height: 32px;
}

.study-notes .icon {
  width: 16px;
  height: 16px;
}

.study-notes__add {
  margin-left: var(--sp-1);
}

.study-notes__list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.study-notes__list > li + li {
  border-top: 1px solid var(--line-soft);
}

.study-notes__note {
  display: grid;
  grid-template-columns: 56px minmax(0, 1fr) auto;
  align-items: start;
  gap: var(--sp-2);
  padding: var(--sp-2) 0;
}

.study-notes__time {
  min-height: 32px;
  padding: 0;
  border: 0;
  border-radius: var(--r-sm);
  background: transparent;
  color: var(--accent-ink);
  font-size: var(--fs-13);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  text-align: left;
}

.study-notes__time:hover {
  text-decoration: underline;
  text-underline-offset: 3px;
}

.study-notes__text {
  padding: 4px 0;
  color: var(--text-body);
  font-size: var(--fs-15);
  line-height: 1.65;
  line-break: strict;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

.study-notes__actions {
  display: flex;
}

.study-notes__state {
  color: var(--text-2);
  font-size: var(--fs-14);
  line-height: 1.65;
  text-wrap: pretty;
}

.study-notes__error {
  color: var(--danger-ink);
  font-size: var(--fs-13);
  line-height: 1.6;
}

/* 有滑鼠時，編輯與刪除等指到那一則才出現。 */
@media (hover: hover) {
  .study-notes__actions {
    opacity: 0;
    transition: opacity var(--t-fast);
  }

  .study-notes__note:hover .study-notes__actions,
  .study-notes__note:focus-within .study-notes__actions {
    opacity: 1;
  }
}

@media (pointer: coarse) {
  .study-notes__header .icon-button,
  .study-notes__actions .icon-button {
    width: 44px;
    height: 44px;
  }

  .study-notes__time {
    min-height: 44px;
  }

  .study-notes__text {
    padding: 10px 0;
  }
}
</style>
