<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from "vue";
import { isRecord } from "../../core/validate";
import {
  audioBackgroundRequest,
  decodeAudioBackground,
  decodeBackgroundList,
  type AudioBackground,
} from "./audioBackgrounds";

const props = defineProps<{ videoId: string; current: AudioBackground }>();
const emit = defineEmits<{ applied: [background: AudioBackground] }>();
const groups = [
  { id: "landscape", label: "風景" },
  { id: "technology", label: "科技" },
  { id: "space", label: "太空" },
  { id: "fantasy", label: "奇幻" },
  { id: "personal", label: "個人圖庫" },
];
const dialog = ref<HTMLDialogElement>();
const fileInput = ref<HTMLInputElement>();
const pictures = ref<AudioBackground[]>([]);
const group = ref("landscape");
const selected = ref<AudioBackground | null>(null);
const defaultId = ref("");
const reset = ref(false);
const busy = ref(false);
const error = ref("");
const status = ref("");
const filtered = computed(() => pictures.value.filter((picture) => picture.category === group.value));
let operation: AbortController | null = null;

async function run(action: (signal: AbortSignal) => Promise<void>) {
  if (operation) return;
  const request = new AbortController();
  operation = request;
  error.value = "";
  busy.value = true;
  try {
    await action(request.signal);
  } catch (cause: unknown) {
    if (!request.signal.aborted) error.value = cause instanceof Error ? cause.message : "操作失敗，請再試一次。";
  } finally {
    if (operation === request) operation = null;
    busy.value = false;
  }
}

function cancelRequest() {
  operation?.abort();
}

onBeforeUnmount(cancelRequest);

async function open() {
  pictures.value = [];
  status.value = "正在載入背景圖";
  reset.value = false;
  selected.value = props.current;
  group.value = props.current.category || "landscape";
  dialog.value?.showModal();
  await run(async (signal) => {
    const body = await audioBackgroundRequest("/api/audio-backgrounds", { signal });
    if (!isRecord(body) || signal.aborted) return;
    pictures.value = [...decodeBackgroundList(body.presets), ...decodeBackgroundList(body.personal)];
    defaultId.value = typeof body.default_id === "string" ? body.default_id : "";
    selected.value = pictures.value.find((picture) => picture.id === props.current.id) ?? props.current;
  });
  status.value = "";
}

function pick(picture: AudioBackground) {
  selected.value = picture;
  reset.value = false;
}

function restore() {
  const picture = pictures.value.find((item) => item.id === defaultId.value);
  if (!picture) return;
  selected.value = picture;
  group.value = picture.category;
  reset.value = true;
}

async function upload(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  status.value = "正在儲存圖片";
  await run(async (signal) => {
    const body = await audioBackgroundRequest(`/api/audio-backgrounds?filename=${encodeURIComponent(file.name)}`,
      { method: "POST", body: file, signal });
    const picture = decodeAudioBackground(isRecord(body) ? body.background : null);
    if (!picture || signal.aborted) return;
    pictures.value = [picture, ...pictures.value];
    group.value = "personal";
    pick(picture);
    status.value = "圖片已存到個人圖庫";
  });
  if (status.value === "正在儲存圖片") status.value = "";
}

async function apply() {
  const picture = selected.value;
  if (!picture) return;
  await run(async (signal) => {
    const body = await audioBackgroundRequest(`/api/videos/${encodeURIComponent(props.videoId)}/audio-background`, {
      method: "PUT", body: JSON.stringify({ id: reset.value ? "" : picture.id }),
      headers: { "Content-Type": "application/json" }, signal,
    });
    const applied = decodeAudioBackground(isRecord(body) ? body.background : null);
    if (!applied || signal.aborted) return;
    emit("applied", { ...applied, name: applied.name || picture.name });
    dialog.value?.close();
  });
}
</script>

<template>
  <button class="tool-button background-trigger" type="button" @click="open">背景圖</button>
  <dialog ref="dialog" class="background-dialog" aria-label="背景圖" @close="cancelRequest">
    <header class="background-heading">
      <h2>背景圖</h2>
      <button class="tool-button" type="button" @click="dialog?.close()">關閉</button>
    </header>
    <figure v-if="selected" class="background-preview">
      <img :src="selected.imageUrl" alt="" />
      <figcaption v-if="selected.name">{{ selected.name }}</figcaption>
    </figure>
    <div class="background-groups" aria-label="背景圖風格">
      <button
        v-for="item in groups" :key="item.id" class="tool-button" type="button"
        :aria-pressed="group === item.id" @click="group = item.id"
      >{{ item.label }}</button>
    </div>
    <div class="background-grid">
      <button
        v-for="picture in filtered" :key="picture.id" type="button" class="background-card"
        :aria-pressed="selected?.id === picture.id" @click="pick(picture)"
      >
        <img :src="picture.thumbnailUrl" alt="" loading="lazy" />
        <span>{{ picture.name }}</span>
      </button>
    </div>
    <p v-if="!busy && !filtered.length && group === 'personal'">上傳的圖片會保存在這裡。</p>
    <p v-if="status" role="status">{{ status }}</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <footer class="background-actions">
      <input ref="fileInput" type="file" accept=".jpg,.jpeg,.png,.webp,image/jpeg,image/png,image/webp" hidden @change="upload" />
      <button class="tool-button" type="button" :disabled="busy" @click="fileInput?.click()">上傳圖片</button>
      <button class="tool-button" type="button" :disabled="busy || !defaultId" @click="restore">還原預設</button>
      <button class="small-primary" type="button" :disabled="busy || !selected" @click="apply">套用</button>
    </footer>
  </dialog>
</template>

<style scoped>
.background-trigger {
  margin: 0.55rem 0 0;
}
.background-dialog {
  box-sizing: border-box;
  width: min(44rem, calc(100vw - 1.5rem));
  max-height: calc(100dvh - 1.5rem);
  padding: clamp(0.85rem, 3vw, 1.4rem);
  border: 1px solid var(--border, #66717d);
  border-radius: 1rem;
  background: var(--surface, var(--panel, Canvas));
  color: var(--text, CanvasText);
  box-shadow: 0 1rem 4rem #0005;
}
.background-dialog::backdrop {
  background: #07111be0;
}
.background-heading, .background-actions {
  display: flex;
  gap: 0.6rem;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
}
.background-heading h2 {
  margin: 0;
  font-size: 1.15rem;
}
.background-preview {
  position: relative;
  margin: 0.75rem 0;
  aspect-ratio: 16 / 9;
  overflow: hidden;
  border-radius: 0.6rem;
  background: #161e29;
}
.background-preview img, .background-card img {
  display: block;
  width: 100%;
  aspect-ratio: 16 / 9;
  object-fit: cover;
}
.background-preview figcaption {
  position: absolute;
  inset: auto 0 0;
  padding: 0.65rem;
  color: white;
  background: linear-gradient(transparent, #101722dc);
}
.background-groups {
  display: flex;
  gap: 0.4rem;
  flex-wrap: wrap;
}
.background-groups button[aria-pressed="true"] {
  outline: 2px solid currentColor;
  outline-offset: -2px;
}
.background-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 7rem), 1fr));
  gap: 0.55rem;
  margin: 0.7rem 0;
}
.background-card {
  min-width: 0;
  padding: 0.3rem;
  border: 1px solid var(--border, #66717d);
  border-radius: 0.55rem;
  background: transparent;
  color: inherit;
  cursor: pointer;
}
.background-card[aria-pressed="true"] {
  border-color: currentColor;
  box-shadow: inset 0 0 0 1px currentColor;
}
.background-card img {
  border-radius: 0.35rem;
}
.background-card span {
  display: block;
  padding-top: 0.25rem;
  text-align: start;
}
.background-actions {
  margin-top: 0.75rem;
  justify-content: flex-start;
}
.background-actions .small-primary {
  margin-inline-start: auto;
}
</style>
