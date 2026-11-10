/**
 * W10 Ask AI view-layer types (計畫 P6-8/P6-9, §5.1 AskPanel/MessageList/
 * SnapshotPreview). Wire DTOs live in api/types.ts; these names describe the
 * panel's own seams and never leak into HTTP payloads.
 */
import type {
  AskChatContextInfo,
  AskChatSourceInfo,
  AskChatWebSourceInfo,
} from "../../api/types";

/** X22: one atomic {video, moment, image} triple taken in a single capture. */
export interface AskFrameSnapshot {
  videoId: string;
  timeMs: number;
  dataUrl: string;
}

/**
 * The player-side seam behind the snapshot flow (PlayerStagePanel wires the
 * real `<video>`; tests inject fakes). `capture` reads the playhead, draws the
 * frame and fixes its moment in one call so the triple can never drift (X22).
 */
export interface AskPlayerFrameSource {
  /** The live playhead in ms at call time (app.ts:4373 `askSnapshotTimeMs`). */
  playheadMs(): number;
  /** app.ts:4276 `askFrameReady` — decoded frame, not seeking, has dimensions. */
  isReady(): boolean;
  /** app.ts:4281 `waitForAskFrame` — resolves on first usable frame. */
  waitForFrame(signal: AbortSignal): Promise<void>;
  /** app.ts:4312 `captureFrame` — throws the legacy copy when not capturable. */
  capture(): AskFrameSnapshot;
}

/** What the store needs to know about the selected video (L07/X10 scope). */
export interface AskVideoScope {
  id: string;
  hasMedia: boolean;
  durationMs: number;
}

/**
 * One rendered chat row. `pending` rows are the waiting animation only —
 * never text (V03/§1.4.9). Saved turns mirror their wire message; transient
 * rows (staged question, failure notice) stay out of the saved conversation.
 */
export interface AskMessageView {
  id: string;
  role: "user" | "assistant";
  content: string;
  context: AskChatContextInfo;
  /** Failure/exclusion note (`.chat-notice`, app.ts:3626-3630). */
  notice: string;
  /** The question a failed turn may re-send ("" = none, app.ts:3631-3637). */
  retryQuestion: string;
  sources: readonly AskChatSourceInfo[];
  webSources: readonly AskChatWebSourceInfo[];
  /** `metadata.model.model_id` only — usage counts never render (V03). */
  modelId: string;
  pending: boolean;
}

/** app.ts:294-300 — the four generic starter chips (never AI-generated). */
export interface AskSuggestion {
  label: string;
  question: string;
}
