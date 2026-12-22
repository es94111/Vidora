/**
 * Upload file pre-checks (F06) — front-end prompts *plus* backend validation.
 *
 * The legacy dialog only enforced the size limit (app.ts:5978-5988,
 * 2295-2300) and relied on the `accept` attribute for hints. F06 requires an
 * understandable prompt for name / MIME / empty / unsupported-format / size,
 * while「不能只依副檔名信任」: the extension alone never authorises a file and
 * the server's validation stays the final word. Only the legacy blockers
 * (size) plus an empty/unnamed file actually block submission; a suspicious
 * type is a hint the user can still send to the server.
 */
import { formatFileSize } from "../../core/format";

/** app.ts:2299 / :5987 — the legacy size message, verbatim. */
export function tooLargeMessage(maxBytes: number): string {
  return `檔案超過上傳上限（${Math.floor(maxBytes / 1024 ** 3)} GB），請選擇較小的影片。`;
}

/** 檔案上限的白話寫法；不足 1 GB 的部署用 MB。 */
export function uploadLimitText(maxBytes: number): string {
  const gigabytes = maxBytes / 1024 ** 3;
  return gigabytes >= 1 ? `${Math.floor(gigabytes * 10) / 10} GB` : `${Math.floor(maxBytes / 1024 ** 2)} MB`;
}

export const EMPTY_FILE_MESSAGE = "檔案是空的，請選擇有效的影片檔案。";
export const INVALID_NAME_MESSAGE = "檔案名稱無效，請重新選擇檔案。";
export const UNSUPPORTED_TYPE_HINT =
  "這個檔案類型不在建議清單（MP4、MOV、WebM、MKV、AVI、MPG、MP3、M4A、WAV）；仍可上傳，伺服器會做最終驗證。";

/** Legacy file input `accept` list (static/index.html:409), split for checks. */
export const ACCEPTED_MIME_TYPES: readonly string[] = [
  "video/mp4",
  "video/quicktime",
  "video/webm",
  "video/x-matroska",
];
export const AUDIO_EXTENSIONS: readonly string[] = ["mp3", "m4a", "wav"];
export const ACCEPTED_EXTENSIONS: readonly string[] = ["mp4", "mov", "webm", "mkv", "avi", "mpg", ...AUDIO_EXTENSIONS];
export function isSupportedAudioFile(file: File | null): boolean {
  return file !== null && AUDIO_EXTENSIONS.includes(uploadFileExtension(file.name));
}

export interface UploadFileCheck {
  /** Blocking problem (null = the file may be submitted). */
  error: string | null;
  /** Non-blocking hint (null = nothing to add). */
  hint: string | null;
}

export function uploadFileExtension(name: string): string {
  const dot = name.lastIndexOf(".");
  return dot >= 0 ? name.slice(dot + 1).toLocaleLowerCase() : "";
}

export function inspectUploadFile(file: File | null | undefined, maxBytes: number): UploadFileCheck {
  if (!file) return { error: null, hint: null };
  if (!file.name.trim()) return { error: INVALID_NAME_MESSAGE, hint: null };
  if (file.size <= 0) return { error: EMPTY_FILE_MESSAGE, hint: null };
  if (file.size > maxBytes) return { error: tooLargeMessage(maxBytes), hint: null };
  const mimeOk = file.type !== "" && ACCEPTED_MIME_TYPES.includes(file.type.toLocaleLowerCase());
  const extensionOk = ACCEPTED_EXTENSIONS.includes(uploadFileExtension(file.name));
  // Browsers often leave `type` empty for MKV/AVI/MPG; neither channel alone
  // is trusted — only when BOTH look foreign do we hint (F06).
  return { error: null, hint: mimeOk || extensionOk ? null : UNSUPPORTED_TYPE_HINT };
}

/** Legacy selection label (app.ts:5980): `${name} · ${size}` or the placeholder. */
export function selectedFileLabel(file: File | null | undefined): string {
  return file ? `${file.name} · ${formatFileSize(file.size)}` : "MP4、MOV、WebM 等格式";
}
