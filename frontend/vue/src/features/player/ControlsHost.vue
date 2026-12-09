<script setup lang="ts">
/**
 * ControlsHost — DOM-ownership boundary for the classic controls engine
 * (計畫 5.4.1/5.4.7, P06/P07).
 *
 * Renderless on purpose: `VidoraPlayerControls.create` appends its
 * `.player-controls` subtree straight into the player wrap (`container`) and
 * toggles `has-player-controls` / `controls-hidden` on it (player-controls.ts:231,
 * :233). Those nodes and classes are engine-owned — a Vue-managed child here
 * would be diffed against engine DOM (G16) — so this component only owns the
 * engine instance lifecycle and hands out typed commands.
 */
import { onBeforeUnmount, ref, watch, type PropType } from "vue";
import { mountControlsEngine, type ControlsEngineInstance } from "./controlsEngine";
import type {
  ControlsChapter,
  ControlsStoryboard,
  PlayerControlsHandle,
} from "../../adapters/classicEngines";
import { useEngineLoader } from "../../composables/useEngineLoader";

const props = defineProps({
  player: { type: Object as PropType<HTMLVideoElement | null>, default: null },
  container: { type: Object as PropType<HTMLElement | null>, default: null },
  chapters: { type: Array as PropType<readonly ControlsChapter[]>, default: () => [] },
  /** Engine loader (test seam); defaults to the shared classic loader. */
  loadEngine: { type: Function as PropType<(() => Promise<void>) | null>, default: null },
  globalScope: { type: Object as PropType<object | null>, default: null },
  canInteract: { type: Function as PropType<(() => boolean) | null>, default: null },
  onFullscreen: { type: Function as PropType<(() => Promise<void> | void) | null>, default: null },
});

const emit = defineEmits({
  error: (message: string) => typeof message === "string",
});

const engineLoader = useEngineLoader();
    const instance = ref<ControlsEngineInstance | null>(null);
    const status = ref<"idle" | "loading" | "ready" | "failed">("idle");
    const lastError = ref<unknown>(null);
    let generation = 0;

    async function ensureEngine(): Promise<ControlsEngineInstance | null> {
      if (instance.value) return instance.value;
      const player = props.player;
      const container = props.container;
      if (!player || !container) return null;
      const captured = ++generation;
      status.value = "loading";
      try {
        const created = await mountControlsEngine({
          player,
          container,
          loadEngine: props.loadEngine ?? ((): Promise<void> => engineLoader.load(["controls"])),
          ...(props.globalScope ? { scope: props.globalScope } : {}),
          ...(props.canInteract ? { canInteract: props.canInteract } : {}),
          ...(props.onFullscreen ? { onFullscreen: props.onFullscreen } : {}),
          onError: (message: string) => emit("error", message),
        });
        if (captured !== generation) {
          // The elements changed while loading: the instance must not stick
          // to a removed container (G12/X10).
          created.dispose();
          return null;
        }
        created.setChapters(props.chapters);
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

    // Structural hosts can settle after mount (template refs) or be re-handed on a
    // remount; every change rebuilds the engine on the current nodes. The single
    // immediate watcher is the only creation path — no mount-time duplicate.
    watch(
      () => [props.player, props.container],
      () => {
        disposeEngine();
        void ensureEngine();
      },
      { immediate: true, flush: "post" },
    );

    watch(() => props.chapters, (chapters) => instance.value?.setChapters(chapters), { flush: "post" });

    onBeforeUnmount(disposeEngine);

    defineExpose({
      status,
      lastError,
      ensureEngine,
      handle: (): PlayerControlsHandle | null => instance.value?.handle ?? null,
      setStoryboard(board: ControlsStoryboard | null): void {
        instance.value?.setStoryboard(board);
      },
      sync(): void {
        instance.value?.sync();
      },
      toggleFullscreen(): Promise<void> {
        return instance.value?.toggleFullscreen() ?? Promise.resolve();
      },
      disposeEngine,
    });
</script>

<!-- Renderless root: v-if never renders; keeps a comment placeholder exactly
     where the engine-less component sits (the controls subtree belongs to
     `container`, never to this component — G16). -->
<template><span v-if="false"></span></template>
