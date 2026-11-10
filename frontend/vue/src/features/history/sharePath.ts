/**
 * Share link sanitizer for personal watch history (history.ts safeSharePath,
 * 42-52) — ported 1:1 so only strictly shaped same-origin share links render.
 *
 * A history row is shown only when `path` is a string URL that: stays on this
 * origin, carries no fragment, has exactly one query parameter (`resume`),
 * whose value matches `[A-Za-z0-9-]+`, and whose path is `/s/<token>/`. The
 * returned href re-encodes only the resume value, exactly like the legacy
 * helper.
 */

export function safeSharePath(origin: string, value: unknown): string {
  if (typeof value !== "string") return "";
  try {
    const url = new URL(value, origin);
    if (url.origin !== origin || url.hash || url.searchParams.size !== 1 ||
        !/^[A-Za-z0-9-]+$/.test(url.searchParams.get("resume") || "") ||
        !/^\/s\/[A-Za-z0-9_-]+\/$/.test(url.pathname)) return "";
    return `${url.pathname}?resume=${encodeURIComponent(url.searchParams.get("resume")!)}`;
  } catch {
    return "";
  }
}
