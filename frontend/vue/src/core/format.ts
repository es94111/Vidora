/**
 * Pure display formatters.
 *
 * Semantics are ported 1:1 from the legacy workspace controller so the Vue
 * pages keep byte/time parity:
 * - formatTime/formatElapsed/formatDuration/formatFileSize:
 *   frontend/src/app.ts (formatTime ~931, formatElapsed ~939,
 *   formatDuration ~947, formatFileSize ~955)
 * - fileExtensionLabel: frontend/src/app.ts (renderVideoNav ~1752)
 */

/** HH:MM:SS playback position (legacy formatTime). */
export function formatTime(milliseconds: number | null | undefined): string {
  const total = Math.max(0, Math.floor(Number(milliseconds || 0) / 1000));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = total % 60;
  return [hours, minutes, seconds].map((part) => String(part).padStart(2, "0")).join(":");
}

/** 0:05、12:03、1:02:09：不滿一小時就不顯示小時。 */
export function clockLabel(milliseconds: number): string {
  const total = Math.max(0, Math.floor((Number(milliseconds) || 0) / 1000));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = String(total % 60).padStart(2, "0");
  return hours > 0 ? `${hours}:${String(minutes).padStart(2, "0")}:${seconds}` : `${minutes}:${seconds}`;
}

/** clockLabel 的反向：「1:35」「1:02:09」，全形冒號也收；看不懂時為 null。 */
export function parseClock(text: string): number | null {
  const match = /^(?:(\d{1,3}):)?(\d{1,3}):(\d{2})$/.exec(text.normalize("NFKC").trim());
  if (!match) return null;
  const [hours, minutes, seconds] = [match[1] ?? "0", match[2], match[3]].map(Number);
  if (seconds > 59 || (match[1] !== undefined && minutes > 59)) return null;
  return ((hours * 60 + minutes) * 60 + seconds) * 1000;
}

/** Elapsed run time as MM:SS; minutes keep counting past 59 (legacy formatElapsed). */
export function formatElapsed(milliseconds: number | null | undefined): string {
  const total = Math.max(0, Math.floor(Number(milliseconds || 0) / 1000));
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}`;
}

/** "X 分 YY 秒" duration; missing media keeps the legacy placeholder. */
export function formatDuration(milliseconds: number | null | undefined): string {
  if (!milliseconds) return "時間長將在影片載入後更新";
  const total = Math.floor(milliseconds / 1000);
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${minutes} 分 ${String(seconds).padStart(2, "0")} 秒`;
}

/** Binary units exactly like the legacy list labels. */
export function formatFileSize(bytes: number | null | undefined): string {
  const value = Number(bytes || 0);
  if (value <= 0) return "大小未提供";
  if (value >= 1024 ** 3) return `${(value / 1024 ** 3).toFixed(2)} GB`;
  if (value >= 1024 ** 2) return `${(value / 1024 ** 2).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(value / 1024))} KB`;
}

/** Uppercase extension label from a filename, or "" (legacy renderVideoNav). */
export function fileExtensionLabel(filename: string | null | undefined): string {
  return typeof filename === "string" && filename.includes(".")
    ? filename.split(".").pop()!.toUpperCase()
    : "";
}
