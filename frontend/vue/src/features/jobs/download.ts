/**
 * Download / export triggers (F09 — the trigger half; the export-job panels
 * arrive with the subtitles batch).
 *
 * URLs and filenames keep the legacy contract:
 * - `/api/videos/{id}/download` original file (app.ts:2088),
 * - `/api/videos/{id}/bundle?kind=all|text|captions` bundles (app.ts:2090-2092),
 * - `/api/videos/{id}/captions?format=…&language=…` caption export with the
 *   `vidora-${language}.${format}` filename (app.ts:3915-3923 downloadExport),
 * - `/api/jobs/{id}/logs?download=1` and
 *   `/api/videos/{videoId}/exports/{assetId}` job outputs (app.ts:5437, :5471).
 *
 * The browser keeps handling authorization and attachment names through the
 * same-origin GET (credentials ride along as before); this module only
 * triggers the transfer. Blob-based saves create their object URL, hand it to
 * the download and release it afterwards (the share.ts:1043-1051 discipline):
 * no object URL outlives its download.
 */

import { CAPTION_LANGUAGE_LABELS } from "../reading/readingDocs";

export type BundleKind = "all" | "text" | "captions";

export function videoDownloadPath(videoId: string): string {
  return `/api/videos/${encodeURIComponent(videoId)}/download`;
}

export function videoBundlePath(videoId: string, kind: BundleKind): string {
  return `/api/videos/${encodeURIComponent(videoId)}/bundle?kind=${kind}`;
}

export function captionsExportPath(videoId: string, format: string, language: string): string {
  return `/api/videos/${encodeURIComponent(videoId)}/captions?format=${encodeURIComponent(format)}&language=${encodeURIComponent(language)}`;
}

/** app.ts:3920 — `vidora-${language}.${format}`. */
export function captionsExportFilename(language: string, format: string): string {
  return `vidora-${language}.${format}`;
}

/* ── downloadExport 版面語言選單 (W08 留白⑤, C11) ───────────────────────── */

/** The layout-language wire values `downloadExport` sends (app.ts:1105-1107). */
export type CaptionExportLanguage = "original" | "translated" | "bilingual";

/**
 * The W09 CaptionOutputDialog output-language options verbatim
 * (readingDocs `CAPTION_LANGUAGE_LABELS`, app.ts:5565). The menu default is
 * the *layout* language (`exportLanguageDefault`, app.ts:1105-1107) — a
 * playback preference never changes the output default (C11).
 */
export const CAPTION_EXPORT_LANGUAGE_OPTIONS: ReadonlyArray<{ value: CaptionExportLanguage; label: string }> = [
  { value: "original", label: CAPTION_LANGUAGE_LABELS.original },
  { value: "translated", label: CAPTION_LANGUAGE_LABELS.translated },
  { value: "bilingual", label: CAPTION_LANGUAGE_LABELS.bilingual },
];

/** A pick outside the W09 option set falls back to the layout-language default. */
export function captionExportLanguage(
  value: string | null | undefined,
  fallback: CaptionExportLanguage,
): CaptionExportLanguage {
  for (const option of CAPTION_EXPORT_LANGUAGE_OPTIONS) {
    if (option.value === value) return option.value;
  }
  return fallback;
}

export function jobLogPath(jobId: string): string {
  return `/api/jobs/${encodeURIComponent(jobId)}/logs?download=1`;
}

export function jobOutputPath(videoId: string, assetId: string): string {
  return `/api/videos/${encodeURIComponent(videoId)}/exports/${encodeURIComponent(assetId)}`;
}

/**
 * app.ts:3915-3923 downloadExport: a temporary anchor performs the GET and is
 * removed again — the page keeps no download state afterwards.
 */
export function triggerDownload(href: string, filename?: string, doc: Document = document): void {
  const link = doc.createElement("a");
  link.href = href;
  if (filename) link.download = filename;
  doc.body.append(link);
  link.click();
  link.remove();
}

/** How long a blob URL stays alive so the download can start (share.ts:1051). */
export const BLOB_URL_RELEASE_MS = 10_000;

/**
 * Save an in-memory Blob: one object URL per download, released afterwards
 * (F09「object URL 最後釋放」). Returns the release timer handle so callers and
 * tests can observe/accelerate the cleanup.
 */
export function saveBlobDownload(
  blob: Blob,
  filename: string,
  doc: Document = document,
  releaseMs: number = BLOB_URL_RELEASE_MS,
): ReturnType<typeof setTimeout> {
  const url = URL.createObjectURL(blob);
  const link = doc.createElement("a");
  link.href = url;
  link.download = filename;
  doc.body.append(link);
  link.click();
  link.remove();
  return setTimeout(() => {
    URL.revokeObjectURL(url);
  }, releaseMs);
}
