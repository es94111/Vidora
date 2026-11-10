/**
 * Legacy `#video=<id>` deep-link compatibility (home.ts 語意, P3-2).
 *
 * Keep previously shared private-video links working after the workspace
 * move: a canonical `#video=<uuid>` hash on the home page redirects to
 * `/workspace` with the hash appended **verbatim** (URL encoding survives the
 * move because nothing is re-encoded), via `location.replace` so refresh and
 * the back/forward buttons never bounce through the redirecting page again.
 * Anything else (no hash, partial IDs, extra parameters, percent-encoded
 * separators) leaves the home page exactly where it is.
 */

export interface RedirectTarget {
  readonly hash: string;
  replace(url: string): void;
}

/** home.ts:4 — the hash must be exactly `#video=<canonical 8-4-4-4-12 hex>`. */
export const VIDEO_HASH_PATTERN =
  /^#video=[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/;

/** Returns the workspace redirect target, or null when the hash is not a legacy video link. */
export function legacyVideoRedirectTarget(hash: string): string | null {
  return VIDEO_HASH_PATTERN.test(hash) ? `/workspace${hash}` : null;
}

/** home.ts:3-7 — applies the redirect once; true when navigation started. */
export function applyLegacyVideoRedirect(location: RedirectTarget): boolean {
  const target = legacyVideoRedirectTarget(location.hash);
  if (target === null) return false;
  location.replace(target);
  return true;
}
