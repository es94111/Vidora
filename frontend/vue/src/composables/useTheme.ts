/**
 * Theme preference service (計畫 U01, U06, X17; storage contract 5.6).
 *
 * `vidora-theme` keeps the legacy auto/light/dark semantics
 * (frontend/src/theme.ts, theme-boot.ts): the synchronous theme-boot script
 * applies the saved mode *before first paint* and must stay the earliest
 * startup step (X17 — it can never be deferred to Vue). This service only
 * takes over subsequent switching: button cycles, OS scheme changes while in
 * auto, and cross-tab sync via the storage event. A blocked/corrupt storage
 * falls back to "auto" without breaking the page (U06).
 */
import { ref, type Ref } from "vue";
import { eventStorageKey, safeGet, safeSet, windowStorage, type KeyValueStore } from "../core/storage";

export type ThemeMode = "auto" | "light" | "dark";
export type ResolvedTheme = "light" | "dark";

export const THEME_STORAGE_KEY = "vidora-theme";

export const NEXT_THEME_MODE: Readonly<Record<ThemeMode, ThemeMode>> = {
  auto: "light",
  light: "dark",
  dark: "auto",
};

export const THEME_MODE_LABEL: Readonly<Record<ThemeMode, string>> = {
  auto: "跟隨系統",
  light: "亮色",
  dark: "暗色",
};

export function normalizeThemeMode(value: unknown): ThemeMode {
  return value === "light" || value === "dark" || value === "auto" ? value : "auto";
}

/** Toggle-button label contract (theme.ts syncButtons, pinned by markup-contract.ts). */
export function themeToggleLabel(mode: ThemeMode): string {
  return `切換顯示主題，目前：${THEME_MODE_LABEL[mode]}，點擊切換為${THEME_MODE_LABEL[NEXT_THEME_MODE[mode]]}`;
}

export interface ThemeMedia {
  matches: boolean;
  addEventListener(type: "change", listener: () => void): void;
  removeEventListener(type: "change", listener: () => void): void;
}

export interface StorageEventSource {
  addEventListener(
    type: "storage",
    listener: (event: Event) => void,
  ): void;
  removeEventListener(
    type: "storage",
    listener: (event: Event) => void,
  ): void;
}

export interface ThemeDeps {
  storage?: KeyValueStore | null;
  /** `matchMedia("(prefers-color-scheme: light)")`-shaped source; null disables OS sync. */
  media?: ThemeMedia | null;
  root?: HTMLElement;
  meta?: HTMLMetaElement | null;
  events?: StorageEventSource | null;
}

export interface ThemeService {
  mode: Ref<ThemeMode>;
  resolved: Ref<ResolvedTheme>;
  setMode(mode: ThemeMode): void;
  cycleMode(): void;
  toggleLabel(): string;
  dispose(): void;
}

function defaultMedia(): ThemeMedia | null {
  return typeof window.matchMedia === "function"
    ? window.matchMedia("(prefers-color-scheme: light)")
    : null;
}

export function createThemeService(deps: ThemeDeps = {}): ThemeService {
  const storage = deps.storage !== undefined ? deps.storage : windowStorage("local");
  const media = deps.media !== undefined ? deps.media : defaultMedia();
  const root = deps.root ?? document.documentElement;
  const meta = deps.meta !== undefined
    ? deps.meta
    : document.querySelector('meta[name="theme-color"]');
  const events: StorageEventSource | null = deps.events !== undefined ? deps.events : window;

  const mode = ref<ThemeMode>("auto");
  const resolved = ref<ResolvedTheme>("dark");

  function readMode(): ThemeMode {
    // U06: blocked storage / corrupt legacy values fall back to auto.
    return normalizeThemeMode(safeGet(storage, THEME_STORAGE_KEY));
  }

  function resolve(value: ThemeMode): ResolvedTheme {
    return value === "auto" ? (media && media.matches ? "light" : "dark") : value;
  }

  function syncMeta(): void {
    if (!meta || typeof window.getComputedStyle !== "function") return;
    const bg = window.getComputedStyle(root).getPropertyValue("--bg").trim();
    if (bg) meta.setAttribute("content", bg);
  }

  function apply(next: ThemeMode): void {
    mode.value = next;
    resolved.value = resolve(next);
    root.dataset.themeMode = next;
    root.dataset.theme = resolved.value;
    syncMeta();
  }

  function setMode(next: ThemeMode): void {
    safeSet(storage, THEME_STORAGE_KEY, next);
    apply(next);
  }

  const onMediaChange = (): void => {
    // OS switch is followed live only while the mode is auto (theme.ts:100).
    // mode.value tracks the *applied* mode: readMode() falls back to "auto"
    // when storage is blocked and would clobber the in-page choice.
    if (mode.value === "auto") apply("auto");
  };
  const onStorage = (event: Event): void => {
    // Cross-tab sync; key === null means storage.clear() elsewhere (theme.ts:103).
    const key = eventStorageKey(event);
    if (key === THEME_STORAGE_KEY || key === null) apply(readMode());
  };

  media?.addEventListener("change", onMediaChange);
  events?.addEventListener("storage", onStorage);
  apply(readMode());

  return {
    mode,
    resolved,
    setMode,
    // Cycle the applied mode (mode.value), not readMode(): with blocked
    // storage readMode() always returns "auto" and the cycle would stall.
    cycleMode: () => setMode(NEXT_THEME_MODE[mode.value]),
    toggleLabel: () => themeToggleLabel(mode.value),
    dispose(): void {
      media?.removeEventListener("change", onMediaChange);
      events?.removeEventListener("storage", onStorage);
    },
  };
}

let shared: ThemeService | null = null;

/** Page-level singleton: theme state must outlive any single component. */
export function useTheme(deps?: ThemeDeps): ThemeService {
  if (deps) return createThemeService(deps);
  shared ??= createThemeService();
  return shared;
}
