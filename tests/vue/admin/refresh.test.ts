import { describe, expect, it } from "vitest";
import {
  computeInlineDirty,
  DEFAULT_AUTO_REFRESH_SECONDS,
  inlineFieldState,
  isAutoRefreshBlocked,
  readAutoRefreshSeconds,
  writeAutoRefreshSeconds,
  AUTO_REFRESH_KEY,
  type AutoRefreshBlockState,
} from "@/features/admin/refresh";
import { windowStorage } from "@/core/storage";

// M09／X23 自動刷新保護：dirty／modal／操作中／背景分頁不覆蓋輸入；
// interval 不累積由 usePoller 與 useAdminAutoRefresh 保證（poller.test.ts
// 已涵蓋 mount/unmount 不洩漏）。X16：localStorage 只保存刷新間隔。

function state(overrides: Partial<AutoRefreshBlockState> = {}): AutoRefreshBlockState {
  return {
    editorOpen: false,
    editorBusy: false,
    confirmOpen: false,
    pendingCount: 0,
    formDirty: false,
    formBusy: false,
    hidden: false,
    loadInFlight: false,
    updatePolling: false,
    backupRunning: false,
    inlineFormsDirty: false,
    focusInFormControl: false,
    ...overrides,
  };
}

describe("auto-refresh skip rules (M09/X23)", () => {
  it("a clean state refreshes", () => {
    expect(isAutoRefreshBlocked(state())).toBe(false);
  });

  it("each protection rule skips one tick on its own", () => {
    expect(isAutoRefreshBlocked(state({ editorOpen: true }))).toBe(true);
    expect(isAutoRefreshBlocked(state({ editorBusy: true }))).toBe(true);
    expect(isAutoRefreshBlocked(state({ confirmOpen: true }))).toBe(true);
    expect(isAutoRefreshBlocked(state({ pendingCount: 1 }))).toBe(true);
    expect(isAutoRefreshBlocked(state({ formDirty: true }))).toBe(true); // X23: dirty, not just modal
    expect(isAutoRefreshBlocked(state({ formBusy: true }))).toBe(true);
    expect(isAutoRefreshBlocked(state({ hidden: true }))).toBe(true); // 背景分頁略過
    expect(isAutoRefreshBlocked(state({ loadInFlight: true }))).toBe(true);
    expect(isAutoRefreshBlocked(state({ updatePolling: true }))).toBe(true);
    expect(isAutoRefreshBlocked(state({ backupRunning: true }))).toBe(true);
    expect(isAutoRefreshBlocked(state({ inlineFormsDirty: true }))).toBe(true);
    expect(isAutoRefreshBlocked(state({ focusInFormControl: true }))).toBe(true);
  });
});

describe("inline form baselines (M09, X16)", () => {
  it("password values are snapshotted as presence only", () => {
    const empty = inlineFieldState("", false, true);
    const filled = inlineFieldState("hunter2", false, true);
    const refilled = inlineFieldState("other-secret", false, true);
    expect(filled).not.toBe(empty);
    // Different secrets with the same presence look identical — nothing to leak.
    expect(filled).toBe(refilled);
  });

  it("a field added after the render starts clean; later edits mark dirty", () => {
    const first = computeInlineDirty([{ state: "a", baseline: undefined }]);
    expect(first.dirty).toBe(false);
    const second = computeInlineDirty([{ state: "b", baseline: "a" }]);
    expect(second.dirty).toBe(true);
    expect(second.baselines).toEqual(["a"]);
  });
});

describe("vidora.admin-auto-refresh preference", () => {
  it("defaults to 30 秒 and rejects missing/corrupt/unknown values", () => {
    window.localStorage.clear();
    expect(readAutoRefreshSeconds(windowStorage("local"))).toBe(DEFAULT_AUTO_REFRESH_SECONDS);
    window.localStorage.setItem(AUTO_REFRESH_KEY, "42");
    expect(readAutoRefreshSeconds(windowStorage("local"))).toBe(DEFAULT_AUTO_REFRESH_SECONDS);
    window.localStorage.setItem(AUTO_REFRESH_KEY, "corrupt");
    expect(readAutoRefreshSeconds(windowStorage("local"))).toBe(DEFAULT_AUTO_REFRESH_SECONDS);
    window.localStorage.setItem(AUTO_REFRESH_KEY, "0");
    expect(readAutoRefreshSeconds(windowStorage("local"))).toBe(0);
  });

  it("persists only the whitelisted interval (never a whole store)", () => {
    window.localStorage.clear();
    expect(writeAutoRefreshSeconds(60, windowStorage("local"))).toBe(true);
    expect(window.localStorage.getItem(AUTO_REFRESH_KEY)).toBe("60");
    // Unknown values normalize to the default instead of being stored raw.
    writeAutoRefreshSeconds(7, windowStorage("local"));
    expect(window.localStorage.getItem(AUTO_REFRESH_KEY)).toBe(String(DEFAULT_AUTO_REFRESH_SECONDS));
    expect(window.localStorage.length).toBe(1);
  });

  it("survives blocked storage without throwing", () => {
    const blocked = {
      getItem: () => { throw new Error("denied"); },
      setItem: () => { throw new Error("denied"); },
      removeItem: () => { throw new Error("denied"); },
    };
    expect(readAutoRefreshSeconds(blocked)).toBe(DEFAULT_AUTO_REFRESH_SECONDS);
    expect(writeAutoRefreshSeconds(15, blocked)).toBe(false);
  });
});
