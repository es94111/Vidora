<script setup lang="ts">
/**
 * ChaptersHost — leaf host for the classic chapters engine (計畫 5.4.1/5.4.7,
 * P09/P10/C12-C14).
 *
 * The engine owns the whole subtree of the host div (chapter list, jump
 * buttons, 上一節/下一節, the split/merge draft editor and generation-job UI,
 * chapters.ts:158). The template below renders the host once, empty and
 * unbound, so Vue never diffs engine DOM (G16). Jump intent (`seek`) and
 * chapter readback (`change`) flow through emits — commands and readback stay
 * separate (§5.4.7).
 */
import { onBeforeUnmount, ref, watch, type PropType } from "vue";
import { mountChaptersEngine, type ChaptersEngineInstance } from "./chaptersEngine";
import type {
  ChapterEntry,
  ChapterPayload,
  ChapterRequestFn,
  ChapterVideo,
} from "../../adapters/classicEngines";
import { useEngineLoader } from "../../composables/useEngineLoader";

const props = defineProps({
  player: { type: Object as PropType<HTMLVideoElement | null>, default: null },
  /** Page API caller (workspace/share). Without it the panel is read-only. */
  request: { type: Function as PropType<ChapterRequestFn | null>, default: null },
  canGenerate: { type: Function as PropType<(() => boolean) | null>, default: null },
  readOnly: { type: Boolean, default: false },
  loadEngine: { type: Function as PropType<(() => Promise<void>) | null>, default: null },
  globalScope: { type: Object as PropType<object | null>, default: null },
});

const emit = defineEmits<{
  seek: [milliseconds: number];
  change: [chapters: ChapterEntry[]];
}>();

const rootEl = ref<HTMLElement | null>(null);
const instance = ref<ChaptersEngineInstance | null>(null);
const status = ref<"idle" | "loading" | "ready" | "failed">("idle");
const lastError = ref<unknown>(null);
const engineLoader = useEngineLoader();
let generation = 0;

async function ensureEngine(): Promise<ChaptersEngineInstance | null> {
  if (instance.value) return instance.value;
  const player = props.player;
  const root = rootEl.value;
  if (!player || !root) return null;
  const captured = ++generation;
  status.value = "loading";
  try {
    const created = await mountChaptersEngine({
      root,
      player,
      loadEngine: props.loadEngine ?? ((): Promise<void> => engineLoader.load(["chapters"])),
      ...(props.globalScope ? { scope: props.globalScope } : {}),
      ...(props.request ? { request: props.request } : {}),
      ...(props.canGenerate ? { canGenerate: props.canGenerate } : {}),
      readOnly: props.readOnly,
      onSeek: (milliseconds: number) => emit("seek", milliseconds),
      onChange: (chapters: ChapterEntry[]) => emit("change", chapters),
    });
    if (captured !== generation) {
      created.dispose();
      return null;
    }
    instance.value = created;
    status.value = "ready";
    return created;
  } catch (error) {
    if (captured === generation) {
      lastError.value = error;
      status.value = "failed";
    }
    return null;
  }
}

function disposeEngine(): void {
  generation += 1;
  instance.value?.dispose();
  instance.value = null;
  status.value = "idle";
}

// Single creation path: the immediate post-flush watcher reacts to the host
// ref settling at mount and to any later player re-handover (G12).
watch(
  () => [props.player, rootEl.value],
  () => {
    disposeEngine();
    void ensureEngine();
  },
  { immediate: true, flush: "post" },
);

onBeforeUnmount(disposeEngine);

defineExpose({
  status,
  lastError,
  instance,
  ensureEngine,
  setVideo(video: ChapterVideo | null): void {
    instance.value?.setVideo(video);
  },
  load(resume = true): Promise<void> {
    return instance.value?.load(resume) ?? Promise.resolve();
  },
  show(payload: ChapterPayload | null): void {
    instance.value?.show(payload);
  },
  clear(): void {
    instance.value?.clear();
  },
  hasDraft(): boolean {
    return instance.value?.hasDraft() ?? false;
  },
  updateCurrent(): void {
    instance.value?.updateCurrent();
  },
  disposeEngine,
});
</script>

<template>
  <!-- Hand-over host: engine-owned subtree, never bound by Vue (5.4.7). -->
  <div ref="rootEl" data-testid="player-chapters-root"></div>
</template>
