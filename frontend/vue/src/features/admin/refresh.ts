/**
 * Admin refresh policy (M09, X23).
 *
 * Preference: `vidora.admin-auto-refresh` keeps the legacy interval-picker
 * semantics (admin.ts:833-845) — one of 0/15/30/60/300 seconds, default 30,
 * a missing or corrupt value falls back to 30. Nothing else is persisted
 * (X16: the whitelist never grows into a whole admin store).
 *
 * Protection: `isAutoRefreshBlocked` reproduces admin.ts:1226-1247
 * `autoRefreshBlocked` verbatim — an open editor, a confirmation dialog,
 * an in-flight operation, an unsaved form/filter input, a background tab,
 * a running backup or a busy update already polling all make one tick skip
 * instead of overwriting what the admin is typing. Manual 重新整理 keeps its
 * legacy retention-discard prompt (shell-side).
 */
import { safeGet, safeSet, windowStorage, type KeyValueStore } from "../../core/storage";

export const AUTO_REFRESH_KEY = "vidora.admin-auto-refresh";
export const AUTO_REFRESH_SECONDS: readonly number[] = [0, 15, 30, 60, 300];
export const DEFAULT_AUTO_REFRESH_SECONDS = 30;

/** admin.ts:836-845 storedAutoRefreshSeconds (bad/unknown → 30 秒). */
export function readAutoRefreshSeconds(storage?: KeyValueStore | null): number {
  const store = storage !== undefined ? storage : windowStorage("local");
  const stored = safeGet(store, AUTO_REFRESH_KEY);
  const seconds = Number(stored);
  return stored !== null && AUTO_REFRESH_SECONDS.includes(seconds) ? seconds : DEFAULT_AUTO_REFRESH_SECONDS;
}

/** Persisting keeps only the interval choice (admin.ts:3470-3475). */
export function writeAutoRefreshSeconds(seconds: number, storage?: KeyValueStore | null): boolean {
  const chosen = AUTO_REFRESH_SECONDS.includes(seconds) ? seconds : DEFAULT_AUTO_REFRESH_SECONDS;
  const store = storage !== undefined ? storage : windowStorage("local");
  return safeSet(store, AUTO_REFRESH_KEY, String(chosen));
}

export interface AutoRefreshBlockState {
  /** Editor dialog open (any section's editor). */
  editorOpen: boolean;
  editorBusy: boolean;
  /** Confirmation dialog waiting for a verdict. */
  confirmOpen: boolean;
  /** In-flight runAction keys (pending operations). */
  pendingCount: number;
  /** Unsaved settings form (e.g. retention) or a running save. */
  formDirty: boolean;
  formBusy: boolean;
  /** document.hidden — a background tab never refreshes (M09 背景分頁略過). */
  hidden: boolean;
  /** A section load is already in flight. */
  loadInFlight: boolean;
  /** An update poll loop or running backup already reloads on its own. */
  updatePolling: boolean;
  backupRunning: boolean;
  /** Inline form/filter fields whose current values differ from the last render. */
  inlineFormsDirty: boolean;
  /** Focus sits inside a form control in the page content. */
  focusInFormControl: boolean;
}

/**
 * admin.ts:1226-1247 autoRefreshBlocked — one predicate per skip rule, so a
 * state change can be tested directly (X23 requires tests per rule).
 */
export function isAutoRefreshBlocked(state: AutoRefreshBlockState): boolean {
  if (state.editorOpen || state.editorBusy || state.confirmOpen || state.pendingCount > 0
    || state.formDirty || state.formBusy || state.hidden) return true;
  // A load is already in flight; the next tick after it settles will refresh.
  if (state.loadInFlight) return true;
  // Busy updates and running backups already poll on their own and survive restarts.
  if (state.updatePolling || state.backupRunning) return true;
  if (state.inlineFormsDirty) return true;
  return state.focusInFormControl;
}

/**
 * admin.ts:1249-1257 inline form baselines — after each successful render the
 * submitted values are remembered; any later difference is unsaved input that
 * must not be overwritten. Password values are never captured, only whether
 * they carry an entry (X16).
 */
export interface InlineFieldSnapshot {
  value: string;
  checked: boolean;
  isPassword: boolean;
}

export function inlineFieldState(
  value: string,
  checked: boolean,
  isPassword: boolean,
): string {
  const shown = isPassword ? Boolean(value) : value;
  return JSON.stringify([shown, checked]) ?? "";
}

export interface InlineDirtyEntry {
  state: string;
  baseline: string | undefined;
}

/**
 * Returns the new baseline map and whether any field carries unsaved input.
 * A field added after the last render (lazy panels) starts clean at first
 * sight (admin.ts:1258-1268).
 */
export function computeInlineDirty(
  entries: InlineDirtyEntry[],
): { dirty: boolean; baselines: string[] } {
  let dirty = false;
  const baselines: string[] = [];
  for (const entry of entries) {
    if (entry.baseline === undefined) {
      baselines.push(entry.state);
      continue;
    }
    if (entry.baseline !== entry.state) dirty = true;
    baselines.push(entry.baseline);
  }
  return { dirty, baselines };
}
