import { describe, expect, it } from "vitest";
import {
  createTimezoneService,
  DEFAULT_TIMEZONE,
  TIMEZONE_STORAGE_KEY,
} from "@/composables/useTimezone";
import type { KeyValueStore } from "@/core/storage";

// 計畫 U02/U03/X18/X32: `vidora.timezone` keeps the legacy two-zone semantics;
// switching is blocked while an editor holds a draft (guard + the legacy
// cancelable `vidora:timezone-beforechange` event); bad stored values fall back.

function fakeStorage(initial: Record<string, string> = {}): KeyValueStore & { data: Map<string, string> } {
  const data = new Map(Object.entries(initial));
  return {
    data,
    getItem: (key) => data.get(key) ?? null,
    setItem: (key, value) => { data.set(key, value); },
    removeItem: (key) => { data.delete(key); },
  };
}

/** DOM node as event target: supports the cancelable legacy custom events. */
function eventTarget(): EventTarget {
  return document.createElement("div");
}

function storageEvent(key: string | null): Event {
  return Object.assign(new Event("storage"), { key });
}

describe("composables/useTimezone zone state (U02)", () => {
  it("defaults to the legacy Taiwan zone and honors stored values", () => {
    expect(createTimezoneService({ storage: fakeStorage(), events: eventTarget() }).zone.value)
      .toBe(DEFAULT_TIMEZONE);
    const service = createTimezoneService({
      storage: fakeStorage({ [TIMEZONE_STORAGE_KEY]: "UTC" }),
      events: eventTarget(),
    });
    expect(service.zone.value).toBe("UTC");
    expect(service.label.value).toBe("UTC");
  });

  it("falls back safely on corrupt stored values (X32/U06)", () => {
    const service = createTimezoneService({
      storage: fakeStorage({ [TIMEZONE_STORAGE_KEY]: "Europe/Paris" }),
      events: eventTarget(),
    });
    expect(service.zone.value).toBe("Asia/Taipei");
  });

  it("persists switches to the whitelisted key only", () => {
    const storage = fakeStorage({ other: "keep" });
    const service = createTimezoneService({ storage, events: eventTarget() });
    expect(service.set("UTC")).toBe(true);
    expect(storage.data.get(TIMEZONE_STORAGE_KEY)).toBe("UTC");
    expect(storage.data.get("other")).toBe("keep");
    expect(service.set("UTC")).toBe(false); // same value: no-op
    expect(service.set("Mars/Olympus")).toBe(false); // invalid: refused
  });
});

describe("composables/useTimezone edit-draft protection (U03)", () => {
  it("blocks switching while a registered guard refuses", () => {
    const service = createTimezoneService({ storage: fakeStorage(), events: eventTarget() });
    const unregister = service.registerChangeGuard(() => "有未儲存的編輯內容。");
    expect(service.set("UTC")).toBe(false);
    expect(service.zone.value).toBe("Asia/Taipei");
    unregister();
    expect(service.set("UTC")).toBe(true);
  });

  it("honors the legacy cancelable beforechange event and fires change after", () => {
    const target = eventTarget();
    const service = createTimezoneService({ storage: fakeStorage(), events: target });
    let changes = 0;
    target.addEventListener("vidora:timezone-change", () => { changes += 1; });
    const veto = (event: Event): void => event.preventDefault();
    target.addEventListener("vidora:timezone-beforechange", veto);
    expect(service.set("UTC")).toBe(false);
    expect(service.zone.value).toBe("Asia/Taipei");
    expect(changes).toBe(0);

    target.removeEventListener("vidora:timezone-beforechange", veto);
    expect(service.set("UTC")).toBe(true);
    expect(changes).toBe(1);
  });
});

describe("composables/useTimezone cross-tab sync", () => {
  it("applies storage events without re-persisting", () => {
    const storage = fakeStorage();
    const target = eventTarget();
    const service = createTimezoneService({ storage, events: target });
    storage.data.set(TIMEZONE_STORAGE_KEY, "UTC");
    target.dispatchEvent(storageEvent(TIMEZONE_STORAGE_KEY));
    expect(service.zone.value).toBe("UTC");
    // set(..., false) — the event handler must not write the key back.
    expect(storage.data.size).toBe(1);

    storage.data.set(TIMEZONE_STORAGE_KEY, "Europe/Paris");
    target.dispatchEvent(storageEvent(TIMEZONE_STORAGE_KEY));
    expect(service.zone.value).toBe(DEFAULT_TIMEZONE); // legacy fallback (timezone.ts:139)
    target.dispatchEvent(storageEvent("unrelated"));
    expect(service.zone.value).toBe(DEFAULT_TIMEZONE);
  });

  it("converts display/input through the service exactly once (X18)", () => {
    const service = createTimezoneService({ storage: fakeStorage(), events: eventTarget() });
    const iso = "2026-01-02T03:04:05.000Z";
    const shown = service.toInput(iso);
    expect(shown).toBe("2026-01-02T11:04:05");
    expect(service.fromInput(shown)).toBe(iso);
    expect(service.format(iso)).toContain("11:04:05");
    expect(service.shiftDaily("23:30", true)).toBe("15:30");
    expect(() => service.fromInput("bad-value")).toThrow("日期時間格式不正確。");
  });

  it("removes listeners on dispose", () => {
    const storage = fakeStorage();
    const target = eventTarget();
    const service = createTimezoneService({ storage, events: target });
    service.dispose();
    storage.data.set(TIMEZONE_STORAGE_KEY, "UTC");
    target.dispatchEvent(storageEvent(TIMEZONE_STORAGE_KEY));
    expect(service.zone.value).toBe("Asia/Taipei");
  });
});
