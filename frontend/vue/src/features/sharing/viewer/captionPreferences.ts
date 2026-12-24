/**
 * Share caption preference store (S10/X26/X32 — share.ts:690-822).
 *
 * The scope contract (preferenceScope.ts, share.ts:797-800): one share link ×
 * one video is one preference namespace. Priority is fixed:
 *   per-video value → the share's "last used" value → the share's defaults.
 * `reset` clears exactly that scope's two keys and falls back to the owner's
 * shipped settings (share.ts:816-821 `resetCaptionSettings`).
 *
 * Storage layout is the legacy one byte-for-byte:
 *   `vidora:share-captions:v1:<share_id>:<video_id>` (per video)
 *   `vidora:share-caption-last:v1:<share_id>` (last used on the share)
 * Values are JSON ≤ 16384 chars (share.ts:722-727). A blocked storage backend
 * keeps the adjustments in memory (share.ts:738-741) — never a crash (U06).
 * Nothing else is persisted and no share identifier leaves these keys (X16).
 */
import type {
  CaptionsGlobalApi,
  CaptionsLayoutItem,
  CaptionsSettings,
  CaptionsStyleSchemaSource,
  CaptionsValues,
} from "../../../adapters/classicEngines";
import { parseJsonValue, safeGet, safeRemove, safeSet, type KeyValueStore } from "../../../core/storage";
import { sharePreferenceKeys, type SharePreferenceKeys } from "../preferenceScope";
import type { ShareViewerCaptions } from "../types";

/** share.ts:690 — accepted caption modes (plus the two legacy aliases). */
export const SHARE_CAPTION_MODES: readonly string[] = ["none", "translated", "bilingual"];
export const SHARE_CAPTION_FORMATS: readonly string[] = ["vtt", "ass"];

/** share.ts:713-719 — stored overrides: schema fields + mode/format only. */
export type ShareCaptionOverrides = CaptionsSettings;

export interface CaptionPreferenceDeps {
  /** The classic captions global (`normaliseValues`/`playbackMode`, X19). */
  api: Pick<CaptionsGlobalApi, "normaliseValues" | "playbackMode">;
  storage: KeyValueStore | null;
}

export interface CaptionPreferenceStore {
  /** X26: derive the scope keys and load this video's overrides (share.ts:794-801). */
  attach(captions: ShareViewerCaptions | null): void;
  /** Drop the scope without touching stored values (share.ts:824-836 `clearCaptions`). */
  detach(): void;
  /** share.ts:802-811 `updateCaptionOverrides`. */
  update(values: ShareCaptionOverrides): void;
  /** share.ts:816-821 `resetCaptionSettings` — clears the scope's two keys. */
  reset(): void;
  /** share.ts:766-775 `captionSettings` — the engine datum's settings block. */
  settings(): CaptionsSettings;
  overrides(): ShareCaptionOverrides;
  keys(): SharePreferenceKeys | null;
  /** Effective mode for the segmented control (share.ts:770). */
  mode(): string;
  format(): string;
}

export function createCaptionPreferenceStore(deps: CaptionPreferenceDeps): CaptionPreferenceStore {
  // share.ts:688 — the in-memory mirror survives a blocked localStorage.
  const memory = new Map<string, ShareCaptionOverrides>();
  let captions: ShareViewerCaptions | null = null;
  let keys: SharePreferenceKeys | null = null;
  let overrides: ShareCaptionOverrides = {};

  function schema(): CaptionsStyleSchemaSource | null {
    return captions?.schema ?? null;
  }

  /** share.ts:713-719 `normaliseCaptionOverrides` verbatim. */
  function normalise(value: ShareCaptionOverrides | null | undefined): ShareCaptionOverrides {
    if (!value || typeof value !== "object" || Array.isArray(value)) return {};
    const normalised = deps.api.normaliseValues(value, schema());
    const result: ShareCaptionOverrides = {};
    for (const field of schema()?.fields || []) {
      if (Object.hasOwn(value, field.key)) result[field.key] = normalised[field.key] as string | number | boolean;
    }
    const mode = value.caption_mode;
    if (typeof mode === "string" && SHARE_CAPTION_MODES.includes(mode)) result.caption_mode = mode;
    else if (mode === "original") result.caption_mode = "bilingual";
    else if (mode === "auto") result.caption_mode = deps.api.playbackMode({}, captions?.layout ?? null);
    const format = value.caption_format;
    if (typeof format === "string" && SHARE_CAPTION_FORMATS.includes(format)) result.caption_format = format;
    return result;
  }

  /** share.ts:721-728 `readStoredOverrides`. */
  function readStored(key: string): ShareCaptionOverrides | null {
    if (!key) return null;
    const cached = memory.get(key);
    if (cached) return normalise(cached);
    const raw = safeGet(deps.storage, key);
    if (!raw || raw.length > 16384) return null;
    const parsed: unknown = parseJsonValue(raw);
    if (parsed === undefined) return null;
    if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    return normalise(parsed as ShareCaptionOverrides);
  }

  /** share.ts:729-733 `readCaptionPreferences`. */
  function readPreferences(): ShareCaptionOverrides {
    if (!keys) return {};
    return readStored(keys.perVideo) ?? readStored(keys.perShareLastUsed) ?? {};
  }

  /** share.ts:734-743 `saveCaptionPreferences` (clear removes both keys). */
  function save(clear = false): void {
    if (!keys) return;
    const write = (key: string): void => {
      memory.set(key, { ...overrides });
      if (clear) safeRemove(deps.storage, key);
      else safeSet(deps.storage, key, JSON.stringify(overrides));
    };
    write(keys.perVideo);
    write(keys.perShareLastUsed);
  }

  /** share.ts:766-775 `captionSettings` — the engine datum's settings block. */
  function buildSettings(): CaptionsSettings {
    const defaults: CaptionsSettings = captions?.settings ?? {};
    const values: CaptionsSettings = { ...defaults, ...overrides };
    const chosen = typeof overrides.caption_mode === "string" && overrides.caption_mode
      ? overrides.caption_mode
      : deps.api.playbackMode(defaults, captions?.layout ?? null);
    // 在別支影片選過「雙語」，到了中文影片一樣只有中文。
    const mode = captions?.chineseOnly && chosen === "bilingual" ? "translated" : chosen;
    const normalised: CaptionsValues = deps.api.normaliseValues(values, schema());
    const settings: CaptionsSettings = { ...normalised };
    settings.caption_format = values.caption_format === "ass" ? "ass" : "vtt";
    settings.caption_mode = mode;
    settings.caption_language_override = mode === "none" ? null : mode;
    return settings;
  }

  return {
    attach(next): void {
      captions = next;
      // share.ts:797-801: keys derive only from a well-shaped scope whose
      // video_id equals the payload id — otherwise nothing is read or saved.
      keys = next ? sharePreferenceKeys(next.preferenceScope, next.videoId ?? "") : null;
      overrides = readPreferences();
    },
    detach(): void {
      captions = null;
      keys = null;
      // share.ts:732 keeps the remembered values across videos (last-used
      // fallback), only the active scope closes here.
      overrides = {};
    },
    update(values): void {
      overrides = normalise({ ...overrides, ...values });
      save();
    },
    reset(): void {
      overrides = {};
      save(true);
    },
    settings(): CaptionsSettings {
      return buildSettings();
    },
    overrides: () => ({ ...overrides }),
    keys: () => keys,
    mode(): string {
      const mode = buildSettings().caption_mode;
      return typeof mode === "string" && mode ? mode : "none";
    },
    format(): string {
      return buildSettings().caption_format === "ass" ? "ass" : "vtt";
    },
  };
}

/** The layout feed for `playbackMode` (share.ts:770). */
export function captionsLayoutOf(captions: ShareViewerCaptions | null): CaptionsLayoutItem | null {
  return captions?.layout ?? null;
}
