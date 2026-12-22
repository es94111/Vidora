<script setup lang="ts">
/**
 * 學習面板：逐字稿、摘要、小節、筆記與 Ask AI 共用影片旁邊的同一塊位置。
 *
 * 一次只看一頁，所以每一頁都有完整寬度；切換分頁不會動到播放器。Ask AI 由外層
 * 透過 slot 放進來，手機上仍是蓋滿畫面的對話視窗，此時其餘分頁暫停操作。
 */
import { computed, nextTick, ref, watch } from "vue";
import { useCaptionsStore } from "../../stores/captions";
import { useProofreadingStore } from "../../stores/proofreading";
import ChaptersPane from "./ChaptersPane.vue";
import type { DockTab, StudyTab } from "./dock";
import SummaryPane from "./SummaryPane.vue";
import TranscriptPane from "./TranscriptPane.vue";

const props = defineProps<{
  tab: StudyTab;
  askOpen: boolean;
  /** 桌面收合後只留播放器；元件仍掛著，草稿與捲動位置都在。 */
  collapsed: boolean;
  stacked: boolean;
  mobile: boolean;
  width: number;
  minWidth: number;
  maxWidth: number;
}>();
const emit = defineEmits<{
  select: [tab: StudyTab];
  "toggle-ask": [];
  "open-panel": [id: string];
  "resize-start": [event: PointerEvent];
  "resize-key": [event: KeyboardEvent];
}>();

const captions = useCaptionsStore();
const proofreading = useProofreadingStore();

const active = computed<DockTab>(() => props.askOpen ? "ask" : props.tab);
const visible = computed(() => !props.collapsed || props.askOpen);
/** 手機的 Ask AI 是全螢幕對話視窗，底下的分頁不能再被操作。 */
const covered = computed(() => props.mobile && props.askOpen);

const tabs = computed<Array<{ id: DockTab; label: string; count: number }>>(() => [
  { id: "transcript", label: "逐字稿", count: proofreading.open },
  { id: "summary", label: "摘要", count: 0 },
  { id: "chapters", label: "小節", count: 0 },
  ...(props.stacked ? [{ id: "notes" as const, label: "筆記", count: 0 }] : []),
  { id: "ask", label: "Ask AI", count: 0 },
]);

// 換影片或字幕有新版本時重讀校正報告，分頁上的數字才會跟著變。
watch([() => captions.videoId, () => captions.baseRevision, () => captions.segments.length], () => {
  void proofreading.sync();
}, { immediate: true });

function choose(id: DockTab): void {
  if (id === "ask") emit("toggle-ask");
  else emit("select", id);
}

const tablist = ref<HTMLElement | null>(null);

/** 方向鍵只移動焦點，按 Enter 才切換：Ask AI 在手機上會蓋滿畫面，不能誤開。 */
function onTabKeydown(event: KeyboardEvent): void {
  const stops = Array.from(tablist.value?.querySelectorAll<HTMLElement>("[role=tab]") ?? []);
  const at = stops.indexOf(document.activeElement as HTMLElement);
  const next = event.key === "ArrowRight" ? (at + 1) % stops.length
    : event.key === "ArrowLeft" ? (at - 1 + stops.length) % stops.length
      : event.key === "Home" ? 0
        : event.key === "End" ? stops.length - 1
          : -1;
  if (at < 0 || next < 0) return;
  event.preventDefault();
  event.stopPropagation();
  stops[next].focus();
}

// 目前的分頁可能在窄畫面外，切過去時捲進來。
watch(active, async () => {
  await nextTick();
  tablist.value?.querySelector<HTMLElement>("[aria-selected=true]")?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
});
</script>

<template>
  <div id="studyDock" class="study-dock" :class="{ 'is-stacked': stacked, 'is-collapsed': !visible }">
    <div
      v-if="!mobile"
      class="study-dock-resize"
      role="separator"
      aria-orientation="vertical"
      aria-label="調整學習面板寬度"
      :aria-valuemin="minWidth"
      :aria-valuemax="maxWidth"
      :aria-valuenow="width"
      tabindex="0"
      data-testid="assistant-resize-handle"
      @pointerdown="emit('resize-start', $event)"
      @keydown="emit('resize-key', $event)"
    />
    <div ref="tablist" class="study-tabs" role="tablist" aria-label="學習面板" :inert="covered ? true : undefined" @keydown="onTabKeydown">
      <button
        v-for="entry in tabs"
        :id="entry.id === 'ask' ? 'askAiToggleButton' : `studyTab-${entry.id}`"
        :key="entry.id"
        class="study-tab"
        type="button"
        role="tab"
        :aria-selected="active === entry.id"
        :aria-controls="entry.id === 'ask' ? 'workspaceAskDock' : `studyPane-${entry.id}`"
        :aria-expanded="entry.id === 'ask' ? askOpen : undefined"
        :aria-haspopup="entry.id === 'ask' && mobile ? 'dialog' : undefined"
        :tabindex="active === entry.id ? 0 : -1"
        @click="choose(entry.id)"
      >
        <span>{{ entry.label }}</span>
        <span v-if="entry.count" class="study-tab-count" :title="`還有 ${entry.count} 處等你確認`">{{ entry.count }}<span class="sr-only"> 處待確認</span></span>
      </button>
    </div>
    <div v-show="active === 'transcript'" id="studyPane-transcript" class="study-pane" role="tabpanel" aria-labelledby="studyTab-transcript" :inert="covered ? true : undefined">
      <TranscriptPane :active="visible && active === 'transcript'" :stacked="stacked" @open-panel="emit('open-panel', $event)" />
    </div>
    <div v-show="active === 'summary'" id="studyPane-summary" class="study-pane" role="tabpanel" aria-labelledby="studyTab-summary" :inert="covered ? true : undefined">
      <SummaryPane :active="visible && active === 'summary'" @open-panel="emit('open-panel', $event)" />
    </div>
    <div v-show="active === 'chapters'" id="studyPane-chapters" class="study-pane" role="tabpanel" aria-labelledby="studyTab-chapters" :inert="covered ? true : undefined">
      <ChaptersPane :active="visible && active === 'chapters'" @open-panel="emit('open-panel', $event)" />
    </div>
    <!-- 筆記元件只有一份：並排時留在播放器下方，上下排時由外層移進這裡。 -->
    <div v-show="active === 'notes'" id="studyPane-notes" class="study-pane study-pane-notes" role="tabpanel" aria-labelledby="studyTab-notes" :inert="covered ? true : undefined"></div>
    <slot name="ask" />
  </div>
</template>
