import { describe, expect, it } from "vitest";
import {
  parseJsonValue,
  safeGet,
  safeRemove,
  safeSet,
  windowStorage,
  type KeyValueStore,
} from "@/core/storage";

// 計畫 U06/X32: storage access can never throw; corrupt JSON values collapse
// to "missing" so callers fall back to safe defaults.

function throwingStore(): KeyValueStore {
  return {
    getItem: () => { throw new Error("blocked"); },
    setItem: () => { throw new Error("blocked"); },
    removeItem: () => { throw new Error("blocked"); },
  };
}

describe("core/storage safety (U06)", () => {
  it("never throws on blocked backends", () => {
    const store = throwingStore();
    expect(safeGet(store, "k")).toBeNull();
    expect(safeSet(store, "k", "v")).toBe(false);
    expect(() => safeRemove(store, "k")).not.toThrow();
    expect(safeGet(null, "k")).toBeNull();
    expect(safeSet(null, "k", "v")).toBe(false);
    expect(() => safeRemove(undefined, "k")).not.toThrow();
  });

  it("parses stored JSON without throwing on corrupt values (X32)", () => {
    expect(parseJsonValue('{"a":1}')).toEqual({ a: 1 });
    expect(parseJsonValue("{corrupt")).toBeUndefined();
    expect(parseJsonValue(null)).toBeUndefined();
    expect(parseJsonValue("")).toBeUndefined();
    expect(parseJsonValue("null")).toBeNull();
  });

  it("resolves browser storages tolerantly", () => {
    expect(windowStorage("local")).not.toBeNull();
    expect(windowStorage("session")).not.toBeNull();
  });
});
