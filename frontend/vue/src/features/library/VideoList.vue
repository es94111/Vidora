<script setup lang="ts">
/**
 * VideoList — the sidebar video rows (W07; legacy renderVideoNav,
 * app.ts:1724-1818). §5.1 boundary: selecting/reordering rows never touches
 * the media element — playback state belongs to the player (§5.2).
 *
 * - Rows are keyed by the stable video id (G11): reordering or refreshing
 *   re-patches rows instead of recreating them, so focus and checkbox state
 *   survive (L08/L10).
 * - Details show the legacy 已看完/上次 marker from `last_played_ms` only —
 *   a stored position is never re-counted as watch time (L04/X31).
 * - Batch checkboxes exist outside the archived tab (app.ts:1768-1778);
 *   ↑/↓ + drag reorder exist only inside a folder without an active filter
 *   (app.ts:1782-1815) and go through the optimistic-lock order API (L05).
 */
import { ref } from "vue";
import { useLibraryStore } from "../../stores/library";
import {
  videoDetailsText,
  videoDetailsTitle,
  videoThumbGlyph,
  videoTitleAttribute,
  videoTitleText,
} from "./labels";
import { runLibraryAction } from "./notify";
import type { VideoListItem } from "../../api/types";

const store = useLibraryStore();
const draggedVideoId = ref<string | null>(null);

function open(videoId: string): void {
  void runLibraryAction(() => store.openVideo(videoId));
}

function toggleSelection(videoId: string): void {
  store.toggleVideoSelection(videoId);
}

function move(videoId: string, direction: -1 | 1): void {
  const targetId = store.reorderNeighbor(videoId, direction);
  const folderId = store.currentFolderId;
  if (!targetId) return;
  void runLibraryAction(async () => {
    await store.reorderVideo(videoId, targetId);
    if (store.currentFolderId !== folderId) return;
    // app.ts:1625-1626 — keep the viewer's place in the list after a reorder.
    document.querySelector<HTMLElement>(`[data-library-video="${videoId}"]`)?.focus();
  });
}

function onDragStart(event: DragEvent, videoId: string): void {
  if (!store.canReorder) {
    event.preventDefault();
    return;
  }
  draggedVideoId.value = videoId;
  if (event.dataTransfer) {
    event.dataTransfer.setData("text/plain", videoId);
    event.dataTransfer.effectAllowed = "move";
  }
}

function onDragOver(event: DragEvent): void {
  if (store.canReorder && draggedVideoId.value) event.preventDefault();
}

function onDrop(event: DragEvent, targetId: string): void {
  event.preventDefault();
  const source = draggedVideoId.value;
  draggedVideoId.value = null;
  if (source) void runLibraryAction(() => store.reorderVideo(source, targetId));
}

function onDragEnd(): void {
  draggedVideoId.value = null;
}

function neighborDisabled(video: VideoListItem, direction: -1 | 1): boolean {
  return !store.canReorder || store.reorderNeighbor(video.id, direction) === null;
}
</script>

<template>
  <nav id="videoList" class="video-nav" aria-label="影片清單">
    <!-- L01: load failures keep the previous rows (§1.4.6) but are always
         announced; a newer successful query clears this line again. -->
    <p v-if="store.status === 'error'" class="library-empty-note" role="alert">{{ store.errorMessage }}</p>
    <div
      v-for="video in store.visibleVideos"
      :key="video.id"
      class="library-video-row"
      :draggable="store.canReorder"
      @dragstart="onDragStart($event, video.id)"
      @dragover="onDragOver"
      @drop="onDrop($event, video.id)"
      @dragend="onDragEnd"
    >
      <input
        v-if="!store.archived"
        type="checkbox"
        :checked="store.selectedIds.has(video.id)"
        :disabled="store.mutating"
        :aria-label="`選取影片：${videoTitleText(video)}`"
        @change="toggleSelection(video.id)"
      >
      <button
        class="nav-video"
        :class="{ active: store.currentVideo?.id === video.id, 'video-pending': store.pendingVideoId === video.id }"
        :aria-busy="store.pendingVideoId === video.id ? 'true' : undefined"
        :aria-current="store.currentVideo?.id === video.id ? 'true' : undefined"
        type="button"
        :data-library-video="video.id"
        :title="videoTitleAttribute(video)"
        @click="open(video.id)"
      >
        <span class="nav-thumb">{{ videoThumbGlyph(video) }}</span>
        <span class="nav-video-title">{{ videoTitleText(video) }}</span>
        <span class="nav-video-details" :title="videoDetailsTitle(video)">{{ store.pendingVideoId === video.id ? '開啟中…' : videoDetailsText(video) }}</span>
      </button>
      <div v-if="store.currentFolderId && !store.archived && !store.libraryFilterActive" class="library-order-controls">
        <button
          type="button"
          :data-reorder-video="video.id"
          :disabled="neighborDisabled(video, -1)"
          :aria-label="`上移影片：${videoTitleText(video)}`"
          @click="move(video.id, -1)"
        >↑</button>
        <button
          type="button"
          :disabled="neighborDisabled(video, 1)"
          :aria-label="`下移影片：${videoTitleText(video)}`"
          @click="move(video.id, 1)"
        >↓</button>
      </div>
    </div>
    <p v-if="store.visibleVideos.length === 0" class="library-empty-note">
      {{ store.libraryFilterActive ? '沒有符合的影片' : '資料夾內沒有影片' }}
    </p>
  </nav>
</template>
