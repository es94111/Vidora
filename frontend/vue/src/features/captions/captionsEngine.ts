/**
 * Captions engine adapter (計畫 P4 item 2, 5.4.1-5.4.7, C01-C08, X20).
 *
 * Wraps the classic `/static/captions.js` engine (`VidoraCaptions`) without
 * re-implementing any caption algorithm: cue selection, bilingual/translated
 * presentation, ASS/VTT approximation, line wrapping/pagination and the
 * server-owned bilingual style schema all stay inside the engine (captions.ts).
 *
 * DOM ownership (5.4.1/5.4.7): the engine owns the internals of the four hand-
 * over hosts — overlay positioning/classes, the source/translation line nodes,
 * the `<track>` attributes and its WebVTT object URLs, and the style panel's
 * control grid. Vue renders those hosts once, empty and unbound, and never
 * diffs their children (G16). The engine's `destroy()` restores its markers
 * and this adapter hands the hosts back empty.
 *
 * X20: track/overlay/object-URL lifetime is unified through `resetForNewMedia`
 * — a media identity change must never leave video A's track/overlay on video
 * B (C08). `destroy()` (captions.ts:1333-1346) already revokes every object
 * URL and disconnects observers; dispose layers the captured-listener and
 * host-content symmetry on top.
 */
import {
  EngineContractError,
  isCaptionsEngine,
  isCaptionsGlobalApi,
  readClassicEngine,
  type CaptionsCreateOptions,
  type CaptionsData,
  type CaptionsDataProvider,
  type CaptionsDisplayMode,
  type CaptionsEngine,
  type CaptionsPresentation,
  type CaptionsSettings,
  type CaptionsSnapshot,
  type CaptionsStyle,
  type CaptionsStyleSchema,
  type CaptionsStyleSchemaSource,
  type CaptionsValues,
} from "../../adapters/classicEngines";
import { captureEventRegistrations } from "../../adapters/engineHost";

export interface CaptionsEngineOptions {
  player: HTMLVideoElement;
  overlay: HTMLElement;
  source: HTMLElement;
  translation: HTMLElement;
  track: HTMLTrackElement | null;
  /** Style-controls leaf host (engine-owned grid, captions.ts:822-882). */
  panel?: HTMLElement | null;
  container?: HTMLElement | null;
  /** Loads `/static/captions.js` (engineLoader); injected for tests. */
  loadEngine: () => Promise<void>;
  /** Global scope to read `VidoraCaptions` from (default `window`). */
  scope?: object;
  data?: CaptionsData | CaptionsDataProvider | null;
  schema?: CaptionsStyleSchemaSource | (() => CaptionsStyleSchemaSource | null | undefined) | null;
  controlPrefix?: string;
  /** Engine → host: style edits (legacy `onStyleInput: saveSettings`). */
  onStyleInput?: (values: CaptionsValues, event: Event) => void;
  /** Engine → host: ASS/VTT + native-fullscreen presentation readback. */
  onPresentationChange?: (info: CaptionsPresentation) => void;
}

export interface CaptionsCommands {
  /** Replace the displayed caption data (provider is re-read every tick). */
  setData(data: CaptionsData | CaptionsDataProvider | null | undefined): void;
  /** X20/C08: drop track/overlay/object URLs before a new media identity. */
  resetForNewMedia(): void;
  apply(): void;
  render(): void;
  renderControls(): void;
  syncControls(settings?: CaptionsSettings): void;
  readControls(): CaptionsValues;
  invalidate(): void;
}

export interface CaptionsReadback {
  schema(): CaptionsStyleSchema;
  style(settings?: CaptionsSettings): CaptionsStyle;
  presentation(): CaptionsPresentation;
  snapshot(milliseconds?: number): CaptionsSnapshot;
  defaults(): Record<string, string | number | boolean>;
  /** Convenience wrappers over the engine's mode semantics (C05/X21). */
  captionMode(settings?: CaptionsSettings, layout?: CaptionsData["layout"]): CaptionsDisplayMode;
}

export interface CaptionsEngineInstance {
  commands: CaptionsCommands;
  readback: CaptionsReadback;
  readonly engine: CaptionsEngine;
  dispose(): void;
}

export async function mountCaptionsEngine(options: CaptionsEngineOptions): Promise<CaptionsEngineInstance> {
  const scope = options.scope ?? window;
  await options.loadEngine();
  const api = readClassicEngine("captions", scope, isCaptionsGlobalApi);
  if (!api) throw new EngineContractError("captions", "global missing after load");

  const dataProvider: CaptionsDataProvider = () => {
    const data = options.data;
    return typeof data === "function" ? data() : data;
  };
  const schemaProvider = (): CaptionsStyleSchemaSource | null | undefined => {
    const schema = options.schema;
    return typeof schema === "function" ? schema() : schema;
  };

  const createOptions: CaptionsCreateOptions = {
    player: options.player,
    overlay: options.overlay,
    source: options.source,
    translation: options.translation,
    track: options.track,
    data: dataProvider,
    schema: schemaProvider,
    ...(options.panel ? { panel: options.panel } : {}),
    ...(options.container ? { container: options.container } : {}),
    ...(options.controlPrefix ? { controlPrefix: options.controlPrefix } : {}),
    ...(options.onStyleInput ? { onStyleInput: options.onStyleInput } : {}),
    ...(options.onPresentationChange ? { onPresentationChange: options.onPresentationChange } : {}),
  };

  const captured = captureEventRegistrations(() => api.create(createOptions));
  const engine = captured.value;
  if (!isCaptionsEngine(engine)) throw new EngineContractError("captions", "create() handle");
  let disposed = false;

  return {
    engine,
    commands: {
      setData(data): void {
        if (disposed) return;
        engine.setData(typeof data === "function" ? () => data() : data ?? null);
      },
      resetForNewMedia(): void {
        if (disposed) return;
        // clear() revokes the native track's object URLs and empties the
        // overlay; invalidate() drops the tick/pagination caches (X20).
        engine.clear();
        engine.invalidate();
      },
      apply(): void {
        if (!disposed) engine.apply();
      },
      render(): void {
        if (!disposed) engine.render();
      },
      renderControls(): void {
        if (!disposed) engine.renderControls();
      },
      syncControls(settings): void {
        if (disposed) return;
        if (settings === undefined) engine.syncControls();
        else engine.syncControls(settings);
      },
      readControls(): CaptionsValues {
        return engine.readControls();
      },
      invalidate(): void {
        if (!disposed) engine.invalidate();
      },
    },
    readback: {
      schema: () => engine.schema(),
      style: (settings) => (settings === undefined ? engine.style() : engine.style(settings)),
      presentation: () => engine.presentation(),
      snapshot: (milliseconds) => (milliseconds === undefined ? engine.snapshot() : engine.snapshot(milliseconds)),
      defaults: () => engine.defaults(),
      captionMode: (settings, layout) => api.captionMode(settings, layout),
    },
    dispose(): void {
      if (disposed) return;
      disposed = true;
      // Symmetric lifecycle (5.4.6): engine destroy (listeners, observer,
      // object URLs, cue rules) + captured listeners + empty hand-over hosts.
      try {
        engine.destroy();
      } finally {
        captured.removeListeners();
        options.overlay.replaceChildren();
        options.source.replaceChildren();
        options.translation.replaceChildren();
        options.panel?.replaceChildren();
      }
    },
  };
}
