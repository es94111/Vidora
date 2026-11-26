<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { useLibraryStore, libraryErrorMessage } from "../../stores/library";
import { videoTitleText } from "./labels";
import { useWorkspaceConfirm } from "../workspace/confirmation";

const MAX_TAGS = 20;
const MAX_TAG_LENGTH = 40;

type CloseReason = "esc" | "backdrop" | "button";

const props = defineProps<{
  open: boolean;
  videoId: string;
}>();

const emit = defineEmits<{
  "request-close": [reason: CloseReason | "saved"];
}>();

const store = useLibraryStore();
const confirmAction = useWorkspaceConfirm();
const tagEntry = ref("");
const initialTags = ref<string[]>([]);
const draftTags = ref<string[]>([]);
const error = ref("");
const saving = ref(false);
let generation = 0;

const selectedVideo = computed(() => {
  if (store.currentVideo?.id === props.videoId) return store.currentVideo;
  return store.videos.find((video) => video.id === props.videoId) ?? null;
});
const dialogLabel = computed(() => selectedVideo.value
  ? `編輯標籤：${videoTitleText(selectedVideo.value)}`
  : "編輯影片標籤");
const hasDraft = computed(() => props.open && (Boolean(tagEntry.value.trim())
  || JSON.stringify(draftTags.value.map(normalizeTag)) !== JSON.stringify(initialTags.value.map(normalizeTag))),
);
const unregisterGuard = store.registerGuardProbe(Symbol("video-tags"), () => hasDraft.value);
onBeforeUnmount(() => {
  generation += 1;
  unregisterGuard();
});

function normalizeTag(value: string): string {
  return value.trim().replace(/\s+/g, " ");
}

watch(() => [props.open, props.videoId] as const, ([open]) => {
  generation += 1;
  tagEntry.value = "";
  error.value = "";
  saving.value = false;
  initialTags.value = open ? [...(selectedVideo.value?.tags ?? [])] : [];
  draftTags.value = [...initialTags.value];
}, { immediate: true });

function addTags(): boolean {
  const incoming = tagEntry.value.split(/[\n,]/).map(normalizeTag).filter(Boolean);
  const next = [...draftTags.value];
  const seen = new Set(next.map((tag) => normalizeTag(tag).toLocaleLowerCase()));
  for (const tag of incoming) {
    if ([...tag].length > MAX_TAG_LENGTH) {
      error.value = `每個標籤最多 ${MAX_TAG_LENGTH} 個字元。`;
      return false;
    }
    const key = tag.toLocaleLowerCase();
    if (seen.has(key)) continue;
    if (next.length >= MAX_TAGS) {
      error.value = `最多設定 ${MAX_TAGS} 個標籤。`;
      return false;
    }
    seen.add(key);
    next.push(tag);
  }
  draftTags.value = next;
  tagEntry.value = "";
  error.value = "";
  return true;
}

function onTagEntryKeydown(event: KeyboardEvent): void {
  if (event.key !== "Enter" || event.isComposing || event.keyCode === 229) return;
  event.preventDefault();
  addTags();
}

async function requestClose(reason: CloseReason): Promise<void> {
  if (saving.value) return;
  const closeGeneration = generation;
  if (hasDraft.value
    && !await confirmAction("標籤尚未儲存。", {
      title: "放棄標籤變更？", label: "放棄變更", destructive: true,
    })) return;
  if (closeGeneration !== generation || !props.open || saving.value) return;
  emit("request-close", reason);
}

function removeTag(tag: string): void {
  const key = tag.toLocaleLowerCase();
  draftTags.value = draftTags.value.filter((item) => item.toLocaleLowerCase() !== key);
  error.value = "";
}

async function save(): Promise<void> {
  if (!props.open || !props.videoId || saving.value) return;
  if (tagEntry.value.trim() && !addTags()) return;
  if (draftTags.value.length > MAX_TAGS) {
    error.value = `最多設定 ${MAX_TAGS} 個標籤。`;
    return;
  }
  const videoId = props.videoId;
  const saveGeneration = generation;
  const tags = draftTags.value.map(normalizeTag);
  if (tags.some((tag) => [...tag].length > MAX_TAG_LENGTH)) {
    error.value = `每個標籤最多 ${MAX_TAG_LENGTH} 個字元。`;
    return;
  }
  saving.value = true;
  error.value = "";
  try {
    await store.updateVideo({ tags }, videoId);
    if (saveGeneration !== generation || !props.open || props.videoId !== videoId) return;
    initialTags.value = tags;
    saving.value = false;
    emit("request-close", "saved");
  } catch (cause) {
    if (saveGeneration === generation && props.open && props.videoId === videoId) {
      error.value = libraryErrorMessage(cause);
    }
  } finally {
    if (saveGeneration === generation) saving.value = false;
  }
}
</script>

<template>
  <BaseDialog
    :open="open"
    :label="dialogLabel"
    class="video-tags-dialog"
    @request-close="requestClose"
  >
    <div class="video-tags-content">
      <p v-if="selectedVideo" class="video-tags-video-title">{{ videoTitleText(selectedVideo) }}</p>
      <form id="videoTagsForm" @submit.prevent="save">
        <label class="video-tags-entry-label" for="videoTagInput">新增標籤</label>
        <div class="video-tags-entry">
          <input
            id="videoTagInput"
            v-model="tagEntry"
            type="text"
            autocomplete="off"
            placeholder="輸入標籤，以逗號分隔"
            :disabled="saving"
            @keydown.enter="onTagEntryKeydown"
          >
          <button class="small-primary" type="button" :disabled="saving || !tagEntry.trim()" @click="addTags">加入</button>
        </div>
        <p class="video-tags-count" aria-live="polite">{{ draftTags.length }} / {{ MAX_TAGS }}</p>
        <div v-if="draftTags.length" class="video-tags-list" aria-label="目前標籤">
          <span v-for="tag in draftTags" :key="tag" class="video-tags-chip">
            <span>{{ tag }}</span>
            <button
              type="button"
              :aria-label="`移除標籤 ${tag}`"
              :disabled="saving"
              @click="removeTag(tag)"
            >×</button>
          </span>
        </div>
        <p v-else class="video-tags-empty">尚未新增標籤。</p>
        <p v-if="error" id="videoTagsError" class="video-tags-error" role="alert">{{ error }}</p>
        <div class="video-tags-actions">
          <button class="text-button" type="button" :disabled="saving" @click="requestClose('button')">取消</button>
          <button class="small-primary" type="submit" :disabled="saving || !videoId">
            {{ saving ? '儲存中…' : '儲存標籤' }}
          </button>
        </div>
      </form>
    </div>
  </BaseDialog>
</template>

<style>
.video-tags-content {
  display: grid;
  gap: 0.75rem;
}

.video-tags-video-title,
.video-tags-empty,
.video-tags-count {
  margin: 0;
  color: var(--text-2, #43565b);
  font-size: 0.9rem;
}

.video-tags-entry-label {
  display: block;
  margin-bottom: 0.35rem;
  font-weight: 600;
}

.video-tags-entry {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.video-tags-entry input {
  min-width: 0;
  flex: 1 1 auto;
  padding: 0.5rem 0.65rem;
  border: 1px solid var(--line, #d3dcdf);
  border-radius: 6px;
  background: var(--surface, #ffffff);
  color: var(--text, #172528);
}

.video-tags-count {
  margin-top: 0.35rem;
  text-align: right;
}

.video-tags-list {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
}

.video-tags-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.2rem 0.35rem 0.2rem 0.6rem;
  border: 1px solid var(--line, #d3dcdf);
  border-radius: 999px;
  background: var(--surface, #ffffff);
}

.video-tags-chip button {
  border: 0;
  padding: 0 0.1rem;
  background: transparent;
  color: inherit;
  cursor: pointer;
  font-size: 1rem;
  line-height: 1;
}

.video-tags-error {
  margin: 0;
  color: var(--danger, #a62626);
}

.video-tags-actions {
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
  margin-top: 0.75rem;
}
</style>
