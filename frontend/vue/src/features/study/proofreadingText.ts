/**
 * 校正報告與確認流程的用字（純函式）。
 *
 * 報告的數字全部來自伺服器；這裡只把它們說成一般人看得懂的句子。
 */
import type { ProofreadingAction, ProofreadingItemInfo, ProofreadingReportInfo } from "../../api/proofreading";
import { spokenLength } from "./transcript";

/** 確認卡片上方的問句。 */
export function questionFor(item: ProofreadingItemInfo): string {
  if (item.guess) return "講者說的是哪一個詞？";
  if (item.spellings.length > 0) return "這個名字哪一種寫法才對？";
  if (item.kind === "name") return `「${item.quote}」這個名字寫對了嗎？`;
  if (item.suggestion) return "這裡要改成建議的寫法嗎？";
  return item.quote ? `「${item.quote}」聽起來對嗎？` : "這句話聽起來對嗎？";
}

/** 做完一個決定後的一句話，讓人知道實際改了多少。 */
export function decisionNotice(
  action: ProofreadingAction,
  result: { changed: number; remembered: number },
): string {
  if (action === "keep" && result.changed === 0) return "已確認，維持原文";
  const scope = result.changed > 1 ? `，共改了 ${result.changed} 句` : "";
  const lasting = result.remembered > 0 ? "，之後的影片也會用這個寫法" : "";
  if (action === "revert") return `已改回原文${scope}`;
  const done = action === "accept" ? "已採用建議" : action === "keep" ? "已統一寫法" : "已改寫";
  return `${done}${scope}${lasting}`;
}

/** 改好的句子，報告裡一句一列；使用者改回原文的不算。 */
export function repairedCount(changes: readonly ProofreadingItemInfo[]): number {
  return changes.filter((item) => item.status === "applied" || item.status === "edited").length;
}

/** 報告最上面的一句話。 */
export function reportHeadline(repaired: number, waiting: number): string {
  const done = repaired > 0 ? `修正 ${repaired} 句` : "沒有需要修正的字";
  return waiting > 0 ? `${done}，還有 ${waiting} 處等你確認` : done;
}

/** 為什麼停在這一輪。 */
export function reportEnding(report: ProofreadingReportInfo): string {
  const rounds = report.rounds.length;
  if (rounds === 0) return "";
  if (report.stopped === "limit") return `做滿 ${rounds} 輪，最後一輪仍有修正，可以再校正一次。`;
  return rounds < report.limit
    ? `第 ${rounds} 輪之後沒有新的線索，提早停止（上限 ${report.limit} 輪）。`
    : `第 ${rounds} 輪之後沒有新的線索。`;
}

/** 沒有拿去問人的疑問也要交代，不然會以為漏掉了。 */
export function reportMinor(count: number): string {
  return count > 0 ? `另有 ${count} 處小疑問沒有其他證據，先保留目前的寫法。` : "";
}

/** 重聽錄音的範圍；沒有重聽時為空。 */
export function reportListening(report: ProofreadingReportInfo): string {
  if (report.clips === 0) return "";
  const who = report.independent ? "用另一個辨識模型重聽" : "重聽";
  return `${who} ${report.clips} 段錄音，共 ${spokenLength(report.heardMs)}`;
}

/** 報告的「存疑」是每一輪的字詞；人名另外請人確認，不說清楚會覺得數字對不上。 */
export function reportNames(waiting: readonly ProofreadingItemInfo[]): string {
  const names = waiting.filter((item) => item.kind === "name" && !item.guess).length;
  return names > 0 ? `等你確認的包含 ${names} 個人名：聽得到讀音，但無法確定是哪幾個字。` : "";
}

/** 只動標點的段落另外說，不算進「修正」。 */
export function reportTidying(report: ProofreadingReportInfo): string {
  const tidied = report.rounds.reduce((total, round) => total + round.tidied, 0);
  return tidied > 0 ? `另外整理了 ${tidied} 句的標點` : "";
}

export interface RoundRow {
  key: number;
  label: string;
  /** 沒有問題的句子佔全片多少，0–100。 */
  sound: number;
  fixed: number | null;
  doubts: number | null;
}

/** 每一輪一列，第一列是校正前的原始稿。 */
export function roundRows(report: ProofreadingReportInfo): RoundRow[] {
  return [
    { key: 0, label: "校正前", sound: report.startSound, fixed: null, doubts: null },
    ...report.rounds.map((round) => ({
      key: round.round,
      label: `第 ${round.round} 輪`,
      sound: round.sound,
      fixed: round.fixed,
      doubts: round.doubts,
    })),
  ];
}

/** 無條件捨去：還有一句存疑時，不能寫成 100%。 */
export function percentLabel(value: number): string {
  return `${Math.floor(value)}%`;
}

/** 一處修正的說明：第幾輪、有沒有重聽、理由。 */
export function changeNote(item: ProofreadingItemInfo): string {
  const last = item.edits[item.edits.length - 1];
  if (!last) return item.reason;
  const reasons = [...new Set(item.edits.map((edit) => edit.reason.trim()).filter(Boolean))].join("；");
  const heard = item.edits.some((edit) => edit.heard) ? "，重聽錄音後確認" : "";
  return `第 ${last.round} 輪${heard}${reasons ? `：${reasons}` : ""}`;
}
