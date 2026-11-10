/**
 * Composable wrapper over adapters/engineLoader.ts (計畫 5.4).
 *
 * Engine URLs are fixed legacy paths and are always passed explicitly — the
 * loader never guesses a list. The engines themselves stay loaded for the page
 * lifetime (they are shared globals); disposal only cancels in-flight loads.
 */
import { getCurrentScope, onScopeDispose } from "vue";
import { createEngineLoader, type EngineLoaderDeps, type EngineSpec } from "../adapters/engineLoader";

export const CLASSIC_ENGINE_SOURCES: Readonly<Record<string, EngineSpec>> = {
  captions: { url: "/static/captions.js", globalName: "VidoraCaptions" },
  controls: { url: "/static/player-controls.js", globalName: "VidoraPlayerControls" },
  chapters: { url: "/static/chapters.js", globalName: "VidoraChapters" },
  watch: { url: "/static/watch-activity.js", globalName: "VidoraWatch" },
};

export type ClassicEngineName = keyof typeof CLASSIC_ENGINE_SOURCES;

export interface EngineLoaderApi {
  load(names: readonly ClassicEngineName[]): Promise<void>;
  loadSpecs(specs: readonly EngineSpec[]): Promise<void>;
}

export function useEngineLoader(deps: EngineLoaderDeps = {}): EngineLoaderApi {
  const loader = createEngineLoader(deps);
  if (getCurrentScope()) onScopeDispose(() => loader.dispose());
  return {
    load: (names) => loader.load(names.map((name) => CLASSIC_ENGINE_SOURCES[name])),
    loadSpecs: (specs) => loader.load(specs),
  };
}
