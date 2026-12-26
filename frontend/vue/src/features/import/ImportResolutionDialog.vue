<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import type { DownloadResolution, ImportResolutionChoice } from "../../api/types";
import BaseDialog from "../../components/BaseDialog.vue";

const props = defineProps<{ shortEdges: readonly number[] | null; local?: boolean }>();
const emit = defineEmits<{ choose: [resolution: ImportResolutionChoice]; cancel: [] }>();
const playlistResolutions: readonly DownloadResolution[] = ["highest", "2160p", "1440p", "1080p", "720p", "480p", "360p"];
const resolutions = computed<readonly ImportResolutionChoice[]>(() =>
  props.shortEdges === null ? playlistResolutions : (props.shortEdges.length ? props.shortEdges : ["highest"]));
const remaining = ref(300);
const deadline = Date.now() + remaining.value * 1000;
let timer: ReturnType<typeof setInterval> | undefined;
let settled = false;

function stop(): void {
  settled = true;
  clearInterval(timer);
  document.removeEventListener("visibilitychange", tick);
}

function resolutionLabel(resolution: ImportResolutionChoice): string {
  if (typeof resolution === "number") return `${resolution}p`;
  if (resolution !== "highest") return `最高 ${resolution}`;
  return props.shortEdges === null ? "最高解析度" : "自動選擇解析度";
}

function choose(resolution: ImportResolutionChoice): void {
  if (settled) return;
  stop();
  emit("choose", !props.local && Date.now() >= deadline ? resolutions.value[0] : resolution);
}

function tick(): void {
  if (settled) return;
  remaining.value = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
  if (remaining.value === 0) choose(resolutions.value[0]);
}

function cancel(): void {
  if (settled) return;
  stop();
  emit("cancel");
}

onMounted(() => {
  if (props.local) return;
  timer = setInterval(tick, 1000);
  document.addEventListener("visibilitychange", tick);
  tick();
});
onBeforeUnmount(stop);
</script>

<template>
  <BaseDialog open label="選擇下載解析度" @request-close="cancel">
    <p v-if="local">選擇解析度後會在這台電腦下載。你可以在上傳前確認檔案和處理設定。</p>
    <p v-else>{{ shortEdges?.length === 0 ? "來源未提供可確認的解析度。倒數結束時會自動開始匯入。" : "倒數結束時會自動以最高解析度開始匯入。" }}</p>
    <p v-if="!local" role="timer" class="resolution-countdown">剩餘 {{ remaining }} 秒</p>
    <div class="resolution-choices" role="group" aria-label="下載解析度">
      <button
        v-for="(resolution, index) in resolutions"
        :key="resolution"
        type="button"
        class="tool-button"
        :data-resolution="typeof resolution === 'number' ? `${resolution}p` : resolution"
        :data-dialog-autofocus="index === 0 ? '' : undefined"
        @click="choose(resolution)"
      >{{ resolutionLabel(resolution) }}</button>
    </div>
    <button type="button" class="outline-button" @click="cancel">返回</button>
  </BaseDialog>
</template>

<style scoped>
.resolution-countdown {
  font-variant-numeric: tabular-nums;
}

.resolution-choices {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-block: 1rem;
}

.resolution-choices button {
  min-height: 44px;
}
</style>
