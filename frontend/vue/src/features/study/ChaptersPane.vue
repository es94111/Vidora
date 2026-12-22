<script setup lang="ts">
/**
 * 小節分頁：影片的目錄，播到哪一節就展開那一節的重點。
 *
 * 內容由 chapters store 提供（播放器載入影片時已讀取一次），這裡不重複請求；
 * 要增刪或改名時打開「小節」面板。
 */
import { computed, nextTick, ref, watch } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import { useCaptionsStore } from "../../stores/captions";
import { useChaptersStore } from "../../stores/chapters";
import { useSessionStore } from "../../stores/session";
import { clockLabel } from "../../core/format";

const props = defineProps<{ active: boolean }>();
const emit = defineEmits<{ "open-panel": [id: string] }>();

const captions = useCaptionsStore();
const chapters = useChaptersStore();
const session = useSessionStore();

const list = ref<HTMLElement | null>(null);
const currentIndex = computed(() => {
  let found = -1;
  chapters.chapters.forEach((chapter, index) => {
    if (chapter.startMs <= captions.playheadMs + 40) found = index;
  });
  return found;
});
const canGenerate = computed(() => session.capabilities?.aiAvailable === true && captions.segments.length > 0);

watch([currentIndex, () => props.active], async () => {
  if (!props.active) return;
  await nextTick();
  list.value?.querySelector<HTMLElement>(".is-current")?.scrollIntoView?.({ block: "nearest" });
});
</script>

<template>
  <div class="ch-pane">
    <template v-if="chapters.chapters.length">
      <div class="ch-toolbar">
        <span>共 {{ chapters.chapters.length }} 節</span>
        <button class="text-button" type="button" @click="emit('open-panel', 'chapters')"><UiIcon name="pencil" />編輯小節</button>
      </div>
      <ol ref="list" class="ch-list" aria-label="影片小節">
        <li v-for="(chapter, index) in chapters.chapters" :key="`${chapter.startMs}-${index}`" :class="{ 'is-current': index === currentIndex }">
          <button type="button" :aria-current="index === currentIndex ? 'true' : undefined" @click="chapters.requestSeek(chapter.startMs)">
            <span class="ch-time">{{ clockLabel(chapter.startMs) }}</span>
            <span class="ch-title">{{ chapter.title }}</span>
          </button>
          <ul v-if="chapter.points.length && index === currentIndex">
            <li v-for="(point, at) in chapter.points" :key="at">{{ point }}</li>
          </ul>
        </li>
      </ol>
    </template>
    <div v-else class="study-empty">
      <h3>{{ chapters.running ? "正在整理小節" : "還沒有小節" }}</h3>
      <p v-if="chapters.running">完成後會自動出現在這裡。</p>
      <p v-else-if="canGenerate">AI 會依內容把影片分成幾節，方便直接跳到想看的地方。</p>
      <p v-else>有逐字稿之後就能整理小節，也可以自己新增。</p>
      <div class="rv-actions">
        <button v-if="canGenerate && !chapters.running" class="small-primary" type="button" @click="chapters.generate(false)">生成小節</button>
        <button v-if="!chapters.running" class="outline-button" type="button" @click="emit('open-panel', 'chapters')">自己新增</button>
      </div>
    </div>
    <p v-if="chapters.notice" class="ch-notice" role="status">{{ chapters.notice }}</p>
  </div>
</template>
