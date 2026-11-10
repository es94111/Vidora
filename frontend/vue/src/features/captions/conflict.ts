/**
 * Save-conflict presentation model (W09, E02/E06/E10, X12).
 *
 * Every editor keeps its own draft and its own base revision; when the server
 * answers 409 the draft is NEVER cleared, never auto-overwritten, and the
 * three explicit recovery actions are offered: 讀取遠端 / 比較 / 重試
 * (計畫核心規則 X12/E02). 422 keeps the input and shows the server's
 * validation message; 500/network failures offer 重試 and never claim success
 * (E06). The remote revision travels in the error envelope (`revision`) and is
 * only *displayed* — it never silently becomes the editable base.
 */
import { isApiError } from "../../api/errors";

export type SaveFailureKind = "conflict" | "validation" | "transient" | "cancelled" | "unknown";

export interface SaveFailureView {
  kind: SaveFailureKind;
  message: string;
  /** The server's current revision from a 409 envelope, when provided. */
  remoteRevision: number | null;
  /** 409 flows show the explicit recovery actions (X12). */
  showActions: boolean;
}

/** The three recovery labels for a 409 (X12/E02). */
export const CONFLICT_ACTION_LABELS = {
  reload: "讀取遠端",
  compare: "比較",
  retry: "重試",
} as const;

export const RETRY_ACTION_LABEL = "重試";

/** app.ts:4557-4558 preview conflict copy (also reused for apply 409). */
export function batchConflictMessage(revision: number | null): string {
  return `字幕已被其他分頁更新（目前 r${revision ?? 0}），套用前請重新載入。`;
}

/** app.ts:4715 — the auto/manual split preview conflict copy. */
export function splitConflictMessage(revision: number | null): string {
  return `字幕已被其他分頁更新（目前 r${revision ?? 0}），請重新載入後再試`;
}

/** chapters.ts:224 — the chapters editor's 409 copy (E10: own base, own draft). */
export const CHAPTER_CONFLICT_MESSAGE =
  "小節或來源已變更。你的編修仍保留，請先複製需要的內容，再取消編修並重新載入。";

/** app.ts:5237-5239 — correction-lexicon conflict copy (draft preserved). */
export function lexiconConflictMessage(prefix: string, cause: unknown): string {
  return `${prefix}${failureMessage(cause)} 你的草稿仍保留在畫面上；可先「放棄未儲存的變更」重新載入遠端版本。`;
}

/**
 * Both lexicons keep their drafts on conflict (E08 supersedes the legacy
 * translation-lexicon reload-overwrite at app.ts:5112-5119): the strip below
 * offers 讀取遠端／比較／重試 and nothing is auto-overwritten (X12).
 */
export const LEXICON_CONFLICT_MESSAGE =
  "詞庫已被其他分頁更新；你的草稿仍保留在畫面上，可重新讀取遠端版本或重試。";

export function failureMessage(cause: unknown): string {
  if (isApiError(cause)) return cause.message;
  return cause instanceof Error && cause.message ? cause.message : String(cause);
}

export function failureStatus(cause: unknown): number | null {
  return isApiError(cause) && cause.kind === "http" ? cause.status : null;
}

export function failureRemoteRevision(cause: unknown): number | null {
  return isApiError(cause) && cause.kind === "http" ? cause.envelope.revision : null;
}

/**
 * Classify one failed save. `conflictMessage` builds the domain copy (batch /
 * chapters / lexicon keep their own legacy wording).
 */
export function describeSaveFailure(
  cause: unknown,
  conflictMessage: (remoteRevision: number | null) => string = batchConflictMessage,
): SaveFailureView {
  if (isApiError(cause) && cause.kind === "cancelled") {
    return { kind: "cancelled", message: cause.message, remoteRevision: null, showActions: false };
  }
  const status = failureStatus(cause);
  const remoteRevision = failureRemoteRevision(cause);
  if (status === 409) {
    // Conflict: keep the draft, show the three actions (X12/E02/E10).
    return { kind: "conflict", message: conflictMessage(remoteRevision), remoteRevision, showActions: true };
  }
  if (status === 422 || status === 400) {
    // Validation: the server's message explains the fix; the input stays.
    return { kind: "validation", message: failureMessage(cause), remoteRevision, showActions: false };
  }
  if (status === null || status >= 500 || status === 429 || status === 408) {
    return { kind: "transient", message: failureMessage(cause), remoteRevision, showActions: false };
  }
  return { kind: "unknown", message: failureMessage(cause), remoteRevision, showActions: false };
}
