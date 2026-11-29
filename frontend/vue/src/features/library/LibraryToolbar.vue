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
import { computed, ref, watch } from "vue";
import { loadDialogOnDemand } from "../../components/loadDialogOnDemand";
import { mountOnFirstUse } from "../../components/loadOnDemand";
import { useLibraryStore } from "../../stores/library";
import type { ShareManagerTarget } from "../sharing/shareState";
import type { ShareTargetKind } from "../../api/clients/sharing";
import { runLibraryAction } from "./notify";

const ShareManagerDialog = loadDialogOnDemand(() => import("../sharing/ShareManagerDialog.vue"));

const emit = defineEmits<{
  "add-video": [];
}>();

const store = useLibraryStore();
const MAX_VISIBLE_TAG_FILTERS = 3;
const visibleTagFilters = computed(() => store.tags.slice(0, MAX_VISIBLE_TAG_FILTERS));
const overflowTagFilters = computed(() => store.tags.slice(MAX_VISIBLE_TAG_FILTERS));

const shareTarget = ref<ShareManagerTarget | null>(null);
const shareMounted = mountOnFirstUse(() => shareTarget.value !== null);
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

function targetFor(mode: ShareTargetKind): ShareManagerTarget | null {
  return mode === "folder" ? folderTarget.value : videoTarget.value;
}

watch(() => targetFor(shareMode.value)?.id, (id) => {
  if (shareTarget.value && shareTarget.value.id !== id) closeShare();
});

/** app.ts:1556-1557 — folder sharing follows the active folder + mutation state. */
const folderShareHidden = computed<boolean>(() => store.archived || !store.currentFolderId);

function openShare(mode: ShareTargetKind, trigger?: EventTarget | null): void {
  const target = targetFor(mode);
  if (!target) return; // legacy open() bails silently without a target
  if (trigger instanceof HTMLElement) trigger.focus();
  shareMode.value = mode;
  shareTarget.value = target;
}

function closeShare(): void {
  shareTarget.value = null;
}

function onInput(event: Event): void {
  const target = event.target;
  if (target instanceof HTMLInputElement) store.setSearch(target.value);
}

function onSearch(): void {
  store.flushSearch();
}

function onAvailableTagChange(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  const tag = target.value;
  target.value = "";
  if (tag) store.toggleTagFilter(tag);
}

function reload(): void {
  void runLibraryAction(() => store.refresh());
}
</script>

<template>
  <div class="library-toolbar">
    <div class="library-controls">
      <button
        id="addLibraryVideoButton"
        class="icon-button library-add-video"
        type="button"
        aria-label="新增影片"
        title="新增影片"
        @click="emit('add-video')"
      >
        <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-plus"/></svg>
      </button>
      <label class="search-box">
        <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-search"/></svg>
        <input
          id="librarySearch"
          type="search"
          placeholder="搜尋資料夾、影片標題、檔名或網址"
          aria-label="搜尋資料夾、影片標題、檔名或網址"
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
        @click="openShare('folder', $event.currentTarget)"
      >分享資料夾</button>
    </div>
    <ShareManagerDialog
      v-if="shareMounted"
      :open="shareTarget !== null"
      :mode="shareMode"
      :target="shareTarget"
      @close="closeShare"
    />
    <div class="tag-filter-bar" :hidden="store.tags.length === 0 && store.availableTags.length === 0">
      <span class="tag-filter-label">標籤篩選</span>
      <select
        id="availableTagFilter"
        class="available-tag-filter"
        aria-label="新增標籤篩選"
        :value="''"
        @change="onAvailableTagChange"
      >
        <option value="">選擇標籤</option>
        <option
          v-for="tag in store.availableTags"
          :key="tag"
          :value="tag"
          :disabled="store.tags.some((active) => active.toLocaleLowerCase() === tag.toLocaleLowerCase())"
        >{{ tag }}</option>
      </select>
      <div class="tag-filter-chips" role="group" aria-label="已啟用標籤篩選">
        <button
          v-for="tag in visibleTagFilters"
          :key="tag"
          class="tag-chip active"
          type="button"
          :aria-label="`取消標籤篩選 ${tag}`"
          :title="tag"
          @click="store.toggleTagFilter(tag)"
        >{{ tag }} ×</button>
        <details v-if="overflowTagFilters.length" class="tag-filter-overflow">
          <summary :aria-label="`顯示另外 ${overflowTagFilters.length} 個標籤篩選`">+{{ overflowTagFilters.length }}</summary>
          <div class="tag-filter-overflow-menu" role="group" aria-label="其他啟用標籤篩選">
            <button
              v-for="tag in overflowTagFilters"
              :key="tag"
              class="tag-chip active"
              type="button"
              :aria-label="`取消標籤篩選 ${tag}`"
              :title="tag"
              @click="store.toggleTagFilter(tag)"
            >{{ tag }} ×</button>
          </div>
        </details>
      </div>
      <button v-if="store.tags.length" class="text-button" type="button" @click="store.clearTagFilters()">清除</button>
    </div>
  </div>
</template>

<style scoped>
.library-share-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.4rem;
}

.library-share-actions .tool-button,
.library-share-actions .share-folder-button {
  white-space: nowrap;
}

.library-controls {
  display: flex;
  align-items: center;
  gap: 0.4rem;
}

.library-add-video {
  flex: 0 0 auto;
  border-color: var(--accent, #1e6470);
  color: var(--accent, #1e6470);
}

.library-controls .search-box {
  min-width: 0;
  flex: 1 1 auto;
}

.available-tag-filter {
  min-width: 7rem;
  max-width: 10rem;
  padding: 0.35rem 0.5rem;
  border: 1px solid var(--line, #d3dcdf);
  border-radius: 6px;
  background: var(--surface, #ffffff);
  color: var(--text, #172528);
}

.tag-filter-chips {
  min-width: 0;
  align-items: center;
}

.tag-filter-chips .tag-chip {
  min-width: 0;
  max-width: 8rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-filter-overflow {
  position: relative;
  flex: 0 0 auto;
}

.tag-filter-overflow summary {
  display: inline-flex;
  min-height: 28px;
  align-items: center;
  padding: 0 0.55rem;
  border: 1px solid var(--accent-line, #a9c9cd);
  border-radius: 999px;
  background: var(--accent-soft, #e5f1f2);
  color: var(--on-soft, #164d55);
  cursor: pointer;
  font-size: 0.8rem;
  list-style: none;
}

.tag-filter-overflow summary::-webkit-details-marker {
  display: none;
}

.tag-filter-overflow summary:focus-visible {
  outline: 2px solid var(--accent, #1e6470);
  outline-offset: 2px;
}

.tag-filter-overflow-menu {
  position: absolute;
  z-index: 20;
  top: calc(100% + 0.25rem);
  right: 0;
  display: grid;
  max-height: 14rem;
  min-width: min(12rem, calc(100vw - 2rem));
  gap: 0.35rem;
  overflow: auto;
  padding: 0.5rem;
  border: 1px solid var(--line, #d3dcdf);
  border-radius: 8px;
  background: var(--surface, #ffffff);
  box-shadow: 0 4px 16px rgb(23 37 40 / 16%);
}

.tag-filter-overflow-menu .tag-chip {
  max-width: 100%;
  justify-content: flex-start;
  text-align: left;
}
</style>
