<script setup lang="ts">
/**
 * LibrarySidebar — the complete left library panel (W07; legacy sidebar body,
 * static/index.html:70-108 with renderLibraryActions app.ts:1538-1561 and
 * renderMoveUndos app.ts:1563-1580).
 *
 * Composes LibraryToolbar + FolderList + VideoList and owns the batch-move
 * bar, the move-undo strip and the reorder hint line. §5.1 boundary: nothing
 * here changes media playback state. Undo copy keeps the legacy promise —
 * restores bring back folder membership and order only and never re-grant
 * sharing (L05).
 */
import { computed, ref } from "vue";
import { loadDialogOnDemand } from "../../components/loadDialogOnDemand";
import { mountOnFirstUse } from "../../components/loadOnDemand";
import { useLibraryStore } from "../../stores/library";
import { useTimezone } from "../../composables/useTimezone";
import LibraryToolbar from "./LibraryToolbar.vue";
import FolderList from "./FolderList.vue";
import VideoList from "./VideoList.vue";
import { runLibraryAction } from "./notify";
import type { FolderListItem } from "../../api/types";

const VideoTagsDialog = loadDialogOnDemand(() => import("./VideoTagsDialog.vue"));

const emit = defineEmits<{
  "manage-folder": [folder: FolderListItem];
  "add-video": [];
}>();

const store = useLibraryStore();
const time = useTimezone();
const bulkTarget = ref("");
const tagsDialogOpen = ref(false);
const tagsDialogMounted = mountOnFirstUse(() => tagsDialogOpen.value);
const tagsVideoId = ref("");

/** app.ts:1540-1545 — the select keeps the previous choice when still valid. */
const effectiveTarget = computed<string>(() => {
  const active = store.activeFolders.filter((folder) => !folder.archived);
  const chosen = bulkTarget.value;
  return active.some((folder) => folder.id === chosen) ? chosen : (active[0]?.id ?? "");
});

/** app.ts:1558-1559 — the reorder hint mirrors the reorder eligibility. */
const orderHelp = computed<string>(() => {
  if (!store.currentFolderId || store.archived) return "";
  if (store.libraryFilterActive) return "清除搜尋與標籤篩選後可調整順序。";
  return store.folderOrder.length > 1000
    ? "資料夾超過 1,000 部影片，無法一次調整完整排序。"
    : "拖曳或用 ↑ ↓ 調整順序（自動儲存）";
});

function moveSelected(): void {
  const folderId = effectiveTarget.value;
  if (!folderId) return;
  void runLibraryAction(() => store.moveSelectedVideos(folderId));
}

function onBulkTargetChange(event: Event): void {
  const target = event.target;
  if (target instanceof HTMLSelectElement) bulkTarget.value = target.value;
}

function undoLabel(videoCount: number, createdAt: string): string {
  return `復原 ${videoCount} 部移動（${time.format(createdAt)}）`;
}

function undoTitle(expiresAt: string): string {
  return `到期：${time.format(expiresAt, { withZone: true })}；不恢復分享授權`;
}

function openCurrentVideoTags(): void {
  const video = store.currentVideo;
  if (!video) return;
  tagsVideoId.value = video.id;
  tagsDialogOpen.value = true;
}

function closeVideoTags(): void {
  tagsDialogOpen.value = false;
  tagsVideoId.value = "";
}
</script>

<template>
  <section class="library-sidebar library-body" aria-label="影片庫">
    <LibraryToolbar @add-video="emit('add-video')" />
    <FolderList @manage-folder="emit('manage-folder', $event)" />
    <section class="library-section videos-section" aria-label="影片">
      <div class="sidebar-heading">
        <span class="heading-text">你的影片 <span id="videoCount">{{ store.visibleVideos.length }}</span></span>
        <button
          id="editCurrentVideoTags"
          class="text-button"
          type="button"
          :disabled="!store.currentVideo || store.mutating"
          @click="openCurrentVideoTags"
        >編輯標籤</button>
      </div>
      <p id="folderOrderHelp" class="library-hint" :hidden="!orderHelp">{{ orderHelp }}</p>
      <section
        id="moveUndoSection"
        class="move-undo"
        aria-label="批次移動復原"
        :hidden="store.activeMoveUndos.length === 0"
      >
        <p class="library-empty-note">24 小時內可復原原資料夾與排序；不恢復分享授權。資料已變更時會拒絕復原。</p>
        <div id="moveUndoList" class="library-bulk-actions">
          <button
            v-for="undo in store.activeMoveUndos"
            :key="undo.id"
            class="text-button"
            type="button"
            :disabled="store.mutating"
            :title="undoTitle(undo.expiresAt)"
            @click="void runLibraryAction(() => store.undoMove(undo.id))"
          >{{ undoLabel(undo.videoCount, undo.createdAt) }}</button>
        </div>
      </section>
      <VideoList />
      <p v-if="store.savingOrder" class="library-hint" role="status">正在儲存順序…</p>
      <div
        id="libraryBulkActions"
        class="library-bulk-actions"
        role="group"
        aria-label="批次移動影片"
        :data-count="String(store.selectionCount)"
        :hidden="store.archived"
      >
        <span id="librarySelectionCount" class="bulk-count" role="status" aria-live="polite">已選 {{ store.selectionCount }} 部</span>
        <select
          id="bulkMoveFolderSelect"
          aria-label="將所選影片移至資料夾"
          :value="effectiveTarget"
          :disabled="store.mutating"
          @change="onBulkTargetChange"
        >
          <option
            v-for="folder in store.activeFolders.filter((item) => !item.archived)"
            :key="folder.id"
            :value="folder.id"
          >{{ folder.name }}</option>
        </select>
        <button
          id="bulkMoveButton"
          class="small-primary"
          type="button"
          :disabled="store.mutating || store.selectionCount === 0 || store.activeFolders.filter((item) => !item.archived).length === 0"
          @click="moveSelected"
        >{{ store.mutating ? '處理中…' : '移動' }}</button>
        <button
          id="clearVideoSelection"
          class="text-button"
          type="button"
          :disabled="store.mutating || store.selectionCount === 0"
          @click="store.clearVideoSelection()"
        >取消選取</button>
      </div>
    </section>
    <VideoTagsDialog
      v-if="tagsDialogMounted"
      :open="tagsDialogOpen"
      :video-id="tagsVideoId"
      @request-close="closeVideoTags"
    />
  </section>
</template>
