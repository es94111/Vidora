/**
 * Storage access that can never throw (計畫 U06、X32).
 *
 * localStorage / sessionStorage may be blocked entirely (private mode, policy)
 * or throw on individual operations; the shared preference services must still
 * work with in-memory state and fall back safely. Migration never calls
 * `localStorage.clear()` (計畫 5.6) and never touches keys outside its
 * whitelist (X16).
 */

export interface KeyValueStore {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export function safeGet(store: KeyValueStore | null | undefined, key: string): string | null {
  if (!store) return null;
  try {
    return store.getItem(key);
  } catch {
    // A blocked storage backend must not break the page (U06).
    return null;
  }
}

export function safeSet(store: KeyValueStore | null | undefined, key: string, value: string): boolean {
  if (!store) return false;
  try {
    store.setItem(key, value);
    return true;
  } catch {
    // The current tab keeps working without browser storage.
    return false;
  }
}

export function safeRemove(store: KeyValueStore | null | undefined, key: string): void {
  if (!store) return;
  try {
    store.removeItem(key);
  } catch {
    // Ignore: an unavailable backend has nothing to forget.
  }
}

/**
 * Parse a stored JSON value without ever throwing. Returns `undefined` for
 * missing, empty or corrupt values so callers fall back to safe defaults
 * instead of failing startup (X32).
 */
export function parseJsonValue(raw: string | null): unknown {
  if (raw === null || raw.trim() === "") return undefined;
  try {
    return JSON.parse(raw) as unknown;
  } catch {
    return undefined;
  }
}

/** Resolve a browser storage backend, tolerating access-time exceptions. */
export function windowStorage(kind: "local" | "session"): KeyValueStore | null {
  try {
    return kind === "local" ? window.localStorage : window.sessionStorage;
  } catch {
    return null;
  }
}

/**
 * Read `StorageEvent.key` from a dispatched event without assuming its class
 * (`null` = storage.clear() elsewhere; `undefined` = a non-storage event).
 */
export function eventStorageKey(event: Event): string | null | undefined {
  return "key" in event ? (event.key as string | null) : undefined;
}
