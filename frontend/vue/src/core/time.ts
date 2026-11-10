/**
 * Pure time helpers (ms / UTC contract preserved, 1.4.4; 輸入顯示與送出轉換
 * 各做一次 — X18).
 *
 * Semantics are ported 1:1 from the legacy timezone controller
 * (frontend/src/timezone.ts): two supported zones with the same fixed offsets
 * (Asia/Taipei = UTC+8, UTC = 0), the same tolerant timestamp parsing, the
 * same zh-TW display format and the same datetime-local input round-trip.
 * `formatRelativeDate` is ported from frontend/src/app.ts:968-981.
 */

export type TimezoneId = "Asia/Taipei" | "UTC";

export const TIMEZONE_IDS: readonly TimezoneId[] = ["Asia/Taipei", "UTC"];

export interface TimeFormatOptions {
  empty?: string;
  zone?: TimezoneId;
  dateOnly?: boolean;
  withZone?: boolean;
}

/** Legacy timezone.ts label(): "UTC" stays "UTC", everything else 台灣時間. */
export function timezoneLabel(zone: TimezoneId): string {
  return zone === "UTC" ? "UTC" : "台灣時間";
}

/**
 * Fixed display offset in minutes (legacy timezone.ts offset()).
 * Display formatting below uses Intl with an explicit zone; input conversion
 * uses this fixed offset exactly like the legacy code (Taipei has no DST and
 * the legacy contract treats it as UTC+8).
 */
export function timezoneOffsetMinutes(zone: TimezoneId): number {
  return zone === "UTC" ? 0 : 480;
}

export function normalizeTimezone(value: unknown): TimezoneId | null {
  return value === "Asia/Taipei" || value === "UTC" ? value : null;
}

/**
 * Tolerant timestamp parsing (legacy timezone.ts parse()): Date instances are
 * validated, strings accept a space separator and naive date-times are read as
 * UTC ("Z" appended once — never double-converted).
 */
export function parseTimestamp(value: unknown): Date | null {
  if (value === null || value === undefined || value === "") return null;
  if (value instanceof Date) return Number.isFinite(value.getTime()) ? value : null;
  let raw = String(value).trim().replace(" ", "T");
  if (/^\d{4}-\d{2}-\d{2}T/.test(raw) && !/(Z|[+-]\d{2}:?\d{2})$/i.test(raw)) raw += "Z";
  const result = new Date(raw);
  return Number.isFinite(result.getTime()) ? result : null;
}

/** zh-TW display format in the chosen zone (legacy timezone.ts format()). */
export function formatTimestamp(value: unknown, options: TimeFormatOptions = {}): string {
  const date = parseTimestamp(value);
  if (!date) return options.empty ?? "—";
  const timeZone = options.zone ?? "Asia/Taipei";
  const fields: Intl.DateTimeFormatOptions = {
    timeZone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  };
  if (!options.dateOnly) Object.assign(fields, { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" });
  return new Intl.DateTimeFormat("zh-TW", fields).format(date).replace(/\s/g, " ")
    + (options.withZone ? ` ${timeZone === "UTC" ? "UTC" : "UTC+8"}` : "");
}

/**
 * UTC instant → `datetime-local` display value in the chosen zone. The offset
 * is applied exactly once (legacy timezone.ts localInput()).
 */
export function toInputValue(value: unknown, zone: TimezoneId = "Asia/Taipei"): string {
  const date = parseTimestamp(value);
  if (!date) return "";
  return new Date(date.getTime() + timezoneOffsetMinutes(zone) * 60000).toISOString().slice(0, 19);
}

/**
 * `datetime-local` display value → UTC ISO string. The offset is subtracted
 * exactly once (legacy timezone.ts fromLocal(), including its two error
 * messages which existing flows surface verbatim).
 */
export function fromInputValue(value: string, zone: TimezoneId = "Asia/Taipei"): string | null {
  if (!value) return null;
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2})?$/.test(value)) throw new Error("日期時間格式不正確。");
  const raw = value.length === 16 ? `${value}:00` : value;
  const date = parseTimestamp(`${raw}Z`);
  if (!date || date.toISOString().slice(0, 19) !== raw) throw new Error("日期時間無效。");
  return new Date(date.getTime() - timezoneOffsetMinutes(zone) * 60000).toISOString();
}

/** Daily "HH:MM" schedule shift between display zone and UTC (legacy daily()). */
export function shiftDailyTime(value: string, toUTC = false, zone: TimezoneId = "Asia/Taipei"): string {
  if (!/^(?:[01]\d|2[0-3]):[0-5]\d$/.test(value)) return "";
  const [hour, minute] = value.split(":").map(Number);
  const total = (hour * 60 + minute + (toUTC ? -1 : 1) * timezoneOffsetMinutes(zone) + 1440) % 1440;
  return `${String(Math.floor(total / 60)).padStart(2, "0")}:${String(total % 60).padStart(2, "0")}`;
}

/** Relative label used by list rows (legacy app.ts formatRelativeDate). */
export function formatRelativeDate(
  value: unknown,
  now: number = Date.now(),
  zone: TimezoneId = "Asia/Taipei",
): string {
  const then = parseTimestamp(value);
  if (!then || Number.isNaN(then.getTime())) return "";
  const minutes = Math.round((now - then.getTime()) / 60000);
  if (minutes < 1) return "剛剛";
  if (minutes < 60) return `${minutes} 分鐘前`;
  const hours = Math.round(minutes / 60);
  if (hours < 24) return `${hours} 小時前`;
  const days = Math.round(hours / 24);
  if (days < 30) return `${days} 天前`;
  return formatTimestamp(then, { dateOnly: true, zone });
}
