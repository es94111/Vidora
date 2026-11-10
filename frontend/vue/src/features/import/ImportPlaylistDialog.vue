<script setup lang="ts">
/**
 * ImportPlaylistDialog — 播放清單預覽選取面板 (app.ts:2634-2706, F07/F08).
 *
 * The legacy `#playlistImportPreview` section verbatim: description with the
 * skipped/truncated notes, search, 全選目前搜尋結果 / 清除全部選取, the entry
 * rows (unavailable entries stay visible with their reason — F08) and the
 * confirmation actions. Selection is explicit: unselected entries never reach
 * `selected_ids`, so no job is created for them (F07). Purely presentational —
 * the request flow lives in ImportDialog.vue.
 */
import { computed, type PropType } from "vue";
import type { PlaylistPreviewInfo } from "../../api/types";
import {
  buildPlaylistRows,
  matchesPlaylistSearch,
  playlistDescriptionText,
  playlistEntryAriaLabel,
  playlistEntryMetaText,
  playlistEntryTitle,
  playlistSelectionCountText,
  type PlaylistRow,
} from "./playlistPreview";

const props = defineProps({
  preview: { type: Object as PropType<PlaylistPreviewInfo>, required: true },
  selectedIds: { type: Array as PropType<readonly string[]>, default: () => [] },
  searchQuery: { type: String, default: "" },
  /** Legacy `playlistImportSubmitting` — controls lock while confirm is in flight. */
  pending: { type: Boolean, default: false },
  confirmationNote: { type: String, default: "" },
});

const emit = defineEmits<{
  "toggle-entry": [id: string, checked: boolean];
  "select-all-visible": [];
  "deselect-all": [];
  "update:searchQuery": [query: string];
  confirm: [];
  "cancel-preview": [];
}>();

const rows = computed<PlaylistRow[]>(() => buildPlaylistRows(props.preview));
const visibleRows = computed(() => rows.value.filter((row) => matchesPlaylistSearch(row, props.searchQuery)));
const availableCount = computed(() => rows.value.filter((row) => row.selectable).length);
const countText = computed(() => playlistSelectionCountText(props.selectedIds.length, availableCount.value));
const descriptionText = computed(() => playlistDescriptionText(props.preview));

function isChecked(row: PlaylistRow): boolean {
  return props.selectedIds.includes(row.id);
}

function onSearch(event: Event): void {
  const target = event.target;
  if (target instanceof HTMLInputElement) emit("update:searchQuery", target.value);
}

function onToggle(row: PlaylistRow, event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLInputElement)) return;
  emit("toggle-entry", row.id, target.checked);
}

function hideThumbnail(event: Event): void {
  const target = event.target;
  if (target instanceof HTMLElement) target.hidden = true;
}
</script>

<template>
  <section class="playlist-import-preview" id="playlistImportPreview" aria-labelledby="playlistPreviewTitle">
    <div class="playlist-preview-heading">
      <div>
        <h3 id="playlistPreviewTitle">選擇要匯入的影片</h3>
        <p id="playlistPreviewDescription">{{ descriptionText }}</p>
      </div>
    </div>
    <label for="playlistSearchInput">搜尋播放清單</label>
    <input
      id="playlistSearchInput"
      type="search"
      placeholder="搜尋影片名稱或 ID"
      autocomplete="off"
      :value="props.searchQuery"
      :disabled="props.pending"
      @input="onSearch"
    >
    <div class="playlist-preview-selection-actions">
      <button
        id="selectAllPlaylistEntriesButton"
        class="text-button"
        type="button"
        :disabled="props.pending"
        @click="emit('select-all-visible')"
      >全選目前搜尋結果</button>
      <button
        id="deselectAllPlaylistEntriesButton"
        class="text-button"
        type="button"
        :disabled="props.pending"
        @click="emit('deselect-all')"
      >清除全部選取</button>
      <span id="playlistSelectionCount" aria-live="polite">{{ countText }}</span>
    </div>
    <p class="playlist-preview-empty" id="playlistNoSearchResults" :hidden="visibleRows.length > 0 || !props.searchQuery.trim()">找不到符合的影片。</p>
    <div id="playlistEntryList" class="playlist-entry-list" role="group" aria-label="播放清單影片">
      <label
        v-for="row in visibleRows"
        :key="`${row.id}-${row.position}`"
        class="playlist-entry"
        :class="{ 'playlist-entry-unavailable': !row.selectable }"
        :data-entry-id="row.id"
      >
        <input
          type="checkbox"
          :value="row.id"
          :checked="isChecked(row)"
          :disabled="props.pending || !row.selectable"
          :aria-label="playlistEntryAriaLabel(row)"
          @change="onToggle(row, $event)"
        >
        <img
          v-if="row.thumbnailUrl"
          class="playlist-entry-thumbnail"
          :src="row.thumbnailUrl"
          alt=""
          loading="lazy"
          referrerpolicy="no-referrer"
          @error="hideThumbnail"
        >
        <span class="playlist-entry-copy">
          <span>{{ playlistEntryTitle(row) }}</span>
          <span class="playlist-entry-meta">{{ playlistEntryMetaText(row) }}</span>
        </span>
      </label>
    </div>
    <p id="playlistConfirmationOptions" class="processing-language-note" aria-live="polite">{{ props.confirmationNote }}</p>
    <div class="playlist-preview-actions">
      <button
        id="cancelPlaylistPreviewButton"
        class="outline-button"
        type="button"
        :disabled="props.pending"
        @click="emit('cancel-preview')"
      >取消選擇</button>
      <button
        id="importSelectedPlaylistButton"
        class="small-primary"
        type="button"
        :disabled="props.selectedIds.length === 0 || props.pending"
        @click="emit('confirm')"
      >{{ props.pending ? "正在匯入所選影片…" : "匯入所選影片" }}</button>
    </div>
  </section>
</template>
