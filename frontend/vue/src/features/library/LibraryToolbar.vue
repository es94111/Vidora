<script setup lang="ts">
/**
 * LibraryToolbar — sidebar search + reload + tag-filter bar (W07), plus the
 * W11 owner share entries (legacy `#shareVideoButton` index.html:156 +
 * `#shareFolderButton` :94 with their app.ts:1556-1557 visibility rules; the
 * folder entry takes over the P7 placeholder kept in LibrarySidebar).
 *
 * Legacy wiring (app.ts:6175-6178, :6282-6296, :1396-1411):
 * - `input` keeps the box responsive and queries the server after the legacy
 *   220ms debounce (searching matches a video's own titles/file name on the
 *   server; a parent folder name never makes a video match — app.ts:1523-1525);
 * - the native `search` event (the field's clear button) queries at once;
 * - tag chips cancel a single filter and 清除 cancels them all.
 * §5.1 boundary: this component never touches the media element. The share
 * dialog is owner-side management state only (never the viewer share app).
 */
import { computed, ref } from "vue";
import { useLibraryStore } from "../../stores/library";
import ShareManagerDialog from "../sharing/ShareManagerDialog.vue";
import type { ShareManagerTarget } from "../sharing/shareState";
import type { ShareTargetKind } from "../../api/clients/sharing";
import { runLibraryAction } from "./notify";

const store = useLibraryStore();

const shareOpen = ref(false);
const shareMode = ref<ShareTargetKind>("video");

/** Legacy targets (share-manager.ts:1013-1023): current video / current folder. */
const videoTarget = computed<ShareManagerTarget | null>(() => {
  const video = store.currentVideo;
  if (!video) return null;
  return { id: video.id, name: video.translatedTitle || video.title || "影片" };
});

const folderTarget = computed<ShareManagerTarget | null>(() => {
  const folderId = store.currentFolderId;
  if (!folderId) return null;
  const folder = store.activeFolders.find((item) => item.id === folderId)
    ?? store.archivedFolders.find((item) => item.id === folderId);
  return folder ? { id: folder.id, name: folder.name } : null;
});

const shareTarget = computed<ShareManagerTarget | null>(() =>
  (shareMode.value === "folder" ? folderTarget.value : videoTarget.value));

/** app.ts:1556-1557 — folder sharing follows the active folder + mutation state. */
const folderShareHidden = computed<boolean>(() => store.archived || !store.currentFolderId);

function openShare(mode: ShareTargetKind): void {
  const target = mode === "folder" ? folderTarget.value : videoTarget.value;
  if (!target) return; // legacy open() bails silently without a target
  shareMode.value = mode;
  shareOpen.value = true;
}

function closeShare(): void {
  shareOpen.value = false;
}

function onInput(event: Event): void {
  const target = event.target;
  if (target instanceof HTMLInputElement) store.setSearch(target.value);
}

function onSearch(): void {
  store.flushSearch();
}

function reload(): void {
  void runLibraryAction(() => store.refresh());
}
</script>

<template>
  <div class="library-toolbar">
    <div class="library-controls">
      <label class="search-box">
        <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-search"/></svg>
        <input
          id="librarySearch"
          type="search"
          placeholder="搜尋資料夾與影片"
          aria-label="搜尋資料夾與影片"
          :value="store.search"
          @input="onInput"
          @search="onSearch"
        >
      </label>
      <button
        id="refreshLibraryButton"
        class="icon-button"
        type="button"
        aria-label="重新載入"
        title="重新載入"
        @click="reload"
      >
        <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-refresh"/></svg>
      </button>
    </div>
    <div class="library-share-actions" role="group" aria-label="分享管理">
      <button
        id="shareVideoButton"
        class="tool-button"
        type="button"
        title="管理外部唯讀分享連結"
        :disabled="!videoTarget || store.mutating"
        @click="openShare('video')"
      >
        <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-share"/></svg>
        <span class="tool-label">分享</span>
      </button>
      <button
        id="shareFolderButton"
        class="text-button share-folder-button"
        type="button"
        :hidden="folderShareHidden"
        :disabled="store.mutating"
        @click="openShare('folder')"
      >分享資料夾</button>
    </div>
    <ShareManagerDialog
      :open="shareOpen"
      :mode="shareMode"
      :target="shareTarget"
      @close="closeShare"
    />
    <div class="tag-filter-bar" :hidden="store.tags.length === 0">
      <span class="tag-filter-label">標籤篩選</span>
      <span class="tag-filter-chips">
        <button
          v-for="tag in store.tags"
          :key="tag"
          class="tag-chip active"
          type="button"
          :aria-label="`取消標籤篩選 ${tag}`"
          @click="store.toggleTagFilter(tag)"
        >{{ tag }} ×</button>
      </span>
      <button class="text-button" type="button" @click="store.clearTagFilters()">清除</button>
    </div>
  </div>
</template>
