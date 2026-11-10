import { describe, expect, it } from "vitest";
import {
  createThemeService,
  NEXT_THEME_MODE,
  normalizeThemeMode,
  THEME_MODE_LABEL,
  THEME_STORAGE_KEY,
  themeToggleLabel,
  type ThemeMedia,
  type StorageEventSource,
} from "@/composables/useTheme";
import type { KeyValueStore } from "@/core/storage";

// 計畫 U01/U06/X17 + 5.6: `vidora-theme` keeps auto/light/dark semantics,
// cross-tab storage events and live OS switching; blocked/corrupt storage
// falls back to "auto". theme-boot stays the first-paint owner (X17) — this
// service only takes over later switching.

function fakeStorage(initial: Record<string, string> = {}): KeyValueStore & { data: Map<string, string>; broken: boolean } {
  const data = new Map(Object.entries(initial));
  return {
    data,
    broken: false,
    getItem(key) {
      if (this.broken) throw new Error("storage blocked");
      return data.get(key) ?? null;
    },
    setItem(key, value) {
      if (this.broken) throw new Error("storage blocked");
      data.set(key, value);
    },
    removeItem(key) {
      if (this.broken) throw new Error("storage blocked");
      data.delete(key);
    },
  };
}

function fakeMedia(matches: boolean): ThemeMedia & { emitChange(next: boolean): void } {
  let current = matches;
  const listeners = new Set<() => void>();
  return {
    get matches() { return current; },
    addEventListener(_type, listener) { listeners.add(listener); },
    removeEventListener(_type, listener) { listeners.delete(listener); },
    emitChange(next: boolean) {
      current = next;
      for (const listener of listeners) listener();
    },
  };
}

function fakeEvents(): StorageEventSource & { emit(key: string | null): void } {
  const listeners = new Set<(event: Event) => void>();
  return {
    addEventListener(_type, listener) { listeners.add(listener); },
    removeEventListener(_type, listener) { listeners.delete(listener); },
    emit(key: string | null) {
      for (const listener of listeners) listener(Object.assign(new Event("storage"), { key }));
    },
  };
}

function setup(initial: Record<string, string> = {}, mediaMatches = false) {
  const storage = fakeStorage(initial);
  const media = fakeMedia(mediaMatches);
  const events = fakeEvents();
  const root = document.createElement("div");
  const service = createThemeService({ storage, media, events, root, meta: null });
  return { storage, media, events, root, service };
}

describe("composables/useTheme mode semantics (U01)", () => {
  it("cycles auto → light → dark → auto like the legacy toggle", () => {
    const { service, storage } = setup();
    expect(normalizeThemeMode("purple")).toBe("auto");
    expect(service.mode.value).toBe("auto");
    service.cycleMode();
    expect(service.mode.value).toBe("light");
    service.cycleMode();
    expect(service.mode.value).toBe("dark");
    service.cycleMode();
    expect(service.mode.value).toBe("auto");
    expect(storage.data.get(THEME_STORAGE_KEY)).toBe("auto");
    expect(NEXT_THEME_MODE.auto).toBe("light");
    expect(THEME_MODE_LABEL.auto).toBe("跟隨系統");
  });

  it("resolves auto from the OS scheme and updates the root data attributes", () => {
    const { service, root, media } = setup({}, false);
    expect(service.resolved.value).toBe("dark"); // auto + no light preference
    expect(root.dataset.themeMode).toBe("auto");
    expect(root.dataset.theme).toBe("dark");
    media.emitChange(true);
    expect(service.resolved.value).toBe("light"); // OS switch live in auto
    expect(root.dataset.theme).toBe("light");
  });

  it("ignores OS switches outside auto mode", () => {
    const { service, media } = setup({ [THEME_STORAGE_KEY]: "light" }, true);
    expect(service.mode.value).toBe("light");
    expect(service.resolved.value).toBe("light");
    media.emitChange(false);
    expect(service.resolved.value).toBe("light");
  });

  it("keeps the legacy toggle label contract", () => {
    expect(themeToggleLabel("auto")).toBe("切換顯示主題，目前：跟隨系統，點擊切換為亮色");
    expect(themeToggleLabel("light")).toBe("切換顯示主題，目前：亮色，點擊切換為暗色");
    expect(themeToggleLabel("dark")).toBe("切換顯示主題，目前：暗色，點擊切換為跟隨系統");
  });
});

describe("composables/useTheme storage resilience (U01 跨分頁 / U06 / X32)", () => {
  it("applies cross-tab changes from the storage event", () => {
    const { service, events, storage } = setup();
    storage.data.set(THEME_STORAGE_KEY, "dark");
    events.emit(THEME_STORAGE_KEY);
    expect(service.mode.value).toBe("dark");
    events.emit("unrelated-key");
    expect(service.mode.value).toBe("dark");
    storage.data.delete(THEME_STORAGE_KEY);
    events.emit(null); // storage.clear() in another tab (theme.ts:103)
    expect(service.mode.value).toBe("auto");
  });

  it("falls back to auto when storage is blocked (U06)", () => {
    const storage = fakeStorage();
    storage.broken = true;
    const root = document.createElement("div");
    const service = createThemeService({ storage, media: fakeMedia(true), events: fakeEvents(), root, meta: null });
    expect(service.mode.value).toBe("auto");
    expect(() => service.setMode("dark")).not.toThrow();
    expect(service.mode.value).toBe("dark"); // switching still works in-memory
  });

  it("treats corrupt stored values as auto (X32)", () => {
    const { service } = setup({ [THEME_STORAGE_KEY]: "purple" });
    expect(service.mode.value).toBe("auto");
  });

  it("removes listeners on dispose", () => {
    const { service, events, media, storage } = setup();
    service.dispose();
    storage.data.set(THEME_STORAGE_KEY, "dark");
    events.emit(THEME_STORAGE_KEY);
    media.emitChange(true);
    expect(service.mode.value).toBe("auto");
  });
});
