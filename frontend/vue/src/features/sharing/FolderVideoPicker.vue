<script setup lang="ts">
/**
 * FolderVideoPicker — 資料夾分享影片選取器 (legacy `mountFolderChoices`,
 * share-manager.ts:658-758). Behaviour is ported 1:1:
 * - search filters by display title, 全選 covers only the visible matches and
 *   reports indeterminate state (:720-727);
 * - the emitted selection keeps legacy `values()` order (:727-733): checked
 *   known videos in folder order first, then ids that disappeared from the
 *   folder (they stay members until the server revokes them — S07 ordering);
 * - with no playable videos the picker reports an empty selection outright
 *   (:667-671) — clearing is a supported, intentional state.
 *
 * Pure ordering lives in `form.ts#selectionValues`; this component only wires
 * DOM state (§5.1: no API calls, no shared high-privilege state).
 */
import { computed, ref, watch } from "vue";
import { SHARE_COPY } from "./copy";
import { pickerMetaText, selectionValues, videoDisplayTitle } from "./form";
import type { ShareFolderVideo } from "./types";

const props = withDefaults(defineProps<{
  videos: ShareFolderVideo[];
  modelValue: string[];
  disabled?: boolean;
}>(), {
  disabled: false,
});

const emit = defineEmits<{
  "update:modelValue": [value: string[]];
}>();

const search = ref("");
const selected = ref<Set<string>>(new Set(props.modelValue));

watch(
  () => props.modelValue,
  (value) => {
    selected.value = new Set(value);
  },
);

watch(
  () => props.videos,
  () => {
    // A reloaded folder listing re-derives the visible set; the draft ids that
    // left the folder stay selected (legacy `selected` set, :662-663).
    selected.value = new Set(currentValues());
  },
);

interface PickerEntry {
  video: ShareFolderVideo;
  title: string;
}

const entries = computed<PickerEntry[]>(() =>
  props.videos.map((video) => ({ video, title: videoDisplayTitle(video) })),
);

const visibleEntries = computed<PickerEntry[]>(() => {
  const query = search.value.trim().toLowerCase();
  return entries.value.filter((entry) => !query || entry.title.toLowerCase().includes(query));
});

function isChecked(videoId: string): boolean {
  return selected.value.has(videoId);
}

/** Legacy `values()` (:727-733); the empty-picker variant matches :669. */
function currentValues(): string[] {
  return props.videos.length ? selectionValues(selected.value, props.videos) : [];
}

function sync(): void {
  emit("update:modelValue", currentValues());
}

function toggle(videoId: string, checked: boolean): void {
  const next = new Set(selected.value);
  if (checked) next.add(videoId);
  else next.delete(videoId);
  selected.value = next;
  sync();
}

function onRowChange(videoId: string, event: Event): void {
  const control = event.target;
  if (control instanceof HTMLInputElement) toggle(videoId, control.checked);
}

const selectAllChecked = computed<boolean>(() =>
  visibleEntries.value.length > 0 && visibleEntries.value.every((entry) => isChecked(entry.video.id)));

const selectAllIndeterminate = computed<boolean>(() => {
  const checked = visibleEntries.value.filter((entry) => isChecked(entry.video.id)).length;
  return checked > 0 && checked < visibleEntries.value.length;
});

const selectAllLabel = computed<string>(() => (search.value.trim()
  ? SHARE_COPY.pickerSelectAllFiltered(visibleEntries.value.length)
  : SHARE_COPY.pickerSelectAll(visibleEntries.value.length)));

function toggleSelectAll(event: Event): void {
  const control = event.target;
  if (!(control instanceof HTMLInputElement)) return;
  const next = new Set(selected.value);
  for (const entry of visibleEntries.value) {
    if (control.checked) next.add(entry.video.id);
    else next.delete(entry.video.id);
  }
  selected.value = next;
  sync();
}

function clearAll(): void {
  selected.value = new Set();
  sync();
}

const countText = computed<string>(() => {
  const query = search.value.trim();
  return SHARE_COPY.pickerCount(selected.value.size, entries.value.length)
    + (query ? SHARE_COPY.pickerCountFiltered(visibleEntries.value.length) : "");
});
</script>

<template>
  <div class="folder-share-picker" role="group" :aria-label="SHARE_COPY.pickerListLabel">
    <p v-if="videos.length === 0" class="folder-share-empty">{{ SHARE_COPY.pickerEmpty }}</p>
    <template v-else>
      <input
        v-model="search"
        type="search"
        class="folder-share-search"
        :placeholder="SHARE_COPY.pickerSearchPlaceholder"
        :aria-label="SHARE_COPY.pickerSearchLabel"
        :disabled="disabled"
        @keydown.enter.prevent
      >
      <div class="folder-share-toolbar">
        <p class="folder-share-selection-count" role="status" aria-atomic="true">{{ countText }}</p>
        <div class="folder-share-picker-actions">
          <label class="folder-share-select-all">
            <input
              type="checkbox"
              class="folder-share-select-all-input"
              :checked="selectAllChecked"
              :indeterminate.prop="selectAllIndeterminate"
              :disabled="disabled || visibleEntries.length === 0"
              @change="toggleSelectAll"
            >
            <span>{{ selectAllLabel }}</span>
          </label>
          <button
            type="button"
            class="text-button folder-share-clear"
            :disabled="disabled || selected.size === 0"
            @click="clearAll"
          >{{ SHARE_COPY.pickerClear }}</button>
        </div>
      </div>
      <ul v-if="visibleEntries.length" class="folder-share-video-list" :aria-label="SHARE_COPY.pickerListLabel">
        <li
          v-for="entry in visibleEntries"
          :key="entry.video.id"
          class="folder-share-video"
          :class="{ 'is-selected': isChecked(entry.video.id) }"
        >
          <label class="folder-share-choice">
            <input
              type="checkbox"
              :value="entry.video.id"
              :checked="isChecked(entry.video.id)"
              :disabled="disabled"
              @change="onRowChange(entry.video.id, $event)"
            >
            <span class="folder-share-video-text">
              <span class="folder-share-video-title">{{ entry.title }}</span>
              <span class="folder-share-video-meta">
                {{ pickerMetaText(entry.video) }}
              </span>
            </span>
          </label>
        </li>
      </ul>
      <p v-else class="folder-share-empty">{{ SHARE_COPY.pickerNoMatch }}</p>
    </template>
  </div>
</template>
