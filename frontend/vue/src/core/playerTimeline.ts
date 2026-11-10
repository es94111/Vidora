/**
 * Player timeline / seek pure judgements (計畫 P4 item 4).
 *
 * Semantics are ported line-for-line from the legacy controllers:
 * - clampSeekSeconds: keyboard seek bounds (app.ts:5933-5938 — clamp to
 *   [0, duration]; an unknown duration only clamps at 0) and the control-bar
 *   slider bound (player-controls.ts:340-343).
 * - seek step acceleration: app.ts:5883-5896 (SEEK_STEPS 5/10/20/40 s,
 *   acceleration window 1200 ms; J/L and the arrow keys share one counter so
 *   mixing them keeps stepping up).
 * - numericSeekSeconds: the 0-9 keys jump to n/10 of the duration
 *   (app.ts:5939-5941).
 * - chapterIndexAt: chapters.ts:99-103 — start-inclusive / end-exclusive,
 *   with the final chapter also claiming its exact end; -1 when outside.
 * - adjacentChapterStartMs: chapters.ts:222-227 — 上一節/下一節 clamp at the
 *   list edges (disabled buttons in the engine, null here); with no current
 *   chapter, 下一節 targets the first chapter (legacy `current + 1 === 0`).
 *
 * All times crossing these helpers keep their legacy units: milliseconds for
 * chapter boundaries (`start_ms`/`end_ms`), seconds for `currentTime`.
 */

export const SEEK_STEPS_SECONDS: readonly number[] = [5, 10, 20, 40];
export const SEEK_ACCELERATION_MS = 1200;

export interface SeekAccelerationState {
  key: string;
  count: number;
  at: number;
}

export function resetSeekAcceleration(): SeekAccelerationState {
  return { key: "", count: 0, at: 0 };
}

/**
 * Legacy seekStep (app.ts:5887-5896) as a pure transition: returns the step in
 * seconds for this press and the counter state for the next one. Switching
 * direction (or pausing > 1200 ms) restarts the ramp at 5 s.
 */
export function nextSeekStep(
  state: SeekAccelerationState,
  key: string,
  nowMs: number,
): { stepSeconds: number; state: SeekAccelerationState } {
  const restarted = state.key !== key || nowMs - state.at > SEEK_ACCELERATION_MS;
  const count = restarted ? 0 : state.count;
  const stepSeconds = SEEK_STEPS_SECONDS[Math.min(count, SEEK_STEPS_SECONDS.length - 1)];
  return { stepSeconds, state: { key, count: count + 1, at: nowMs } };
}

/**
 * Clamp a seek target to the seekable bounds. An unknown/zero duration only
 * clamps at zero (legacy `limit = Number.isFinite(duration) ? duration : target`).
 */
export function clampSeekSeconds(targetSeconds: number, durationSeconds: number | null | undefined): number {
  const target = Number.isFinite(targetSeconds) ? targetSeconds : 0;
  const limit = Number.isFinite(Number(durationSeconds)) && Number(durationSeconds) > 0
    ? Number(durationSeconds)
    : Math.max(0, target);
  return Math.min(limit, Math.max(0, target));
}

/** 0-9 keys jump to n/10 of the duration (app.ts:5939-5941). */
export function numericSeekSeconds(key: number, durationSeconds: number | null | undefined): number | null {
  if (!Number.isInteger(key) || key < 0 || key > 9) return null;
  const duration = Number(durationSeconds);
  if (!Number.isFinite(duration) || duration <= 0) return null;
  return duration * key / 10;
}

export interface ChapterBounds {
  start_ms: number;
  end_ms: number;
}

/**
 * Index of the chapter containing a player position in milliseconds
 * (chapters.ts:99-103). Start is inclusive, end exclusive; the last chapter
 * also claims its exact end. Returns -1 outside every chapter / with none.
 */
export function chapterIndexAt(positionMs: number, chapters: readonly ChapterBounds[]): number {
  const now = Math.round(Number(positionMs) || 0);
  return chapters.findIndex((item, index, list) => now >= item.start_ms
    && (now < item.end_ms || (index === list.length - 1 && now === item.end_ms)));
}

/**
 * 上一節/下一節 jump target (chapters.ts:222-227): the adjacent chapter's
 * start, or null at the edges / when there are no chapters at all (P09 — the
 * player must stay seekable with an empty chapter list).
 */
export function adjacentChapterStartMs(
  chapters: readonly ChapterBounds[],
  currentIndex: number,
  delta: -1 | 1,
): number | null {
  const target = chapters[currentIndex + delta];
  return target ? target.start_ms : null;
}
