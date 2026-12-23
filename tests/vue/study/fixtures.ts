import type { ProofreadingItemInfo, ProofreadingReportInfo, ProofreadingStateInfo } from "@/api/proofreading";
import { decodeVideoDetail, type SubtitleSegmentInfo, type VideoDetailInfo } from "@/api/types";

/** 三句話的影片，字幕版本 7。 */
export function lesson(texts: readonly string[] = ["今天談正則化", "請李炭老師說明", "李炭老師會示範"]): VideoDetailInfo {
  const decoded = decodeVideoDetail({
    id: "video", title: "第三堂", translated_title: null, filename: "a.mp4", folder_id: null, has_media: true,
    duration_ms: 60_000, media_size_bytes: 1, media_key: "key", last_played_ms: 0, favorite: false, source_url: null,
    tags: [], current_subtitle_revision: 7, segment_count: texts.length, folder_archived: false, playback: null,
    segments: texts.map((text, at) => ({
      id: `s${at}`, start_ms: at * 5_000, end_ms: at * 5_000 + 4_000, source_text: text, translated_text: "",
    })),
    translation_cues: [], settings: {}, language: { mode: "auto", ids: [] },
  });
  if (!decoded) throw new Error("fixture decode failed");
  return decoded;
}

export function item(overrides: Partial<ProofreadingItemInfo> = {}): ProofreadingItemInfo {
  return {
    id: "d1", kind: "doubt", status: "open", segmentIds: ["s0"], startMs: 0, endMs: 4_000, text: "今天談正則化",
    quote: "正則化", spellings: [], guess: false, reason: "重聽不一致", heard: "", before: "", suggestion: "今天談正規化",
    parts: [{ text: "今天談", was: "", changed: false }, { text: "正規化", was: "正則化", changed: true }],
    edits: [], elsewhere: 0, ...overrides,
  };
}

export const nameItem = item({
  id: "n1", kind: "name", segmentIds: ["s1", "s2"], startMs: 5_000, endMs: 9_000, text: "請李炭老師說明",
  quote: "李炭", suggestion: "", parts: [], reason: "",
});

/** 同一個模型名稱被辨識成三種寫法，沒有證據能分出哪個才對。 */
export const spelledTexts = ["REM reads it first", "We remove the noise", "then REM answers and Realm", "so RE-M wins"];
export const spelledItem = item({
  id: "n2", kind: "name", segmentIds: ["s0", "s2", "s3"], text: spelledTexts[0], quote: "REM", spellings: ["Realm", "RE-M"],
  suggestion: "", parts: [], reason: "同一個名字也寫成「Realm」「RE-M」，讀音分不出來。",
});

/** 辨識每次都寫 genie，只有 AI 猜是 GenAI。 */
export const guessedTexts = ["You ask the genie for a program", "Then you wait", "Genie's answers look right"];
export const guessedItem = item({
  id: "n3", kind: "name", segmentIds: ["s0", "s2"], text: guessedTexts[0], quote: "genie", spellings: ["GenAI"], guess: true,
  suggestion: "", parts: [], reason: "辨識時有 2 處都寫成「genie」。AI 依前後文猜是「GenAI」，但沒有在錄音裡聽到。聽一下再選，全片會一起改。",
});

export function report(overrides: Partial<ProofreadingReportInfo> = {}): ProofreadingReportInfo {
  return {
    limit: 7, stopped: "clean", startSound: 60.9, heardMs: 167_000, clips: 12, independent: true, updatedAt: null,
    rounds: [
      { round: 1, fixed: 20, tidied: 2, refused: 0, listened: 12, studied: 0, doubts: 3, sound: 95 },
      { round: 2, fixed: 0, tidied: 1, refused: 0, listened: 0, studied: 0, doubts: 2, sound: 99.9 },
    ],
    ...overrides,
  };
}

export function stateOf(items: ProofreadingItemInfo[], revision = 7): ProofreadingStateInfo {
  return {
    report: report(), revision, items,
    open: items.filter((entry) => entry.status === "open" && entry.kind !== "change").length,
  };
}

export function segmentsWith(detail: VideoDetailInfo, texts: Readonly<Record<string, string>>): SubtitleSegmentInfo[] {
  return detail.segments.map((segment) => ({ ...segment, sourceText: texts[segment.id] ?? segment.sourceText }));
}
