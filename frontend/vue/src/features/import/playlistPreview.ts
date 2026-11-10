/**
 * Playlist preview presentation rules (app.ts:2508-2516, 2619-2630,
 * 2634-2696) — pure functions so the import dialog keeps the legacy copy and
 * ordering verbatim.
 *
 * Rows merge selectable entries with the unavailable ones and keep the legacy
 * sort: explicit positions first, position-less rows last (app.ts:2675-2677).
 * Unselectable rows stay visible with their `reason` so a broken playlist
 * entry is an understandable outcome, never a silent drop (F08).
 */
import { formatTime } from "../../core/format";
import type { PlaylistEntryInfo, PlaylistPreviewInfo } from "../../api/types";

export interface PlaylistRow extends PlaylistEntryInfo {
  selectable: boolean;
}

export interface ImportModeChoices {
  /** The URL carries a YouTube `list=` parameter. */
  playlist: boolean;
  /** A `v=`/youtu.be id makes single-video import an option on top. */
  single: boolean;
}

/** app.ts:2508-2516 youtubeImportChoices (host + id shape checks verbatim). */
export function youtubeImportChoices(url: string): ImportModeChoices {
  try {
    const parsed = new URL(url);
    const host = parsed.hostname.toLowerCase().replace(/\.$/, "");
    const youtube = /(^|\.)youtube(-nocookie)?\.com$/.test(host) || host === "youtu.be";
    const playlist = youtube && !!parsed.searchParams.get("list");
    const videoId = host === "youtu.be" ? parsed.pathname.split("/")[1] : parsed.searchParams.get("v");
    return { playlist, single: playlist && /^[A-Za-z0-9_-]{11}$/.test(videoId || "") };
  } catch {
    return { playlist: false, single: false };
  }
}

/** app.ts:2672-2677 row merge + sort. */
export function buildPlaylistRows(preview: PlaylistPreviewInfo): PlaylistRow[] {
  return [
    ...preview.entries.map((entry, index) => ({
      ...entry,
      position: entry.position || index + 1,
      selectable: true,
    })),
    ...preview.skippedEntries.map((entry) => ({ ...entry, selectable: false })),
  ].sort((a, b) => (a.position || Infinity) - (b.position || Infinity));
}

/** app.ts:2663-2671 — the preview description line. */
export function playlistDescriptionText(preview: PlaylistPreviewInfo): string {
  const entries = preview.entries;
  const skipped = preview.skippedCount;
  const total = preview.totalCount !== null ? preview.totalCount : entries.length + skipped;
  const notes = [`${entries.length} 部可選影片`];
  if (skipped) notes.push(`${skipped} 個無法提供或重複的項目已略過`);
  if (preview.truncated) notes.push("YouTube 回報清單內容不完整；僅能選取以下已讀取的項目");
  if (preview.expiresAt) notes.push("預覽有效 30 分鐘");
  return `${preview.playlistTitle || "YouTube 播放清單"} · ${notes.join("；")}（共 ${total} 個項目）`;
}

/** app.ts:2613 — `已選 N 部影片（共 M 部可匯入影片）`. */
export function playlistSelectionCountText(selected: number, available: number): string {
  return `已選 ${selected} 部影片（共 ${available} 部可匯入影片）`;
}

/** app.ts:2682-2683 — `#<position> · <duration|reason>`. */
export function playlistEntryMetaText(row: PlaylistRow): string {
  const duration = row.durationMs !== null ? formatTime(row.durationMs) : "片長未提供";
  return `#${row.position || "?"} · ${row.selectable ? duration : row.reason || "無法匯入，已略過"}`;
}

/** app.ts:2679 — missing titles fall back to the legacy placeholder. */
export function playlistEntryTitle(row: PlaylistRow): string {
  return row.title || "YouTube 影片";
}

/** app.ts:2647 — checkbox labels stay distinguishable for screen readers. */
export function playlistEntryAriaLabel(row: PlaylistRow): string {
  const title = playlistEntryTitle(row);
  return row.selectable ? `選取 ${title}` : `${title}（已略過）`;
}

/** app.ts:2619-2628 filterPlaylistEntries. */
export function matchesPlaylistSearch(row: PlaylistRow, query: string): boolean {
  const needle = query.trim().toLocaleLowerCase();
  if (!needle) return true;
  return `${playlistEntryTitle(row)} ${row.id}`.toLocaleLowerCase().includes(needle);
}

/** app.ts:2548-2555 — the confirmation sentence above the actions. */
export function confirmationOptionsText(folderName: string | null, languageSummary: string): string {
  return `確認後才會下載所選影片。資料夾：${folderName || "預設資料夾"}；語音語言：${languageSummary || "請選擇語言"}。可在上方調整設定。`;
}
