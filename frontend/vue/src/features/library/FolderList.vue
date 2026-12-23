<script setup lang="ts">
/**
 * 側欄的資料夾：挑資料夾、新增、排序，以及切到已封存的資料夾（L03）。
 *
 * 資料夾名稱在本機比對搜尋字；影片不會因為上層資料夾的名稱符合而被找到
 * （伺服器端搜尋）。沒有封存過資料夾時，不顯示「使用中／已封存」的切換。
 */
import { computed, ref } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import { useLibraryStore } from "../../stores/library";
import { useTimezone } from "../../composables/useTimezone";
import { folderMetaTitle } from "./labels";
import { runLibraryAction } from "./notify";
import CreateFolderDialog from "./CreateFolderDialog.vue";
import type { FolderListItem } from "../../api/types";

const emit = defineEmits<{
  "manage-folder": [folder: FolderListItem];
}>();

const store = useLibraryStore();
const time = useTimezone();

const folderSort = ref<"default" | "name">("default");
const creatingFolder = ref(false);

const filteredFolders = computed<FolderListItem[]>(() => {
  const query = store.search.trim().toLocaleLowerCase();
  const filtered = store.folders.filter((folder) => !query || folder.name.toLocaleLowerCase().includes(query));
  if (folderSort.value === "default") return filtered;
  return [...filtered].sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: "base" }));
});

const showsArchive = computed(() => store.archived || store.archivedFolders.length > 0);

function metaTitle(folder: FolderListItem): string {
  return folderMetaTitle(folder, (value, options) => time.format(value, options));
}
</script>

<template>
  <section class="library-section folders-section" aria-label="資料夾">
    <div class="sidebar-heading">
      <span class="heading-text">資料夾</span>
      <span class="sidebar-heading-actions">
        <select
          v-if="store.folders.length > 1"
          id="folderSortSelect"
          v-model="folderSort"
          class="folder-sort"
          aria-label="資料夾排序"
        >
          <option value="default">預設排序</option>
          <option value="name">名稱排序</option>
        </select>
        <button
          id="newFolderButton"
          class="icon-button"
          type="button"
          aria-label="新增資料夾"
          title="新增資料夾"
          :hidden="store.archived"
          @click="creatingFolder = true"
        ><UiIcon name="plus" /></button>
      </span>
    </div>
    <div v-if="showsArchive" class="folder-tabs" role="tablist" aria-label="資料夾狀態">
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
    <nav id="folderList" class="folder-nav" aria-label="資料夾清單">
      <div
        v-for="folder in filteredFolders"
        :key="folder.id"
        class="folder-row"
        :class="{ active: store.currentFolderId === folder.id, 'is-shown': store.browsedFolderId === folder.id && !store.currentVideo }"
      >
        <button
          class="folder-select"
          type="button"
          :title="metaTitle(folder)"
          :aria-current="store.currentFolderId === folder.id ? 'true' : 'false'"
          @click="void runLibraryAction(() => store.selectFolder(folder.id))"
        >
          <UiIcon name="folder" />
          <span class="folder-name">{{ folder.name }}</span>
          <span class="folder-count"><span class="sr-only">共 </span>{{ folder.videoCount || 0 }}<span class="sr-only"> 部</span></span>
        </button>
        <button
          class="folder-actions"
          type="button"
          :aria-label="`管理資料夾：${folder.name}`"
          :title="store.archived ? '還原資料夾' : '重新命名或封存資料夾'"
          @click="emit('manage-folder', folder)"
        ><UiIcon name="more" /></button>
      </div>
      <p v-if="filteredFolders.length === 0" class="library-empty-note">
        {{ store.search.trim() ? '沒有符合的資料夾' : store.loaded ? '目前沒有資料夾' : store.status === 'error' ? '無法載入' : '載入中…' }}
      </p>
    </nav>
    <CreateFolderDialog :open="creatingFolder" @close="creatingFolder = false" />
  </section>
</template>
