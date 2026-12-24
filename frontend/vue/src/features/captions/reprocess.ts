/**
 * 重新執行全流程 (P6 留白④) — app.ts:5670-5683 `startVideoProcessing`.
 *
 * One testable flow behind the 字幕／閱讀區 entry: the legacy guard order,
 * confirm copy and notices are verbatim, and the request is the legacy
 * `POST /api/videos/{id}/process` with the validated `{ language_selection }`
 * (app.ts:5678-5680). The endpoint and body keys are the frozen HTTP contract
 * (§1.4.4) — only the transport seam is injected here.
 */
import type { LanguageSelectionInfo } from "../../api/types";
import { failureMessage } from "./conflict";
import {
  AI_KEY_HINT,
  TRANSCRIPTION_KEY_HINT,
  normaliseLanguageSelection,
  validateLanguageSelection,
} from "./glossary";

/** Legacy copy verbatim (app.ts:5670-5683 + index.html:177, :5512-5517). */
export const REPROCESS_COPY = {
  button: "重新執行轉錄、翻譯、摘要與小節生成",
  chineseButton: "重新執行轉錄、摘要與小節生成",
  confirm: "重新處理會以新的轉錄取代現有字幕，再重新產生摘要與 AI 小節；人工小節編修會保留。要繼續嗎？",
  noMedia: "請先上傳影片",
  transcriptionKeyHint: TRANSCRIPTION_KEY_HINT,
  aiKeyHint: AI_KEY_HINT,
  started: "背景處理已開始；你可以離開頁面稍後回來查看",
  activeTitle: "背景工作處理中",
  readyTitle: "在背景處理，可離開頁面稍後查看",
} as const;

export interface ReprocessDeps {
  hasMedia: boolean;
  transcriptionAvailable: boolean;
  aiAvailable: boolean;
  /** `activeSegments().length` (app.ts:5673) — only then is the confirm asked. */
  hasSegments: boolean;
  /** The video's saved 語音語言 picker state (app.ts:4932-4943 "video"). */
  language: LanguageSelectionInfo | null;
  confirm: (message: string) => boolean | Promise<boolean>;
  isCurrent?: () => boolean;
  notify: (message: string, isError: boolean) => void;
  /** `POST /api/videos/{id}/process` (the captions store's startVideoProcessing). */
  start: (selection: { mode: string; ids: string[] }) => Promise<void>;
}

/**
 * app.ts:5670-5683 line for line: media → 轉錄 key → AI key → confirm (only
 * when subtitles exist) → validated language selection → POST → notice. The
 * confirm runs BEFORE the language check exactly like legacy.
 */
export async function runVideoProcessing(deps: ReprocessDeps): Promise<boolean> {
  if (!deps.hasMedia) {
    deps.notify(REPROCESS_COPY.noMedia, true);
    return false;
  }
  if (!deps.transcriptionAvailable) {
    deps.notify(REPROCESS_COPY.transcriptionKeyHint, true);
    return false;
  }
  if (!deps.aiAvailable) {
    deps.notify(REPROCESS_COPY.aiKeyHint, true);
    return false;
  }
  if (deps.hasSegments && !await deps.confirm(REPROCESS_COPY.confirm)) return false;
  if (deps.isCurrent?.() === false) return false;
  // app.ts:5675 `checkedLanguageSelection("video")` — validate, tell why, stop.
  const selection = validateLanguageSelection(normaliseLanguageSelection(
    deps.language ?? { mode: "auto", ids: [], detected: null, detectedLabel: null, mismatch: false },
  ));
  if ("error" in selection) {
    deps.notify(selection.error, true);
    return false;
  }
  try {
    await deps.start(selection);
    deps.notify(REPROCESS_COPY.started, false);
    return true;
  } catch (cause) {
    deps.notify(failureMessage(cause), true);
    return false;
  }
}
