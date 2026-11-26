<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { useLibraryStore } from "../../stores/library";
import { useStudyNotesStore } from "../../stores/studyNotes";
import type { StudyNote } from "./client";
import { useWorkspaceConfirm } from "../workspace/confirmation";

const library = useLibraryStore();
const notes = useStudyNotesStore();
const confirmAction = useWorkspaceConfirm();
const editorOpen = ref(false);
const editingId = ref<number | null>(null);
const draftText = ref("");
const draftTimestampMs = ref(0);
const initialText = ref("");
const initialTimestampMs = ref(0);
const notice = ref("");
let editorGeneration = 0;
const dirty = computed(() => editorOpen.value && (
  draftText.value !== initialText.value || draftTimestampMs.value !== initialTimestampMs.value
));
const guarded = computed(() => dirty.value || notes.saving);
const currentVideo = computed(() => library.currentVideo);
const canNavigatePrevious = computed(() => notes.sortedNotes.some((note) => note.timestampMs < notes.playheadMs));
const canNavigateNext = computed(() => notes.sortedNotes.some((note) => note.timestampMs > notes.playheadMs));

function formatTimestamp(milliseconds: number): string {
  const seconds = Math.floor(milliseconds / 1000);
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  const remainder = seconds % 60;
  return hours > 0
    ? `${String(hours).padStart(2, "0")}:${String(minutes).padStart(2, "0")}:${String(remainder).padStart(2, "0")}`
    : `${String(minutes).padStart(2, "0")}:${String(remainder).padStart(2, "0")}`;
}

function openNew(): void {
  if (!notes.videoId || notes.saving) return;
  editorGeneration += 1;
  editingId.value = null;
  draftText.value = "";
  draftTimestampMs.value = notes.playheadMs;
  initialText.value = "";
  initialTimestampMs.value = notes.playheadMs;
  notice.value = "";
  notes.errorMessage = "";
  editorOpen.value = true;
}

function openEdit(note: StudyNote): void {
  if (notes.saving) return;
  editorGeneration += 1;
  editingId.value = note.id;
  draftText.value = note.text;
  draftTimestampMs.value = note.timestampMs;
  initialText.value = note.text;
  initialTimestampMs.value = note.timestampMs;
  notice.value = "";
  notes.errorMessage = "";
  editorOpen.value = true;
}

async function requestEditorClose(): Promise<void> {
  if (notes.saving) return;
  const generation = editorGeneration;
  if (dirty.value && !await confirmAction("筆記內容尚未儲存。", {
    title: "放棄筆記變更？", label: "放棄變更", destructive: true,
  })) return;
  if (generation !== editorGeneration || notes.saving) return;
  closeEditor();
}

function closeEditor(): void {
  editorGeneration += 1;
  editorOpen.value = false;
  editingId.value = null;
  notice.value = "";
}

function onTimestampInput(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLInputElement)) return;
  draftTimestampMs.value = target.value.trim() === "" ? 0 : Number(target.value);
}

async function saveDraft(): Promise<void> {
  if (!editorOpen.value || notes.saving) return;
  const draftGeneration = editorGeneration;
  notice.value = "";
  const timestampMs = draftTimestampMs.value;
  if (!Number.isSafeInteger(timestampMs) || timestampMs < 0) {
    notice.value = "時間位置必須是 0 或以上的整數毫秒。";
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
    `將從目前影片移除 ${formatTimestamp(note.timestampMs)} 的筆記。`,
    { title: "刪除筆記？", label: "刪除筆記", destructive: true },
  )) return;
  if (notes.saving || notes.videoId !== videoId || !notes.sortedNotes.some(({ id }) => id === note.id)) return;
  await notes.remove(note.id);
}

watch(() => currentVideo.value?.id ?? "", (videoId) => {
  if (editorOpen.value) closeEditor();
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
</script>

<template>
  <section class="study-notes" aria-labelledby="study-notes-title">
    <header class="study-notes__header">
      <div>
        <p class="study-notes__eyebrow">VIDEO STUDY NOTES</p>
        <h2 id="study-notes-title">學習筆記</h2>
        <p v-if="currentVideo" class="study-notes__video">{{ currentVideo.title }}</p>
      </div>
      <button type="button" class="study-notes__add" :disabled="!notes.videoId || notes.saving" @click="openNew">＋ 新增筆記</button>
    </header>

    <div v-if="!notes.videoId" class="study-notes__state">選擇影片後即可建立時間戳筆記。</div>
    <div v-else-if="notes.status === 'loading'" class="study-notes__state" role="status">正在載入筆記…</div>
    <div v-else-if="notes.status === 'error'" class="study-notes__state study-notes__state--error" role="alert">
      <span>{{ notes.errorMessage }}</span>
      <button type="button" class="study-notes__text-button" @click="notes.load(notes.videoId)">重試</button>
    </div>
    <template v-else>
      <div class="study-notes__toolbar">
        <span>{{ notes.notes.length }} 則筆記</span>
        <div class="study-notes__navigation" aria-label="筆記導覽">
          <button type="button" :disabled="!canNavigatePrevious" aria-label="上一則筆記" @click="notes.navigatePrevious">← 上一則</button>
          <button type="button" :disabled="!canNavigateNext" aria-label="下一則筆記" @click="notes.navigateNext">下一則 →</button>
        </div>
      </div>
      <ul v-if="notes.notes.length" class="study-notes__list">
        <li v-for="note in notes.sortedNotes" :key="note.id" class="study-notes__note">
          <button type="button" class="study-notes__time" @click="notes.seekToMs(note.timestampMs)">
            {{ formatTimestamp(note.timestampMs) }}
          </button>
          <p class="study-notes__text">{{ note.text }}</p>
          <div class="study-notes__actions">
            <button type="button" class="study-notes__text-button" :disabled="notes.saving" @click="openEdit(note)">編輯</button>
            <button type="button" class="study-notes__text-button study-notes__text-button--danger" :disabled="notes.saving" @click="deleteNote(note)">刪除</button>
          </div>
        </li>
      </ul>
      <div v-else class="study-notes__empty">
        <span class="study-notes__empty-mark" aria-hidden="true">✎</span>
        <p>把影片中的重點，記在對應的時間位置。</p>
        <button type="button" class="study-notes__text-button" :disabled="notes.saving" @click="openNew">建立第一則筆記</button>
      </div>
      <p v-if="notes.errorMessage" class="study-notes__error" role="alert">{{ notes.errorMessage }}</p>
    </template>

    <BaseDialog :open="editorOpen" :label="editingId === null ? '新增學習筆記' : '編輯學習筆記'" @request-close="requestEditorClose">
      <form class="study-notes__editor" @submit.prevent="saveDraft">
        <label class="study-notes__field">
          <span>影片時間（毫秒）</span>
          <div class="study-notes__timestamp-row">
            <input type="number" min="0" step="1" :value="draftTimestampMs" :disabled="notes.saving" @input="onTimestampInput">
            <button type="button" class="study-notes__text-button" :disabled="notes.saving" @click="draftTimestampMs = notes.playheadMs;">使用目前播放位置</button>
          </div>
          <small>目前位置 {{ formatTimestamp(draftTimestampMs) }}</small>
        </label>
        <label class="study-notes__field">
          <span>筆記內容</span>
          <textarea v-model="draftText" rows="5" maxlength="4000" required :disabled="notes.saving" placeholder="記下這個時間點的重點…" />
        </label>
        <p v-if="notice" class="study-notes__error" role="alert">{{ notice }}</p>
        <p v-else-if="notes.errorMessage" class="study-notes__error" role="alert">{{ notes.errorMessage }}</p>
        <footer class="study-notes__editor-actions">
          <button type="button" class="outline-button study-notes__cancel" :disabled="notes.saving" @click="requestEditorClose">取消</button>
          <button type="submit" class="study-notes__save" :disabled="notes.saving">
            {{ notes.saving ? "儲存中…" : "儲存筆記" }}
          </button>
        </footer>
      </form>
    </BaseDialog>
  </section>
</template>

<style scoped>
.study-notes__header, .study-notes__toolbar, .study-notes__actions, .study-notes__navigation,
.study-notes__timestamp-row, .study-notes__editor-actions { display: flex; align-items: center; justify-content: space-between; gap: 0.75rem; }
.study-notes__header { align-items: flex-start; margin-bottom: 1rem; }
.study-notes__eyebrow { margin: 0 0 0.25rem; color: var(--warn-ink); font-size: 0.68rem; font-weight: 700; letter-spacing: 0.12em; }
.study-notes h2 { margin: 0; font-size: 1.1rem; }
.study-notes__video, .study-notes__toolbar { color: var(--text-2); }
.study-notes__video { margin: 0.35rem 0 0; font-size: 0.82rem; }
.study-notes__add, .study-notes__save { border: 1px solid #c79d42; border-radius: 0.65rem; background: #d7b55f; color: #2b2515; padding: 0.55rem 0.8rem; font: inherit; font-weight: 700; cursor: pointer; }
.study-notes__add:disabled, .study-notes__save:disabled, .study-notes__cancel:disabled { opacity: 0.55; cursor: not-allowed; }
.study-notes__toolbar { padding: 0.5rem 0; font-size: 0.84rem; }
.study-notes__navigation button { border: 1px solid var(--control-line); border-radius: 0.55rem; background: transparent; color: var(--text); padding: 0.45rem 0.6rem; font: inherit; cursor: pointer; }
.study-notes__navigation button:disabled { opacity: 0.45; cursor: not-allowed; }
.study-notes__list { display: grid; gap: 0.65rem; margin: 0; padding: 0; list-style: none; }
.study-notes__note { padding: 0.85rem; border: 1px solid #e3d7ad; border-radius: 0.75rem; background: #fff8dc; color: #2b2515; box-shadow: 0 2px 7px #513b1512; }
.study-notes__time { border: 0; border-radius: 999px; background: #e8d79b; color: #4d3d15; padding: 0.28rem 0.6rem; font: inherit; font-size: 0.78rem; font-weight: 700; cursor: pointer; }
.study-notes__text { margin: 0.65rem 0; white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.55; }
.study-notes__actions { justify-content: flex-end; }
.study-notes__text-button { border: 0; background: transparent; color: var(--link-ink); padding: 0.25rem; font: inherit; font-size: 0.82rem; text-decoration: underline; text-underline-offset: 0.15em; cursor: pointer; }
.study-notes__text-button--danger { color: var(--danger-ink); }
.study-notes__text-button:disabled { opacity: 0.55; cursor: not-allowed; }
.study-notes__state, .study-notes__empty { padding: 1.25rem; border: 1px dashed var(--line); border-radius: 0.75rem; color: var(--text-2); text-align: center; }
.study-notes__state--error, .study-notes__error { color: var(--danger-ink); }
.study-notes__empty-mark { display: block; color: var(--warn-ink); font-size: 1.4rem; }
.study-notes__empty p { margin: 0.35rem 0 0.6rem; }
.study-notes__editor { display: grid; gap: 1rem; color: var(--text); }
.study-notes__field { display: grid; gap: 0.45rem; font-weight: 650; }
.study-notes__field input, .study-notes__field textarea { box-sizing: border-box; width: 100%; border: 1px solid var(--control-line); border-radius: 0.6rem; background: var(--field); color: var(--text); padding: 0.65rem 0.75rem; font: inherit; font-weight: 400; }
.study-notes__field small { color: var(--text-2); font-weight: 400; }
.study-notes__timestamp-row { justify-content: flex-start; flex-wrap: wrap; }
.study-notes__timestamp-row input { max-width: 11rem; }
.study-notes__editor-actions { justify-content: flex-end; }
.study-notes__error { margin: 0; font-size: 0.86rem; }
@media (max-width: 520px) { .study-notes__header { flex-direction: column; } .study-notes__timestamp-row { align-items: flex-start; } }
</style>
