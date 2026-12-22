<script setup lang="ts">
/**
 * 側欄的搜尋與標籤篩選（L01、L02）。
 *
 * 打字停 220ms 才問伺服器；按搜尋框的清除鈕則立刻查。搜尋比對影片自己的標題、
 * 檔名與網址，資料夾名稱由 FolderList 在本機比對。
 */
import { computed } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import { useLibraryStore } from "../../stores/library";
import { runLibraryAction } from "./notify";

const store = useLibraryStore();
const MAX_VISIBLE_TAG_FILTERS = 3;
const visibleTagFilters = computed(() => store.tags.slice(0, MAX_VISIBLE_TAG_FILTERS));
const overflowTagFilters = computed(() => store.tags.slice(MAX_VISIBLE_TAG_FILTERS));

function onInput(event: Event): void {
  const target = event.target;
  if (target instanceof HTMLInputElement) store.setSearch(target.value);
}

function onAvailableTagChange(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  const tag = target.value;
  target.value = "";
  if (tag) store.toggleTagFilter(tag);
}

function isActiveTag(tag: string): boolean {
  return store.tags.some((active) => active.toLocaleLowerCase() === tag.toLocaleLowerCase());
}
</script>

<template>
  <div class="library-toolbar">
    <div class="library-controls">
      <label class="search-box">
        <UiIcon name="search" />
        <input
          id="librarySearch"
          type="search"
          placeholder="搜尋標題、檔名或網址"
          aria-label="搜尋資料夾、影片標題、檔名或網址"
          autocomplete="off"
          :value="store.search"
          @input="onInput"
          @search="store.flushSearch()"
        >
      </label>
      <button
        id="refreshLibraryButton"
        class="icon-button"
        type="button"
        aria-label="重新載入影片庫"
        title="重新載入影片庫"
        @click="void runLibraryAction(() => store.refresh())"
      ><UiIcon name="refresh" /></button>
    </div>
    <div class="tag-filter-bar" :hidden="store.tags.length === 0 && store.availableTags.length === 0">
      <select
        id="availableTagFilter"
        class="available-tag-filter"
        aria-label="用標籤篩選影片"
        :value="''"
        @change="onAvailableTagChange"
      >
        <option value="">選擇標籤</option>
        <option v-for="tag in store.availableTags" :key="tag" :value="tag" :disabled="isActiveTag(tag)">{{ tag }}</option>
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
        ><span>{{ tag }}</span><UiIcon name="x" /></button>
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
            ><span>{{ tag }}</span><UiIcon name="x" /></button>
          </div>
        </details>
      </div>
      <button v-if="store.tags.length" class="text-button" type="button" @click="store.clearTagFilters()">清除</button>
    </div>
  </div>
</template>
