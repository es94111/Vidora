/**
 * Player-side frame capture (W10, X22/Q06) — a structural port of app.ts
 * `askFrameReady` / `waitForAskFrame` / `captureFrame` (app.ts:4276-4340).
 *
 * X22: `captureFrame` fixes the video identity, the moment and the image in
 * one call, so continuing playback can never move a taken snapshot's context.
 * Only explicit captures pin (app.ts:4318 comment: automatic captures are
 * request-local); the store owns the pinning state.
 */
import { askFrameThumbnail } from "../../api/types";
import { ASK_MESSAGES } from "./askCopy";
import type { AskFrameSnapshot, AskPlayerFrameSource } from "./types";

/** app.ts:4276-4279 — a decoded frame, not seeking, with real dimensions. */
export function askFrameReady(player: HTMLVideoElement): boolean {
  return !player.hidden && !player.error && !player.seeking &&
    player.videoWidth > 0 && player.videoHeight > 0 && player.readyState >= 2;
}

/** app.ts:4281-4310 — wait for the first usable frame; 5s timeout; preload fix. */
export function waitForAskFrame(player: HTMLVideoElement, signal: AbortSignal): Promise<void> {
  const preload = player.preload;
  return new Promise<void>((resolve, reject) => {
    let settled = false;
    const events = ["loadeddata", "canplay", "seeked", "resize"];
    const finish = (error?: Error): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timeout);
      events.forEach((event) => player.removeEventListener(event, check));
      player.removeEventListener("error", fail);
      signal.removeEventListener("abort", cancel);
      if (player.preload === "auto") player.preload = preload;
      if (error) reject(error);
      else resolve();
    };
    const fail = (): void => finish(new Error(ASK_MESSAGES.frameLoadFailed));
    const cancel = (): void => finish(new Error(ASK_MESSAGES.frameWaitCancelled));
    const check = (): void => {
      if (signal.aborted) cancel();
      else if (player.hidden || player.error) fail();
      else if (askFrameReady(player)) finish();
    };
    const timeout = setTimeout(() => finish(new Error(ASK_MESSAGES.frameWaitTimeout)), 5000);
    events.forEach((event) => player.addEventListener(event, check));
    player.addEventListener("error", fail);
    signal.addEventListener("abort", cancel, { once: true });
    check();
    // A metadata-only preload may never decode the first frame until asked.
    if (!settled) player.preload = "auto";
  });
}

/**
 * app.ts:4312-4340 `captureFrame({ pin: false })`: draw to an offscreen canvas
 * and return the atomic triple. The pinned branch's state lives in the store.
 */
export function captureAskFrame(player: HTMLVideoElement | null, videoId: string): AskFrameSnapshot {
  if (!player || !askFrameReady(player)) {
    throw new Error(ASK_MESSAGES.frameNotReady);
  }
  const canvas = document.createElement("canvas");
  const scale = Math.min(1, 640 / player.videoWidth);
  canvas.width = Math.max(1, Math.round(player.videoWidth * scale));
  canvas.height = Math.max(1, Math.round(player.videoHeight * scale));
  // The moment is read before the draw and travels with the image (X22).
  const timeMs = Math.max(0, Math.floor((player.currentTime || 0) * 1000));
  const context = canvas.getContext("2d");
  if (!context) throw new Error(ASK_MESSAGES.frameInvalid);
  context.drawImage(player, 0, 0, canvas.width, canvas.height);
  const dataUrl = canvas.toDataURL("image/jpeg", 0.7);
  if (!/^data:image\/jpeg;base64,[A-Za-z0-9+/]+={0,2}$/.test(dataUrl)) {
    throw new Error(ASK_MESSAGES.frameInvalid);
  }
  return { videoId, timeMs, dataUrl };
}

/** The seam PlayerStagePanel wires to the live `<video>` (see types.ts). */
export function createVideoFrameSource(
  player: () => HTMLVideoElement | null,
  videoId: () => string,
): AskPlayerFrameSource {
  return {
    playheadMs: () => Math.max(0, Math.floor((player()?.currentTime || 0) * 1000)),
    isReady: () => {
      const element = player();
      return element ? askFrameReady(element) : false;
    },
    waitForFrame: (signal) => {
      const element = player();
      return element
        ? waitForAskFrame(element, signal)
        : Promise.reject(new Error(ASK_MESSAGES.frameLoadFailed));
    },
    capture: () => captureAskFrame(player(), videoId()),
  };
}

/** Re-export for the message thumbnail rule (Q11). */
export { askFrameThumbnail };
