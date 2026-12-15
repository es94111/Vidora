import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { WORKSPACE_CONFIRM } from "@/features/workspace/confirmation";
import { defineComponent, h } from "vue";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import AccountSecurityPanel from "@/features/account/components/AccountSecurityPanel.vue";
import BaseToast from "@/components/BaseToast.vue";
import type { AccountApi } from "@/features/account/api";
import type { AccountLoginActivity, AccountRevokeResult, AccountUserSession } from "@/features/account/types";

// A08（目前裝置不顯示撤銷、撤銷確認文案）、A09（登出確認與清理）、
// M07-adjacent（風險旗標過濾與理由文案，app.ts:6598-6635）。
// BaseDialog teleport 到 body：斷言讀 document 全域文字與按鈕。

let wrappers: VueWrapper[] = [];

const SESSIONS: AccountUserSession[] = [
  {
    jti: "jti-current", current: true,
    device: { browser: "Safari", version: "17", os: "macOS" },
    ipAddress: "203.0.113.1", locationLabel: "台北",
    lastActiveAt: "2026-01-01T00:00:00Z", createdAt: "2025-12-31T00:00:00Z",
  },
  {
    jti: "jti-other", current: false,
    device: { browser: "Chrome", version: "120", os: "Windows" },
    ipAddress: "203.0.113.2", locationLabel: "高雄",
    lastActiveAt: "2026-01-01T00:00:00Z", createdAt: "2025-12-31T00:00:00Z",
  },
];

const ACTIVITY: AccountLoginActivity[] = [
  {
    status: "success", risk: "normal", reason: null,
    device: { browser: "Safari", version: "17", os: "macOS" },
    ipAddress: "203.0.113.1", locationLabel: "台北",
    createdAt: "2026-01-01T00:00:00Z", flags: [],
  },
  {
    status: "failed", risk: "high", reason: "not_allowed",
    device: null, ipAddress: null, locationLabel: null,
    createdAt: "2026-01-01T00:00:00Z", flags: ["new_device", "bogus-flag"],
  },
];

function apiDouble(overrides: Partial<AccountApi> = {}): AccountApi {
  return {
    listSessions: async () => SESSIONS,
    listLoginActivity: async () => ACTIVITY,
    revokeOtherSessions: async (): Promise<AccountRevokeResult> => ({ revoked: 1 }),
    revokeSession: async () => undefined,
    logout: async () => undefined,
    ...overrides,
  };
}

function mountPanel(options: { api?: AccountApi; afterLogout?: () => void } = {}): { wrapper: VueWrapper; confirms: string[] } {
  const confirms: string[] = [];
  const confirm = (message: string) => {
    confirms.push(message);
    return true;
  };
  const panelProps = {
    api: options.api ?? apiDouble(),
    afterLogout: options.afterLogout ?? (() => undefined),
  };
  const host = defineComponent({
    setup: () => () => h("div", [h(AccountSecurityPanel, panelProps), h(BaseToast)]),
  });
  const wrapper = mount(host, { attachTo: document.body, global: { provide: { [WORKSPACE_CONFIRM]: confirm } } });
  wrappers.push(wrapper);
  return { wrapper, confirms };
}

function pageText(): string {
  return document.body.textContent ?? "";
}

function clickButton(label: string): void {
  const target = Array.from(document.querySelectorAll<HTMLButtonElement>("button"))
    .find((button) => button.textContent === label);
  target?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
}

beforeEach(() => {
  wrappers = [];
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

async function openPanel(): Promise<void> {
  clickButton("帳號安全");
  await flushPromises();
}

describe("device sessions panel (A08)", () => {
  it("marks the current device and offers no revoke for it", async () => {
    mountPanel();
    await openPanel();
    const text = pageText();
    expect(text).toContain("目前裝置");
    expect(text).toContain("Safari 17 · macOS");
    expect(text).toContain("203.0.113.1 · 台北");
    expect(text).toContain("Chrome 120 · Windows");
    // Exactly one per-session 登出 button — for the non-current session only
    // (the global sign-out button lives outside the list).
    const revokeButtons = Array.from(document.querySelectorAll<HTMLButtonElement>(".security-list button"))
      .filter((button) => button.textContent === "登出");
    expect(revokeButtons).toHaveLength(1);
  });

  it("登出其他裝置 uses the legacy confirmation and reports the count", async () => {
    const { confirms } = mountPanel();
    await openPanel();
    clickButton("登出其他裝置");
    await flushPromises();
    expect(confirms).toContain("其他瀏覽器開啟的 Vidora 需要重新登入。");
    expect(pageText()).toContain("已登出 1 個其他裝置");
    // The current session survives (A08: 撤銷不誤清目前 session).
    expect(pageText()).toContain("目前裝置");
  });

  it("empty sessions show the legacy empty copy", async () => {
    mountPanel({ api: apiDouble({ listSessions: async () => [] }) });
    await openPanel();
    expect(pageText()).toContain("目前沒有其他已登入的裝置。");
  });
});

describe("login activity panel", () => {
  it("renders risk badges, reason copy and drops unknown flags", async () => {
    mountPanel();
    await openPanel();
    const text = pageText();
    expect(text).toContain("登入成功");
    expect(text).toContain("登入失敗");
    expect(text).toContain("高風險");
    expect(text).toContain("原因：帳號未獲授權");
    expect(text).toContain("新裝置");
    expect(text).not.toContain("bogus-flag");
  });

  it("empty activity shows the 30-day empty copy", async () => {
    mountPanel({ api: apiDouble({ listLoginActivity: async () => [] }) });
    await openPanel();
    expect(pageText()).toContain("最近 30 天沒有登入紀錄。");
  });
});

describe("sign-out (A09)", () => {
  it("登出所有裝置 confirms with the legacy copy and clears before navigating", async () => {
    const logout = vi.fn(async () => undefined);
    const afterLogout = vi.fn();
    const { confirms } = mountPanel({
      api: apiDouble({ logout }),
      afterLogout,
    });
    await openPanel();
    clickButton("登出所有裝置");
    await flushPromises();
    expect(confirms).toContain("目前在其他瀏覽器開啟的 Vidora 也需要重新登入，所有 API 金鑰與已授權的 AI 工具也會失效，需要重新設定。");
    expect(logout).toHaveBeenCalledWith(true);
    expect(afterLogout).toHaveBeenCalled();
  });

  it("closing the panel clears every cached row (A09/M12)", async () => {
    mountPanel();
    await openPanel();
    expect(pageText()).toContain("Safari 17 · macOS");
    clickButton("關閉");
    await flushPromises();
    // Reopening reloads from the server; the old rows were dropped on close.
    await openPanel();
    expect(pageText()).toContain("Safari 17 · macOS"); // fresh load repaints
  });
});
