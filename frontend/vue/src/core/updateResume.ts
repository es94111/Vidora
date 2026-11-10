/**
 * `vidora:update-resume:v1` resume envelope (計畫 5.6、X27).
 *
 * Semantics are ported from frontend/src/update-notice.ts:
 * - sessionStorage, ~10 minute TTL (RESUME_TTL at update-notice.ts:38),
 * - envelope validation at update-notice.ts:88-104: 64-hex page fingerprint,
 *   non-future createdAt, ≤ 10 players, strict position shape
 *   (validPosition at :75-82), each player's `source` is the 64-hex
 *   fingerprint of its same-origin media identity,
 * - scope verification: the envelope only applies to the exact page identity
 *   and source identity it was captured for — a resume captured for video A
 *   must never be applied to video B (X27), restore matching at :151-153 and
 *   consumption at :163-169.
 */
import { APP_REVISION_PATTERN } from "./dto";
import { isBoolean, isFiniteNumber, isRecord } from "./validate";

export const RESUME_STORAGE_KEY = "vidora:update-resume:v1";
export const RESUME_TTL_MS = 10 * 60 * 1000;
/** update-notice.ts:35 — player DOM ids look like `videoPlayer`, `shareVideo`. */
export const RESUME_PLAYER_ID_PATTERN = /^[A-Za-z][\w-]{0,79}$/;
export const RESUME_MAX_PLAYERS = 10;

export interface ResumePosition {
  /** DOM id of the player element (legacy MediaPosition.id). */
  id: string;
  /** 64-hex fingerprint of the same-origin source identity — never the URL. */
  source: string;
  /** Player position in seconds (`HTMLVideoElement.currentTime` units, kept in the legacy envelope format for rollback compatibility — X35). */
  time: number;
  rate: number;
  paused: boolean;
}

export interface ResumeEnvelope {
  /** 64-hex fingerprint of `window.location.href` at capture time. */
  page: string;
  createdAt: number;
  players: ResumePosition[];
}

/** Legacy validPosition (update-notice.ts:75-82). */
export function isValidResumePosition(value: unknown): value is ResumePosition {
  if (!isRecord(value)) return false;
  return typeof value.id === "string" && RESUME_PLAYER_ID_PATTERN.test(value.id)
    && isFiniteNumber(value.time) && value.time >= 0
    && isFiniteNumber(value.rate) && value.rate >= 0.25 && value.rate <= 4
    && isBoolean(value.paused)
    && typeof value.source === "string" && APP_REVISION_PATTERN.test(value.source);
}

/**
 * Build an envelope for the current page. Returns null when the inputs cannot
 * satisfy the legacy validation (callers then skip persistence entirely).
 */
export function createResumeEnvelope(
  pageHash: string,
  players: readonly ResumePosition[],
  now: number,
): ResumeEnvelope | null {
  if (!APP_REVISION_PATTERN.test(pageHash)) return null;
  if (!Number.isFinite(now) || players.length === 0 || players.length > RESUME_MAX_PLAYERS) return null;
  if (!players.every((item) => isValidResumePosition(item))) return null;
  return { page: pageHash, createdAt: now, players: [...players] };
}

export function encodeResumeEnvelope(envelope: ResumeEnvelope): string {
  return JSON.stringify({ page: envelope.page, createdAt: envelope.createdAt, players: envelope.players });
}

/**
 * Decode + validate a stored envelope against the *current* page identity and
 * age. Anything stale, corrupt, out of scope (page hash mismatch) or malformed
 * returns null so the caller safely starts fresh (X27).
 */
export function decodeResumeEnvelope(
  raw: unknown,
  now: number,
  pageHash: string,
  ttlMs: number = RESUME_TTL_MS,
): ResumeEnvelope | null {
  if (typeof raw !== "string" || !APP_REVISION_PATTERN.test(pageHash)) return null;
  let value: unknown;
  try {
    value = JSON.parse(raw) as unknown;
  } catch {
    return null;
  }
  if (!isRecord(value)) return null;
  const page = value.page;
  const createdAt = value.createdAt;
  const players = value.players;
  if (typeof page !== "string" || !APP_REVISION_PATTERN.test(page)) return null;
  if (!isFiniteNumber(createdAt)) return null;
  const age = now - createdAt;
  if (age < 0 || age > ttlMs) return null;
  if (!Array.isArray(players) || players.length > RESUME_MAX_PLAYERS) return null;
  if (!players.every((item) => isValidResumePosition(item))) return null;
  if (page !== pageHash) return null;
  return { page, createdAt, players: players as ResumePosition[] };
}

/** Legacy restore matching (update-notice.ts:151-153): id + hashed source. */
export function findResumePosition(
  envelope: ResumeEnvelope | null,
  playerId: string,
  sourceHash: string,
): ResumePosition | null {
  if (!envelope) return null;
  return envelope.players.find((item) => item.id === playerId && item.source === sourceHash) ?? null;
}

/**
 * Consume a stored position (legacy removes it after restore so a second
 * player on the page does not re-apply it — update-notice.ts:163-169).
 */
export function consumeResumePosition(
  envelope: ResumeEnvelope | null,
  playerId: string,
  sourceHash: string,
): { position: ResumePosition | null; remaining: ResumePosition[] } {
  if (!envelope) return { position: null, remaining: [] };
  const position = findResumePosition(envelope, playerId, sourceHash);
  const remaining = envelope.players.filter((item) => item !== position);
  return { position, remaining };
}

/**
 * Restore clamp (update-notice.ts:155): never seek to the very end.
 * Both arguments are player seconds (`currentTime`/`duration` units).
 */
export function clampResumeTime(timeSeconds: number, durationSeconds: number): number {
  const duration = Number.isFinite(durationSeconds) && durationSeconds > 0 ? durationSeconds : 0;
  return Math.min(timeSeconds, Math.max(0, duration - 0.1));
}

/**
 * Minimal crypto surface for fingerprinting (structural so tests can inject a
 * deterministic double).
 */
export interface SourceHasher {
  digest(algorithm: string, data: BufferSource): Promise<ArrayBuffer>;
}

/**
 * SHA-256 hex fingerprint of a source identity (legacy fingerprint() at
 * update-notice.ts:68-75): the raw URL never reaches storage — only this hash.
 * Returns "" when crypto is unavailable, which callers treat as "no resume".
 */
export async function fingerprintSource(value: string, subtle?: SourceHasher | null): Promise<string> {
  const cryptoImpl: SourceHasher | undefined = subtle
    ?? (typeof globalThis.crypto !== "undefined" ? globalThis.crypto.subtle : undefined);
  if (!value || !cryptoImpl) return "";
  try {
    const digest = await cryptoImpl.digest("SHA-256", new TextEncoder().encode(value));
    return Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, "0")).join("");
  } catch {
    return "";
  }
}
