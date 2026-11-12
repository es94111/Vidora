<script setup lang="ts">
import { ref, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { libraryErrorMessage, useLibraryStore } from "../../stores/library";

const props = defineProps<{
  open: boolean;
  videoId: string;
  videoTitle: string;
}>();

const emit = defineEmits<{ "request-close": []; saved: [] }>();
const store = useLibraryStore();
const title = ref("");
const initialTitle = ref("");
const error = ref("");
const saving = ref(false);
let targetGeneration = 0;

watch([() => props.open, () => props.videoId], ([open, videoId], previous = [false, ""]) => {
  const [wasOpen, previousVideoId] = previous;
  targetGeneration += 1;
  if (!open) {
    saving.value = false;
    return;
  }
  if (!wasOpen || videoId !== previousVideoId) {
    title.value = props.videoTitle;
    initialTitle.value = props.videoTitle;
    error.value = "";
    saving.value = false;
  }
}, { immediate: true });

watch(() => props.videoTitle, (videoTitle) => {
  if (!props.open || title.value !== initialTitle.value) return;
  title.value = videoTitle;
  initialTitle.value = videoTitle;
});

function requestClose(): void {
  if (!saving.value) emit("request-close");
}

async function save(): Promise<void> {
  const videoId = props.videoId;
  const nextTitle = title.value.trim();
  if (!props.open || !videoId || !nextTitle || saving.value) return;
  const generation = targetGeneration;
  saving.value = true;
  error.value = "";
  try {
    await store.updateVideo({ title: nextTitle }, videoId);
    if (generation === targetGeneration && props.open && props.videoId === videoId) emit("saved");
  } catch (cause) {
    if (generation === targetGeneration && props.open && props.videoId === videoId) {
      error.value = libraryErrorMessage(cause);
    }
  } finally {
    if (generation === targetGeneration) saving.value = false;
  }
}
</script>

<template>
  <BaseDialog :open="open" :close-on-esc="!saving" label="重新命名影片" @request-close="requestClose">
    <form class="workspace-dialog-form" @submit.prevent="void save()">
      <label class="workspace-field-label" for="renameVideoTitle">影片名稱</label>
      <input
        id="renameVideoTitle"
        v-model="title"
        class="workspace-text-field"
        type="text"
        maxlength="240"
        autocomplete="off"
        data-dialog-autofocus
        :disabled="saving"
      >
      <p v-if="error" class="workspace-dialog-error" role="alert">{{ error }}</p>
      <div class="workspace-dialog-actions">
        <button class="tool-button" type="button" :disabled="saving" @click="emit('request-close')">取消</button>
        <button class="small-primary" type="submit" :disabled="saving || !title.trim()">{{ saving ? "儲存中…" : "儲存名稱" }}</button>
      </div>
    </form>
  </BaseDialog>
</template>
