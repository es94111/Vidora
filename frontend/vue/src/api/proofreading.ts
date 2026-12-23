/**
 * AI 轉錄校正報告的資料型別（GET／POST /api/videos/{id}/proofreading）。
 *
 * 一個「項目」是報告裡的一處：改過的字（change）、校正後仍聽不準的字
 * （doubt）、或全片出現多次的人名（name）。狀態由伺服器依目前字幕算出，
 * 使用者改過字幕後，舊項目會自動失效，前端不自行推算。
 */
import {
  isRecord,
  readBoolean,
  readCount,
  readFiniteNumber,
  readMillis,
  readOptionalString,
  readString,
} from "../core/validate";
import {
  decodeCaptionTimeline,
  decodeSubtitleSegments,
  decodeTranslationCues,
  readIdString,
  type SubtitleBatchResultInfo,
} from "./types";

export type ProofreadingKind = "change" | "doubt" | "name";
export type ProofreadingStatus = "open" | "minor" | "applied" | "reverted" | "kept" | "edited";
export type ProofreadingAction = "accept" | "revert" | "keep" | "edit" | "reopen";

export interface ProofreadingPartInfo {
  text: string;
  was: string;
  changed: boolean;
}

export interface ProofreadingEditInfo {
  round: number;
  from: string;
  to: string;
  reason: string;
  /** 這次修改有重聽錄音的結果支持。 */
  heard: boolean;
}

export interface ProofreadingItemInfo {
  id: string;
  kind: ProofreadingKind;
  status: ProofreadingStatus;
  segmentIds: string[];
  startMs: number;
  endMs: number;
  /** 目前字幕上的整段文字。 */
  text: string;
  /** 有疑問的那幾個字。 */
  quote: string;
  /** 同一個名字的其他寫法。讀音分不出哪個才對，選定一個後全片一起改。 */
  spellings: string[];
  /** 只有 AI 依前後文認為講者說的是 `spellings` 那個詞，沒有在錄音裡聽到。 */
  guess: boolean;
  reason: string;
  /** 另一個辨識器聽到的內容；沒有重聽時為空。 */
  heard: string;
  before: string;
  suggestion: string;
  parts: ProofreadingPartInfo[];
  edits: ProofreadingEditInfo[];
  /** 同一個寫法在其他段落還有幾處。 */
  elsewhere: number;
}

export interface ProofreadingRoundInfo {
  round: number;
  fixed: number;
  tidied: number;
  refused: number;
  listened: number;
  studied: number;
  doubts: number;
  /** 這一輪結束時沒有問題的句子佔全片多少（0–100），依最後的結果回頭計算。 */
  sound: number;
}

export interface ProofreadingReportInfo {
  limit: number;
  /** clean＝已沒有可改的地方；limit＝做滿上限。 */
  stopped: "clean" | "limit";
  startSound: number;
  rounds: ProofreadingRoundInfo[];
  heardMs: number;
  clips: number;
  /** 沒有其他證據、不必問人的小疑問有幾處。 */
  /** 有另一個模型的辨識器參與比對。 */
  independent: boolean;
  updatedAt: string | null;
}

export interface ProofreadingStateInfo {
  report: ProofreadingReportInfo | null;
  open: number;
  revision: number;
  items: ProofreadingItemInfo[];
}

export interface ProofreadingDecisionInput {
  action: ProofreadingAction;
  text?: string;
  /** 同樣的寫法全片一起改。 */
  everywhere?: boolean;
  /** 記進校正詞庫，之後的影片也用這個寫法。 */
  remember?: boolean;
  baseRevision?: number;
}

export interface ProofreadingDecisionInfo {
  state: ProofreadingStateInfo;
  /** 這次改了幾段字幕。 */
  changed: number;
  /** 記進校正詞庫的寫法數量。 */
  remembered: number;
  /** 有改到字幕時才有值，形狀與字幕批次編輯的回應相同。 */
  subtitles: SubtitleBatchResultInfo | null;
}

const KINDS: readonly ProofreadingKind[] = ["change", "doubt", "name"];
const STATUSES: readonly ProofreadingStatus[] = ["open", "minor", "applied", "reverted", "kept", "edited"];

function decodePart(value: unknown): ProofreadingPartInfo | null {
  if (!isRecord(value)) return null;
  return { text: readString(value.text), was: readString(value.was), changed: readBoolean(value.changed) };
}

function decodeEdit(value: unknown): ProofreadingEditInfo | null {
  if (!isRecord(value)) return null;
  return {
    round: readCount(value.round),
    from: readString(value.from),
    to: readString(value.to),
    reason: readString(value.reason),
    heard: readBoolean(value.heard),
  };
}

export function decodeProofreadingItem(value: unknown): ProofreadingItemInfo | null {
  if (!isRecord(value)) return null;
  const id = readString(value.id);
  const kind = KINDS.find((entry) => entry === value.kind);
  const status = STATUSES.find((entry) => entry === value.status);
  if (!id || !kind || !status) return null;
  return {
    id,
    kind,
    status,
    segmentIds: Array.isArray(value.segment_ids)
      ? value.segment_ids.map(readIdString).filter((entry): entry is string => entry !== null)
      : [],
    startMs: readMillis(value.start_ms),
    endMs: readMillis(value.end_ms),
    text: readString(value.text),
    quote: readString(value.quote),
    spellings: Array.isArray(value.spellings)
      ? value.spellings.filter((name): name is string => typeof name === "string" && name !== "")
      : [],
    guess: value.guess === true,
    reason: readString(value.reason),
    heard: readString(value.heard),
    before: readString(value.before),
    suggestion: readString(value.suggestion),
    parts: Array.isArray(value.parts)
      ? value.parts.map(decodePart).filter((part): part is ProofreadingPartInfo => part !== null)
      : [],
    edits: Array.isArray(value.edits)
      ? value.edits.map(decodeEdit).filter((edit): edit is ProofreadingEditInfo => edit !== null)
      : [],
    elsewhere: readCount(value.elsewhere),
  };
}

function decodeRound(value: unknown): ProofreadingRoundInfo | null {
  if (!isRecord(value)) return null;
  return {
    round: readCount(value.round),
    fixed: readCount(value.fixed),
    tidied: readCount(value.tidied),
    refused: readCount(value.refused),
    listened: readCount(value.listened),
    studied: readCount(value.studied),
    doubts: readCount(value.doubts),
    sound: readFiniteNumber(value.sound) ?? 0,
  };
}

function decodeReport(value: unknown): ProofreadingReportInfo | null {
  if (!isRecord(value)) return null;
  return {
    limit: readCount(value.limit),
    stopped: value.stopped === "limit" ? "limit" : "clean",
    startSound: readFiniteNumber(value.start_sound) ?? 0,
    rounds: Array.isArray(value.rounds)
      ? value.rounds.map(decodeRound).filter((round): round is ProofreadingRoundInfo => round !== null)
      : [],
    heardMs: readMillis(value.heard_ms),
    clips: readCount(value.clips),
    independent: readBoolean(value.independent),
    updatedAt: readOptionalString(value.updated_at),
  };
}

export function decodeProofreadingState(value: unknown): ProofreadingStateInfo | null {
  if (!isRecord(value) || !Array.isArray(value.items)) return null;
  return {
    report: decodeReport(value.report),
    open: readCount(value.open),
    revision: readCount(value.revision),
    items: value.items
      .map(decodeProofreadingItem)
      .filter((item): item is ProofreadingItemInfo => item !== null),
  };
}

export function decodeProofreadingDecision(value: unknown): ProofreadingDecisionInfo | null {
  const state = decodeProofreadingState(value);
  if (!state || !isRecord(value)) return null;
  return {
    state,
    changed: readCount(value.changed),
    remembered: readCount(value.remembered),
    subtitles: Array.isArray(value.segments)
      ? {
          applied: true,
          ...decodeCaptionTimeline(value.caption_timeline),
          segments: decodeSubtitleSegments(value.segments),
          translationCues: Array.isArray(value.translation_cues)
            ? decodeTranslationCues(value.translation_cues)
            : null,
          summary: "",
          revision: state.revision,
        }
      : null,
  };
}

export function proofreadingDecisionBody(input: ProofreadingDecisionInput): Record<string, unknown> {
  return {
    action: input.action,
    ...(input.text !== undefined ? { text: input.text } : {}),
    ...(input.everywhere ? { everywhere: true } : {}),
    ...(input.remember ? { remember: true } : {}),
    ...(input.baseRevision !== undefined ? { base_revision: input.baseRevision } : {}),
  };
}
