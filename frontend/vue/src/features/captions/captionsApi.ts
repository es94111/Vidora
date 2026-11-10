/**
 * Typed access to the classic `VidoraCaptions` *pure helpers* (W09, X19).
 *
 * The captions engine owns every caption algorithm — cue selection, the
 * 25-field server schema normalisation (`normaliseValues`), the mode priority
 * (`captionMode`/`playbackMode`) and the layout row extraction (`layoutItems`).
 * The W09 editors call those helpers through the validated global instead of
 * re-implementing them (計畫「字幕演算法不重寫」), exactly as app.ts did
 * (`VidoraCaptions.normaliseValues`, app.ts:3347; `canonicalLanguage`,
 * app.ts:1097; `layoutItems`, app.ts:1075).
 *
 * The global comes from `/static/captions.js` (side-effect import in tests).
 * `loadCaptionsApi()` awaits the shared engine loader once if the global is
 * not installed yet and reports a diagnosable `EngineContractError` instead of
 * a `undefined is not a function` (X30).
 */
import {
  EngineContractError,
  isCaptionsGlobalApi,
  readClassicEngine,
  type CaptionsGlobalApi,
  type CaptionsStyleSchema,
  type CaptionsStyleSchemaSource,
} from "../../adapters/classicEngines";
import { createEngineLoader } from "../../adapters/engineLoader";
import { CLASSIC_ENGINE_SOURCES } from "../../composables/useEngineLoader";

export type CaptionsApiLoader = () => Promise<void>;

let engineLoader: CaptionsApiLoader | null = null;

/** Test seam: install a no-op/controlled loader (the tests import the engine). */
export function setCaptionsApiLoader(loader: CaptionsApiLoader | null): void {
  engineLoader = loader;
}

export function readCaptionsApi(scope: object = globalThis): CaptionsGlobalApi | null {
  return readClassicEngine("captions", scope, isCaptionsGlobalApi);
}

/** Sync access when the engine is already installed (data providers, getters). */
export function captionsApi(scope: object = globalThis): CaptionsGlobalApi {
  const api = readCaptionsApi(scope);
  if (!api) throw new EngineContractError("captions", "global missing (load the captions engine first)");
  return api;
}

/** Await the classic engine, loading `/static/captions.js` on first use. */
export async function loadCaptionsApi(scope: object = globalThis): Promise<CaptionsGlobalApi> {
  const existing = readCaptionsApi(scope);
  if (existing) return existing;
  if (engineLoader) {
    await engineLoader();
  } else {
    const loader = createEngineLoader();
    await loader.load([CLASSIC_ENGINE_SOURCES.captions]);
    loader.dispose();
  }
  const api = readCaptionsApi(scope);
  if (!api) throw new EngineContractError("captions", "global missing after load");
  return api;
}

/** Schema with the engine's field validation applied (X19: server schema wins). */
export function schemaWithDefaults(api: CaptionsGlobalApi, source: CaptionsStyleSchemaSource | null): {
  schema: CaptionsStyleSchema;
  defaults: Record<string, string | number | boolean>;
} {
  const schema = api.styleSchema(source ?? undefined);
  const defaults: Record<string, string | number | boolean> = {};
  for (const field of schema.fields) defaults[field.key] = field.default;
  return { schema, defaults };
}
