/**
 * `/api/user/history` payload guards (history.ts HistoryResult, 19-23).
 *
 * External JSON stays `unknown`; entries keep their raw `path`, `label`, and
 * `updated_at` values because the legacy guards validate them at use time
 * (safeSharePath / VidoraTime.format) without converting units or formats.
 */
import { isRecord, readOptionalString } from "../../core/validate";

export interface HistoryEntrySource {
  path: unknown;
  label: unknown;
  updatedAt: unknown;
}

export interface HistoryResultInfo {
  items: HistoryEntrySource[];
  /** Legacy `result.error` (history.ts:86). */
  error: string | null;
}

export function decodeHistoryEntry(value: unknown): HistoryEntrySource | null {
  if (!isRecord(value)) return null;
  return { path: value.path, label: value.label, updatedAt: value.updated_at };
}

export function decodeHistoryResult(value: unknown): HistoryResultInfo {
  const record = isRecord(value) ? value : {};
  const rawItems = Array.isArray(record.items) ? record.items : [];
  return {
    items: rawItems
      .map(decodeHistoryEntry)
      .filter((item): item is HistoryEntrySource => item !== null),
    error: readOptionalString(record.error),
  };
}
