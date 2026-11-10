<script setup lang="ts">
/**
 * CaptionsHost — leaf hosts handed to the classic captions engine
 * (計畫 5.4.1/5.4.7, C01/C03-C08, X20).
 *
 * The overlay, the two line spans and (optionally) the style panel are created
 * here once, empty and unbound: the engine owns their classes, styles,
 * children and `hidden` state (captions.ts:711-713, :1046-1120). Vue must
 * never diff those subtrees (G16), so this template carries no dynamic
 * bindings on the hand-over nodes.
 *
 * Data flows one way (Vue → engine) through `setData`, presentation and
 * style-edit readbacks flow back through emits — commands and readback stay
 * separate (§5.4.7). The engine handles bilingual/translated display, the
 * ASS/VTT approximation, the server style schema and the native-track
 * fallback; nothing is re-implemented here.
 */
import { onBeforeUnmount, watch, ref, type PropType } from "vue";
import {
  mountCaptionsEngine,
  type CaptionsEngineInstance,
} from "./captionsEngine";
import type {
  CaptionsData,
  CaptionsDataProvider,
  CaptionsPresentation,
  CaptionsSettings,
  CaptionsStyleSchemaSource,
  CaptionsValues,
} from "../../adapters/classicEngines";
import { useEngineLoader } from "../../composables/useEngineLoader";

const props = defineProps({
  player: { type: Object as PropType<HTMLVideoElement | null>, default: null },
  track: { type: Object as PropType<HTMLTrackElement | null>, default: null },
  container: { type: Object as PropType<HTMLElement | null>, default: null },
  data: {
    type: [Object, Function] as PropType<CaptionsData | CaptionsDataProvider | null>,
    default: null,
  },
  schema: {
    type: [Object, Function] as PropType<CaptionsStyleSchemaSource | (() => CaptionsStyleSchemaSource | null | undefined) | null>,
    default: null,
  },
  panel: { type: Object as PropType<HTMLElement | null>, default: null },
  controlPrefix: { type: String, default: "captionStyle_" },
  loadEngine: { type: Function as PropType<(() => Promise<void>) | null>, default: null },
  globalScope: { type: Object as PropType<object | null>, default: null },
});

const emit = defineEmits<{
  "style-input": [info: { values: CaptionsValues; event: Event }];
  "presentation-change": [info: CaptionsPresentation];
  error: [message: string];
}>();

const overlayEl = ref<HTMLElement | null>(null);
const sourceEl = ref<HTMLElement | null>(null);
const translationEl = ref<HTMLElement | null>(null);
const instance = ref<CaptionsEngineInstance | null>(null);
const status = ref<"idle" | "loading" | "ready" | "failed">("idle");
const lastError = ref<unknown>(null);
const engineLoader = useEngineLoader();
let generation = 0;

async function ensureEngine(): Promise<CaptionsEngineInstance | null> {
  if (instance.value) return instance.value;
  const { player, track, container, panel } = props;
  const overlay = overlayEl.value;
  const source = sourceEl.value;
  const translation = translationEl.value;
  if (!player || !overlay || !source || !translation) return null;
  const captured = ++generation;
  status.value = "loading";
  try {
    const created = await mountCaptionsEngine({
      player,
      overlay,
      source,
      translation,
      track,
      panel,
      container,
      loadEngine: props.loadEngine ?? ((): Promise<void> => engineLoader.load(["captions"])),
      ...(props.globalScope ? { scope: props.globalScope } : {}),
      ...(props.controlPrefix ? { controlPrefix: props.controlPrefix } : {}),
      data: () => (typeof props.data === "function" ? props.data() : props.data),
      schema: () => (typeof props.schema === "function" ? props.schema() : props.schema),
      onStyleInput: (values, event) => emit("style-input", { values, event }),
      onPresentationChange: (info) => emit("presentation-change", info),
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

// Element hand-overs can arrive after mount (refs settle post-render); every
// structural change re-mounts the engine on the current nodes (G12). This
// immediate watcher is the single creation path.
watch(
  () => [props.player, props.track, props.container, props.panel],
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
  resetForNewMedia(): void {
    instance.value?.commands.resetForNewMedia();
  },
  commands: () => instance.value?.commands ?? null,
  readback: () => instance.value?.readback ?? null,
  syncControls(settings?: CaptionsSettings): void {
    if (settings === undefined) instance.value?.commands.syncControls();
    else instance.value?.commands.syncControls(settings);
  },
  disposeEngine,
});
</script>

<template>
  <!-- Hand-over hosts: engine-owned internals, never bound by Vue (5.4.7). -->
  <div
    ref="overlayEl"
    class="caption-overlay"
    hidden
    data-testid="player-caption-overlay"
  >
    <span ref="translationEl" data-testid="player-caption-translation"></span>
    <span ref="sourceEl" data-testid="player-caption-source"></span>
  </div>
</template>
