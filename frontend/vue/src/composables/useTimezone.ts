/**
 * Timezone preference service (計畫 U02, U03, X18; storage contract 5.6).
 *
 * `vidora.timezone` keeps the legacy "Asia/Taipei" | "UTC" semantics
 * (frontend/src/timezone.ts): display formatting and datetime-local input
 * conversion each translate exactly once between display and UTC (X18), the
 * server contract stays milliseconds/UTC, and switching is blocked while an
 * editor holds a draft (U03) — via registered guards or the legacy cancelable
 * `vidora:timezone-beforechange` event. Cross-tab sync reuses the storage
 * event. Bad stored values fall back safely (U06/X32).
 */
import { computed, ref, type ComputedRef, type Ref } from "vue";
import {
  formatTimestamp,
  formatRelativeDate,
  fromInputValue,
  normalizeTimezone,
  shiftDailyTime,
  timezoneLabel,
  toInputValue,
  type TimezoneId,
  type TimeFormatOptions,
} from "../core/time";
import { eventStorageKey, safeGet, safeSet, windowStorage, type KeyValueStore } from "../core/storage";

export const TIMEZONE_STORAGE_KEY = "vidora.timezone";
export const DEFAULT_TIMEZONE: TimezoneId = "Asia/Taipei";

/** A guard blocks a switch by returning false or a reason string (U03). */
export type TimezoneChangeGuard = () => boolean | string;

export interface TimezoneEventSource {
  addEventListener(
    type: "storage" | "vidora:timezone-beforechange" | "vidora:timezone-change",
    listener: (event: Event) => void,
  ): void;
  removeEventListener(
    type: "storage" | "vidora:timezone-beforechange" | "vidora:timezone-change",
    listener: (event: Event) => void,
  ): void;
  dispatchEvent(event: Event): boolean;
}

export interface TimezoneDeps {
  storage?: KeyValueStore | null;
  events?: TimezoneEventSource | null;
}

export interface TimezoneService {
  zone: Ref<TimezoneId>;
  label: ComputedRef<string>;
  format(value: unknown, options?: TimeFormatOptions): string;
  formatRelative(value: unknown, now?: number): string;
  toInput(value: unknown, zone?: TimezoneId): string;
  fromInput(value: string, zone?: TimezoneId): string | null;
  shiftDaily(value: string, toUTC?: boolean, zone?: TimezoneId): string;
  /** Returns true when the switch happened. */
  set(value: string, persist?: boolean): boolean;
  /** Register an edit-draft guard; returns the unregister function. */
  registerChangeGuard(guard: TimezoneChangeGuard): () => void;
  dispose(): void;
}

export function createTimezoneService(deps: TimezoneDeps = {}): TimezoneService {
  const storage = deps.storage !== undefined ? deps.storage : windowStorage("local");
  const events: TimezoneEventSource | null = deps.events !== undefined ? deps.events : window;
  const guards = new Set<TimezoneChangeGuard>();

  const initial = normalizeTimezone(safeGet(storage, TIMEZONE_STORAGE_KEY)) ?? DEFAULT_TIMEZONE;
  const zone = ref<TimezoneId>(initial);
  const label = computed(() => timezoneLabel(zone.value));

  function set(value: string, persist = true): boolean {
    const next = normalizeTimezone(value);
    if (next === null || next === zone.value) return false;
    // U03: an editor with a draft blocks the switch before anything re-renders.
    for (const guard of guards) {
      const verdict = guard();
      if (verdict === false || typeof verdict === "string") return false;
    }
    const before = new CustomEvent("vidora:timezone-beforechange", {
      cancelable: true,
      detail: { zone: next },
    });
    if (events && !events.dispatchEvent(before)) return false;
    zone.value = next;
    if (persist) safeSet(storage, TIMEZONE_STORAGE_KEY, next);
    events?.dispatchEvent(new CustomEvent("vidora:timezone-change", { detail: { zone: next } }));
    return true;
  }

  const onStorage = (event: Event): void => {
    if (eventStorageKey(event) !== TIMEZONE_STORAGE_KEY) return;
    // Legacy handler (timezone.ts:139): an invalid cross-tab value falls back
    // to the default zone rather than keeping a stale one.
    const raw = safeGet(storage, TIMEZONE_STORAGE_KEY);
    set(normalizeTimezone(raw) ?? DEFAULT_TIMEZONE, false);
  };
  events?.addEventListener("storage", onStorage);

  return {
    zone,
    label,
    format: (value, options) => formatTimestamp(value, { zone: zone.value, ...options }),
    formatRelative: (value, now) => formatRelativeDate(value, now ?? Date.now(), zone.value),
    toInput: (value, target) => toInputValue(value, target ?? zone.value),
    fromInput: (value, target) => fromInputValue(value, target ?? zone.value),
    shiftDaily: (value, toUTC = false, target) => shiftDailyTime(value, toUTC, target ?? zone.value),
    set,
    registerChangeGuard(guard: TimezoneChangeGuard): () => void {
      guards.add(guard);
      return () => guards.delete(guard);
    },
    dispose(): void {
      guards.clear();
      events?.removeEventListener("storage", onStorage);
    },
  };
}

let shared: TimezoneService | null = null;

/** Page-level singleton: the selected zone must outlive any single component. */
export function useTimezone(deps?: TimezoneDeps): TimezoneService {
  if (deps) return createTimezoneService(deps);
  shared ??= createTimezoneService();
  return shared;
}
