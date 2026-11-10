/**
 * Answer clipboard flow (W10) — app.ts `copyChatMessage` / `htmlOf`
 * (app.ts:3539-3572, :3591-4028).
 *
 * The plain half round-trips the original Markdown; the rich half is
 * re-serialised from the controlled block model (never read back as markup),
 * so nothing the model wrote can become executable on the way to the
 * clipboard. A browser that refuses rich/plain writes falls back step by step
 * and finally reports manual copying.
 */
import { answerRichHtml, parseAnswerBlocks } from "./askAnswer";

export type AskCopyOutcome = "copied" | "copied-plain" | "denied";

export async function copyAnswerContent(content: string): Promise<AskCopyOutcome> {
  const plain = String(content ?? "");
  // Timestamps flatten to plain text in rich targets (app.ts:4008-4012), so
  // the moment table is irrelevant here.
  const rich = answerRichHtml(parseAnswerBlocks(plain, 0));
  const clipboard = navigator.clipboard;
  const ClipboardItemCtor = (window as Window & { ClipboardItem?: typeof ClipboardItem }).ClipboardItem;
  try {
    if (rich && clipboard?.write && ClipboardItemCtor) {
      await clipboard.write([
        new ClipboardItemCtor({
          "text/plain": new Blob([plain], { type: "text/plain" }),
          "text/html": new Blob([rich], { type: "text/html" }),
        }),
      ]);
    } else if (clipboard?.writeText) {
      await clipboard.writeText(plain);
    } else {
      throw new Error("no clipboard");
    }
    return "copied";
  } catch {
    // A browser that refuses the clipboard, or a target without a rich text
    // editor, still gets the plain text (app.ts:3561-3568).
    try {
      await navigator.clipboard.writeText(plain);
      return "copied-plain";
    } catch {
      return "denied";
    }
  }
}
