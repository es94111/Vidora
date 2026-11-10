import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises } from "@vue/test-utils";
import AccountSecurityPanel from "@/features/account/components/AccountSecurityPanel.vue";
import { useJobsStore } from "@/stores/jobs";
import { createShellHarness, type ShellHarness } from "../workspace/shellHarness";

// P8 掛入（整合時以 <AccountSecurityPanel /> 掛入即可）：WorkspaceShell 的
// 帳號／安全入口對齊 app.ts:6552-6743 的入口語意 —— 開啟「帳號安全性」時
// 並行載入登入裝置（GET /api/user/sessions）與登入活動
// （GET /api/user/login-activity），A08 撤銷不誤清目前 session 的行為已在
// 元件內（tests/vue/account/account-panel.test.ts 已覆蓋）。
// 這裡只驗「掛載 smoke＋入口存在＋開啟即載入兩份清單」。

let harness: ShellHarness;
let requested: string[] = [];
let originalFetch: typeof globalThis.fetch;

beforeEach(() => {
  harness = createShellHarness();
  harness.reset();
  requested = [];
  useJobsStore().setDeps({
    client: {
      listJobs: async () => [],
      runJobAction: async () => undefined,
    },
    onTerminal: () => undefined,
  });
  originalFetch = globalThis.fetch;
  globalThis.fetch = (async (input: string | URL | Request) => {
    const path = new URL(String(input), "http://localhost/workspace").pathname;
    requested.push(path);
    const body = path === "/api/user/sessions"
      ? { sessions: [] }
      : path === "/api/user/login-activity"
        ? { events: [] }
        : {};
    return {
      ok: true,
      status: 200,
      headers: { get: () => "application/json" },
      text: async () => JSON.stringify(body),
      json: async () => body,
      blob: async () => new Blob(),
    };
  }) as unknown as typeof globalThis.fetch;
});

afterEach(() => {
  globalThis.fetch = originalFetch;
  harness.restore();
});

describe("features/account — P8 掛入工作區（掛載 smoke＋入口存在）", () => {
  it("mounts AccountSecurityPanel behind the workspace 帳號安全 entry and loads both lists on open", async () => {
    const wrapper = harness.mountShell();
    await flushPromises();

    // 入口存在於帳號區（#globalSession），面板未開啟時不載入敏感清單（M24/X16）。
    expect(wrapper.findComponent(AccountSecurityPanel).exists()).toBe(true);
    const entry = wrapper.findAll("button").find((button) => button.text() === "帳號安全");
    expect(entry).toBeTruthy();
    expect(entry?.attributes("disabled")).toBeUndefined();
    expect(requested).toEqual([]);

    await entry?.trigger("click");
    await flushPromises();

    // app.ts:6653 openSecurityDialog → 兩份清單並行載入。
    expect(requested).toContain("/api/user/sessions");
    expect(requested).toContain("/api/user/login-activity");

    // 掛載 smoke：裝置／活動區塊與撤銷／登出入口都在（A08 語意在元件內）。
    const text = wrapper.text();
    expect(text).toContain("登入裝置");
    expect(text).toContain("登入活動");
    expect(text).toContain("目前沒有其他已登入的裝置。");
    expect(text).toContain("最近 30 天沒有登入紀錄。");
    expect(text).toContain("登出所有裝置");
  });
});
