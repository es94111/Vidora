/**
 * Shared preference store: theme + timezone only (計畫 5.2, 5.6, X16, U06).
 *
 * Persistence is an explicit whitelist — `vidora-theme` and `vidora.timezone`
 * through the shared preference services. Whole-store persistence
 * (pinia-plugin-persistedstate style) is forbidden: it would leak share tokens
 * or admin form drafts the moment another state slice is added (X16). Corrupt
 * or blocked storage falls back to safe defaults without clearing unrelated
 * data (U06/X32, core/storage.ts).
 */
import { computed, type ComputedRef } from "vue";
import { defineStore } from "pinia";
import {
  useTheme,
  type ThemeMode,
  type ResolvedTheme,
  type ThemeService,
} from "../composables/useTheme";
import {
  useTimezone,
  type TimezoneChangeGuard,
  type TimezoneService,
} from "../composables/useTimezone";
import type { TimezoneId } from "../core/time";

/** The only keys this store may ever write (X16 whitelist). */
export const PREFERENCE_STORAGE_KEYS: readonly string[] = ["vidora-theme", "vidora.timezone"];

export const usePreferencesStore = defineStore("preferences", () => {
  const theme: ThemeService = useTheme();
  const time: TimezoneService = useTimezone();

  const themeMode: ComputedRef<ThemeMode> = computed(() => theme.mode.value);
  const resolvedTheme: ComputedRef<ResolvedTheme> = computed(() => theme.resolved.value);
  const timezone: ComputedRef<TimezoneId> = computed(() => time.zone.value);
  const timezoneLabel: ComputedRef<string> = computed(() => time.label.value);

  function setThemeMode(mode: ThemeMode): void {
    theme.setMode(mode);
  }

  function cycleTheme(): void {
    theme.cycleMode();
  }

  /** Returns false when an edit guard blocked the switch (U03). */
  function setTimezone(zone: string): boolean {
    return time.set(zone);
  }

  function registerTimezoneGuard(guard: TimezoneChangeGuard): () => void {
    return time.registerChangeGuard(guard);
  }

  return {
    themeMode,
    resolvedTheme,
    timezone,
    timezoneLabel,
    setThemeMode,
    cycleTheme,
    setTimezone,
    registerTimezoneGuard,
  };
});
