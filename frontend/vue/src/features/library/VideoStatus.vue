<script setup lang="ts">
/** 影片的狀況，一行寫完：處理中、看到哪裡、幾處待確認。側欄與首頁共用。 */
import { computed } from "vue";
import type { VideoListItem } from "../../api/types";
import { useTimezone } from "../../composables/useTimezone";
import { useJobsStore } from "../../stores/jobs";
import { videoStatusParts, type VideoStatusPart } from "./labels";

const props = defineProps<{
  video: VideoListItem;
  /** 沒有特別的狀況時，改寫什麼時候加入。 */
  showAdded?: boolean;
}>();

const jobs = useJobsStore();
const time = useTimezone();

const parts = computed<VideoStatusPart[]>(() => {
  const found = videoStatusParts(props.video, jobs.activeByVideo.get(props.video.id));
  if (found.length || !props.showAdded) return found;
  const added = time.formatRelative(props.video.createdAt);
  // 一個月以上會寫成日期，數字和中文之間空一格。
  return added ? [{ text: `${added}${/\d$/.test(added) ? " " : ""}加入`, tone: "" }] : [];
});
</script>

<template>
  <span class="video-status"><template v-for="(part, index) in parts" :key="part.text"><span v-if="index" aria-hidden="true"> · </span><span :class="part.tone ? `is-${part.tone}` : undefined">{{ part.text }}</span></template></span>
</template>
