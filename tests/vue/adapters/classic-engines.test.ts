/**
 * Structural typing + runtime validation for the classic engine globals
 * (計畫 5.4 items 2+4, X30). The guards are exercised both against the *real*
 * legacy engines (side-effect imports execute the classic IIFEs) and against
 * malformed globals — the wrapper must reject broken shapes with a
 * diagnosable EngineContractError, never `undefined is not a function`.
 */
import { describe, expect, it } from "vitest";
// Real classic engines: these imports run the legacy engine sources, which is
// exactly what the /static/*.js scripts do in the browser.
import "../../../frontend/src/captions";
import "../../../frontend/src/player-controls";
import "../../../frontend/src/chapters";
import "../../../frontend/src/watch-activity";
import {
  EngineContractError,
  isCaptionsEngine,
  isCaptionsGlobalApi,
  isChaptersGlobalApi,
  isChaptersHandle,
  isPlayerControlsGlobalApi,
  isPlayerControlsHandle,
  isWatchGlobalApi,
  isWatchTracker,
  readClassicEngine,
} from "@/adapters/classicEngines";

describe("classic engine global guards (X30)", () => {
  it("accepts the real Vidora* globals with full structural validation", () => {
    expect(isCaptionsGlobalApi(Reflect.get(window, "VidoraCaptions"))).toBe(true);
    expect(isPlayerControlsGlobalApi(Reflect.get(window, "VidoraPlayerControls"))).toBe(true);
    expect(isChaptersGlobalApi(Reflect.get(window, "VidoraChapters"))).toBe(true);
    expect(isWatchGlobalApi(Reflect.get(window, "VidoraWatch"))).toBe(true);
  });

  it("rejects absent, null and malformed globals distinctly", () => {
    expect(readClassicEngine("captions", {}, isCaptionsGlobalApi)).toBeNull();
    const scope: Record<string, unknown> = { VidoraCaptions: null };
    expect(readClassicEngine("captions", scope, isCaptionsGlobalApi)).toBeNull();
    scope.VidoraCaptions = { create: "not-a-function" };
    const failure = (() => {
      try {
        readClassicEngine("captions", scope, isCaptionsGlobalApi);
        return null;
      } catch (error: unknown) {
        return error;
      }
    })();
    expect(failure).toBeInstanceOf(EngineContractError);
    if (failure instanceof EngineContractError) {
      expect(failure.engine).toBe("captions");
      expect(failure.message).toContain("VidoraCaptions");
    }
  });

  it("validates created handles, not just the factories", () => {
    expect(isCaptionsEngine({})).toBe(false);
    expect(isPlayerControlsHandle({ sync: 1 })).toBe(false);
    expect(isChaptersHandle({ setVideo: null })).toBe(false);
    expect(isWatchTracker({ setSource: () => undefined })).toBe(false);
    expect(isWatchTracker({
      setSource: () => undefined,
      destroy: () => undefined,
    })).toBe(true);
  });

  it("creates a real captions engine instance and destroys it cleanly", () => {
    const api = readClassicEngine("captions", window, isCaptionsGlobalApi);
    expect(api).not.toBeNull();
    if (!api) return;
    const player = document.createElement("video");
    const overlay = document.createElement("div");
    const source = document.createElement("span");
    const translation = document.createElement("span");
    const engine = api.create({ player, overlay, source, translation });
    expect(isCaptionsEngine(engine)).toBe(true);
    expect(player.getAttribute("data-vidora-caption-engine")).toBeTruthy();
    engine.destroy();
    expect(player.getAttribute("data-vidora-caption-engine")).toBeNull();
  });
});
