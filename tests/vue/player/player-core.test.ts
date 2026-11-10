/**
 * Player pure-function contracts (計畫 P4 item 4: 時間軸/seek 邊界、章節切換
 * 判定、來源世代比較、續播 envelope 還原判定、WebM 狀態轉移).
 *
 * Case IDs in the titles map to the plan's detailed cases (10.7 / 10.12).
 */
import { describe, expect, it } from "vitest";
import {
  adjacentChapterStartMs,
  chapterIndexAt,
  clampSeekSeconds,
  nextSeekStep,
  numericSeekSeconds,
  resetSeekAcceleration,
  SEEK_STEPS_SECONDS,
} from "@/core/playerTimeline";
import {
  advanceSourceGeneration,
  classifyMediaErrorCode,
  decodePlaybackPollInfo,
  isLiveGeneration,
  nextPollDelaySeconds,
  planErrorRecovery,
  planPollOutcome,
  preservesPositionOnSwitch,
  selectInitialSource,
  shouldSwitchSource,
  type PlaybackDescriptor,
} from "@/core/playerSource";
import {
  clampSourceSwitchPosition,
  planLastPlayedRestore,
  planResumeRestore,
  resolveResumeSourceIdentity,
} from "@/core/playerResume";
import type { ResumePosition } from "@/core/updateResume";

const HASH = "a".repeat(64);
const OTHER_HASH = "b".repeat(64);

function descriptor(patch: Partial<PlaybackDescriptor> = {}): PlaybackDescriptor {
  return {
    state: "ready",
    webmUrl: "/playback/abc.webm",
    originalUrl: "/media/v1?v=k",
    mimeType: 'video/webm; codecs="vp9, opus"',
    sourceId: "src-1",
    statusUrl: "/api/videos/v1/playback",
    retryAfterSeconds: 5,
    ...patch,
  };
}

function position(patch: Partial<ResumePosition> = {}): ResumePosition {
  return { id: "videoPlayer", source: HASH, time: 12.5, rate: 1.5, paused: false, ...patch };
}

describe("player timeline pure judgements (P06/P09)", () => {
  it("clamps seeks to [0, duration] and only at 0 for unknown duration", () => {
    expect(clampSeekSeconds(-4, 100)).toBe(0);
    expect(clampSeekSeconds(120, 100)).toBe(100);
    expect(clampSeekSeconds(42.5, 100)).toBe(42.5);
    expect(clampSeekSeconds(-4, Number.NaN)).toBe(0);
    expect(clampSeekSeconds(42.5, Number.NaN)).toBe(42.5);
    expect(clampSeekSeconds(42.5, 0)).toBe(42.5);
  });

  it("ramps the shared J/L + arrow seek steps 5/10/20/40 and resets after 1200 ms or on direction switch", () => {
    let state = resetSeekAcceleration();
    const steps: number[] = [];
    for (let index = 0; index < 5; index += 1) {
      const stepped = nextSeekStep(state, "ArrowRight", 1000 + index * 100);
      steps.push(stepped.stepSeconds);
      state = stepped.state;
    }
    expect(steps).toEqual([5, 10, 20, 40, 40]);
    expect(SEEK_STEPS_SECONDS).toEqual([5, 10, 20, 40]);

    // A pause longer than the window restarts the ramp…
    const afterGap = nextSeekStep(state, "ArrowRight", 1000 + 400 + 1201);
    expect(afterGap.stepSeconds).toBe(5);
    // …and the mirrored J/L key shares the same counter (legacy app.ts:5930-5932).
    const mirrored = nextSeekStep(afterGap.state, "ArrowRight", afterGap.state.at + 500);
    expect(mirrored.stepSeconds).toBe(10);
  });

  it("maps 0-9 to tenths of the duration only when duration is known (P06)", () => {
    expect(numericSeekSeconds(0, 200)).toBe(0);
    expect(numericSeekSeconds(5, 200)).toBe(100);
    expect(numericSeekSeconds(9, 200)).toBe(180);
    expect(numericSeekSeconds(5, Number.NaN)).toBeNull();
    expect(numericSeekSeconds(10, 200)).toBeNull();
  });

  it("chapterIndexAt keeps start-inclusive/end-exclusive with the last chapter claiming its end (P09)", () => {
    const chapters = [
      { start_ms: 0, end_ms: 10_000 },
      { start_ms: 10_000, end_ms: 20_000 },
      { start_ms: 20_000, end_ms: 30_000 },
    ];
    expect(chapterIndexAt(0, chapters)).toBe(0);
    expect(chapterIndexAt(9_999, chapters)).toBe(0);
    expect(chapterIndexAt(10_000, chapters)).toBe(1);
    expect(chapterIndexAt(20_000, chapters)).toBe(2);
    expect(chapterIndexAt(30_000, chapters)).toBe(2); // exact end of the last chapter
    expect(chapterIndexAt(30_001, chapters)).toBe(-1);
    expect(chapterIndexAt(5_000, [])).toBe(-1); // P09: no chapters is still seekable
  });

  it("adjacentChapterStartMs clamps at the list edges (P09)", () => {
    const chapters = [
      { start_ms: 0, end_ms: 10_000 },
      { start_ms: 10_000, end_ms: 20_000 },
    ];
    expect(adjacentChapterStartMs(chapters, 1, -1)).toBe(0);
    expect(adjacentChapterStartMs(chapters, 0, 1)).toBe(10_000);
    expect(adjacentChapterStartMs(chapters, 0, -1)).toBeNull();
    expect(adjacentChapterStartMs(chapters, 1, 1)).toBeNull();
    expect(adjacentChapterStartMs([], -1, 1)).toBeNull();
  });
});

describe("source generation + WebM state machine (P01/P12/P14, X10)", () => {
  it("advances generations monotonically and only the live one may write back (X10)", () => {
    let generation = advanceSourceGeneration(0);
    const captured = generation;
    expect(isLiveGeneration(generation, captured)).toBe(true);
    generation = advanceSourceGeneration(generation);
    expect(isLiveGeneration(generation, captured)).toBe(false);
  });

  it("selects WebM when supported+ready, original while pending, original when unsupported (P01)", () => {
    expect(selectInitialSource(descriptor(), true)).toEqual({
      url: "/playback/abc.webm", active: "webm", webm: "ready", poll: false,
    });
    expect(selectInitialSource(descriptor({ state: "preparing" }), true)).toEqual({
      url: "/media/v1?v=k", active: "original", webm: "pending", poll: true,
    });
    expect(selectInitialSource(descriptor(), false)).toEqual({
      url: "/media/v1?v=k", active: "original", webm: "failed", poll: false,
    });
  });

  it("keeps the play head for same-media/same-src reconfigures and preserves across fallbacks (Range resume)", () => {
    expect(shouldSwitchSource(false, true)).toBe(true); // new media always switches
    expect(shouldSwitchSource(true, false)).toBe(true); // same media, new url switches
    expect(shouldSwitchSource(true, true)).toBe(false); // identical src: do not touch the element
    expect(preservesPositionOnSwitch(true, true, 0)).toBe(true);
    expect(preservesPositionOnSwitch(true, false, 3.5)).toBe(true);
    expect(preservesPositionOnSwitch(true, false, 0)).toBe(false);
    expect(preservesPositionOnSwitch(false, true, 9)).toBe(false);
    expect(clampSourceSwitchPosition(59.95, 60)).toBe(59.9);
    expect(clampSourceSwitchPosition(59.95, Number.NaN)).toBe(59.95);
  });

  it("classifies media error codes (P14)", () => {
    expect(classifyMediaErrorCode(1)).toBe("aborted");
    expect(classifyMediaErrorCode(2)).toBe("network");
    expect(classifyMediaErrorCode(3)).toBe("decode");
    expect(classifyMediaErrorCode(4)).toBe("unsupported");
    expect(classifyMediaErrorCode(null)).toBe("unknown");
  });

  it("routes recoveries: network keeps the frame, WebM falls back once, terminal classifies (P14/P05)", () => {
    const webm = { webm: "ready" as const, supported: true, active: "webm" as const };
    const pendingOriginal = { webm: "pending" as const, supported: true, active: "original" as const };
    const failedOriginal = { webm: "failed" as const, supported: true, active: "original" as const };
    const unsupported = { webm: "failed" as const, supported: false, active: "original" as const };

    expect(planErrorRecovery(webm, "network", true)).toMatchObject({ action: "reconnect" });
    // No update-notice service → still classified instead of dropping the frame silently.
    expect(planErrorRecovery(webm, "network", false).action).toBe("fallback-original");
    expect(planErrorRecovery(webm, "decode", false)).toMatchObject({
      action: "fallback-original", webm: "failed",
    });
    expect(planErrorRecovery(pendingOriginal, "decode", false)).toMatchObject({
      action: "terminal", transient: true,
    });
    expect(planErrorRecovery(failedOriginal, "decode", false)).toMatchObject({
      action: "terminal", transient: false,
    });
    expect(planErrorRecovery(unsupported, "unsupported", false)).toMatchObject({
      action: "terminal", transient: false,
    });
  });

  it("poll outcomes: stale source_id never touches the new media (P12/X10)", () => {
    const info = { state: "preparing", sourceId: "src-1", webmUrl: null, retryAfterSeconds: 7, storyboard: null };
    expect(planPollOutcome("src-1", info)).toEqual({ action: "continue", delaySeconds: 7 });
    expect(planPollOutcome("src-2", info)).toMatchObject({ action: "source-changed" });
    expect(planPollOutcome("src-1", null)).toMatchObject({ action: "source-changed" });
    expect(planPollOutcome("src-1", {
      state: "ready", sourceId: "src-1", webmUrl: "/playback/new.webm", retryAfterSeconds: null, storyboard: null,
    })).toEqual({ action: "switch-webm", url: "/playback/new.webm" });
  });

  it("keeps the legacy poll delay clamp and 30 s failure delay", () => {
    expect(nextPollDelaySeconds(5)).toBe(5);
    expect(nextPollDelaySeconds(0)).toBe(5);
    expect(nextPollDelaySeconds(null)).toBe(5);
    expect(nextPollDelaySeconds(1)).toBe(2);
    expect(nextPollDelaySeconds(900)).toBe(300);
    expect(nextPollDelaySeconds(5, true)).toBe(30);
  });

  it("decodes the poll envelope tolerantly", () => {
    expect(decodePlaybackPollInfo({ playback: { state: "ready", source_id: "s", webm_url: "/w", retry_after: 3 } }))
      .toEqual({ state: "ready", sourceId: "s", webmUrl: "/w", retryAfterSeconds: 3, storyboard: null });
    expect(decodePlaybackPollInfo({ playback: { state: "ready", storyboard: { state: "ready", status_url: "/s" } } })?.storyboard)
      .toEqual({ state: "ready", status_url: "/s" }); // raw payload for the player layer (app.ts:1995)
    expect(decodePlaybackPollInfo({})).toBeNull();
    expect(decodePlaybackPollInfo(null)).toBeNull();
  });
});

describe("resume restore decisions (P04, X27, D04)", () => {
  it("resolves the source identity to the playbackSource URL, same-origin only", () => {
    const base = "https://vidora.example/workspace";
    expect(resolveResumeSourceIdentity("https://vidora.example/playback/a.webm", "/media/v1", base))
      .toBe("https://vidora.example/playback/a.webm");
    expect(resolveResumeSourceIdentity(null, "/media/v1", base)).toBe("https://vidora.example/media/v1");
    expect(resolveResumeSourceIdentity(null, "https://evil.example/x.webm", base)).toBe("");
    expect(resolveResumeSourceIdentity(null, "", base)).toBe("");
  });

  it("applies a stored position only for the exact player id + source hash (X27)", () => {
    const plan = planResumeRestore(position(), "videoPlayer", HASH, 60);
    expect(plan).toEqual({ timeSeconds: 12.5, rate: 1.5, paused: false });
    // A position captured for another source must never move this media (X27).
    expect(planResumeRestore(position(), "videoPlayer", OTHER_HASH, 60)).toBeNull();
    expect(planResumeRestore(position(), "shareVideo", HASH, 60)).toBeNull();
    expect(planResumeRestore(position(), "videoPlayer", "", 60)).toBeNull();
    expect(planResumeRestore(null, "videoPlayer", HASH, 60)).toBeNull();
    // Malformed envelopes are rejected by the shared validator.
    expect(planResumeRestore(position({ rate: 99 }), "videoPlayer", HASH, 60)).toBeNull();
    expect(planResumeRestore(position({ time: -1 }), "videoPlayer", HASH, 60)).toBeNull();
  });

  it("refuses the envelope restore while the duration is unknown (legacy update-notice.ts:128)", () => {
    expect(planResumeRestore(position(), "videoPlayer", HASH, Number.NaN)).toBeNull();
    expect(planResumeRestore(position(), "videoPlayer", HASH, 0)).toBeNull();
    expect(planResumeRestore(position(), "videoPlayer", HASH, undefined)).toBeNull();
  });

  it("clamps restores off the very end (completion is not a resume target)", () => {
    const plan = planResumeRestore(position({ time: 59.99 }), "videoPlayer", HASH, 60);
    expect(plan?.timeSeconds).toBe(59.9);
  });

  it("last_played_ms fallback resumes only strictly before the final second (P04)", () => {
    expect(planLastPlayedRestore(30_000, 60_000)).toBe(30);
    expect(planLastPlayedRestore(59_500, 60_000)).toBeNull(); // within the final second
    expect(planLastPlayedRestore(0, 60_000)).toBeNull();
    expect(planLastPlayedRestore(null, 60_000)).toBeNull();
    expect(planLastPlayedRestore(30_000, null)).toBeNull();
  });
});
