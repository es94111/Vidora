/**
 * Player keyboard shortcuts (計畫 P4 item 2, P06, G20).
 *
 * Ported from the legacy page-level `handleShortcuts` player subset
 * (app.ts:5908-5965) onto a document listener owned by the player shell:
 * - Space/K toggle, J/L and ←/→ share the seek-acceleration counter
 *   (app.ts:5883-5896 via core/playerTimeline), 0-9 jump by tenths, M mutes,
 *   F fullscreens, `<`/`>` step the rate by 0.25× within 0.25–3 (app.ts:5898-5906).
 * - G20 exclusions are preserved exactly: IME composition (`isComposing`),
 *   already-handled keys, editable targets (contentEditable /
 *   INPUT/TEXTAREA/SELECT) and focus inside `.player-controls` never trigger
 *   shortcuts; browser chords (⌘/Ctrl/Alt) are left to the browser.
 * - Page-level keys (B/I sidebar+Ask toggles, P/N video switching, C caption
 *   mode, R reload subtitles, T theater, ?/`/`) stay with the page controllers
 *   and are deliberately *not* re-implemented here (5.4.3 — no legacy page
 *   controller is loaded).
 *
 * This module never writes caption/report text; the rate toast copy matches
 * the legacy `播放速度 ${rate}×` notice (app.ts:5903).
 */
import { getCurrentScope, onScopeDispose } from "vue";
import {
  clampSeekSeconds,
  nextSeekStep,
  numericSeekSeconds,
  resetSeekAcceleration,
  type SeekAccelerationState,
} from "../../core/playerTimeline";

export interface PlayerShortcutTargets {
  /** Live player element (null while the placeholder state is shown). */
  player: () => HTMLVideoElement | null;
  /** Controls handle for the F key (legacy `playerControls.toggleFullscreen`). */
  controls: () => { toggleFullscreen(): Promise<void> } | null;
  /** Dialog guard (legacy `anyDialogOpen()`); Escape passes through. */
  isDialogOpen?: () => boolean;
  canInteract?: () => boolean;
  /** Legacy `notify` for the rate-change toast. */
  onNotice?: (message: string) => void;
  now?: () => number;
  doc?: Document;
}

export interface PlayerShortcuts {
  handleKeyDown(event: KeyboardEvent): void;
  dispose(): void;
}

export function usePlayerShortcuts(targets: PlayerShortcutTargets): PlayerShortcuts {
  const doc = targets.doc ?? document;
  const now = targets.now ?? ((): number => Date.now());
  let acceleration: SeekAccelerationState = resetSeekAcceleration();
  let disposed = false;

  function changePlaybackRate(delta: number, player: HTMLVideoElement): void {
    const rate = Math.min(3, Math.max(0.25, Math.round((player.playbackRate + delta) * 100) / 100));
    if (rate === player.playbackRate) return;
    player.playbackRate = rate;
    targets.onNotice?.(`播放速度 ${rate}×`);
  }

  function handleKeyDown(event: KeyboardEvent): void {
    if (disposed || event.isComposing || event.defaultPrevented) return;
    const target = event.target instanceof HTMLElement ? event.target : null;
    // G20: typing (including IME editors) and the controls' own widgets keep
    // their keys; the engine's buttons/sliders handle focus themselves.
    const typing = Boolean(target && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName)));
    if (typing || target?.closest(".player-controls")) return;
    // Browser-owned chords (⌘R reload, ⌘P print, ⌘F find …) must keep their
    // browser behaviour (app.ts:5918-5921).
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    // A dialog owns the keyboard (app.ts:5922-5923).
    if (targets.isDialogOpen?.() && event.key !== "Escape") return;
    const player = targets.player();
    if (!player || player.hidden || targets.canInteract?.() === false) return;
    const key = event.key.toLowerCase();
    if (event.code === "Space" || key === "k") {
      if (event.code === "Space" && target?.closest("button, summary, a[href], [role=button]")) return;
      event.preventDefault();
      // play() may be rejected by autoplay policy: caught, never unhandled (G23).
      if (player.paused || player.ended) player.play().catch(() => undefined);
      else player.pause();
      return;
    }
    // J/L mirror ←/→ and share their acceleration counter (app.ts:5930-5932).
    const seekDirection = event.key === "ArrowRight" || key === "l" ? 1
      : event.key === "ArrowLeft" || key === "j" ? -1 : 0;
    if (seekDirection !== 0) {
      event.preventDefault();
      const stepped = nextSeekStep(acceleration, seekDirection > 0 ? "ArrowRight" : "ArrowLeft", now());
      acceleration = stepped.state;
      player.currentTime = clampSeekSeconds(
        player.currentTime + seekDirection * stepped.stepSeconds,
        Number.isFinite(player.duration) ? player.duration : null,
      );
      return;
    }
    if (/^[0-9]$/.test(event.key)) {
      const seconds = numericSeekSeconds(Number(event.key), Number.isFinite(player.duration) ? player.duration : null);
      if (seconds !== null) player.currentTime = seconds;
      return;
    }
    if (key === "m") {
      player.muted = !player.muted;
      return;
    }
    if (key === "f") {
      void targets.controls()?.toggleFullscreen();
      return;
    }
    if (event.key === "<" || event.key === ",") {
      event.preventDefault();
      changePlaybackRate(-0.25, player);
      return;
    }
    if (event.key === ">" || event.key === ".") {
      event.preventDefault();
      changePlaybackRate(0.25, player);
    }
  }

  function dispose(): void {
    if (disposed) return;
    disposed = true;
    doc.removeEventListener("keydown", handleKeyDown);
  }

  doc.addEventListener("keydown", handleKeyDown);
  if (getCurrentScope()) onScopeDispose(dispose);
  return { handleKeyDown, dispose };
}
