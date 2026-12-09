<script setup lang="ts">
/**
 * ShareFolderSidebar — share.html:38-53 + share.ts:1126-1235/1302-1345.
 *
 * The folder link's video list (single links render their one row too):
 * title, refresh entry, per-row duration/progress/selection labels and the
 * legacy mobile-drawer / desktop-collapse disclosure behaviour.
 */
import type { ShareViewerState } from "./shareViewState";
import { SHARE_VIEWER_COPY } from "./viewerCopy";

defineProps<{
  state: ShareViewerState;
  expanded: boolean;
  narrow: boolean;
}>();
const emit = defineEmits<{
  select: [id: string];
  refresh: [];
  toggle: [];
}>();
</script>

<template>
  <aside
    class="sidebar"
    :hidden="!state.listVisible.value"
    aria-labelledby="shareFolderTitle"
    :inert="narrow && !expanded ? true : undefined"
    data-testid="share-folder"
  >
    <div class="sidebar-brand-row">
      <span class="brand" aria-label="Vidora"><span class="brand-mark">v</span><span class="brand-word">vidora</span></span>
      <button
        class="icon-button sidebar-toggle"
        type="button"
        :aria-label="expanded ? SHARE_VIEWER_COPY.listToggleCollapse : SHARE_VIEWER_COPY.listToggleExpand"
        aria-controls="shareListContent"
        :aria-expanded="expanded ? 'true' : 'false'"
        data-testid="share-sidebar-toggle"
        @click="emit('toggle')"
      ><svg class="icon icon-desktop" aria-hidden="true"><use href="#i-panel"/></svg><svg class="icon icon-mobile" aria-hidden="true"><use href="#i-close"/></svg></button>
    </div>
    <div class="library-body" id="shareListContent" :hidden="!expanded">
      <section class="library-section videos-section">
        <h2 class="sidebar-heading" id="shareFolderTitle">{{ state.folderTitle.value }}</h2>
        <p class="library-hint">{{ state.listCountLabel.value }}</p>
        <button
          id="shareFolderRefresh"
          class="text-button"
          type="button"
          :disabled="state.listRefreshBusy.value"
          :aria-busy="state.listRefreshBusy.value ? 'true' : undefined"
          :hidden="!state.folderMode.value"
          data-testid="share-folder-refresh"
          @click="emit('refresh')"
        >{{ SHARE_VIEWER_COPY.listRefresh }}</button>
        <ul class="video-nav" :aria-label="SHARE_VIEWER_COPY.listAria" data-testid="share-video-list">
          <li v-for="row in state.rows.value" :key="row.id" class="share-video-row-wrap">
            <button
              v-if="state.folderMode.value"
              class="nav-video share-video-row"
              type="button"
              :aria-current="row.selected ? 'true' : 'false'"
              :class="{ active: row.selected, 'video-pending': state.pendingVideoId.value === row.id }"
              :aria-busy="state.pendingVideoId.value === row.id ? 'true' : undefined"
              :data-shared-video="row.id"
              data-testid="share-video-row"
              @click="emit('select', row.id)"
            >
              <span class="nav-thumb" aria-hidden="true">▶</span>
              <span class="nav-video-title share-video-title">{{ row.title }}</span>
              <span class="nav-video-details">
                <span class="share-video-meta">
                  <span class="share-video-duration">{{ row.durationLabel }}</span>
                  <span class="share-video-progress" :data-state="row.progressState">{{ row.progressLabel }}</span>
                </span>
                <span class="share-video-state">{{ state.pendingVideoId.value === row.id ? '開啟中…' : row.selected ? SHARE_VIEWER_COPY.videoSelected : SHARE_VIEWER_COPY.videoChoose }}</span>
              </span>
            </button>
            <div v-else class="nav-video share-video-row" :aria-current="row.selected ? 'true' : 'false'" :class="{ active: row.selected }">
              <span class="nav-thumb" aria-hidden="true">▶</span>
              <span class="nav-video-title share-video-title">{{ row.title }}</span>
              <span class="nav-video-details">
                <span class="share-video-meta">
                  <span class="share-video-duration">{{ row.durationLabel }}</span>
                  <span class="share-video-progress" :data-state="row.progressState">{{ row.progressLabel }}</span>
                </span>
                <span class="share-video-state">{{ SHARE_VIEWER_COPY.videoSelected }}</span>
              </span>
            </div>
          </li>
          <li v-if="!state.rows.value.length" class="share-list-empty">{{ SHARE_VIEWER_COPY.listEmpty }}</li>
        </ul>
      </section>
    </div>
  </aside>
</template>
