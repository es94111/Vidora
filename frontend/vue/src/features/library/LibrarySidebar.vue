<script setup lang="ts">
/**
 * 側欄的影片庫：搜尋、資料夾與影片清單（W07、L05）。
 *
 * 平常只有挑影片需要的東西。批次移動、勾選與調整順序收在「管理」裡，按「完成」
 * 就回到乾淨的清單。復原批次移動只還原資料夾與順序，不會恢復分享授權。
 */
import { computed, ref, watch } from "vue";
import { loadDialogOnDemand } from "../../components/loadDialogOnDemand";
import { mountOnFirstUse } from "../../components/loadOnDemand";
import UiIcon from "../../components/UiIcon.vue";
import { useLibraryStore } from "../../stores/library";
import { useTimezone } from "../../composables/useTimezone";
import LibraryToolbar from "./LibraryToolbar.vue";
import FolderList from "./FolderList.vue";
import VideoList from "./VideoList.vue";
import { runLibraryAction } from "./notify";
import type { FolderListItem } from "../../api/types";
import type { ShareManagerTarget } from "../sharing/shareState";

const ShareManagerDialog = loadDialogOnDemand(() => import("../sharing/ShareManagerDialog.vue"));

const emit = defineEmits<{
  "manage-folder": [folder: FolderListItem];
  "add-video": [];
}>();

const store = useLibraryStore();
const time = useTimezone();

/* ── 管理模式 ───────────────────────────────────────────────────────── */

const wantsManaging = ref(false);
const canManage = computed(() => !store.archived && (store.visibleVideos.length > 0 || store.selectionCount > 0));
const managing = computed(() => wantsManaging.value && canManage.value);

function toggleManaging(): void {
  wantsManaging.value = !managing.value;
  if (!wantsManaging.value) store.clearVideoSelection();
}

// 清單空了就離開管理模式，換到別的資料夾時不會突然又冒出勾選框。
watch(canManage, (can) => {
  if (!can) wantsManaging.value = false;
});

const bulkTarget = ref("");
const targetFolders = computed(() => store.activeFolders.filter((folder) => !folder.archived));
/** 上次選的資料夾還在就沿用。 */
const effectiveTarget = computed<string>(() =>
  targetFolders.value.some((folder) => folder.id === bulkTarget.value) ? bulkTarget.value : targetFolders.value[0]?.id ?? "");

const orderHelp = computed<string>(() => {
  if (!store.currentFolderId || store.archived) return "";
  if (store.libraryFilterActive) return "清除搜尋與標籤篩選後可調整順序。";
  return store.folderOrder.length > 1000
    ? "資料夾超過 1,000 部影片，無法一次調整完整排序。"
    : "拖曳或用上下箭頭調整順序，會自動儲存。";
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

/* ── 分享資料夾 ─────────────────────────────────────────────────────── */

const currentFolder = computed(() => store.folders.find((folder) => folder.id === store.currentFolderId) ?? null);
const shareTarget = ref<ShareManagerTarget | null>(null);
const shareMounted = mountOnFirstUse(() => shareTarget.value !== null);

function shareFolder(): void {
  if (currentFolder.value) shareTarget.value = { id: currentFolder.value.id, name: currentFolder.value.name };
}

// 換了資料夾就關掉，不會把新設定存到別的資料夾上。
watch(() => currentFolder.value?.id, (id) => {
  if (shareTarget.value && shareTarget.value.id !== id) shareTarget.value = null;
});
</script>

<template>
  <section class="library-sidebar library-body" aria-label="影片庫">
    <LibraryToolbar />
    <FolderList @manage-folder="emit('manage-folder', $event)" />
    <section class="library-section videos-section" aria-label="影片">
      <div class="sidebar-heading">
        <span class="heading-text">影片 <span id="videoCount">{{ store.loaded ? store.visibleVideos.length : '' }}</span></span>
        <span class="sidebar-heading-actions">
          <button
            id="shareFolderButton"
            class="icon-button"
            type="button"
            aria-label="分享資料夾"
            title="分享這個資料夾"
            :hidden="store.archived || !currentFolder || managing"
            :disabled="store.mutating"
            @click="shareFolder"
          ><UiIcon name="share" /></button>
          <button
            v-if="canManage"
            id="manageVideosButton"
            class="text-button"
            type="button"
            :aria-pressed="managing"
            title="批次移動影片，或調整順序"
            @click="toggleManaging"
          >{{ managing ? '完成' : '管理' }}</button>
        </span>
      </div>
      <p v-if="managing" id="folderOrderHelp" class="library-hint" :hidden="!orderHelp">{{ orderHelp }}</p>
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
      <VideoList :managing="managing" @add-video="emit('add-video')" />
      <p v-if="store.savingOrder" class="library-hint" role="status">正在儲存順序…</p>
      <div
        v-if="managing"
        id="libraryBulkActions"
        class="library-bulk-actions"
        role="group"
        aria-label="批次移動影片"
      >
        <span id="librarySelectionCount" class="bulk-count" role="status" aria-live="polite">已選 {{ store.selectionCount }} 部</span>
        <button
          id="clearVideoSelection"
          class="text-button"
          type="button"
          :disabled="store.mutating || store.selectionCount === 0"
          @click="store.clearVideoSelection()"
        >取消選取</button>
        <select
          id="bulkMoveFolderSelect"
          aria-label="將所選影片移至資料夾"
          :value="effectiveTarget"
          :disabled="store.mutating"
          @change="onBulkTargetChange"
        >
          <option v-for="folder in targetFolders" :key="folder.id" :value="folder.id">{{ folder.name }}</option>
        </select>
        <button
          id="bulkMoveButton"
          class="small-primary"
          type="button"
          :disabled="store.mutating || store.selectionCount === 0 || targetFolders.length === 0"
          @click="moveSelected"
        >{{ store.mutating ? '處理中…' : '移動' }}</button>
      </div>
    </section>
    <ShareManagerDialog
      v-if="shareMounted"
      :open="shareTarget !== null"
      mode="folder"
      :target="shareTarget"
      @close="shareTarget = null"
    />
  </section>
</template>
