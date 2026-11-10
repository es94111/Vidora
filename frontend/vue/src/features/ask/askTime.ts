/**
 * Moment parsing for Ask answers (W10, Q02) — the pure half of app.ts
 * `parseTimestamp` / `timestampWithinVideo` (app.ts:3957-3966), kept separate
 * so the renderer and the store share one definition.
 */

/** Turn "01:14" or "1:02:03" into the milliseconds it names (app.ts:3963-3969). */
export function parseTimestamp(text: string | null | undefined): number | null {
  const parts = String(text ?? "").split(":").map((part) => Number(part));
  if (parts.some((part) => !Number.isInteger(part) || part < 0)) return null;
  if (parts.length === 2) return (parts[0] * 60 + parts[1]) * 1000;
  if (parts.length === 3) return (parts[0] * 3600 + parts[1] * 60 + parts[2]) * 1000;
  return null;
}

/** Whether a moment is inside the video, so a button never seeks nowhere. */
export function timestampWithinVideo(milliseconds: number, durationMs: number): boolean {
  if (!durationMs) return true;
  return milliseconds >= 0 && milliseconds <= durationMs;
}
