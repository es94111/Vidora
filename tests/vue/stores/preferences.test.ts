import { beforeEach, describe, expect, it } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { PREFERENCE_STORAGE_KEYS, usePreferencesStore } from "@/stores/preferences";
import { useTheme } from "@/composables/useTheme";
import { useTimezone } from "@/composables/useTimezone";

// 計畫 5.2/5.6/X16: preference persistence is an explicit whitelist
// (`vidora-theme`, `vidora.timezone`) — never whole-store persistence — and
// corrupt/missing values fall back safely (U06/X32; the corrupt-read paths
// themselves are covered with fresh services in the composable tests).

beforeEach(() => {
  // The services are page-level singletons (theme/timezone must outlive any
  // component); reset their in-memory state between cases.
  useTheme().setMode("auto");
  useTimezone().set("Asia/Taipei", false);
  window.localStorage.clear();
  setActivePinia(createPinia());
});

describe("stores/preferences", () => {
  it("persists only whitelisted preference keys (X16)", () => {
    const store = usePreferencesStore();
    store.setThemeMode("dark");
    store.setTimezone("UTC");
    const keys = Object.keys(window.localStorage);
    expect(keys.length).toBeGreaterThan(0);
    for (const key of keys) {
      expect(PREFERENCE_STORAGE_KEYS).toContain(key);
    }
    expect(window.localStorage.getItem("vidora-theme")).toBe("dark");
    expect(window.localStorage.getItem("vidora.timezone")).toBe("UTC");
  });

  it("cycles theme and exposes resolved state", () => {
    const store = usePreferencesStore();
    expect(store.themeMode).toBe("auto");
    store.cycleTheme();
    expect(store.themeMode).toBe("light");
    expect(store.resolvedTheme).toBe("light");
  });

  it("lets editors block timezone switches through a guard (U03)", () => {
    const store = usePreferencesStore();
    const unregister = store.registerTimezoneGuard(() => false);
    expect(store.setTimezone("UTC")).toBe(false);
    expect(store.timezone).toBe("Asia/Taipei");
    unregister();
    expect(store.setTimezone("UTC")).toBe(true);
    expect(store.timezone).toBe("UTC");
    expect(store.timezoneLabel).toBe("UTC");
  });

  it("falls back safely when stored values are corrupt (U06/X32)", () => {
    window.localStorage.setItem("vidora-theme", "neon");
    window.localStorage.setItem("vidora.timezone", "Mars/Olympus");
    const store = usePreferencesStore();
    expect(store.themeMode).toBe("auto");
    expect(store.timezone).toBe("Asia/Taipei");
  });
});
