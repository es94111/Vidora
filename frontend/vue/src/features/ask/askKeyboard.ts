/**
 * Ask question-field keyboard rules (W10, G20/Q08) — the pure half of the
 * app.ts `#questionInput` keydown handler (app.ts:6435-6464).
 *
 * While a Chinese input method is composing, every key belongs to it: the
 * arrow keys move the caret inside the composition, and Enter confirms the
 * candidate, so none of them may reach the panel (app.ts:6437-6440).
 */

/** app.ts:6439 — `event.isComposing || event.keyCode === 229`. */
export function isImeComposing(event: KeyboardEvent): boolean {
  return event.isComposing || event.keyCode === 229;
}

/**
 * Whether an arrow key may walk through the question history (app.ts:3824-3838
 * `caretCanMove`): a multi-line question keeps its arrows for the caret unless
 * the caret sits on the first line.
 */
export function caretCanMove(input: HTMLTextAreaElement): boolean {
  const text = String(input?.value ?? "");
  if (!text.includes("\n")) return true;
  const caret = Number.isInteger(input.selectionStart) ? input.selectionStart : text.length;
  const before = text.slice(0, caret);
  const lines = before.split("\n");
  return lines.length <= 1;
}
