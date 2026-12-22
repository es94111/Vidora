<script setup lang="ts">
/**
 * 側欄的影片清單（L01、L04、L05、L08、L10）。
 *
 * - 列以影片 id 為 key，重新排序或更新時沿用同一個節點，焦點不會跑掉（G11）。
 * - 平常只負責挑影片；勾選、上移下移與拖曳只在「管理」時出現，不會誤觸。
 * - 排序只在單一資料夾、沒有搜尋或篩選時能用，並走有版本檢查的 API（L05）。
 */
import { ref } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import { useLibraryStore } from "../../stores/library";
import { videoDetailsTitle, videoTitleAttribute, videoTitleText } from "./labels";
import { runLibraryAction } from "./notify";
import VideoStatus from "./VideoStatus.vue";
import VideoThumb from "./VideoThumb.vue";
import type { VideoListItem } from "../../api/types";

const props = defineProps<{ managing?: boolean }>();
const emit = defineEmits<{ "add-video": [] }>();

const store = useLibraryStore();
const draggedVideoId = ref<string | null>(null);

function open(videoId: string): void {
  void runLibraryAction(() => store.openVideo(videoId));
}

function move(videoId: string, direction: -1 | 1): void {
  const targetId = store.reorderNeighbor(videoId, direction);
  const folderId = store.currentFolderId;
  if (!targetId) return;
  void runLibraryAction(async () => {
    await store.reorderVideo(videoId, targetId);
    if (store.currentFolderId !== folderId) return;
    // 換完順序後，焦點留在剛移動的那一部。
    document.querySelector<HTMLElement>(`[data-library-video="${videoId}"]`)?.focus();
  });
}

function onDragStart(event: DragEvent, videoId: string): void {
  if (!props.managing || !store.canReorder) {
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

function neighborDisabled(video: VideoListItem, direction: -1 | 1): boolean {
  return !store.canReorder || store.reorderNeighbor(video.id, direction) === null;
}
</script>

<template>
  <nav id="videoList" class="video-nav" aria-label="影片清單">
    <!-- 載入失敗時保留原本的清單，但一定要讓人知道（L01）。 -->
    <p v-if="store.status === 'error'" class="library-empty-note" role="alert">{{ store.errorMessage }}</p>
    <div
      v-for="video in store.visibleVideos"
      :key="video.id"
      class="library-video-row"
      :class="{ 'is-dragged': draggedVideoId === video.id }"
      :draggable="managing === true && store.canReorder"
      @dragstart="onDragStart($event, video.id)"
      @dragover="onDragOver"
      @drop="onDrop($event, video.id)"
      @dragend="draggedVideoId = null"
    >
      <input
        v-if="managing && !store.archived"
        type="checkbox"
        :checked="store.selectedIds.has(video.id)"
        :disabled="store.mutating"
        :aria-label="`選取影片：${videoTitleText(video)}`"
        @change="store.toggleVideoSelection(video.id)"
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
        <VideoThumb :video="video" />
        <span class="nav-video-title">{{ videoTitleText(video) }}</span>
        <span class="nav-video-details" :title="videoDetailsTitle(video)">
          <span v-if="video.favorite" class="nav-video-favorite"><UiIcon name="star" /><span class="sr-only">我的最愛</span></span>
          <template v-if="store.pendingVideoId === video.id">開啟中…</template>
          <VideoStatus v-else :video="video" show-added />
        </span>
      </button>
      <div v-if="managing && store.currentFolderId && !store.archived && !store.libraryFilterActive" class="library-order-controls">
        <button
          type="button"
          :data-reorder-video="video.id"
          :disabled="neighborDisabled(video, -1)"
          :aria-label="`上移影片：${videoTitleText(video)}`"
          @click="move(video.id, -1)"
        ><UiIcon name="arrow-up" /></button>
        <button
          type="button"
          :disabled="neighborDisabled(video, 1)"
          :aria-label="`下移影片：${videoTitleText(video)}`"
          @click="move(video.id, 1)"
        ><UiIcon name="arrow-down" /></button>
      </div>
    </div>
    <div v-if="store.visibleVideos.length === 0 && store.status !== 'loading'" class="library-empty-note">
      <p>{{ store.libraryFilterActive ? '沒有符合的影片' : '資料夾內沒有影片' }}</p>
      <button
        v-if="!store.libraryFilterActive && !store.archived"
        id="addLibraryVideoButton"
        class="text-button library-add-video"
        type="button"
        @click="emit('add-video')"
      ><UiIcon name="plus" />新增影片</button>
    </div>
  </nav>
</template>
