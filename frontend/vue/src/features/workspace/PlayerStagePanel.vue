<script setup lang="ts">
/**
 * PlayerStagePanel — the workspace's fixed player node (W07; 計畫 P5-4,
 * §1.4.5, P03/X09).
 *
 * Wraps the shared PlayerShell (P4) exactly once: selection only swaps the
 * `media`/`lastPlayedMs` data, and panel toggles, list updates and theme or
 * timezone changes never re-create the `<video>` (its identity is asserted in
 * tests/vue/workspace). The watch reporter stays the P4 singleton behind
 * PlayerShell (X14) and only reports for signed-in sessions —
 * app.ts:1898 `setSource(authenticated ? id : null, url)`.
 *
 * `releaseMedia()` is the shell→player cleanup call required by L09: after a
 * delete or source replace succeeds, the old source context is released
 * (VideoPlayer.applyMedia(null) drops src, poll timers and pending restores)
 * before any refreshed detail attaches a new media identity.
 *
 * AGENTS.md/§1.4.10: only playback notices render here — never background
 * processing progress or retention copy.
 */
import { computed, onBeforeUnmount, ref, watch, type PropType } from "vue";
import PlayerShell from "../player/PlayerShell.vue";
import AudioBackgroundPicker from "../player/AudioBackgroundPicker.vue";
import type { AudioBackground } from "../player/audioBackgrounds";
import CaptionDisplayBar from "../captions/CaptionDisplayBar.vue";
import { loadCaptionsApi } from "../captions/captionsApi";
import type { CaptionModeOption } from "../captions/captionSettings";
import type { UnavailableNoticer } from "../player/playback";
import type { PlayerMedia } from "../player/playback";
import type { WatchTarget } from "../watch/useWatchReporter";
import { useLibraryStore } from "../../stores/library";
import { useSessionStore } from "../../stores/session";
import { useCaptionsStore } from "../../stores/captions";
import { useChaptersStore } from "../../stores/chapters";
import { useReadingStore } from "../../stores/reading";
import { useAskStore } from "../../stores/ask";
import { useStudyNotesStore } from "../../stores/studyNotes";
import { createVideoFrameSource } from "../ask/frameCapture";

const props = defineProps({
  /** Engine-loader seam (P4 contract); null = the shared loader. */
  loadEngine: { type: Function as PropType<(() => Promise<void>) | null>, default: null },
  /** Update-notice seam forwarded to PlayerShell (X15). */
  updateNotice: { type: Object as PropType<UnavailableNoticer | null>, default: null },
});

/**
 * W08 留白②: the placeholder 「選擇影片」 button is the 媒體替換入口 — the
 * shell opens UploadDialog(targetVideoId) on this event (legacy
 * `#placeholderUploadButton` → `showUrlImportDialog("file", …)`, app.ts:6071).
 * It never downloads or re-plays anything itself (X21).
 */
const emit = defineEmits<{ uploadMedia: []; openCaptionStyle: [] }>();

const store = useLibraryStore();
const session = useSessionStore();
const captions = useCaptionsStore();
const chapters = useChaptersStore();
const reading = useReadingStore();
const ask = useAskStore();
const studyNotes = useStudyNotesStore();

const released = ref(false);
const shellRef = ref<InstanceType<typeof PlayerShell> | null>(null);

/* ── W09/W10 domain stores attach to the selected video (L07/X10 scope) ── */

watch(
  () => {
    // Object identity changes on every refetch (rename, search refresh,
    // job-terminal refresh, upload completion). Re-attach only when the
    // SOURCE context truly changes — video id or media key — so in-flight
    // write-backs survive benign refetches and open panels keep their data,
    // while a real source change still resets everything (C09 preview drop).
    const video = store.currentVideo;
    return video ? `${video.id} ${video.mediaKey ?? ""}` : "";
  },
  () => {
    const video = store.currentVideo;
    captions.attach(video);
    chapters.attach(video);
    if (video?.hasMedia && !chapters.data) void chapters.load(false);
    reading.attach(video);
    // W10 Ask AI (app.ts:2060-2062 + :2147): the conversation switches with
    // the video and its history reloads beside the player — never in it.
    const nextId = video?.id ?? "";
    const switched = ask.videoId !== nextId;
    ask.attach(video ? { id: video.id, hasMedia: video.hasMedia, durationMs: video.durationMs } : null);
    if (switched && nextId) void ask.loadHistory();
    if (video) void captions.ensureStyleSchema().catch(() => undefined);
  },
  { immediate: true },
);

/* ── captions data/schema providers (app.ts:3291-3300) ───────────────── */

const captionsProvider = () => captions.captionData();
const schemaProvider = () => captions.styleSchemaSource;

/* ── seek / playhead / timeline hooks (app.ts:3256-3265, :3303) ───────── */

captions.setSeekHandler((milliseconds) => shellRef.value?.seekTo(milliseconds));
captions.setClipHandler(playClip);
chapters.setSeekHandler((milliseconds) => shellRef.value?.seekTo(milliseconds));
studyNotes.setSeekHandler((milliseconds) => shellRef.value?.seekTo(milliseconds));
// W10: answer timestamps/sources jump through the same seam (app.ts:3256).
ask.setSeekHandler((milliseconds) => shellRef.value?.seekTo(milliseconds));
// W10 X22/Q06: the frame source reads `<video>` at capture time and fixes the
// video/moment/image triple in one call (app.ts:4312-4340).
ask.setFrameSource(createVideoFrameSource(
  () => shellRef.value?.playerEl ?? null,
  () => store.currentVideo?.id ?? "",
));

onBeforeUnmount(() => {
  captions.setSeekHandler(null);
  captions.setClipHandler(null);
  stopClip();
  chapters.setSeekHandler(null);
  chapters.detach();
  studyNotes.setSeekHandler(null);
  ask.setSeekHandler(null);
  ask.setFrameSource(null);
});

const timelineChapters = computed(() => chapters.chapters.map((item) => ({
  title: item.title,
  start_ms: item.startMs,
  end_ms: item.endMs,
})));

// Playhead mirror for split-at-position/current highlight (chapters.ts:93) and
// the Ask AI time badge (app.ts:4379-4395 `updateAskTimeBadge`).
let playheadSource: HTMLVideoElement | null = null;
const onTimeupdate = (): void => {
  const milliseconds = Math.round((playheadSource?.currentTime ?? 0) * 1000);
  watchClip(milliseconds);
  captions.setPlayheadMs(milliseconds);
  chapters.setPlayheadMs(milliseconds);
  studyNotes.setPlayheadMs(milliseconds);
  ask.setPlayheadMs(milliseconds);
};

/* ── 只播放一小段：校正時逐句核對，播完就停在句尾 ─────────────────────── */

let clip: { startMs: number; endMs: number } | null = null;
let clipTimer: ReturnType<typeof setTimeout> | null = null;

function stopClip(): void {
  clip = null;
  if (clipTimer) clearTimeout(clipTimer);
  clipTimer = null;
}

function playClip(startMs: number, endMs: number): void {
  stopClip();
  if (!shellRef.value?.playerEl) return;
  clip = { startMs, endMs };
  shellRef.value.seekTo(startMs);
}

/** timeupdate 約每 250 毫秒一次，最後一小段改用計時器停得準一點。 */
function watchClip(milliseconds: number): void {
  if (!clip) return;
  const player = shellRef.value?.playerEl;
  // 使用者自己拖到別的位置，就不再替他停下來。
  if (!player || milliseconds < clip.startMs - 1000 || milliseconds > clip.endMs + 1000) {
    stopClip();
    return;
  }
  const remaining = (clip.endMs - milliseconds) / (player.playbackRate || 1);
  if (remaining <= 0) {
    player.pause();
    stopClip();
    return;
  }
  if (remaining < 300 && !clipTimer && !player.paused) {
    const current = clip;
    clipTimer = setTimeout(() => {
      if (clip !== current) return;
      player.pause();
      stopClip();
    }, remaining);
  }
}

watch(
  () => shellRef.value?.playerEl ?? null,
  (player) => {
    if (playheadSource) playheadSource.removeEventListener("timeupdate", onTimeupdate);
    playheadSource = player;
    if (player) player.addEventListener("timeupdate", onTimeupdate);
  },
  { flush: "post" },
);

onBeforeUnmount(() => {
  if (playheadSource) playheadSource.removeEventListener("timeupdate", onTimeupdate);
  playheadSource = null;
});

const media = computed<PlayerMedia | null>(() => (released.value ? null : store.currentVideo?.playerMedia ?? null));
const localBackground = ref<AudioBackground | null>(null);
const background = computed(() => localBackground.value ?? media.value?.playback?.background);
watch(() => media.value?.videoId, () => { localBackground.value = null; });

/**
 * The visible list's next video after the current one (legacy
 * prefetchNextVideo): VideoPlayer warms only its head, and only while
 * the current video plays directly from the object store.
 */
const nextMedia = computed<PlayerMedia | null>(() => {
  const current = store.currentVideo;
  if (!current) return null;
  const list = store.visibleVideos;
  const index = list.findIndex((item) => item.id === current.id);
  const next = index >= 0 ? list[index + 1] : undefined;
  if (!next || !next.hasMedia) return null;
  return { videoId: next.id, mediaKey: next.mediaKey, playback: null };
});
const lastPlayedMs = computed<number>(() => store.currentVideo?.lastPlayedMs ?? 0);
const watchTarget = computed<WatchTarget | null>(() => {
  const video = store.currentVideo;
  // Legacy app.ts:1898: reporting only for authenticated sessions.
  if (!video || !session.isAuthenticated) return null;
  return { videoId: video.id, url: `/api/videos/${encodeURIComponent(video.id)}/watch` };
});

/** Placeholder copy is the legacy #playerPlaceholder verbatim (index.html:232-236). */
const showPlaceholder = computed<boolean>(() => Boolean(store.currentVideo && !store.currentVideo.hasMedia));
const captionMode = computed(() => {
  try {
    return captions.selection();
  } catch {
    return "bilingual";
  }
});

const noticeText = ref("");

async function setCaptionMode(mode: CaptionModeOption): Promise<void> {
  const videoId = captions.videoId;
  try {
    await loadCaptionsApi();
    if (videoId && captions.videoId === videoId) captions.selectCaptionMode(mode);
  } catch {
    if (captions.videoId === videoId) noticeText.value = "目前無法調整字幕，請稍後重試。";
  }
}

/**
 * L09 cleanup: release the current media source. Re-armed automatically when
 * the media identity changes (the replacement source then loads fresh).
 */
function releaseMedia(): void {
  released.value = true;
}

watch(
  // X10 media identity = playerMedia.videoId + playerMedia.mediaKey; a new
  // identity re-arms the stage after an L09 release.
  () => {
    const playerMedia = store.currentVideo?.playerMedia ?? null;
    return playerMedia ? `${playerMedia.videoId}|${playerMedia.mediaKey}` : "";
  },
  () => {
    released.value = false;
  },
);

defineExpose({ releaseMedia });
</script>

<template>
  <section class="player-card card" data-testid="workspace-player-card">
    <PlayerShell
      ref="shellRef"
      player-id="videoPlayer"
      :media="media"
      :next-media="nextMedia"
      :audio-background-url="localBackground?.imageUrl ?? ''"
      :last-played-ms="lastPlayedMs"
      :save-playback-position="store.savePlaybackPosition"
      :watch-target="watchTarget"
      :captions-data="captionsProvider"
      :captions-schema="schemaProvider"
      :load-engine="props.loadEngine"
      :update-notice="props.updateNotice"
      :timeline-chapters="timelineChapters"
      :show-chapters-host="false"
      @notice="noticeText = $event"
      @style-input="captions.applyStyleValues($event.values)"
      @presentation-change="captions.presentationNote = $event.note"
    >
      <template #periphery>
        <div class="player-placeholder" :hidden="!showPlaceholder">
          <div class="placeholder-icon"><svg class="icon" aria-hidden="true" focusable="false"><use href="#i-play"/></svg></div>
          <strong>先上傳想學習的影片</strong>
          <span>影片會保存在你的 Vidora 工作區</span>
          <!-- W08 留白② wired: the entry opens UploadDialog(targetVideoId)
               (app.ts:6071 `showUrlImportDialog("file", state.video?.id)`). -->
          <button
            class="small-primary"
            type="button"
            data-testid="placeholder-upload-button"
            @click="emit('uploadMedia')"
          >選擇影片</button>
        </div>
      </template>
    </PlayerShell>
    <CaptionDisplayBar
      v-if="store.currentVideo"
      :mode="captionMode"
      :format="captions.settings.captionFormat || 'vtt'"
      :chinese-only="captions.chineseOnly"
      data-testid="workspace-caption-bar"
      @mode-change="setCaptionMode"
      @format-change="captions.toggleCaptionFormat()"
      @open-style="emit('openCaptionStyle')"
    >
      <AudioBackgroundPicker
        v-if="media && background"
        :key="media.videoId"
        :video-id="media.videoId"
        :current="background"
        @applied="localBackground = $event"
      />
    </CaptionDisplayBar>
    <p class="video-meta" role="status" aria-live="polite" :hidden="!noticeText">{{ noticeText }}</p>
    <p class="video-meta" role="status" :hidden="!captions.presentationNote">{{ captions.presentationNote }}</p>
  </section>
</template>
