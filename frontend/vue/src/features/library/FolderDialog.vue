<script setup lang="ts">
/**
 * FolderDialog — 資料夾管理（W07；legacy #folderDialog DOM at
 * static/index.html:600-617 and its handlers at app.ts:6387-6419）.
 *
 * Copy and behaviour are verbatim: rename validates empty/duplicate names
 * locally (「請輸入資料夾名稱。」/unchanged → just close), archiving confirms
 * first and jumps to the archived tab, restoring lands on the folder, and the
 * permanent delete keeps its full scope warning (app.ts:1508-1510). Failures
 * show the inline `folderDialogError` line and never fake success (L03).
 */
import { ref, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { useLibraryStore, LIBRARY_COPY, libraryErrorMessage } from "../../stores/library";
import { collapseSpaces } from "./labels";
import { useToast } from "../../composables/useToast";
import type { FolderListItem } from "../../api/types";

const props = defineProps<{
  open: boolean;
  folder: FolderListItem | null;
}>();

const emit = defineEmits<{
  close: [];
}>();

const store = useLibraryStore();
const toast = useToast();
const nameInput = ref("");
const errorText = ref("");
const pending = ref(false);

const archived = (): boolean => Boolean(props.folder?.archived);

watch(
  () => [props.open, props.folder] as const,
  ([open]) => {
    errorText.value = "";
    nameInput.value = props.folder?.name ?? "";
    void open;
  },
  { immediate: true },
);

function showError(message: string): void {
  errorText.value = message;
}

function scopeText(): string {
  return props.folder ? store.folderScopeText(props.folder) : "";
}

/** app.ts:1491-1506 updateFolder — close on success, inline error otherwise. */
async function run(action: () => Promise<void | boolean>): Promise<void> {
  if (pending.value) return;
  const folderId = props.folder?.id;
  pending.value = true;
  try {
    const applied = await action();
    if (applied === false || !props.open || props.folder?.id !== folderId) return;
    emit("close");
    const notice = store.takeNotice();
    if (notice) toast.show("success", notice);
  } catch (cause) {
    if (props.open && props.folder?.id === folderId) showError(libraryErrorMessage(cause));
  } finally {
    pending.value = false;
  }
}

/** app.ts:6388-6395 — save name (submit). */
function submit(): void {
  const folder = props.folder;
  if (!folder) {
    showError(LIBRARY_COPY.folderMissing);
    return;
  }
  const name = collapseSpaces(nameInput.value);
  if (!name) {
    showError(LIBRARY_COPY.folderNameRequired);
    return;
  }
  if (name === folder.name) {
    emit("close");
    return;
  }
  void run(() => store.renameFolder(folder.id, name));
}

/** app.ts:6397-6404 — archive (with its confirmation). */
function archive(): void {
  const folder = props.folder;
  if (!folder) {
    showError(LIBRARY_COPY.folderMissing);
    return;
  }
  void run(() => store.archiveFolder(folder, () => props.open && props.folder?.id === folder.id));
}

/** app.ts:6406-6413 — restore. */
function restore(): void {
  const folder = props.folder;
  if (!folder) {
    showError(LIBRARY_COPY.folderMissing);
    return;
  }
  void run(() => store.restoreFolder(folder));
}

/** app.ts:6415-6419 + deleteFolder:1508-1520 — permanent delete. */
function remove(): void {
  const folder = props.folder;
  if (!folder) return;
  void run(() => store.deleteFolder(folder, () => props.open && props.folder?.id === folder.id));
}
</script>

<template>
  <BaseDialog
    :open="open"
    :label="folder?.name || '管理資料夾'"
    class="folder-dialog"
    @request-close="!pending && emit('close')"
  >
    <p id="folderDialogMeta">{{ archived() ? '已封存資料夾' : '使用中的資料夾' }}</p>
    <form class="folder-dialog-form" @submit.prevent="submit">
      <label class="folder-dialog-field" for="folderNameInput">資料夾名稱
        <input
          id="folderNameInput"
          v-model="nameInput"
          type="text"
          maxlength="120"
          required
          autocomplete="off"
          :disabled="archived() || pending"
          data-dialog-autofocus
        >
      </label>
      <p id="folderDialogScope" class="folder-dialog-scope">{{ scopeText() }}</p>
      <p id="folderDialogError" class="folder-dialog-error" :hidden="!errorText" role="alert">{{ errorText }}</p>
      <p v-if="pending" class="folder-dialog-scope" role="status">處理中…</p>
      <div class="folder-dialog-actions">
        <button v-if="!archived()" class="primary-button" type="submit" id="folderSaveButton" :disabled="pending">儲存名稱</button>
        <button v-if="!archived()" class="text-button" type="button" id="folderArchiveButton" :disabled="pending" @click="archive">封存</button>
        <button v-if="archived()" class="text-button" type="button" id="folderRestoreButton" :disabled="pending" @click="restore">還原</button>
        <button v-if="archived()" class="text-button folder-dialog-danger" type="button" id="folderDeleteButton" :disabled="pending" @click="remove">永久刪除</button>
      </div>
    </form>
  </BaseDialog>
</template>
