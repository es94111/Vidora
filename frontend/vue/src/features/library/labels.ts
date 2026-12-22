/**
 * 影片庫清單的顯示文字：標題、看到哪裡、處理與校正狀況、資料夾說明。
 *
 * 看完了沒、看到哪裡只由 `last_played_ms` 與 `duration_ms` 判斷
 * （core/state playbackCompleted），不會從位置推算看了多久（L04/X31）。
 */
import { clockLabel, fileExtensionLabel, formatFileSize } from "../../core/format";
import type { FolderListItem, JobDetailInfo, VideoListItem } from "../../api/types";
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

export interface WatchState {
  finished: boolean;
  /** 看到哪裡（毫秒）；沒看過或已看完是 0。 */
  positionMs: number;
  /** 進度條的百分比。 */
  percent: number;
}

/**
 * 看完了沒、看到哪裡。只用最後的播放位置判斷，位置不等於觀看時間（X31）。
 */
export function watchState(video: Pick<VideoListItem, "lastPlayedMs" | "durationMs">): WatchState {
  if (playbackCompleted(video.lastPlayedMs, video.durationMs)) return { finished: true, positionMs: 0, percent: 100 };
  const percent = video.durationMs > 0 ? Math.min(100, (video.lastPlayedMs / video.durationMs) * 100) : 0;
  return { finished: false, positionMs: Math.max(0, video.lastPlayedMs), percent };
}

export interface VideoStatusPart {
  text: string;
  /** busy：正在處理。waiting：等使用者確認。 */
  tone: "" | "busy" | "waiting";
}

/**
 * 清單列要說的狀況，最要緊的在前：正在處理、看到哪裡、還有幾處等人確認。
 * 片長畫在縮圖上；檔案大小、格式與標籤留在提示文字裡。
 */
export function videoStatusParts(
  video: VideoListItem,
  job?: Pick<JobDetailInfo, "status" | "progress"> | null,
): VideoStatusPart[] {
  const parts: VideoStatusPart[] = [];
  if (job) parts.push({ text: job.status === "queued" ? "排隊中" : `處理中 ${job.progress}%`, tone: "busy" });
  if (!video.hasMedia) parts.push({ text: "只有字幕", tone: "" });
  const state = watchState(video);
  if (state.finished) parts.push({ text: "已看完", tone: "" });
  else if (state.positionMs > 0) parts.push({ text: `看到 ${clockLabel(state.positionMs)}`, tone: "" });
  if (video.proofreadingOpen) parts.push({ text: `${video.proofreadingOpen} 處待確認`, tone: "waiting" });
  if (!job && video.hasMedia && video.segmentCount === 0) parts.push({ text: "尚無逐字稿", tone: "" });
  return parts;
}

/** 長度的說法：「45 秒」「12 分鐘」「1 小時 5 分」。 */
export function lengthText(milliseconds: number): string {
  const seconds = Math.round(Math.max(0, milliseconds) / 1000);
  if (seconds < 60) return `${seconds} 秒`;
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes} 分鐘`;
  const rest = minutes % 60;
  return rest ? `${Math.floor(minutes / 60)} 小時 ${rest} 分` : `${minutes / 60} 小時`;
}

/** 繼續觀看卡片：看到哪裡、還剩多久。 */
export function resumeText(video: Pick<VideoListItem, "lastPlayedMs" | "durationMs">): string {
  const rest = video.durationMs - video.lastPlayedMs;
  return `看到 ${clockLabel(video.lastPlayedMs)}${rest > 0 ? `，剩 ${lengthText(rest)}` : ""}`;
}

/**
 * 值得接著看：看超過 5 秒，而且後面還有內容。
 * 很多人在片尾就離開，只剩不到 2%（最少 15 秒、最多 1 分鐘）就不再提醒。
 */
function worthResuming(video: VideoListItem): boolean {
  if (!video.hasMedia || video.lastPlayedMs < 5_000 || watchState(video).finished) return false;
  const ending = Math.min(60_000, Math.max(15_000, video.durationMs * 0.02));
  return video.durationMs <= 0 || video.durationMs - video.lastPlayedMs > ending;
}

/** 還沒看完的影片，最近看的在前。 */
export function resumableVideos(videos: readonly VideoListItem[]): VideoListItem[] {
  const seen = (video: VideoListItem): string => video.lastPlayedAt || video.createdAt || "";
  return videos.filter(worthResuming).sort((a, b) => seen(b).localeCompare(seen(a)));
}

/** 最近加入的在前。 */
export function newestVideos(videos: readonly VideoListItem[]): VideoListItem[] {
  return [...videos].sort((a, b) => (b.createdAt ?? "").localeCompare(a.createdAt ?? ""));
}

/** app.ts:1757-1765 details tooltip. */
export function videoDetailsTitle(video: VideoListItem): string {
  return [
    video.durationMs > 0 ? `片長 ${clockLabel(video.durationMs)}` : "",
    fileExtensionLabel(video.filename),
    video.mediaSizeBytes > 0 ? formatFileSize(video.mediaSizeBytes) : "",
    video.lastPlayedMs > 0 ? `上次播放到 ${clockLabel(video.lastPlayedMs)}` : "",
    video.tags.length ? `標籤：${video.tags.join("、")}` : "",
  ].filter(Boolean).join(" · ");
}

/** app.ts:1665-1674 folder meta tooltip. */
export function folderMetaTitle(folder: FolderListItem, zoneTime: (value: unknown, options?: { withZone?: boolean }) => string): string {
  return [
    `${folder.videoCount || 0} 部影片`,
    folder.playableCount ? `可播放 ${folder.playableCount} 部` : "",
    folder.totalDurationMs ? `總時長 ${lengthText(folder.totalDurationMs)}` : "",
    folder.mediaSizeBytes ? `媒體大小 ${formatFileSize(folder.mediaSizeBytes)}` : "",
    folder.updatedAt ? `更新時間 ${zoneTime(folder.updatedAt, { withZone: true })}` : "",
  ].filter(Boolean).join(" · ");
}

/** 沒有代表畫面時的圖示：音檔、影片，或只有字幕。 */
export function videoIconName(video: Pick<VideoListItem, "hasMedia" | "mediaKind">): string {
  if (!video.hasMedia) return "file-text";
  return video.mediaKind === "audio" ? "music" : "film";
}
