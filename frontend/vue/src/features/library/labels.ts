/**
 * Display-label builders for the library lists (W07). Every string and its
 * composition order mirrors the legacy render functions verbatim:
 * - videoTitleText / collapseSpaces: app.ts:1005-1011 (translated title wins,
 *   original title stays available via the hover tooltip)
 * - renderVideoNav row details/tooltip: app.ts:1744-1766 — the 已看完/上次
 *   marker uses only `last_played_ms` + `duration_ms` (core/state
 *   playbackCompleted, app.ts:1717-1722) and never derives watched time from
 *   a position (L04/X31).
 * - folder meta line + tooltip: app.ts:1654-1676 (relative update time from
 *   core/time — wall-clock display follows the shared timezone service).
 */
import { fileExtensionLabel, formatDuration, formatFileSize, formatTime } from "../../core/format";
import { formatRelativeDate } from "../../core/time";
import type { FolderListItem, VideoListItem } from "../../api/types";
import { playbackCompleted } from "../../core/state";

export function collapseSpaces(value: string | null | undefined): string {
  return String(value ?? "").trim().replace(/\s+/g, " ");
}

/** app.ts:1009-1011 videoTitleText. */
export function videoTitleText(video: Pick<VideoListItem, "title" | "translatedTitle"> | null): string {
  return collapseSpaces(video?.translatedTitle) || collapseSpaces(video?.title) || "影片標題";
}

/** app.ts:1745-1748 — hover title keeps the original when a translation shows. */
export function videoTitleAttribute(video: VideoListItem): string {
  const shown = videoTitleText(video);
  return shown !== collapseSpaces(video.title)
    ? `${shown}\n原文：${video.title}`
    : video.title;
}

/**
 * app.ts:1750-1755 details line. The finished marker comes from the legacy
 * end-of-video judgement; a stored position is shown *as* a position
 * ("上次 HH:MM:SS"), never reinterpreted as watch time (X31).
 */
export function videoDetailsText(video: VideoListItem): string {
  const completed = playbackCompleted(video.lastPlayedMs, video.durationMs);
  const lastPlayed = completed ? "✓ 已看完"
    : video.lastPlayedMs > 0 ? `上次 ${formatTime(video.lastPlayedMs)}` : formatFileSize(video.mediaSizeBytes);
  const extension = fileExtensionLabel(video.filename);
  const tags = video.tags;
  const tagHint = tags.length ? `#${tags.slice(0, 2).join(" #")}${tags.length > 2 ? ` +${tags.length - 2}` : ""}` : "";
  return `${video.favorite ? "★ · " : ""}${lastPlayed}${extension ? ` · ${extension}` : ""}${tagHint ? ` · ${tagHint}` : ""}`;
}

/** app.ts:1757-1765 details tooltip. */
export function videoDetailsTitle(video: VideoListItem): string {
  const completed = playbackCompleted(video.lastPlayedMs, video.durationMs);
  return [
    formatDuration(video.durationMs),
    formatFileSize(video.mediaSizeBytes),
    video.lastPlayedMs > 0
      ? (completed ? `已看完（上次播放 ${formatTime(video.lastPlayedMs)}）` : `上次播放 ${formatTime(video.lastPlayedMs)}`)
      : "",
    video.tags.length ? `標籤：${video.tags.join("、")}` : "",
  ].filter(Boolean).join(" · ");
}

/** app.ts:1657-1663 folder meta parts before the relative update label. */
export function folderMetaText(folder: FolderListItem, now?: number): string {
  const parts = [`${folder.videoCount || 0} 部`];
  if (folder.totalDurationMs) parts.push(formatDuration(folder.totalDurationMs));
  if (folder.mediaSizeBytes) parts.push(formatFileSize(folder.mediaSizeBytes));
  const updated = formatRelativeDate(folder.updatedAt, now ?? Date.now());
  return [...parts, ...(updated ? [`更新 ${updated}`] : [])].join(" · ");
}

/** app.ts:1665-1674 folder meta tooltip. */
export function folderMetaTitle(folder: FolderListItem, zoneTime: (value: unknown, options?: { withZone?: boolean }) => string): string {
  return [
    `${folder.videoCount || 0} 部影片`,
    folder.playableCount ? `可播放 ${folder.playableCount} 部` : "",
    folder.totalDurationMs ? `總時長 ${formatDuration(folder.totalDurationMs)}` : "",
    folder.mediaSizeBytes ? `媒體大小 ${formatFileSize(folder.mediaSizeBytes)}` : "",
    folder.updatedAt ? `更新時間 ${zoneTime(folder.updatedAt, { withZone: true })}` : "",
  ].filter(Boolean).join(" · ");
}

/** app.ts:1734-1735 — thumbnail glyph: playable vs. metadata-only. */
export function videoThumbGlyph(video: VideoListItem): string {
  return video.hasMedia ? "▶" : "▤";
}
