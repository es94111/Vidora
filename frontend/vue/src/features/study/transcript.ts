/**
 * 學習面板逐字稿的資料整理（純函式，不碰 DOM）。
 *
 * 一列對應一段原文，譯文放在它所屬的最後一段底下，所以播放標示、校對記號與
 * 就地編輯都能一對一落在同一段字幕上。只看中文時改以譯文字幕為一列。
 */
import type { ProofreadingItemInfo } from "../../api/proofreading";
import type { SubtitleSegmentInfo, TranslationCueInfo } from "../../api/types";
import { repeatsSource } from "../../core/captionText";

export type TranscriptMode = "original" | "translated" | "bilingual";

export const TRANSCRIPT_MODES: ReadonlyArray<{ id: TranscriptMode; label: string }> = [
  { id: "original", label: "原文" },
  { id: "translated", label: "中文" },
  { id: "bilingual", label: "雙語" },
];

export interface TranscriptRow {
  id: string;
  /** 點「編輯」與校對記號時對應的原文段落。 */
  segmentId: string;
  /** 譯文來自哪一條譯文字幕；沒有獨立譯文字幕，或由多條組成時為空。 */
  cueId: string;
  startMs: number;
  endMs: number;
  speaker: string;
  source: string;
  translation: string;
}

export interface TranscriptSource {
  segments: readonly SubtitleSegmentInfo[];
  cues: readonly TranslationCueInfo[];
  /** 播放器實際使用的時間（字幕時間軸修正後）。 */
  segmentClock: (segment: SubtitleSegmentInfo) => { startMs: number; endMs: number };
  cueClock: (cue: TranslationCueInfo) => { startMs: number; endMs: number };
}

/** 中文影片的「譯文」與原文是同一句話，不重複顯示。 */
function differs(translation: string, source: string): boolean {
  return translation.trim() !== "" && !repeatsSource(source, translation);
}

/** 譯文字幕和它所屬的整段原文比；一條譯文可能跨好幾段原文。 */
function cueDiffers(source: TranscriptSource): (cue: TranslationCueInfo) => boolean {
  const texts = new Map(source.segments.map((segment) => [segment.id, segment.sourceText]));
  return (cue) => differs(cue.text, cue.sourceSegmentIds.map((id) => texts.get(id) ?? "").join(" "));
}

/** 辨識服務多半只給編號（0、1…）。一個人從頭說到尾就不標，好幾個人才照出場順序寫成「講者 1」。 */
function speakerNames(segments: readonly SubtitleSegmentInfo[]): (speaker: string) => string {
  const labels = [...new Set(segments.map((segment) => segment.speaker ?? ""))].filter(Boolean);
  return (speaker) => /^\d+$/.test(speaker)
    ? labels.length > 1 ? `講者 ${labels.indexOf(speaker) + 1}` : ""
    : speaker;
}

export function hasTranslations(source: TranscriptSource): boolean {
  return source.cues.length > 0
    ? source.cues.some(cueDiffers(source))
    : source.segments.some((segment) => differs(segment.translatedText, segment.sourceText));
}

export function buildTranscriptRows(mode: TranscriptMode, source: TranscriptSource): TranscriptRow[] {
  if (mode === "translated" && source.cues.length > 0) {
    return source.cues.map((cue) => ({
      id: `cue-${cue.id}`,
      segmentId: cue.sourceSegmentIds[0] ?? "",
      cueId: cue.id,
      ...clock(source.cueClock(cue)),
      speaker: "",
      source: "",
      translation: cue.text,
    }));
  }
  const translations = new Map<string, TranslationCueInfo[]>();
  if (mode === "bilingual") {
    for (const cue of source.cues) {
      const last = cue.sourceSegmentIds[cue.sourceSegmentIds.length - 1];
      if (last === undefined) continue;
      translations.set(last, [...translations.get(last) ?? [], cue]);
    }
  }
  const worthShowing = cueDiffers(source);
  const nameOf = speakerNames(source.segments);
  return source.segments.map((segment) => {
    const own = translations.get(segment.id) ?? [];
    const translated = source.cues.length > 0
      ? own.some(worthShowing) ? own.map((cue) => cue.text).join("\n") : ""
      : differs(segment.translatedText, segment.sourceText) ? segment.translatedText : "";
    return {
      id: segment.id,
      segmentId: segment.id,
      cueId: own.length === 1 ? own[0].id : "",
      ...clock(source.segmentClock(segment)),
      speaker: nameOf(segment.speaker ?? ""),
      source: mode === "translated" ? "" : segment.sourceText,
      translation: mode === "translated"
        ? segment.translatedText || segment.sourceText
        : mode === "bilingual" ? translated : "",
    };
  });
}

function clock(range: { startMs: number; endMs: number }): { startMs: number; endMs: number } {
  return { startMs: range.startMs, endMs: range.endMs };
}

/** 播放到哪一列；兩句之間的空檔停在上一句。還沒開始時為 -1。 */
export function currentRowIndex(rows: readonly TranscriptRow[], playheadMs: number): number {
  let low = 0;
  let high = rows.length - 1;
  let found = -1;
  while (low <= high) {
    const middle = (low + high) >> 1;
    if (rows[middle].startMs <= playheadMs + 40) {
      found = middle;
      low = middle + 1;
    } else {
      high = middle - 1;
    }
  }
  return found;
}

export function filterRows(rows: readonly TranscriptRow[], query: string): readonly TranscriptRow[] {
  const needle = query.trim().toLocaleLowerCase();
  if (!needle) return rows;
  return rows.filter((row) =>
    `${row.speaker} ${row.source} ${row.translation}`.toLocaleLowerCase().includes(needle));
}

/* ── 校對記號 ───────────────────────────────────────────────────────── */

export interface TextPiece {
  text: string;
  /** fixed＝校正改過；doubt＝還要人確認；hit＝搜尋符合。 */
  mark: "" | "fixed" | "doubt" | "hit";
  /** 校正前的寫法。 */
  was: string;
}

function plain(text: string): TextPiece {
  return { text, mark: "", was: "" };
}

/** 把 `needle` 的每一處標起來。 */
export function markMatches(text: string, needle: string, mark: "doubt" | "hit", once = false): TextPiece[] {
  const wanted = needle.trim();
  if (!wanted) return [plain(text)];
  const haystack = text.toLocaleLowerCase();
  const target = wanted.toLocaleLowerCase();
  // 少數文字轉小寫後長度會變，位置對不上時就不標。
  if (haystack.length !== text.length) return [plain(text)];
  const pieces: TextPiece[] = [];
  let from = 0;
  for (let at = haystack.indexOf(target); at >= 0; at = haystack.indexOf(target, from)) {
    if (at > from) pieces.push(plain(text.slice(from, at)));
    pieces.push({ text: text.slice(at, at + target.length), mark, was: "" });
    from = at + target.length;
    if (once) break;
  }
  if (from < text.length) pieces.push(plain(text.slice(from)));
  return pieces.length > 0 ? pieces : [plain(text)];
}

/** 這種文字的詞與詞之間有空格；中文沒有，任何位置都可能是一個詞的開頭。 */
const spelledOut = (character: string | undefined): boolean => character !== undefined
  && /[\p{Script=Latin}\p{Script=Greek}\p{Script=Cyrillic}\p{Nd}]/u.test(character);

interface Place { start: number; end: number }

/** 幾個詞在一段文字裡的位置。英文要整個字符合，REM 不是 remove 的一部分。 */
function wordPlaces(text: string, words: readonly string[]): Place[] {
  const wanted = words.filter(Boolean).sort((left, right) => right.length - left.length)
    .map((name) => name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
  if (wanted.length === 0) return [];
  return [...text.matchAll(new RegExp(wanted.join("|"), "g"))]
    .map((match) => ({ start: match.index, end: match.index + match[0].length }))
    .filter(({ start, end }) => !(spelledOut(text[start - 1]) && spelledOut(text[start])) && !(spelledOut(text[end - 1]) && spelledOut(text[end])));
}

function markDoubts(text: string, places: readonly Place[]): TextPiece[] {
  const pieces: TextPiece[] = [];
  let from = 0;
  for (const { start, end } of places) {
    if (start > from) pieces.push(plain(text.slice(from, start)));
    pieces.push({ text: text.slice(start, end), mark: "doubt", was: "" });
    from = end;
  }
  if (from < text.length || pieces.length === 0) pieces.push(plain(text.slice(from)));
  return pieces;
}

/** 每一種寫法先各列一處，聽過就能比較；其餘照原本的順序。 */
export function placesByName<T extends { sourceText: string }>(places: readonly T[], names: readonly string[]): T[] {
  const first = names.map((name) => places.find((place) => wordPlaces(place.sourceText, [name]).length > 0));
  return [...new Set([...first.filter((place) => place !== undefined), ...places])];
}

/** 一段原文加上它的校對記號。字幕後來又改過、對不上時只顯示文字。 */
export function proofreadPieces(text: string, item: ProofreadingItemInfo | undefined): TextPiece[] {
  if (!item) return [plain(text)];
  if (item.kind === "name") {
    const words = [item.quote, ...item.spellings];
    // 普通的詞在句首是大寫。
    return markDoubts(text, wordPlaces(text, item.guess ? words.flatMap((word) => [word, word.charAt(0).toUpperCase() + word.slice(1)]) : words));
  }
  if (item.kind === "doubt") {
    const [place] = wordPlaces(text, [item.quote]);
    // 模型照抄的疑點偶爾只有半個字，找不到整個字時才標字面相同的地方。
    return place ? markDoubts(text, [place]) : markMatches(text, item.quote, "doubt", true);
  }
  if (item.parts.map((part) => part.text).join("") !== text) return [plain(text)];
  return item.parts
    .filter((part) => part.text !== "" || part.changed)
    .map((part) => part.changed ? { text: part.text, mark: "fixed", was: part.was } : plain(part.text));
}

/* ── 時間 ───────────────────────────────────────────────────────────── */

/** 報告裡的長度：「2 分 47 秒」。 */
export function spokenLength(milliseconds: number): string {
  const total = Math.round(Math.max(0, milliseconds) / 1000);
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  if (minutes === 0) return `${seconds} 秒`;
  return seconds === 0 ? `${minutes} 分鐘` : `${minutes} 分 ${seconds} 秒`;
}
