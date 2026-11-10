<script setup lang="ts">
/**
 * UploadProgress — app 級上傳佇列／進度 (計畫 5.1, F04).
 *
 * Lives outside the dialog so the transfer's state is visible no matter what
 * is open (§5.1: 上傳不依賴對話框顯示). Rows cover the multi-file FIFO queue;
 * 取消上傳 is the only UI that aborts a transfer — it cancels the task in the
 * app service, which aborts the XHR and DELETEs the server session (§5.2).
 * Dismissing an error row only removes it from the list (the legacy session
 * stays resumable by re-selecting the identical file).
 */
import { computed } from "vue";
import { useUploadStore } from "../../stores/upload";
import type { UploadTask } from "./service";

const upload = useUploadStore();

function isActive(task: UploadTask): boolean {
  return task.phase === "queued" || task.phase === "preparing"
    || task.phase === "uploading" || task.phase === "completing";
}

const visibleTasks = computed(() => upload.tasks.filter((task) => task.phase !== "done"));
const anyActive = computed(() => visibleTasks.value.some(isActive));
</script>

<template>
  <section class="upload-progress" data-testid="upload-progress" :hidden="visibleTasks.length === 0" aria-label="上傳進度">
    <p v-if="anyActive" class="upload-progress-note">關閉新增影片視窗不會中斷上傳。</p>
    <ul class="upload-progress-list">
      <li
        v-for="task in visibleTasks"
        :key="task.id"
        class="upload-progress-row"
        :data-task-id="task.id"
      >
        <span class="upload-progress-name">{{ task.fileName }}</span>
        <span class="upload-progress-status" role="status">
          {{ task.phase === "error" ? task.errorMessage : task.statusText }}
        </span>
        <button
          v-if="isActive(task)"
          class="text-button"
          type="button"
          :data-testid="`cancel-upload-${task.id}`"
          @click="upload.cancelTask(task.id)"
        >取消上傳</button>
        <button
          v-else
          class="text-button"
          type="button"
          @click="upload.dismissTask(task.id)"
        >移除</button>
      </li>
    </ul>
  </section>
</template>
