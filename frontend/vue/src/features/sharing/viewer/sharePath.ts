/**
 * Share URL/identity helpers (share.ts:227-229, :570-575, :2537 + history.ts
 * safeSharePath semantics).
 *
 * - `parseShareBase` keeps the legacy page pattern `/s/<token>/?` verbatim:
 *   the token charset is `[A-Za-z0-9_-]+`, a trailing slash is optional at
 *   this layer (Go normalises the no-trailing-slash entry already, S03) and
 *   anything else yields "" so the page reports 分享連結無效 without a router
 *   swallowing the route (S03/X08).
 * - `protectedShareUrl` is share.ts `protectedUrl`: every media/board URL the
 *   payload carries must resolve to this share's own base, same-origin, with
 *   no query and no fragment — otherwise the URL is refused (never fetched).
 * - `readResumeVideoId` keeps the `?resume=<id>` deep link semantics; the
 *   value only acts when the folder listing contains that id (share.ts:1243).
 */

/** share.ts:227 — `/^\/s\/([A-Za-z0-9_-]+)\/?$/`. */
export const SHARE_PAGE_PATH_PATTERN = /^\/s\/([A-Za-z0-9_-]+)\/?$/;

/** `/s/<token>/` for a well-shaped page path; "" when the path is not a share page. */
export function parseShareBase(pathname: string): string {
  const match = SHARE_PAGE_PATH_PATTERN.exec(pathname);
  return match ? `/s/${match[1]}/` : "";
}

/**
 * share.ts:570-575 `protectedUrl` verbatim (throws the legacy message). The
 * returned value is the resolved absolute URL.
 */
export function protectedShareUrl(base: string, value: string | null | undefined, origin: string): string {
  if (typeof value !== "string" || !value) throw new Error("分享媒體網址無效。");
  const url = new URL(value, origin);
  if (url.origin !== origin || !url.pathname.startsWith(base) || url.search || url.hash) {
    throw new Error("分享媒體網址無效。");
  }
  return url.href;
}

/** Same validation without throwing (for capability gating on optional URLs). */
export function isProtectedShareUrl(base: string, value: string | null | undefined, origin: string): boolean {
  try {
    protectedShareUrl(base, value, origin);
    return true;
  } catch {
    return false;
  }
}

/**
 * share.ts:2537 `?resume=` — consumed once per page load and only for a video
 * the folder listing actually contains (share.ts:1243-1245); history links
 * are built under safeSharePath's `[A-Za-z0-9-]+` rule (history.ts:31).
 */
export function readResumeVideoId(search: string): string | null {
  return new URLSearchParams(search).get("resume");
}

/** update-notice.ts:307 — the folder-video selector shape `[A-Za-z0-9-]{1,80}`. */
export const SHARE_RESUME_VIDEO_PATTERN = /^[A-Za-z0-9-]{1,80}$/;

/**
 * update-notice.ts:299-311 refresh() — the folder-share `?resume=<id>`
 * rewrite target, as the exact single-parameter shape history.ts safeSharePath
 * accepts (`/s/<token>/?resume=<id>`, id `[A-Za-z0-9-]+`). Returns "" when the
 * page or the selected video cannot carry one (single-video shares never
 * rewrite — their media lives outside `/videos/<id>/`).
 */
export function shareResumeHref(pathname: string, resumeVideoId: string | null | undefined): string {
  if (!SHARE_PAGE_PATH_PATTERN.test(pathname)) return "";
  if (!resumeVideoId || !SHARE_RESUME_VIDEO_PATTERN.test(resumeVideoId)) return "";
  return `${pathname}?resume=${encodeURIComponent(resumeVideoId)}`;
}

/** share.ts:2253 — `?google=` outcome token for the unlock form. */
export function readGoogleOutcome(search: string): string | null {
  return new URLSearchParams(search).get("google");
}
