/**
 * Share playback-position tracker (share.ts:507-607: playbackCompleted,
 * restoreProgress, saveProgress, queueProgress).
 *
 * Semantics verbatim from the legacy guest page:
 * - 「看完」 reuses the resume rule: a position within the final 1.5 s is the
 *   end of the video, never a restore target (share.ts:511-515).
 * - Restore order is the update-resume envelope first (X27 page/source
 *   verification inside core/playerResume + the update-notice service), then
 *   this share's saved position — and only while the captured context is
 *   still the live one (X10: a late response must not move another source).
 * - Saves are gated on a completed restore (`progressReady`) so an early
 *   `timeupdate` can never overwrite the stored spot (share.ts:581), debounced
 *   4 s / immediate on pause·seek·end, with a keepalive flush on pagehide.
 */
import {
  clampSourceSwitchPosition,
  planResumeRestore,
} from "../../../core/playerResume";
import {
  fingerprintSource,
  isValidResumePosition,
  type ResumePosition,
  type SourceHasher,
} from "../../../core/updateResume";

/** share.ts:512-515 `playbackCompleted`. */
export function playbackCompleted(positionMs: number, durationMs: number): boolean {
  return Number.isSafeInteger(positionMs) && positionMs > 0 && Number.isSafeInteger(durationMs)
    && durationMs > 0 && positionMs >= durationMs - 1500;
}

/** One live viewing context: generation + endpoint + video identity (X10). */
export interface ShareProgressContext {
  generation: number;
  /** Progress endpoint action (`progress` or `videos/<id>/progress`). */
  action: string;
  /** Video key the position belongs to (list display). */
  videoKey: string;
  /** Media identity anchor for the X27 source fingerprint. */
  mediaIdentity: string;
}

export function sameProgressContext(a: ShareProgressContext | null, b: ShareProgressContext | null): boolean {
  return Boolean(
    a && b && a.generation === b.generation && a.action === b.action
      && a.videoKey === b.videoKey && a.mediaIdentity === b.mediaIdentity,
  );
}

/** X27 envelope seam: fetch (without consuming) + consume-after-apply. */
export interface ResumeEnvelopeSeam {
  restorePosition(playerId: string, sourceHash: string): Promise<ResumePosition | null>;
  consumeResume(playerId: string, sourceHash: string): Promise<void>;
}

export interface ShareProgressDeps {
  /** GET progress (share.ts:548) for the tracker's live context. */
  loadPosition(): Promise<number | null>;
  /** POST progress (share.ts:592-605); keepalive for the pagehide flush. */
  savePosition(positionMs: number, keepalive: boolean): void;
  resume: ResumeEnvelopeSeam | null;
  playerId: string;
  player(): HTMLVideoElement | null;
  /** Live context, or null while nothing is selected. */
  context(): ShareProgressContext | null;
  /** noteProgress (share.ts:516-520) → list display. */
  onPosition(videoKey: string, positionMs: number): void;
  /** Crypto seam for the X27 source fingerprint (default: webcrypto). */
  subtle?: SourceHasher | null;
}

export interface ShareProgressTracker {
  /** restoreProgress (share.ts:542-573) — starts the GET + restore chain. */
  beginRestore(): void;
  /** queueProgress (share.ts:607-623). */
  queue(immediate?: boolean): void;
  /** pagehide keepalive flush (share.ts:2296). */
  flushKeepalive(): void;
  /** clearMedia's progress half (share.ts:390-394). */
  reset(): void;
  /** X27 entry point wired to the player's `resume` fallback path (test seam). */
  envelopeRestore(): Promise<boolean>;
  /** update-notice.ts:312-318 — the pre-reload capture of the live player:
   * `{ id, hashed source, time, rate, paused }` for the resume envelope. */
  captureResumePosition(): Promise<ResumePosition | null>;
  ready(): boolean;
}

export function createShareProgressTracker(deps: ShareProgressDeps): ShareProgressTracker {
  let progressReady = false;
  let saveTimer: ReturnType<typeof setTimeout> | null = null;
  let pendingRestore: (() => Promise<void>) | null = null;
  let pendingPlayer: HTMLVideoElement | null = null;

  function clearRestoreListener(): void {
    if (pendingRestore && pendingPlayer) {
      pendingPlayer.removeEventListener("loadedmetadata", pendingRestore);
    }
    pendingRestore = null;
    pendingPlayer = null;
  }

  /** share.ts:522-525 `progressContextCurrent` (identity instead of `src`). */
  function current(captured: ShareProgressContext | null): boolean {
    return sameProgressContext(captured, deps.context()) && captured !== null;
  }

  /**
   * X27 resume envelope restore (share.ts:567 `restorePlayer` ported on the
   * typed seams): the stored position is applied only after core/playerResume
   * re-verifies player id + hashed source identity + validity, and the entry
   * is consumed only after the seek actually applied.
   */
  async function restoreFromEnvelope(captured: ShareProgressContext | null): Promise<boolean> {
    const seam = deps.resume;
    const player = deps.player();
    if (!seam || !player || !captured) return false;
    const identity = captured.mediaIdentity;
    if (!identity) return false;
    const sourceHash = await fingerprintSource(identity, deps.subtle ?? undefined);
    if (!sourceHash) return false;
    const position = await seam.restorePosition(deps.playerId, sourceHash);
    if (!current(captured)) return false;
    const duration = Number(player.duration);
    const plan = planResumeRestore(position, deps.playerId, sourceHash, duration);
    if (!plan) return false;
    player.currentTime = plan.timeSeconds;
    player.playbackRate = plan.rate;
    if (plan.paused) player.pause();
    else player.play().catch(() => undefined);
    await seam.consumeResume(deps.playerId, sourceHash);
    return true;
  }

  function envelopeRestore(): Promise<boolean> {
    return restoreFromEnvelope(deps.context());
  }

  /**
   * update-notice.ts:298-318 refresh() capture body — read the live player
   * ({time, rate, paused}) and hash the context's media identity exactly like
   * `restoreFromEnvelope`, so a captured entry always restores back (X27).
   * Anything legacy `snapshot`/`validPosition` would skip returns null.
   */
  async function captureResumePosition(): Promise<ResumePosition | null> {
    const captured = deps.context();
    const player = deps.player();
    if (!captured || !captured.mediaIdentity || !player) return null;
    if (player.readyState < 1 || !Number.isFinite(player.currentTime)) return null;
    const sourceHash = await fingerprintSource(captured.mediaIdentity, deps.subtle ?? undefined);
    if (!sourceHash) return null;
    const position: ResumePosition = {
      id: deps.playerId,
      source: sourceHash,
      time: Math.max(0, player.currentTime),
      rate: player.playbackRate,
      paused: player.paused,
    };
    return isValidResumePosition(position) ? position : null;
  }

  /** share.ts:542-573 `restoreProgress`. */
  function beginRestore(): void {
    progressReady = false;
    const captured = deps.context();
    if (!captured) return;
    void (async (): Promise<void> => {
      let position: number | null = null;
      try {
        position = await deps.loadPosition();
      } catch {
        if (current(captured)) progressReady = true;
        return;
      }
      if (!current(captured)) return;
      if (Number.isSafeInteger(position) && (position ?? 0) > 0) {
        deps.onPosition(captured.videoKey, position ?? 0);
      }
      const restore = async (): Promise<void> => {
        if (pendingRestore === restore) clearRestoreListener();
        if (!current(captured)) return;
        const player = deps.player();
        if (!player) return;
        const updateRestored = await restoreFromEnvelope(captured);
        if (!current(captured)) return;
        const saved = Number(position) || 0;
        if (!updateRestored && Number.isSafeInteger(saved) && saved > 0
          && Number.isFinite(player.duration) && player.duration > 0
          && saved < Math.max(0, player.duration * 1000 - 1500)) {
          player.currentTime = Math.min(saved / 1000, Math.max(0, player.duration - 0.25));
        }
        progressReady = true;
      };
      const player = deps.player();
      if (!player) {
        progressReady = true;
        return;
      }
      if (player.readyState >= 1) {
        await restore();
        return;
      }
      clearRestoreListener();
      pendingRestore = restore;
      pendingPlayer = player;
      player.addEventListener("loadedmetadata", restore, { once: true });
    })();
  }

  /** share.ts:575-605 `saveProgress` + `queueProgress`. */
  function save(captured: ShareProgressContext, keepalive: boolean): void {
    if (!current(captured)) return;
    const player = deps.player();
    if (!player || !progressReady || player.seeking || player.readyState < 1
      || !Number.isFinite(player.currentTime)) return;
    const positionMs = Math.max(0, Math.floor(player.currentTime * 1000));
    deps.onPosition(captured.videoKey, positionMs);
    deps.savePosition(positionMs, keepalive);
  }

  function queue(immediate = false): void {
    const captured = deps.context();
    const player = deps.player();
    if (!captured || !progressReady || !player || player.seeking) return;
    if (immediate) {
      if (saveTimer !== null) {
        clearTimeout(saveTimer);
        saveTimer = null;
      }
      save(captured, false);
      return;
    }
    if (saveTimer !== null) return;
    const timer = setTimeout(() => {
      if (saveTimer !== timer) return;
      saveTimer = null;
      save(captured, false);
    }, 4000);
    saveTimer = timer;
  }

  function flushKeepalive(): void {
    const captured = deps.context();
    if (captured) save(captured, true);
  }

  function reset(): void {
    if (saveTimer !== null) {
      clearTimeout(saveTimer);
      saveTimer = null;
    }
    progressReady = false;
    clearRestoreListener();
  }

  return { beginRestore, queue, flushKeepalive, reset, envelopeRestore, captureResumePosition, ready: () => progressReady };
}

/** share.ts:566-570 — the legacy seek clamp used by the progress fallback. */
export function clampProgressRestoreSeconds(positionMs: number, durationSeconds: number): number {
  return Math.min(positionMs / 1000, Math.max(0, durationSeconds - 0.25));
}

/** Shared clamp for preserved in-media switches (re-exported for the page). */
export { clampSourceSwitchPosition };
