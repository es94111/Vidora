<script setup lang="ts">
/**
 * PlayerFixture — real-browser fixture page for the P4 player/caption/chapter
 * engine specs (計畫 P4 step 1, G25: decode/seek/fullscreen verification needs
 * a real browser; this fixture is mounted by tests/e2e/fixtures/mount-fixture.ts
 * and driven through the stable `data-testid` hooks below).
 *
 * Fixture media (served by the Playwright webServer):
 * - `/test-media/sample.webm`  — WebM/VP9+Opus (the preferred format)
 * - `/test-media/sample.mp4`   — the original-format fallback
 * - `/test-media/sample.webm` + server-side playback status endpoint drives the
 *   ready/pending/failed matrix; `broken.webm` is intentionally undecodable.
 */
import { computed, ref, shallowRef } from "vue";
import PlayerShell from "@/features/player/PlayerShell.vue";
import type { PlayerMedia, PlayerPlaybackInfo } from "@/features/player/playback";
import type { CaptionsData, ChapterRequestFn } from "@/adapters/classicEngines";
import { fingerprintSource, type ResumePosition } from "@/core/updateResume";

export interface FixtureState {
  webm: "ready" | "pending" | "failed";
  source: "a" | "b" | "broken";
  bilingual: boolean;
  ass: boolean;
  withChapters: boolean;
}

const state = ref<FixtureState>({
  webm: "ready",
  source: "a",
  bilingual: true,
  ass: false,
  withChapters: true,
});

const panelOpen = ref(false);
const theme = ref("light");
const lastPlayedMs = ref(0);
const listRevision = ref(0);

function playback(source: string, webm: "ready" | "pending" | "failed"): PlayerPlaybackInfo {
  return {
    state: webm === "ready" ? "ready" : "preparing",
    webmUrl: `/test-media/${source}.webm`,
    originalUrl: `/test-media/${source}.mp4`,
    mimeType: 'video/webm; codecs="vp9, opus"',
    sourceId: `fixture-${source}`,
    statusUrl: `/test-media/${source}-playback.json`,
    retryAfterSeconds: 2,
    storyboard: null,
  };
}

/** Each assignment produces a fresh object — models a library list refresh. */
const media = computed<PlayerMedia>(() => ({
  videoId: `fixture-${state.value.source}`,
  mediaKey: `fixture-key-${state.value.source}`,
  playback: playback(state.value.source, state.value.webm),
}));

const listIdentity = computed(() => `${media.value.videoId}:${listRevision.value}`);

const captionsData = shallowRef<CaptionsData | null>(null);
function refreshCaptions(): void {
  captionsData.value = {
    id: media.value.videoId,
    revision: 1,
    duration_ms: 90_000,
    mode: state.value.bilingual ? "bilingual" : "translated",
    settings: { caption_format: state.value.ass ? "ass" : "vtt" },
    segments: [
      { id: 1, start_ms: 0, end_ms: 30_000, source_text: "Hello fixture", translated_text: "你好，固定檔" },
      { id: 2, start_ms: 30_000, end_ms: 60_000, source_text: "Second cue", translated_text: "第二段" },
    ],
    translation_cues: [],
    layout: null,
  };
}
refreshCaptions();

const chaptersRequest: ChapterRequestFn = (url, init) => fetch(url, init).then(async (response) => {
  const body = (await response.json()) as Record<string, unknown>;
  return body;
});

const resumeLookup: (playerId: string, sourceHash: string) => Promise<ResumePosition | null> = async (
  playerId,
  sourceHash,
) => {
  // The spec seeds this through the fixture controls; consumption matches the
  // update-notice service (consume-on-read, X27 re-verified before the seek).
  const raw = window.sessionStorage.getItem("fixture:resume");
  window.sessionStorage.removeItem("fixture:resume");
  if (!raw) return null;
  const parsed = JSON.parse(raw) as ResumePosition;
  return parsed.id === playerId && parsed.source === sourceHash ? parsed : null;
};

async function seedResume(): Promise<void> {
  const identity = new URL(`/test-media/${state.value.source}.webm`, document.baseURI).href;
  const source = await fingerprintSource(identity);
  window.sessionStorage.setItem("fixture:resume", JSON.stringify({
    id: "videoPlayer",
    source,
    time: 12.5,
    rate: 1.5,
    paused: true,
  }));
}

const shell = shallowRef<InstanceType<typeof PlayerShell> | null>(null);
const notices = ref<string[]>([]);

function onLastPlayedChange(event: Event): void {
  const input = event.target as HTMLInputElement;
  lastPlayedMs.value = Number(input.value);
}
</script>

<template>
  <main class="player-fixture" :data-theme="theme" :data-list-identity="listIdentity">
    <div class="fixture-controls" data-testid="fixture-controls">
      <button type="button" data-testid="fixture-media-a" @click="state.source = 'a'; refreshCaptions()">來源 A</button>
      <button type="button" data-testid="fixture-media-b" @click="state.source = 'b'; refreshCaptions()">來源 B</button>
      <button type="button" data-testid="fixture-media-broken" @click="state.source = 'broken'; refreshCaptions()">毀損來源</button>
      <button type="button" data-testid="fixture-webm-ready" @click="state.webm = 'ready'">WebM ready</button>
      <button type="button" data-testid="fixture-webm-pending" @click="state.webm = 'pending'">WebM pending</button>
      <button type="button" data-testid="fixture-webm-failed" @click="state.webm = 'failed'">WebM failed</button>
      <button type="button" data-testid="fixture-toggle-panel" @click="panelOpen = !panelOpen">切換面板</button>
      <button type="button" data-testid="fixture-toggle-theme" @click="theme = theme === 'light' ? 'dark' : 'light'">切換主題</button>
      <button type="button" data-testid="fixture-refresh-list" @click="listRevision += 1">更新清單</button>
      <button type="button" data-testid="fixture-toggle-bilingual" @click="state.bilingual = !state.bilingual; refreshCaptions()">雙語切換</button>
      <button type="button" data-testid="fixture-toggle-ass" @click="state.ass = !state.ass; refreshCaptions()">ASS/VTT</button>
      <button type="button" data-testid="fixture-toggle-chapters" @click="state.withChapters = !state.withChapters">小節有無</button>
      <button type="button" data-testid="fixture-seed-resume" @click="seedResume()">寫入續播</button>
      <input data-testid="fixture-last-played" type="number" @change="onLastPlayedChange">
    </div>
    <PlayerShell
      ref="shell"
      player-id="videoPlayer"
      :media="media"
      :last-played-ms="lastPlayedMs"
      :resolve-resume="resumeLookup"
      :captions-data="captionsData"
      :show-periphery="panelOpen"
      :chapters-request="state.withChapters ? chaptersRequest : null"
      @notice="notices.push($event)"
    >
      <template #periphery>
        <div class="fixture-panel" data-testid="fixture-panel">面板內容</div>
      </template>
    </PlayerShell>
    <ul data-testid="fixture-notices">
      <li v-for="notice in notices" :key="notice">{{ notice }}</li>
    </ul>
  </main>
</template>
