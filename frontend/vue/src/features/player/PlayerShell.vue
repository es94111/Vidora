<script setup lang="ts">
/**
 * PlayerShell — the embeddable player container for the workspace and share
 * pages (計畫 P4 item 3, §1.4.5, §5.5, P03/P08, X09/X20/G19).
 *
 * Composition: one stable VideoPlayer node plus the three engine hosts
 * (controls / captions / chapters). DOM ownership is layered:
 * - `.player-wrap` belongs to this shell (static classes only — the controls
 *   engine adds `has-player-controls` / `controls-hidden` to it and appends
 *   its `.player-controls` subtree; the caption engine positions its overlay
 *   child). Vue never binds classes/styles onto the wrap (G16).
 * - Peripheral UI lives in the `periphery` slot behind a `v-if`: toggling it
 *   only patches around the media node — the `<video>` is never re-created and
 *   play head / pause / volume / rate survive every panel, theme or timezone
 *   change (X09/P03).
 * - Menus and dialogs for fullscreen use must teleport inside the wrap (or the
 *   fullscreen element), never blindly to `body` (G19/P08). Pages embed such
 *   UI through the `periphery`/`chapters` slots, which live inside the shell.
 *
 * Chapter jump intent (P09) is wired to the legacy `seekTo` semantics
 * (app.ts:3255-3265) and chapter readback feeds the controls timeline
 * (app.ts:3303). Fullscreen follows the legacy iPhone fallback ladder
 * (app.ts:3267-3285). The keyboard shortcuts are the player subset only
 * (features/player/usePlayerShortcuts.ts).
 *
 * Copy guard (AGENTS.md): viewer-facing strings here are playback-only. No
 * watch-report retention, question-retention or management-record wording may
 * ever appear — including in title/aria-label attributes.
 */
import { computed, ref, watch, type PropType } from "vue";
import VideoPlayer from "./VideoPlayer.vue";
import ControlsHost from "./ControlsHost.vue";
import CaptionsHost from "../captions/CaptionsHost.vue";
import ChaptersHost from "../chapters/ChaptersHost.vue";
import { usePlayerShortcuts } from "./usePlayerShortcuts";
import { useWatchReporter, type WatchTarget } from "../watch/useWatchReporter";
import { useEngineLoader } from "../../composables/useEngineLoader";
import { toControlsStoryboard, sameMediaIdentity, type PlayerMedia, type ResumeLookup, type StoryboardInfo, type UnavailableNoticer, type PlaybackReadiness } from "./playback";
import type { ChapterEntry, ChapterRequestFn, ControlsStoryboard } from "../../adapters/classicEngines";
import type { CaptionsData, CaptionsPresentation, CaptionsStyleSchemaSource, CaptionsValues } from "../../adapters/classicEngines";
import type { FetchLike } from "../../api/transport";

const props = defineProps({
  playerId: { type: String, default: "videoPlayer" },
  media: { type: Object as PropType<PlayerMedia | null>, default: null },
  /** The list's next video; VideoPlayer warms its head during direct playback. */
  nextMedia: { type: Object as PropType<PlayerMedia | null>, default: null },
  audioBackgroundUrl: { type: String, default: "" },
  lastPlayedMs: { type: Number, default: 0 },
  savePlaybackPosition: { type: Function as PropType<SavePlaybackPosition | null>, default: null },
  resolveResume: { type: Function as PropType<ResumeLookup | null>, default: null },
  onResumeApplied: { type: Function as PropType<((playerId: string, sourceHash: string) => void) | null>, default: null },
  updateNotice: { type: Object as PropType<UnavailableNoticer | null>, default: null },
  fetchImpl: { type: Function as PropType<FetchLike | null>, default: null },
  /** Caption payload provider/datum forwarded to the captions engine. */
  captionsData: {
    type: [Object, Function] as PropType<CaptionsData | (() => CaptionsData | null) | null>,
    default: null,
  },
  /** Server style schema source (the schema stays server-owned, X19). */
  captionsSchema: {
    type: [Object, Function] as PropType<CaptionsStyleSchemaSource | (() => CaptionsStyleSchemaSource | null | undefined) | null>,
    default: null,
  },
  /** Optional style-panel leaf host handed to the captions engine. */
  captionsPanel: { type: Object as PropType<HTMLElement | null>, default: null },
  chaptersRequest: { type: Function as PropType<ChapterRequestFn | null>, default: null },
  chaptersCanGenerate: { type: Function as PropType<(() => boolean) | null>, default: null },
  chaptersReadOnly: { type: Boolean, default: false },
  /** Reporting target; null disables reporting (pages decide, N04/S12). */
  watchTarget: { type: Object as PropType<WatchTarget | null>, default: null },
  /** Periphery slot gate: toggling must not touch the media node (X09). */
  showPeriphery: { type: Boolean, default: true },
  /** Gate for the fallback classic chapters host; consumers with their own chapters UI turn it off. */
  showChaptersHost: { type: Boolean, default: true },
  /** Dialog guard for the keyboard subset (legacy `anyDialogOpen`). */
  isDialogOpen: { type: Function as PropType<(() => boolean) | null>, default: null },
  canInteract: { type: Function as PropType<(() => boolean) | null>, default: null },
  /** Engine loader / global seams for tests. */
  loadEngine: { type: Function as PropType<(() => Promise<void>) | null>, default: null },
  globalScope: { type: Object as PropType<object | null>, default: null },
});

const emit = defineEmits<{
  notice: [text: string];
  "playback-error": [info: { kind: string; transient: boolean }];
  source: [info: { media: PlayerMedia; active: string; url: string; generation: number }];
  duration: [durationMs: number];
  resume: [info: { applied: boolean; origin: string }];
  "chapter-change": [chapters: ChapterEntry[]];
  "style-input": [info: { values: CaptionsValues; event: Event }];
  "presentation-change": [info: CaptionsPresentation];
  error: [message: string];
}>();

const wrapEl = ref<HTMLElement | null>(null);
const videoPlayer = ref<InstanceType<typeof VideoPlayer> | null>(null);
const controlsHost = ref<InstanceType<typeof ControlsHost> | null>(null);
const captionsHost = ref<InstanceType<typeof CaptionsHost> | null>(null);
const chaptersHost = ref<InstanceType<typeof ChaptersHost> | null>(null);

const playerEl = computed<HTMLVideoElement | null>(() => videoPlayer.value?.videoEl ?? null);
const trackEl = computed<HTMLTrackElement | null>(() => videoPlayer.value?.trackEl ?? null);
const playbackState = computed<PlaybackReadiness>(() => videoPlayer.value?.playbackState ?? "idle");
const engineLoader = useEngineLoader();

/* ── chapter wiring (legacy app.ts:3297-3304) ─────────────────────────── */

function seekTo(milliseconds: number): void {
  const player = playerEl.value;
  if (!player || player.hidden || !Number.isFinite(player.duration)) {
    emit("notice", "請先上傳並載入影片");
    return;
  }
  player.currentTime = Math.max(0, milliseconds / 1000);
  void videoPlayer.value?.attemptPlay();
}

function onChapterChange(chapters: ChapterEntry[]): void {
  // Legacy `onChange: playerControls.setChapters` (app.ts:3303): one owner
  // feeds the timeline; the chapters engine never talks to controls directly.
  controlsHost.value?.setChapters(chapters.map((item) => ({
    start_ms: item.start_ms,
    end_ms: item.end_ms,
    title: item.title,
  })));
  emit("chapter-change", chapters);
}

/* ── fullscreen ladder (legacy toggleWorkspaceFullscreen, app.ts:3267-3285) */

type VoidAction = () => void;
type AsyncAction = () => Promise<void>;

function isVoidAction(value: unknown): value is VoidAction {
  return typeof value === "function";
}

function isAsyncAction(value: unknown): value is AsyncAction {
  return typeof value === "function";
}

function readAction(target: object, key: string): unknown {
  return Reflect.get(target, key);
}

async function toggleFullscreen(): Promise<void> {
  const wrap = wrapEl.value;
  const player = playerEl.value;
  if (!wrap || !player) return;
  try {
    const doc = wrap.ownerDocument;
    const active = doc.fullscreenElement ?? null;
    const webkitActive: unknown = readAction(doc, "webkitFullscreenElement");
    const webkitExit: unknown = readAction(doc, "webkitExitFullscreen");
    const displaying: unknown = readAction(player, "webkitDisplayingFullscreen");
    const enterNative: unknown = readAction(player, "webkitEnterFullscreen");
    const exitNative: unknown = readAction(player, "webkitExitFullscreen");
    const requestWebkit: unknown = readAction(wrap, "webkitRequestFullscreen");
    if (active === wrap) {
      await doc.exitFullscreen();
    } else if (webkitActive === wrap && isAsyncAction(webkitExit)) {
      await webkitExit.call(doc);
    } else if (displaying === true && isVoidAction(exitNative)) {
      exitNative.call(player);
    } else if (typeof wrap.requestFullscreen === "function") {
      await wrap.requestFullscreen();
    } else if (isAsyncAction(requestWebkit)) {
      await requestWebkit.call(wrap);
    } else if (isVoidAction(enterNative)) {
      // iPhone Safari has no element fullscreen: native video fullscreen keeps
      // the F key useful (app.ts:3277-3283).
      enterNative.call(player);
    } else {
      emit("notice", "此瀏覽器不支援全螢幕播放。");
    }
  } catch {
    emit("notice", "無法開啟全螢幕，請繼續使用頁內播放器。");
  }
  controlsHost.value?.sync();
}

/* ── storyboard feed (P10: hover frames; missing → text fallback) ─────── */

function applyStoryboard(board: StoryboardInfo | null): void {
  const controls: ControlsStoryboard | null = board ? toControlsStoryboard(board) : null;
  controlsHost.value?.setStoryboard(controls);
}

watch(
  () => props.media?.playback?.storyboard ?? null,
  (board) => applyStoryboard(board),
  { flush: "post" },
);

/* ── captions scope reset on media identity change (X20/C08) ──────────── */

watch(
  () => props.media,
  (media, previous) => {
    if (!sameMediaIdentity(previous ?? null, media)) captionsHost.value?.resetForNewMedia();
  },
  { flush: "post" },
);

/* ── watch reporting (single reporter per page, N04/X14) ──────────────── */

const watchReporter = useWatchReporter({
  loadEngine: props.loadEngine ?? ((): Promise<void> => engineLoader.load(["watch"])),
  ...(props.globalScope ? { scope: props.globalScope } : {}),
});

watch(
  () => props.watchTarget,
  (target) => watchReporter.setTarget(target),
  { immediate: true, flush: "post" },
);

/* ── keyboard subset (P06/G20) ───────────────────────────────────────── */

usePlayerShortcuts({
  player: () => playerEl.value,
  controls: () => ({ toggleFullscreen }),
  canInteract: () => props.canInteract?.() ?? true,
  ...(props.isDialogOpen ? { isDialogOpen: props.isDialogOpen } : {}),
  onNotice: (message: string) => emit("notice", message),
});

watch(
  () => playerEl.value,
  (player) => {
    void watchReporter.attach(player);
  },
  { immediate: true, flush: "post" },
);

defineExpose({
  wrapEl,
  videoPlayer,
  controlsHost,
  captionsHost,
  chaptersHost,
  playerEl,
  trackEl,
  playbackState,
  watchStatus: watchReporter.status,
  toggleFullscreen,
  seekTo,
  syncControls(): void {
    controlsHost.value?.sync();
  },
  setChapters(chapters: readonly ChapterEntry[]): void {
    onChapterChange([...chapters]);
  },
});
</script>

<template>
  <section class="player-shell" :data-player-shell="playerId">
    <!--
      The wrap holds engine-owned children (controls subtree) and hand-over
      hosts; its classes are static because the controls engine toggles
      `has-player-controls` / `controls-hidden` on it.
    -->
    <div
      :id="`${playerId}-wrap`"
      ref="wrapEl"
      class="player-wrap"
      data-testid="player-wrap"
    >
      <VideoPlayer
        ref="videoPlayer"
        :player-id="playerId"
        :media="media"
        :next-media="nextMedia"
        :last-played-ms="lastPlayedMs"
        :save-playback-position="savePlaybackPosition"
        :resolve-resume="resolveResume"
        :on-resume-applied="onResumeApplied"
        :update-notice="updateNotice"
        :fetch-impl="fetchImpl"
        @notice="emit('notice', $event)"
        @playback-error="emit('playback-error', $event)"
        @source="emit('source', $event)"
        @duration="emit('duration', $event)"
        @resume="emit('resume', $event)"
        @storyboard="applyStoryboard"
      />
      <div v-if="media?.playback?.background" class="audio-art" aria-hidden="true">
        <img :src="audioBackgroundUrl || media.playback.background.imageUrl" alt="" />
      </div>
      <CaptionsHost
        ref="captionsHost"
        :player="playerEl"
        :track="trackEl"
        :container="wrapEl"
        :data="captionsData"
        :schema="captionsSchema"
        :panel="captionsPanel"
        :load-engine="loadEngine"
        :global-scope="globalScope"
        @style-input="emit('style-input', $event)"
        @presentation-change="emit('presentation-change', $event)"
        @error="emit('error', $event)"
      />
      <!-- X09: only this periphery switches on panel toggles. -->
      <div
        v-if="showPeriphery"
        class="player-shell-periphery"
        data-testid="player-periphery"
      >
        <slot name="periphery" />
      </div>
    </div>
    <ControlsHost
      ref="controlsHost"
      :player="playerEl"
      :container="wrapEl"
      :load-engine="loadEngine"
      :global-scope="globalScope"
      :can-interact="canInteract"
      :on-fullscreen="toggleFullscreen"
      @error="emit('notice', $event)"
    />
    <slot name="chapters">
      <ChaptersHost
        v-if="showChaptersHost"
        ref="chaptersHost"
        :player="playerEl"
        :request="chaptersRequest"
        :can-generate="chaptersCanGenerate"
        :read-only="chaptersReadOnly"
        :load-engine="loadEngine"
        :global-scope="globalScope"
        @seek="seekTo"
        @change="onChapterChange"
      />
    </slot>
  </section>
</template>

<style scoped>
.player-wrap:has(> .audio-art) {
  aspect-ratio: 16 / 9;
}
.player-wrap:has(> .audio-art) :deep(video) {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
}
.audio-art {
  position: absolute;
  inset: 0;
  pointer-events: none;
  background: #16202e;
}
.audio-art img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.audio-art::after {
  content: "";
  position: absolute;
  inset: 0;
  background: linear-gradient(transparent 58%, #0008);
}
</style>
