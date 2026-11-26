/**
 * Home scene maths — the rules behind the homepage's paused lesson frame.
 *
 * The page pretends to be one frame of an 18:40 lesson with four chapters;
 * moving the pointer left and right scrubs through it. These are the pure
 * parts: where the pointer is, which second and chapter that means, and how a
 * value eases toward its target. The legacy shell's script
 * (frontend/src/home.ts) follows the same rules; both are checked against
 * tests/frontend/fixtures/home-scene.json.
 */

/** Length of the pretend lesson, in seconds (18:40). */
export const LESSON_SECONDS = 1120;

/** Second each chapter starts at: 00:00, 04:40, 09:20, 14:00. */
export const CHAPTER_STARTS: readonly number[] = [0, 280, 560, 840];

/** Time constant of the pointer smoothing, in milliseconds. */
const EASE_MS = 100;

/** A normalised value (-1…1) this close to its target lands on it. */
export const SETTLE_UNIT = 0.002;

/** A pixel offset this close to its target lands on it. */
export const SETTLE_PX = 0.5;

function clamp(value: number, low: number, high: number): number {
  return Math.min(high, Math.max(low, value));
}

/**
 * Where `position` sits across a span `size` pixels wide, as -1…1 around the
 * span's centre. The span's first and last pixel are the two ends, so a
 * pointer on the edge of the stage reaches the start or the end of the lesson.
 */
export function pointerOffset(position: number, start: number, size: number): number {
  if (!(size > 1)) return 0;
  return clamp(((position - start) / (size - 1)) * 2 - 1, -1, 1);
}

/** Horizontal offset (-1…1) → lesson progress (0…1). */
export function progressOf(offset: number): number {
  return clamp((offset + 1) / 2, 0, 1);
}

function secondAt(progress: number): number {
  return Math.round(clamp(progress, 0, 1) * LESSON_SECONDS);
}

/** The lesson clock at `progress`, as `mm:ss`. */
export function clockAt(progress: number): string {
  const second = secondAt(progress);
  const pad = (value: number): string => String(value).padStart(2, "0");
  return `${pad(Math.floor(second / 60))}:${pad(second % 60)}`;
}

/**
 * The chapter playing at `progress` (0-based). It follows the same rounded
 * second as the clock, so the two never disagree at a chapter boundary.
 */
export function chapterAt(progress: number): number {
  const second = secondAt(progress);
  let chapter = 0;
  CHAPTER_STARTS.forEach((start, index) => {
    if (second >= start) chapter = index;
  });
  return chapter;
}

/**
 * One frame of exponential smoothing: moves `current` toward `target` by the
 * share that `elapsedMs` covers, and lands exactly on the target once the gap
 * is within `settle` so the animation loop can stop.
 */
export function approach(current: number, target: number, elapsedMs: number, settle: number): number {
  const gap = target - current;
  if (Math.abs(gap) <= settle) return target;
  return current + gap * (1 - Math.exp(-elapsedMs / EASE_MS));
}
