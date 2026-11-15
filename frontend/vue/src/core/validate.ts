/**
 * Primitive runtime guards for external data (計畫 5.3).
 *
 * Every API/storage payload starts as `unknown` and is narrowed through these
 * checks; `as T` must never replace them. Field semantics are never converted
 * here: millisecond timestamps stay milliseconds and server counters keep
 * their units (1.4.4).
 */

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function isFiniteNumber(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value);
}

export function isString(value: unknown): value is string {
  return typeof value === "string";
}

export function isBoolean(value: unknown): value is boolean {
  return typeof value === "boolean";
}

/** Read a string with an explicit fallback for wrong-typed values. */
export function readString(value: unknown, fallback = ""): string {
  return isString(value) ? value : fallback;
}

/** Read an optional string field; wrong types collapse to `null`. */
export function readOptionalString(value: unknown): string | null {
  return isString(value) ? value : null;
}

/** Required non-empty string (identifiers such as upload IDs, revisions). */
export function readNonEmptyString(value: unknown): string | null {
  return isString(value) && value.length > 0 ? value : null;
}

export function readBoolean(value: unknown, fallback = false): boolean {
  return isBoolean(value) ? value : fallback;
}

/**
 * Millisecond count (duration_ms, last_played_ms, …). The numeric value keeps
 * its ms semantics — only validity is checked. Negative or non-finite values
 * fall back (default 0, matching the legacy formatters' behaviour).
 */
export function readMillis(value: unknown, fallback = 0): number {
  return isFiniteNumber(value) && value >= 0 ? value : fallback;
}

/** Finite number preserving `null` as "unknown" (X28: null ≠ 0). */
export function readFiniteNumber(value: unknown, fallback: number | null = null): number | null {
  return isFiniteNumber(value) ? value : fallback;
}

/** Non-negative integer counter (progress, attempt, segment_count, …). */
export function readCount(value: unknown, fallback = 0): number {
  return isFiniteNumber(value) && value >= 0 ? Math.floor(value) : fallback;
}

/**
 * Optimistic-lock revision token: a non-negative integer, never coerced. A
 * float, a string or a negative refuses to `null` — these fields guard lost
 * updates (`chapters.Revision` / `vidora.chapters.revision` semantics).
 */
export function readRevision(value: unknown): number | null {
  return isFiniteNumber(value) && Number.isInteger(value) && value >= 0 ? value : null;
}

export function readStringList(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((item): item is string => isString(item)) : [];
}
