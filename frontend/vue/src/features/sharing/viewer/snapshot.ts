/**
 * SharePage snapshot + Ask frame capture (S09/Q06/X22 — share.ts:838-1064,
 * :1876-1893).
 *
 * One canvas serves both the screenshot figure and the question's frame
 * attachment, exactly like the legacy page:
 * - `drawSnapshot` bakes the current video frame, the rendered captions and
 *   the watermark into a single image at capture time (X22: the {video,
 *   moment, image} triple is fixed atomically — later playback can never move
 *   a taken snapshot's context);
 * - the manual 截圖 shows the figure; the Ask 擷取畫面 pins the same capture
 *   silently (share.ts:1840-1852) and the form then always sends that fixed
 *   moment until the attachment is removed;
 * - without a pin, each question auto-captures the live frame (or skips the
 *   frame with the legacy notice when capture is impossible — never a crash).
 */
import type { CaptionsSnapshot, CaptionsStyle } from "../../../adapters/classicEngines";
import type { ShareAskFrameControl } from "./shareAskState";
import { askTimeLabel, SHARE_VIEWER_COPY } from "./viewerCopy";

/** The caption-engine readback the caption burn-in needs (share.ts:852-907). */
export interface SnapshotCaptionSource {
  render(): void;
  snapshot(): CaptionsSnapshot;
  style(): CaptionsStyle;
  /** Engine line pagination (captions.ts `pages`). */
  pages(text: string, element: HTMLElement): string[];
  sourceFontScale: number;
  /** Live overlay DOM (the ASS path reads its rendered lines verbatim). */
  overlayVisible(): boolean;
  translationEl(): HTMLElement | null;
  sourceEl(): HTMLElement | null;
}

export interface SnapshotWatermarkMark {
  text: string;
  corner: string | null;
}

export interface ShareSnapshotDeps {
  player(): HTMLVideoElement | null;
  /** The figure's canvas (`#shareSnapshotCanvas`). */
  canvas(): HTMLCanvasElement | null;
  captionSource(): SnapshotCaptionSource | null;
  watermarkMark(): SnapshotWatermarkMark | null;
  active(): boolean;
  /** share.ts checkExpiry semantics: false (and stop the share) once expired. */
  guardExpiry(): boolean;
  /** Generation token for the save's late-callback guard (share.ts:1026). */
  generation(): number;
  /** Whether the wrapper is currently in element fullscreen (share.ts:965). */
  inFullscreen(): boolean;
  /** Player-message sink (share.ts `message("sharePlayerMessage", …)`). */
  notice(text: string): void;
  /** Called whenever the pinned moment changes (→ the ask time badge). */
  onMomentChange(): void;
  /** Ask attachment gate: vision + checkbox state (share.ts:2008). */
  previewEnabled(): boolean;
  /** Playhead mirror for the preview throttle (share.ts:2011). */
  playheadMs(): number;
  /** Object-URL seam for tests. */
  createObjectUrl?(blob: Blob): string;
  revokeObjectUrl?(url: string): void;
  triggerDownload?(url: string, filename: string): void;
}

export interface ShareSnapshotModel extends ShareAskFrameControl {
  /** Whether the screenshot figure is on screen (share.ts:967 `hidden`). */
  visible: { value: boolean };
  /** The figure's caption text (share.ts:966). */
  captionText: { value: string };
  pinnedTime: { value: number | null };
  /** share.ts:957-974 `captureSnapshot` (the visible figure). */
  capture(): boolean;
  /** share.ts:1023-1043 `saveSnapshot` (PNG download). */
  save(): void;
  /** The figure's 清除截圖 button (share.ts:2309). */
  clearFromFigure(): void;
}

/** share.ts:844-851 `wrappedLines`. */
function wrappedLines(context: CanvasRenderingContext2D, text: string | null, width: number): string[] {
  return String(text).split("\n").flatMap((paragraph) => {
    const lines: string[] = [];
    let line = "";
    for (const character of paragraph) {
      if (line && context.measureText(line + character).width > width) {
        lines.push(line);
        line = "";
      }
      line += character;
    }
    lines.push(line);
    return lines;
  });
}

interface SnapshotRow {
  line: string;
  font: string;
  size: number;
  height: number;
}

/** share.ts:853-907 `drawSnapshotCaptions` — burn the rendered captions in. */
function drawSnapshotCaptions(
  context: CanvasRenderingContext2D,
  canvas: HTMLCanvasElement,
  video: HTMLVideoElement,
  captions: SnapshotCaptionSource,
): void {
  captions.render();
  const selected = captions.snapshot();
  if (selected.mode === "none") return;
  const style = captions.style();
  const values = style.values;
  const overlayVisible = captions.overlayVisible();
  const renderedLines = (element: HTMLElement | null): string[] => {
    if (!element || element.hidden) return [];
    return element.classList.contains("approved-layout-lines")
      ? Array.from(element.children, (line) => line.textContent ?? "")
      : String(element.textContent ?? "").split("\n");
  };
  const groups = overlayVisible
    ? [
        { lines: renderedLines(captions.translationEl()), source: false },
        { lines: renderedLines(captions.sourceEl()), source: selected.mode !== "translated" },
      ]
    : [
        { lines: selected.translatedLines, source: false },
        { lines: selected.sourceLines, source: true },
      ];
  const scale = canvas.width / (video.videoWidth || 1);
  const baseFont = style.fontSize * 1.9 * scale;
  const rows: SnapshotRow[] = [];
  for (const group of groups) {
    const size = baseFont * (group.source ? captions.sourceFontScale : 1);
    const font = `${values.italic ? "italic " : ""}${values.bold ? "bold " : ""}${size}px ${String(values.font_family ?? "sans-serif")}`;
    context.font = font;
    for (const text of group.lines || []) {
      const plain = !overlayVisible && style.format === "ass" && values.inline_font_scale
        ? String(text).replace(/\{\\fs\d+(?:\.\d+)?\}/g, "")
        : String(text);
      const lines = overlayVisible ? [plain] : wrappedLines(context, plain, canvas.width * 0.9);
      lines.forEach((line) => {
        if (line) rows.push({ line, font, size, height: size * 1.45 });
      });
    }
  }
  if (!rows.length) return;
  const height = rows.reduce((sum, row) => sum + row.height, 0);
  const margin = style.marginVertical * scale;
  let y = style.position === "top"
    ? margin
    : style.position === "middle"
      ? (canvas.height - height) / 2
      : canvas.height - height - margin;
  y = Math.max(0, Math.min(y, canvas.height - height));
  const horizontal = ["left", "center", "right"][style.horizontal] ?? "center";
  const x = horizontal === "left"
    ? style.marginLeft * scale
    : horizontal === "right"
      ? canvas.width - style.marginRight * scale
      : canvas.width / 2;
  context.save();
  context.textAlign = horizontal as CanvasTextAlign;
  context.textBaseline = "top";
  context.fillStyle = style.fontColor;
  context.strokeStyle = String(values.outline_color ?? "#000");
  context.lineWidth = style.outline * scale;
  context.shadowColor = String(values.outline_color ?? "#000");
  context.shadowBlur = style.shadow * scale;
  rows.forEach((row) => {
    context.font = row.font;
    const width = context.measureText(row.line).width;
    if (style.borderStyle === "box") {
      context.fillStyle = style.background;
      context.fillRect(
        x - (horizontal === "center" ? width / 2 : horizontal === "right" ? width : 0) - 5,
        y,
        width + 10,
        row.height,
      );
    }
    context.fillStyle = style.fontColor;
    if (style.borderStyle === "outline" && style.outline > 0) context.strokeText(row.line, x, y);
    context.fillText(row.line, x, y);
    y += row.height;
  });
  context.restore();
}

export function createShareSnapshotState(deps: ShareSnapshotDeps): ShareSnapshotModel {
  const visible = { value: false };
  const captionText = { value: "" };
  const pinnedTime = { value: null as number | null };
  let revision = 0;
  let downloadUrl: string | null = null;
  let downloadTimer: ReturnType<typeof setTimeout> | null = null;
  let previewUrl: string | null = null;
  let previewPlayhead = -1000000;

  const createUrl = deps.createObjectUrl ?? ((blob: Blob): string => URL.createObjectURL(blob));
  const revokeUrl = deps.revokeObjectUrl ?? ((url: string): void => URL.revokeObjectURL(url));
  const download = deps.triggerDownload ?? ((url: string, filename: string): void => {
    const link = document.createElement("a");
    link.href = url;
    link.download = filename;
    document.body.append(link);
    link.click();
    link.remove();
  });

  function canvasReady(canvas: HTMLCanvasElement | null): boolean {
    return Boolean(canvas && canvas.width > 0 && canvas.height > 0);
  }

  /** share.ts:854-857 `drawSnapshot` (frame + captions + watermark). */
  function drawSnapshot(canvas: HTMLCanvasElement, maxWidth = 1920): number {
    const video = deps.player();
    if (!video || video.seeking || video.readyState < 2 || !video.videoWidth || !video.videoHeight) {
      throw new Error("影片畫面尚未載入");
    }
    canvas.width = Math.min(maxWidth, video.videoWidth);
    canvas.height = Math.round((canvas.width * video.videoHeight) / video.videoWidth);
    const context = canvas.getContext("2d");
    if (!context) throw new Error("Canvas unavailable");
    const timeMs = Math.max(0, Math.round((Number(video.currentTime) || 0) * 1000));
    context.drawImage(video, 0, 0, canvas.width, canvas.height);
    const captions = deps.captionSource();
    if (captions) drawSnapshotCaptions(context, canvas, video, captions);
    const mark = deps.watermarkMark();
    if (mark && mark.text) {
      const size = Math.max(11, canvas.width * 0.017);
      context.font = `${size}px sans-serif`;
      context.fillStyle = "#ffffff9c";
      context.shadowColor = "#000";
      context.shadowBlur = 4;
      const right = (mark.corner ?? "").endsWith("right");
      context.textAlign = right ? "right" : "left";
      let markY = canvas.height * ((mark.corner ?? "").startsWith("middle") ? 0.48 : 0.12);
      wrappedLines(context, mark.text, canvas.width * 0.7).forEach((line) => {
        context.fillText(line, canvas.width * (right ? 0.96 : 0.04), markY);
        markY += size * 1.5;
      });
    }
    return timeMs;
  }

  /** share.ts:1854-1857 `clearSnapshot`. */
  function clearPinned(): void {
    revision += 1;
    pinnedTime.value = null;
    if (downloadTimer) clearTimeout(downloadTimer);
    downloadTimer = null;
    if (downloadUrl) revokeUrl(downloadUrl);
    downloadUrl = null;
    const canvas = deps.canvas();
    if (canvas) canvas.width = canvas.height = 0;
    visible.value = false;
    captionText.value = "";
    dropPreview();
    deps.onMomentChange();
  }

  function dropPreview(): void {
    if (previewUrl) {
      revokeUrl(previewUrl);
      previewUrl = null;
    }
    previewPlayhead = -1000000;
  }

  /** share.ts:1835-1852 — shared capture body of 截圖/擷取畫面. */
  function captureInto(): number | null {
    if (!deps.guardExpiry()) return null;
    const video = deps.player();
    const canvas = deps.canvas();
    if (!video || !canvas || video.seeking || video.readyState < 2 || !video.videoWidth || !video.videoHeight) {
      return null;
    }
    clearPinned();
    try {
      pinnedTime.value = drawSnapshot(canvas);
      return pinnedTime.value;
    } catch {
      clearPinned();
      return null;
    }
  }

  /** share.ts:957-974 `captureSnapshot`. */
  function capture(): boolean {
    const timeMs = captureInto();
    if (timeMs === null) {
      syncPreview(true);
      deps.notice(SHARE_VIEWER_COPY.snapshotFailed);
      return false;
    }
    captionText.value = SHARE_VIEWER_COPY.snapshotCaption(askTimeLabel(timeMs));
    visible.value = true;
    deps.onMomentChange();
    syncPreview(true);
    deps.notice(deps.inFullscreen() ? SHARE_VIEWER_COPY.snapshotTakenFullscreen : SHARE_VIEWER_COPY.snapshotTaken);
    return true;
  }

  /** share.ts:1840-1852 `pinAskFrame` (silent capture for the form). */
  function pinFrame(): boolean {
    const timeMs = captureInto();
    if (timeMs === null) {
      syncPreview(true);
      return false;
    }
    deps.onMomentChange();
    syncPreview(true);
    return true;
  }

  /** share.ts:1876-1893 `askFrame` — the image this question would carry. */
  function captureFrame(): { dataUrl: string; timeMs: number } | null {
    if (!deps.previewEnabled()) return null;
    const video = deps.player();
    const source = deps.canvas();
    const copy = document.createElement("canvas");
    if (pinnedTime.value !== null && canvasReady(source) && source) {
      const scale = Math.min(1, 960 / source.width);
      copy.width = Math.max(1, Math.round(source.width * scale));
      copy.height = Math.max(1, Math.round(source.height * scale));
      const context = copy.getContext("2d");
      if (!context) throw new Error("Canvas unavailable");
      context.drawImage(source, 0, 0, copy.width, copy.height);
      return { dataUrl: copy.toDataURL("image/jpeg", 0.72), timeMs: pinnedTime.value };
    }
    if (!video) throw new Error("Canvas unavailable");
    const timeMs = drawSnapshot(copy, 960);
    return { dataUrl: copy.toDataURL("image/jpeg", 0.72), timeMs };
  }

  /** share.ts:2003-2024 `syncAskFramePreview` — 320px attachment preview. */
  function syncPreview(force = false): void {
    const source = deps.canvas();
    const pinned = pinnedTime.value !== null && canvasReady(source);
    const wanted = deps.active() && deps.previewEnabled();
    if (!wanted) {
      dropPreview();
      return;
    }
    const playhead = Math.round(deps.playheadMs());
    if (!force) {
      if (pinned) return;
      if (Math.abs(playhead - previewPlayhead) < 250) return;
    }
    try {
      const preview = document.createElement("canvas");
      if (pinned && source) {
        const scale = Math.min(1, 320 / source.width);
        preview.width = Math.max(1, Math.round(source.width * scale));
        preview.height = Math.max(1, Math.round(source.height * scale));
        const context = preview.getContext("2d");
        if (!context) throw new Error("Canvas unavailable");
        context.drawImage(source, 0, 0, preview.width, preview.height);
      } else {
        drawSnapshot(preview, 320);
      }
      const next = preview.toDataURL("image/jpeg", 0.7);
      if (previewUrl) revokeUrl(previewUrl);
      previewUrl = next;
    } catch {
      if (!pinned) dropPreview();
    }
    previewPlayhead = playhead;
  }

  function previewDataUrl(): string | null {
    return deps.previewEnabled() && deps.active() ? previewUrl : null;
  }

  /** share.ts:1023-1043 `saveSnapshot` (PNG; late callbacks re-validated). */
  function save(): void {
    if (!deps.guardExpiry() || !visible.value) return;
    const canvas = deps.canvas();
    if (!canvas) return;
    const scope = deps.generation();
    const snapshot = revision;
    try {
      canvas.toBlob((blob) => {
        if (!blob || scope !== deps.generation() || snapshot !== revision || !deps.guardExpiry()) return;
        if (downloadTimer) clearTimeout(downloadTimer);
        if (downloadUrl) revokeUrl(downloadUrl);
        downloadUrl = createUrl(blob);
        download(downloadUrl, SHARE_VIEWER_COPY.snapshotFilename);
        downloadTimer = setTimeout(() => {
          if (downloadUrl) revokeUrl(downloadUrl);
          downloadUrl = null;
          downloadTimer = null;
        }, 10000);
      }, "image/png");
    } catch {
      deps.notice(SHARE_VIEWER_COPY.snapshotSaveFailed);
    }
  }

  function clearFromFigure(): void {
    clearPinned();
    syncPreview(true);
    deps.notice(SHARE_VIEWER_COPY.snapshotCleared);
  }

  return {
    visible,
    captionText,
    pinnedTime,
    pinnedTimeMs: () => pinnedTime.value,
    pinFrame,
    captureFrame,
    clearPinned,
    previewDataUrl,
    syncPreview,
    capture,
    save,
    clearFromFigure,
  };
}
