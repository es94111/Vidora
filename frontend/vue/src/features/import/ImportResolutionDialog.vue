<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import type { DownloadResolution } from "../../api/types";
import BaseDialog from "../../components/BaseDialog.vue";

const emit = defineEmits<{ choose: [resolution: DownloadResolution]; cancel: [] }>();
const resolutions: readonly DownloadResolution[] = ["highest", "2160p", "1440p", "1080p", "720p", "480p", "360p"];
const remaining = ref(300);
const deadline = Date.now() + remaining.value * 1000;
let timer: ReturnType<typeof setInterval> | undefined;
let settled = false;

function stop(): void {
  settled = true;
  clearInterval(timer);
  document.removeEventListener("visibilitychange", tick);
}

function choose(resolution: DownloadResolution): void {
  if (settled) return;
  stop();
  emit("choose", Date.now() >= deadline ? "highest" : resolution);
}

function tick(): void {
  if (settled) return;
  remaining.value = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
  if (remaining.value === 0) choose("highest");
}

function cancel(): void {
  if (settled) return;
  stop();
  emit("cancel");
}

onMounted(() => {
  timer = setInterval(tick, 1000);
  document.addEventListener("visibilitychange", tick);
  tick();
});
onBeforeUnmount(stop);
</script>

<template>
  <BaseDialog open label="選擇下載解析度" @request-close="cancel">
    <p>選擇後立即開始匯入。倒數結束時會自動以最高解析度開始匯入。</p>
    <p role="timer" class="resolution-countdown">剩餘 {{ remaining }} 秒</p>
    <div class="resolution-choices" role="group" aria-label="下載解析度">
      <button
        v-for="resolution in resolutions"
        :key="resolution"
        type="button"
        class="tool-button"
        :data-resolution="resolution"
        :data-dialog-autofocus="resolution === 'highest' ? '' : undefined"
        @click="choose(resolution)"
      >{{ resolution === "highest" ? "最高解析度" : `最高 ${resolution}` }}</button>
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
