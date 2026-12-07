<script setup lang="ts">
/**
 * VideoPlayer — the one stable `<video>` node of a Vidora page (計畫 §1.4.5,
 * §5.2, §5.5, P4 item 1, P01–P05/P12/P14, X09/X10/X27, G23).
 *
 * Contracts enforced here:
 * - The media element is created once and never re-keyed: currentTime, theme,
 *   timezone, open panels or list refreshes cannot recreate it (X09). Only a
 *   *media identity* change (video id + media key) re-approaches the source.
 * - The HTMLVideoElement owns real playback state; Vue only reacts to events
 *   and sends commands — no per-frame watch writes (§5.2). `timeupdate` is
 *   deliberately not bound here (engines subscribe directly).
 * - Every `play()` is caught: an autoplay rejection leaves an operable paused
 *   frame and a `blocked` readback, never an unhandled rejection (G23/P05).
 * - Source generations (X10/P12): each deliberate switch advances a counter;
 *   late poll responses, resume lookups and preserved-position restores are
 *   generation- and URL-checked before they may touch the element.
 * - WebM-preferred pipeline (P01, app.ts:1918-2025): ready → WebM, pending →
 *   original format while the status poll waits, failed → original format.
 *   A same-media source switch preserves position/rate/paused so Range
 *   resumes never reset the play head (app.ts:1928-1952).
 * - Resume (X27/P04): the envelope position is applied only after re-verifying
 *   player id + hashed source identity via core/updateResume + core/playerResume;
 *   otherwise the `last_played_ms` fallback applies once per media identity.
 * - Playback notices are playback-only. Per AGENTS.md/§1.4.10 this component
 *   never renders background-processing or retention copy of any kind.
 */
import { onBeforeUnmount, onMounted, ref, watch, type PropType } from "vue";
import "../../../../src/playback-progress";
import {
  advanceSourceGeneration,
  classifyMediaErrorCode,
  decodePlaybackPollInfo,
  isLiveGeneration,
  nextPollDelaySeconds,
  planErrorRecovery,
  planPollOutcome,
  selectInitialSource,
  shouldSwitchSource,
  preservesPositionOnSwitch,
  type ActiveFormat,
  type MediaErrorKind,
  type PlaybackDescriptor,
  type SourceGeneration,
  type SourceRuntimeState,
  type WebmPhase,
} from "../../core/playerSource";
import {
  clampSourceSwitchPosition,
  planLastPlayedRestore,
  planResumeRestore,
  resolveResumeSourceIdentity,
} from "../../core/playerResume";
import { clampSeekSeconds } from "../../core/playerTimeline";
import { fingerprintSource } from "../../core/updateResume";
import { createTransport, type FetchLike } from "../../api/transport";
import {
  decodeStoryboardInfo,
  originalMediaUrl,
  preconnectStreamOrigin,
  prefetchMediaHead,
  proxyForcedUrl,
  sameMediaIdentity,
  WEBM_PROBE_MIME,
  type PlayerMedia,
  type PlaybackReadiness,
  type ResumeLookup,
  type StoryboardInfo,
  type UnavailableNoticer,
} from "./playback";

const props = defineProps({
  /** DOM id of the `<video>` (legacy MediaPosition.id, e.g. `videoPlayer`). */
  playerId: { type: String, required: true },
  media: { type: Object as PropType<PlayerMedia | null>, default: null },
  /** Server `last_played_ms` fallback for the resume sequence (app.ts:6093). */
  lastPlayedMs: { type: Number, default: 0 },
  savePlaybackPosition: { type: Function as PropType<SavePlaybackPosition | null>, default: null },
  resolveResume: { type: Function as PropType<ResumeLookup | null>, default: null },
  /** Called only after a resume was actually applied — the consume-after-apply
   * counterpart of the non-destructive lookup (legacy update-notice.ts:145-151). */
  onResumeApplied: { type: Function as PropType<((playerId: string, sourceHash: string) => void) | null>, default: null },
  updateNotice: { type: Object as PropType<UnavailableNoticer | null>, default: null },
  fetchImpl: { type: Function as PropType<FetchLike | null>, default: null },
  /** The list's next video, warmed (head only) while direct playback is active. */
  nextMedia: { type: Object as PropType<PlayerMedia | null>, default: null },
});

const emit = defineEmits<{
  notice: [text: string];
  "playback-error": [info: { kind: MediaErrorKind; transient: boolean }];
  source: [info: { media: PlayerMedia; active: ActiveFormat; url: string; generation: number }];
  duration: [durationMs: number];
  resume: [info: { applied: boolean; origin: "envelope" | "last-played" | "none" }];
  storyboard: [board: StoryboardInfo | null];
}>();

const videoEl = ref<HTMLVideoElement | null>(null);
const trackEl = ref<HTMLTrackElement | null>(null);

const playbackState = ref<PlaybackReadiness>("idle");
const noticeText = ref("");
const activeFormat = ref<ActiveFormat | "none">("none");
const webmPhase = ref<WebmPhase | null>(null);
const generation = ref<SourceGeneration>(0);

interface PreservedRestore {
  url: string;
  generation: SourceGeneration;
  position: number;
  rate: number;
  paused: boolean;
}

let currentMedia: PlayerMedia | null = null;
let webmSupported = false;
/** Set once a cross-origin (presigned) load fell back to the proxy path. */
let corsProxyFallbackUsed = false;
let restoreOnce: PreservedRestore | null = null;
let resumeHandled = false;
let pollTimer: ReturnType<typeof setTimeout> | undefined;
let pollAbort: AbortController | null = null;
let disposed = false;
let reconnectTimer: ReturnType<typeof setInterval> | undefined;
let progress: PlaybackProgressTracker | null = null;

function setNotice(text: string): void {
  noticeText.value = text;
  if (text) emit("notice", text);
}

function resolved(url: string): string | null {
  try {
    return new URL(url, document.baseURI).href;
  } catch {
    return null;
  }
}

function srcMatchesUrl(player: HTMLVideoElement, url: string): boolean {
  // Legacy restore guard (app.ts:1938): compare resolved URLs so a stale
  // one-shot restore can never seek a source that is no longer loaded.
  const current = player.getAttribute("src");
  if (!current) return false;
  return resolved(current) === resolved(url);
}

function toDescriptor(media: PlayerMedia): PlaybackDescriptor | null {
  const playback = media.playback;
  if (!playback) return null;
  return {
    state: playback.state,
    webmUrl: playback.webmUrl,
    originalUrl: playback.originalUrl ?? originalMediaUrl(media.videoId, media.mediaKey),
    mimeType: playback.mimeType,
    sourceId: playback.sourceId,
    statusUrl: playback.statusUrl,
    retryAfterSeconds: playback.retryAfterSeconds,
  };
}

function emitSource(url: string): void {
  const media = currentMedia;
  const active = activeFormat.value;
  if (!media || active === "none") return;
  emit("source", { media, active, url, generation: generation.value });
}

function stopPoll(): void {
  if (pollTimer !== undefined) {
    clearTimeout(pollTimer);
    pollTimer = undefined;
  }
  pollAbort?.abort();
  pollAbort = null;
}

function switchSource(url: string, active: ActiveFormat, preserve: boolean): void {
  stopReconnectRetry();
  const player = videoEl.value;
  if (!player) return;
  const pending = preserve ? restoreOnce : null;
  const position = pending?.position ?? (Number(player.currentTime) || 0);
  const rate = pending?.rate ?? player.playbackRate;
  const paused = pending?.paused ?? player.paused;
  const doRestore = pending !== null || preservesPositionOnSwitch(preserve, player.readyState >= 1, position);
  progress?.loading();
  activeFormat.value = active;
  if (doRestore) {
    // app.ts:1936-1937: a preserved switch counts as "resume handled" so the
    // loadedmetadata pass restores *this* position, not the stored one.
    resumeHandled = true;
    restoreOnce = { url, generation: generation.value, position, rate, paused };
  } else {
    restoreOnce = null;
  }
  player.src = url;
  player.load();
  emitSource(url);
}

function applyMedia(media: PlayerMedia | null, previous: PlayerMedia | null): void {
  const player = videoEl.value;
  if (!player) return;
  const sameMedia = sameMediaIdentity(previous, media);
  progress?.setTarget(media);
  generation.value = advanceSourceGeneration(generation.value);
  stopPoll();
  stopReconnectRetry();
  restoreOnce = sameMedia && restoreOnce ? { ...restoreOnce, generation: generation.value } : null;
  currentMedia = media;
  if (!media) {
    delete player.dataset.playbackSource;
    delete player.dataset.mediaKey;
    activeFormat.value = "none";
    webmPhase.value = null;
    webmSupported = false;
    resumeHandled = false;
    player.crossOrigin = null;
    if (player.getAttribute("src")) {
      player.removeAttribute("src");
      player.load();
    }
    return;
  }
  // Direct (presigned) playback: warm the store origin, load eagerly
  // (the viewer deliberately opened this video), and request anonymous
  // CORS so frame capture stays usable when the bucket allows this
  // origin — onError falls back to the same-origin proxy path when it
  // does not. crossOrigin must be set before any source is assigned.
  const streamOrigin = media.playback?.streamOrigin ?? null;
  preconnectStreamOrigin(streamOrigin);
  player.preload = "auto";
  if (!sameMedia) corsProxyFallbackUsed = false;
  player.crossOrigin = streamOrigin && !corsProxyFallbackUsed ? "anonymous" : null;
  const descriptor = toDescriptor(media);
  if (!sameMedia) resumeHandled = false;
  if (descriptor) {
    // Identity anchor (update-notice.ts:108-115): the WebM URL identifies the
    // media across original-format fallbacks, so Range resumes stay scoped.
    try {
      player.dataset.playbackSource = new URL(descriptor.webmUrl, document.baseURI).href;
    } catch {
      delete player.dataset.playbackSource;
    }
  } else {
    delete player.dataset.playbackSource;
  }
  webmSupported = Boolean(descriptor && player.canPlayType?.(descriptor.mimeType ?? WEBM_PROBE_MIME));
  const selection = descriptor
    ? selectInitialSource(descriptor, webmSupported)
    : { url: originalMediaUrl(media.videoId, media.mediaKey), active: "original" as ActiveFormat, webm: "failed" as WebmPhase, poll: false };
  // A retained CORS fallback (same media reapplied by a library refresh)
  // must keep the proxy marker on whichever source is selected —
  // original or copy: falling back to the bare URL would redirect
  // cross-origin again without CORS, and the spent one-shot fallback
  // could not recover a second time.
  if (corsProxyFallbackUsed) {
    selection.url = proxyForcedUrl(selection.url);
  }
  webmPhase.value = selection.webm;
  // app.ts:1973-1976: same media resolving to the same `src` must not touch
  // the element (a Range resume keeps the play head exactly where it is).
  if (shouldSwitchSource(sameMedia, player.getAttribute("src") === selection.url)) {
    switchSource(selection.url, selection.active, sameMedia);
  } else {
    activeFormat.value = selection.active;
    emitSource(selection.url);
  }
  player.dataset.mediaKey = media.mediaKey;
  if (selection.poll && descriptor) schedulePoll(nextPollDelaySeconds(descriptor.retryAfterSeconds));
  maybePrefetchNext();
}

/**
 * Warm only the head of the list's next video, and only while direct
 * playback is in play (a proxied origin gains nothing from a second
 * stream through the server). The warm-up URL goes through the same
 * authorized media route as playback itself.
 */
function maybePrefetchNext(): void {
  const next = props.nextMedia;
  if (!currentMedia?.playback?.streamOrigin || !next) return;
  if (next.videoId === currentMedia.videoId) return;
  const url = next.playback?.originalUrl ?? originalMediaUrl(next.videoId, next.mediaKey);
  prefetchMediaHead(url, `${next.videoId}|${next.mediaKey}`);
}

async function runPoll(): Promise<void> {
  const captured = generation.value;
  const media = currentMedia;
  const descriptor = media ? toDescriptor(media) : null;
  if (!media || !descriptor || webmPhase.value !== "pending") return;
  pollAbort = new AbortController();
  const transport = createTransport(props.fetchImpl ? { fetchImpl: props.fetchImpl } : {});
  let delaySeconds = nextPollDelaySeconds(descriptor.retryAfterSeconds, true);
  try {
    const result = await transport.send(descriptor.statusUrl, {
      cache: "no-store",
      signal: pollAbort?.signal,
    });
    if (disposed || !isLiveGeneration(generation.value, captured)) return;
    const info = decodePlaybackPollInfo(result.body);
    const outcome = planPollOutcome(descriptor.sourceId, info);
    if (outcome.action === "source-changed") {
      // P12/X10: a stale descriptor must not touch the media; polling stops.
      setNotice(outcome.message);
      return;
    }
    if (outcome.action === "switch-webm") {
      webmPhase.value = "ready";
      // A CORS fallback that fired while the original played during
      // preparation covers the copy too: switching to the bare copy URL
      // would redirect cross-origin again without CORS.
      switchSource(corsProxyFallbackUsed ? proxyForcedUrl(outcome.url) : outcome.url, "webm", true);
      return;
    }
    // app.ts:1995: a storyboard that first appears (or flips to `ready`) in
    // the status poll is adopted so hover thumbnails come alive mid-poll.
    const board = decodeStoryboardInfo(info?.storyboard ?? null);
    if (board && board.state !== currentMedia?.playback?.storyboard?.state) {
      emit("storyboard", board);
    }
    delaySeconds = outcome.delaySeconds;
  } catch {
    if (disposed || !isLiveGeneration(generation.value, captured)) return;
  }
  if (!disposed && isLiveGeneration(generation.value, captured) && webmPhase.value === "pending") {
    schedulePoll(delaySeconds);
  }
}

function schedulePoll(delaySeconds: number): void {
  if (disposed) return;
  if (pollTimer !== undefined) clearTimeout(pollTimer);
  pollTimer = setTimeout(() => {
    pollTimer = undefined;
    void runPoll();
  }, Math.max(0, delaySeconds * 1000));
}

const RECONNECT_RETRY_MS = 5000;

function stopReconnectRetry(): void {
  if (reconnectTimer !== undefined) {
    clearInterval(reconnectTimer);
    reconnectTimer = undefined;
  }
}

/**
 * update-notice.ts recoverMedia(): a network loss (`code 2`) retries the same
 * source on a fixed ≥5s cadence instead of giving up. Each attempt re-loads the
 * element and keeps the play head through the one-shot restore, exactly like a
 * preserved switch. Stops on canplay, source change and unmount.
 */
function startReconnectRetry(): void {
  stopReconnectRetry();
  const player = videoEl.value;
  if (!player) return;
  const captured = generation.value;
  reconnectTimer = setInterval(() => {
    const target = videoEl.value;
    if (disposed || !target || !isLiveGeneration(generation.value, captured)) {
      stopReconnectRetry();
      return;
    }
    const url = target.getAttribute("src");
    if (url && restoreOnce?.url !== url) {
      resumeHandled = true;
      restoreOnce = {
        url,
        generation: generation.value,
        position: Number(target.currentTime) || 0,
        rate: target.playbackRate,
        paused: target.paused,
      };
    }
    progress?.loading();
    target.load();
  }, RECONNECT_RETRY_MS);
}

function onLoadStart(): void {
  playbackState.value = "idle";
}

async function onLoadedMetadata(): Promise<void> {
  const player = videoEl.value;
  if (!player) return;
  const captured = generation.value;
  const source = player.getAttribute("src");
  const duration = Number(player.duration);
  if (Number.isFinite(duration)) emit("duration", Math.round(duration * 1000));
  const pending = restoreOnce;
  if (pending && isLiveGeneration(generation.value, pending.generation) && srcMatchesUrl(player, pending.url)) {
    // Preserved in-media switch (app.ts:1938-1945): put back position/rate and
    // the paused flag; play() may be policy-rejected and must stay caught (G23).
    restoreOnce = null;
    player.currentTime = clampSourceSwitchPosition(pending.position, duration);
    progress?.ready();
    player.playbackRate = pending.rate;
    if (!pending.paused) player.play().catch(() => undefined);
    return;
  }
  restoreOnce = null;
  if (resumeHandled) {
    progress?.ready();
    return;
  }
  resumeHandled = true;
  await applyResume(player, captured, duration);
  if (!disposed && isLiveGeneration(generation.value, captured) && player.getAttribute("src") === source) {
    progress?.ready();
  }
}

async function applyResume(player: HTMLVideoElement, captured: SourceGeneration, durationSeconds: number): Promise<void> {
  const lookup = props.resolveResume;
  if (lookup) {
    const identity = resolveResumeSourceIdentity(
      player.dataset.playbackSource ?? null,
      player.getAttribute("src"),
      window.location.href,
    );
    if (identity) {
      const sourceHash = await fingerprintSource(identity);
      const position = sourceHash ? await lookup(props.playerId, sourceHash) : null;
      if (disposed || !isLiveGeneration(generation.value, captured)) return;
      // X27/P12: the identity must still be the one we looked up; a foreign or
      // stale position never moves the play head (core/playerResume re-checks).
      const stillSame = resolveResumeSourceIdentity(
        player.dataset.playbackSource ?? null,
        player.getAttribute("src"),
        window.location.href,
      ) === identity;
      const plan = stillSame
        ? planResumeRestore(position, props.playerId, sourceHash, durationSeconds)
        : null;
      if (plan) {
        player.currentTime = plan.timeSeconds;
        player.playbackRate = plan.rate;
        if (plan.paused) player.pause();
        else player.play().catch(() => undefined);
        emit("resume", { applied: true, origin: "envelope" });
        // Consume-after-apply (legacy update-notice.ts:151): only now is the
        // entry spent; a dropped/stale lookup above must leave it untouched.
        props.onResumeApplied?.(props.playerId, sourceHash);
        return;
      }
    }
  }
  const fallback = planLastPlayedRestore(props.lastPlayedMs, Math.round(durationSeconds * 1000));
  if (fallback !== null && isLiveGeneration(generation.value, captured)) {
    player.currentTime = fallback;
    emit("resume", { applied: true, origin: "last-played" });
    return;
  }
  emit("resume", { applied: false, origin: "none" });
}

function onCanPlay(): void {
  stopReconnectRetry();
  // app.ts:1923: once the media can play, transient notices stand down.
  if (noticeText.value) setNotice("");
}

function onError(): void {
  const player = videoEl.value;
  if (!player || disposed) return;
  const captured = generation.value;
  const kind = classifyMediaErrorCode(player.error?.code ?? null);
  const runtime: SourceRuntimeState = {
    webm: webmPhase.value ?? "failed",
    supported: webmSupported,
    active: activeFormat.value === "webm" ? "webm" : "original",
  };
  const recovery = planErrorRecovery(runtime, kind, Boolean(props.updateNotice));
  if (!isLiveGeneration(generation.value, captured)) return;
  stopReconnectRetry();
  if (player.crossOrigin && !corsProxyFallbackUsed) {
    // The anonymous-CORS load was refused (the bucket does not allow
    // this origin): drop CORS and reload the active source — original
    // or copy — through the same-origin proxy path (?proxy=1 skips
    // the redirect). Playback and frame capture both work there; only
    // the direct-path speed is given up, for this video only. A failed
    // copy retries as the copy: the original may be a file no browser
    // can play (the MKV the copy was made from).
    const media = currentMedia;
    const descriptor = media ? toDescriptor(media) : null;
    // A decode error means the bytes already arrived, so CORS cannot be
    // its cause: the copy keeps its decode path (fall back to the
    // original below) and only load failures retry the copy through
    // the proxy.
    const onCopy = activeFormat.value === "webm";
    const copy = onCopy && kind !== "decode" ? descriptor?.webmUrl ?? null : null;
    const original = !onCopy && media
      ? media.playback?.originalUrl ?? originalMediaUrl(media.videoId, media.mediaKey)
      : null;
    const retry = copy ?? original;
    if (retry) {
      corsProxyFallbackUsed = true;
      player.crossOrigin = null;
      setNotice("正在重試播放…");
      switchSource(proxyForcedUrl(retry), copy ? "webm" : "original", true);
      return;
    }
  }
  if (recovery.action === "reconnect") {
    props.updateNotice?.noteUnavailable();
    setNotice(recovery.message);
    startReconnectRetry();
  } else if (recovery.action === "fallback-original") {
    webmPhase.value = recovery.webm;
    stopPoll();
    setNotice(recovery.message);
    const media = currentMedia;
    const original = media
      ? media.playback?.originalUrl ?? originalMediaUrl(media.videoId, media.mediaKey)
      : null;
    // Resolve through the fallback flag at switch time: the CORS
    // fallback may have fired while the original played during
    // preparation, before the poll switched to this copy — returning
    // to the bare URL would redirect cross-origin again without CORS.
    if (original) {
      switchSource(corsProxyFallbackUsed ? proxyForcedUrl(original) : original, "original", true);
    }
  } else {
    setNotice(recovery.message);
  }
  emit("playback-error", {
    kind,
    transient: recovery.action === "terminal" ? recovery.transient : true,
  });
}

/** Caught play intent (G23): resolves even when the browser refuses (P05). */
async function attemptPlay(): Promise<void> {
  const player = videoEl.value;
  if (!player) return;
  try {
    await player.play();
    playbackState.value = "playing";
  } catch {
    // Autoplay policy / source switch: stay on an operable paused frame.
    playbackState.value = "blocked";
  }
}

function seekToSeconds(seconds: number): void {
  const player = videoEl.value;
  if (!player) return;
  player.currentTime = clampSeekSeconds(seconds, Number.isFinite(player.duration) ? player.duration : null);
}

watch(
  () => props.media,
  (media, previous) => {
    applyMedia(media, previous ?? null);
  },
  { flush: "post" },
);

watch(
  () => props.nextMedia,
  () => {
    maybePrefetchNext();
  },
  { flush: "post" },
);

onMounted(() => {
  if (videoEl.value && props.savePlaybackPosition) {
    progress = window.VidoraPlaybackProgress.track(videoEl.value, props.savePlaybackPosition);
  }
  applyMedia(props.media, null);
});

onBeforeUnmount(() => {
  progress?.destroy();
  disposed = true;
  stopPoll();
  stopReconnectRetry();
  restoreOnce = null;
});

defineExpose({
  videoEl,
  trackEl,
  playbackState,
  noticeText,
  activeFormat,
  webmPhase,
  generation,
  attemptPlay,
  seekToSeconds,
});
</script>

<template>
  <!--
    Stable media node (X09): no :key anywhere — currentTime/theme/timezone/
    panels never recreate it. The <track> is created once here and handed to
    the captions engine (static, never bound — engine owns its attributes).
  -->
  <video
    :id="playerId"
    ref="videoEl"
    data-testid="player-video"
    :data-media-kind="media?.playback?.background ? 'audio' : undefined"
    controls
    playsinline
    preload="metadata"
    :hidden="media === null"
    @loadstart="onLoadStart"
    @loadedmetadata="onLoadedMetadata"
    @canplay="onCanPlay"
    @error="onError"
    @play="playbackState = 'playing'"
    @playing="playbackState = 'playing'"
    @waiting="playbackState = 'waiting'"
    @pause="playbackState = 'paused'"
    @ended="playbackState = 'ended'"
  >
    <track
      ref="trackEl"
      kind="subtitles"
      srclang="zh-Hant"
      label="Vidora 字幕"
      data-testid="player-caption-track"
    />
  </video>
</template>
