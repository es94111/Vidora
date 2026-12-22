<script setup lang="ts">
/**
 * 影片縮圖：代表畫面、片長與看到哪裡。
 *
 * 代表畫面第一次要用到時伺服器才開始做，先回 202。`<img>` 會把它當成載入失敗，
 * 所以隔一段時間再要一次；一直拿不到就留著圖示，不會出現破圖。
 */
import { computed, onBeforeUnmount, ref, watch } from "vue";
import type { VideoListItem } from "../../api/types";
import UiIcon from "../../components/UiIcon.vue";
import { clockLabel } from "../../core/format";
import { videoIconName, watchState } from "./labels";

const props = defineProps<{ video: VideoListItem }>();

const RETRY_AFTER_MS = [2_000, 5_000, 12_000, 30_000];

const attempt = ref(0);
const loaded = ref(false);
/** 等下一次重試時先拿掉圖片，下一次才會真的重新要求。 */
const resting = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;

const source = computed(() => props.video.posterUrl ?? "");
const progress = computed(() => watchState(props.video).percent);

function reset(): void {
  clearTimeout(timer);
  attempt.value = 0;
  loaded.value = false;
  resting.value = false;
}

function retryLater(): void {
  loaded.value = false;
  resting.value = true;
  const delay = RETRY_AFTER_MS[attempt.value];
  if (delay === undefined) return;
  clearTimeout(timer);
  timer = setTimeout(() => {
    attempt.value += 1;
    resting.value = false;
  }, delay);
}

watch(source, reset);
onBeforeUnmount(() => clearTimeout(timer));
</script>

<template>
  <span class="video-thumb" aria-hidden="true">
    <UiIcon v-if="!loaded" :name="videoIconName(video)" />
    <img
      v-if="source && !resting"
      :class="{ 'is-loaded': loaded }"
      :src="source"
      alt=""
      loading="lazy"
      decoding="async"
      draggable="false"
      @load="loaded = true"
      @error="retryLater"
    >
    <span v-if="video.durationMs > 0" class="video-thumb-length">{{ clockLabel(video.durationMs) }}</span>
    <span v-if="progress > 0" class="video-thumb-progress"><span :style="{ transform: `scaleX(${progress / 100})` }" /></span>
  </span>
</template>
