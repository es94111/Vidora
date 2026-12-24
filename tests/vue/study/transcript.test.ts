import { describe, expect, it } from "vitest";
import { correctionChoices, defaultCorrectionPasses } from "@/core/correction";
import { decodeProofreadingState, proofreadingDecisionBody } from "@/api/proofreading";
import {
  buildTranscriptRows,
  currentRowIndex,
  filterRows,
  hasTranslations,
  markMatches,
  proofreadPieces,
  type TranscriptSource,
} from "@/features/study/transcript";
import {
  changeNote,
  decisionNotice,
  percentLabel,
  questionFor,
  reportEnding,
  reportMinor,
  reportHeadline,
  reportListening,
  reportNames,
  reportTidying,
  roundRows,
} from "@/features/study/proofreadingText";
import { guessedItem, item, lesson, nameItem, report, spelledItem } from "./fixtures";

function sourceOf(texts: readonly string[], cues: ReadonlyArray<{ text: string; ids: string[] }> = []): TranscriptSource {
  return {
    segments: lesson(texts).segments,
    cues: cues.map((cue, at) => ({
      id: `c${at}`, startMs: at * 5_000, endMs: at * 5_000 + 4_000, text: cue.text, sourceSegmentIds: cue.ids, sourceWordRanges: [],
    })),
    segmentClock: (segment) => segment,
    cueClock: (cue) => cue,
  };
}

describe("transcript rows", () => {
  it("places a translation under the last sentence it covers", () => {
    const rows = buildTranscriptRows("bilingual", sourceOf(["Hello there", "my friends", "Bye"], [
      { text: "各位朋友好", ids: ["s0", "s1"] }, { text: "再見", ids: ["s2"] },
    ]));
    expect(rows.map((row) => row.translation)).toEqual(["", "各位朋友好", "再見"]);
    expect(rows.map((row) => row.source)).toEqual(["Hello there", "my friends", "Bye"]);
  });

  it("does not show a Chinese lecture twice", () => {
    const same = sourceOf(["今天談正則化"], [{ text: "今天談正則化。", ids: ["s0"] }]);
    expect(hasTranslations(same)).toBe(false);
    expect(buildTranscriptRows("bilingual", same)[0].translation).toBe("");
  });

  it("numbers the people who talk, and names nobody when there is only one", () => {
    const talk = (...speakers: string[]) => {
      const source = sourceOf(speakers.map((_, at) => `第 ${at} 句`));
      return buildTranscriptRows("original", { ...source, segments: source.segments.map((segment, at) => ({ ...segment, speaker: speakers[at] })) })
        .map((row) => row.speaker);
    };
    expect(talk("0", "0", "0")).toEqual(["", "", ""]);
    expect(talk("0", "2", "0", "")).toEqual(["講者 1", "講者 2", "講者 1", ""]);
    expect(talk("Kent", "Kent")).toEqual(["Kent", "Kent"]);
  });

  it("stays on the last sentence through a pause", () => {
    const rows = buildTranscriptRows("original", sourceOf(["一", "二", "三"]));
    expect(currentRowIndex(rows, 4_500)).toBe(0);
    expect(currentRowIndex(rows, 5_000)).toBe(1);
    expect(currentRowIndex(rows, 59_000)).toBe(2);
    expect(currentRowIndex([], 0)).toBe(-1);
  });

  it("finds text regardless of letter case and keeps the original spelling", () => {
    const rows = buildTranscriptRows("original", sourceOf(["用 Docker 部署", "下課"]));
    expect(filterRows(rows, " docker ").map((row) => row.id)).toEqual(["s0"]);
    expect(markMatches("用 Docker 部署", "docker", "hit")).toEqual([
      { text: "用 ", mark: "", was: "" }, { text: "Docker", mark: "hit", was: "" }, { text: " 部署", mark: "", was: "" },
    ]);
  });

  it("marks a repair only while the text is still the repaired one", () => {
    const change = item({ kind: "change", status: "applied" });
    expect(proofreadPieces("今天談正規化", change)).toEqual([
      { text: "今天談", mark: "", was: "" }, { text: "正規化", mark: "fixed", was: "正則化" },
    ]);
    expect(proofreadPieces("今天改談別的", change)).toEqual([{ text: "今天改談別的", mark: "", was: "" }]);
  });

  it("marks the word in doubt, not the same letters inside another word", () => {
    const marked = (text: string, quote: string) => {
      const pieces = proofreadPieces(text, item({ kind: "doubt", quote }));
      expect(pieces.map((piece) => piece.text).join("")).toBe(text);
      return pieces.flatMap((piece, at) => piece.mark === "doubt" ? [`${at}:${piece.text}`] : []);
    };
    expect(marked("The information came form there.", "form")).toEqual(["1:form"]);
    expect(proofreadPieces("The information came form there.", item({ kind: "doubt", quote: "form" }))[0]?.text).toBe("The information came ");
    expect(marked("The information came.", "form")).toEqual(["1:form"]);
    expect(marked("這是歸律", "歸律")).toEqual(["1:歸律"]);
    expect(marked("缺了一個字", "")).toEqual([]);
  });

  it("asks about the whole sentence when no word is singled out", () => {
    expect(questionFor(item({ quote: "", suggestion: "" }))).toBe("這句話聽起來對嗎？");
    expect(questionFor(item({ quote: "正則化", suggestion: "" }))).toBe("「正則化」聽起來對嗎？");
  });

  it("marks a name as it is written, not the ordinary word", () => {
    const marked = (text: string) => proofreadPieces(text, spelledItem).filter((piece) => piece.mark).map((piece) => piece.text);
    expect(marked("Realm's authors open a new realm, pre-REM or RE-M")).toEqual(["Realm", "REM", "RE-M"]);
    expect(marked("Realmé remains")).toEqual([]);
    expect(marked("請REM說明")).toEqual(["REM"]);
  });
});

describe("proofreading wording", () => {
  it("says why it stopped and never rounds an unfinished result up to 100%", () => {
    expect(reportEnding(report())).toBe("第 2 輪之後沒有新的線索，提早停止（上限 7 輪）。");
    expect(reportMinor(0)).toBe("");
    expect(reportMinor(4)).toContain("另有 4 處小疑問");
    expect(reportEnding(report({ stopped: "limit" }))).toContain("最後一輪仍有修正");
    expect(percentLabel(99.9)).toBe("99%");
    expect(roundRows(report()).map((row) => row.sound)).toEqual([60.9, 95, 99.9]);
    expect(reportHeadline(20, 2)).toBe("修正 20 句，還有 2 處等你確認");
    expect(reportListening(report())).toBe("用另一個辨識模型重聽 12 段錄音，共 2 分 47 秒");
    expect(reportListening(report({ clips: 0 }))).toBe("");
    expect(reportTidying(report())).toBe("另外整理了 3 句的標點");
  });

  it("explains a repair and a decision in plain words", () => {
    const edits = [
      { round: 1, from: "a", to: "b", reason: "同音字", heard: false },
      { round: 2, from: "b", to: "c", reason: "同音字", heard: true },
    ];
    expect(changeNote(item({ kind: "change", edits }))).toBe("第 2 輪，重聽錄音後確認：同音字");
    expect(decisionNotice("edit", { changed: 3, remembered: 1 })).toBe("已改寫，共改了 3 句，之後的影片也會用這個寫法");
    expect(decisionNotice("keep", { changed: 0, remembered: 0 })).toBe("已確認，維持原文");
  });
});

describe("correction quality", () => {
  it("defaults to the highest quality and follows a valid site setting", () => {
    expect(defaultCorrectionPasses(null)).toBe(7);
    expect(defaultCorrectionPasses(0)).toBe(0);
    expect(defaultCorrectionPasses(9)).toBe(7);
    expect(correctionChoices(7).map((choice) => choice.value)).toEqual([7, 3, 1, 0]);
    expect(correctionChoices(5).map((choice) => choice.value)).toEqual([7, 5, 3, 1, 0]);
  });
});

describe("proofreading wire format", () => {
  it("drops unusable items instead of failing the report", () => {
    const state = decodeProofreadingState({
      report: null, open: 1, revision: 7,
      items: [{ id: "a", kind: "doubt", status: "open", segment_ids: ["s0"], quote: "字" }, { id: "b", kind: "unknown", status: "open" }, 3],
    });
    expect(state?.items.map((entry) => entry.id)).toEqual(["a"]);
    expect(decodeProofreadingState({ open: 1 })).toBeNull();
  });

  it("sends only the options that were chosen", () => {
    expect(proofreadingDecisionBody({ action: "keep" })).toEqual({ action: "keep" });
    expect(proofreadingDecisionBody({ action: "edit", text: "李坦", everywhere: true, remember: true, baseRevision: 7 }))
      .toEqual({ action: "edit", text: "李坦", everywhere: true, remember: true, base_revision: 7 });
  });
});

it("says how many of the open questions are names", () => {
  expect(reportNames([nameItem, guessedItem, item()])).toBe("等你確認的包含 1 個人名：聽得到讀音，但無法確定是哪幾個字。");
  expect(reportNames([item()])).toBe("");
});
