<script setup lang="ts">
/**
 * FolderList — 使用中／已封存 tabs, new-folder entry and the folder rows
 * (W07; legacy renderFolderNav + tab wiring, app.ts:1646-1715, :6164-6176).
 *
 * - Folder names filter locally against the search box (app.ts:1649-1650);
 *   videos never match by parent folder name (server-side search).
 * - Row select switches the folder and clears the batch selection
 *   (app.ts:1677-1688); the ⋯ button opens the management dialog
 *   (app.ts:1696-1699) whose copy/behaviour lives in FolderDialog.vue.
 * - Stable row keys are folder ids (G11). §5.1: no media-element access.
 */
import { computed, ref } from "vue";
import { useLibraryStore } from "../../stores/library";
import { useTimezone } from "../../composables/useTimezone";
import { folderMetaText, folderMetaTitle } from "./labels";
import { runLibraryAction } from "./notify";
import type { FolderListItem } from "../../api/types";

const emit = defineEmits<{
  "manage-folder": [folder: FolderListItem];
}>();

const store = useLibraryStore();
const time = useTimezone();

const folderSort = ref<"default" | "name">("default");

const filteredFolders = computed<FolderListItem[]>(() => {
  const query = store.search.trim().toLocaleLowerCase();
  const filtered = store.folders.filter((folder) => !query || folder.name.toLocaleLowerCase().includes(query));
  if (folderSort.value === "default") return filtered;
  return [...filtered].sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: "base" }));
});

function metaTitle(folder: FolderListItem): string {
  return folderMetaTitle(folder, (value, options) => time.format(value, options));
}

function createFolder(): void {
  // app.ts:1348-1351 — prompt copy and the empty-name bail verbatim.
  const name = window.prompt("新資料夾名稱");
  if (!name?.trim()) return;
  void runLibraryAction(() => store.createFolder(name));
}
</script>

<template>
  <section class="library-section folders-section" aria-label="資料夾">
    <div class="folder-toolbar">
      <div class="folder-tabs" role="tablist" aria-label="資料夾狀態">
        <button
          id="activeFolderTab"
          class="folder-tab"
          :class="{ active: !store.archived }"
          type="button"
          role="tab"
          :aria-selected="!store.archived ? 'true' : 'false'"
          @click="void runLibraryAction(() => store.setArchivedTab(false))"
        >使用中 <span id="activeFolderCount">{{ store.activeFolders.length }}</span></button>
        <button
          id="archivedFolderTab"
          class="folder-tab"
          :class="{ active: store.archived }"
          type="button"
          role="tab"
          :aria-selected="store.archived ? 'true' : 'false'"
          @click="void runLibraryAction(() => store.setArchivedTab(true))"
        >已封存 <span id="archivedFolderCount">{{ store.archivedFolders.length }}</span></button>
      </div>
      <button
        id="newFolderButton"
        class="icon-button"
        type="button"
        aria-label="新增資料夾"
        title="新增資料夾"
        :hidden="store.archived"
        @click="createFolder"
      >
        <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-plus"/></svg>
      </button>
      <select
        id="folderSortSelect"
        class="library-parity-sort"
        aria-label="資料夾排序"
        v-model="folderSort"
      >
        <option value="default">預設排序</option>
        <option value="name">名稱排序</option>
      </select>
    </div>
    <nav id="folderList" class="folder-nav" aria-label="資料夾清單">
      <div
        v-for="folder in filteredFolders"
        :key="folder.id"
        class="folder-row"
        :class="{ active: store.currentFolderId === folder.id }"
      >
        <button
          class="folder-select"
          type="button"
          :aria-current="store.currentFolderId === folder.id ? 'true' : 'false'"
          @click="void runLibraryAction(() => store.selectFolder(folder.id))"
        >
          <span class="folder-name">{{ folder.name }}</span>
          <span class="folder-count">{{ folder.videoCount || 0 }}</span>
          <span class="folder-meta" :title="metaTitle(folder)">{{ folderMetaText(folder) }}</span>
        </button>
        <button
          class="folder-actions"
          type="button"
          :aria-label="`管理資料夾：${folder.name}`"
          :title="store.archived ? '還原資料夾' : '重新命名或封存資料夾'"
          @click="emit('manage-folder', folder)"
        >⋯</button>
      </div>
      <p v-if="filteredFolders.length === 0" class="library-empty-note">
        {{ store.search.trim() ? '沒有符合的資料夾' : '目前沒有資料夾' }}
      </p>
    </nav>
  </section>
</template>

<style scoped>
.folder-toolbar {
  flex-wrap: wrap;
}
.folder-tabs {
  min-width: 0;
}
.folder-tab {
  white-space: nowrap;
}
/* Own row beneath the tabs and the new-folder button, at any sidebar width. */
.library-parity-sort {
  min-width: 0;
  flex: 1 0 100%;
  padding: 0.35rem 0.4rem;
  border: 1px solid var(--line, #d3dcdf);
  border-radius: 6px;
  background: var(--surface, #ffffff);
  color: var(--text, #172528);
  font-size: 0.8rem;
}
</style>
