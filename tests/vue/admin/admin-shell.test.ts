import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, shallowMount, type VueWrapper } from "@vue/test-utils";
import { createPinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import AdminShell from "@/features/admin/components/AdminShell.vue";

let wrapper: VueWrapper | null = null;
let fetchCalls: string[] = [];
let role = "admin";
let capabilities: string[] = [];
let budgets: Record<string, unknown> = {};

const readCapabilities = ["users.read", "overview.read", "services.read", "usage.read", "errors.read", "audit.read", "health.read", "costs.read", "quality.read", "jobs.read", "alerts.read"];

function jsonResponse(status: number, body: unknown): ResponseLike {
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (name: string) => (name.toLowerCase() === "content-type" ? "application/json" : null) },
    text: async () => JSON.stringify(body),
    blob: async () => new Blob(),
    json: async () => body,
  };
}

beforeEach(() => {
  fetchCalls = [];
  role = "admin";
  capabilities = [...readCapabilities, "settings.read", "keys.read", "feedback.read", "exports.read"];
  budgets = {};
  window.localStorage.clear();
  window.history.replaceState(null, "", "/admin");
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const url = new URL(String(input), window.location.href);
    fetchCalls.push(`${init?.method ?? "GET"} ${url.pathname}`);
    if (url.pathname === "/api/session") {
      return Promise.resolve(jsonResponse(200, {
        authenticated: true,
        admin_role: role,
        admin_capabilities: capabilities,
        email: "admin@vidora.test",
      }));
    }
    if (url.pathname === "/api/admin/overview") {
      return Promise.resolve(jsonResponse(200, { stats: {}, trend: [], services: [], period_days: 30 }));
    }
    if (["/api/admin/users", "/api/admin/errors", "/api/admin/audit"].includes(url.pathname)) {
      return Promise.resolve(jsonResponse(200, { items: [], total: 0, limit: 25, offset: 0 }));
    }
    if (url.pathname === "/api/admin/retention") {
      return Promise.resolve(jsonResponse(200, { usage_days: 90, error_days: 90, audit_days: 90, minimum_audit_days: 30 }));
    }
    if (url.pathname === "/api/admin/budgets") return Promise.resolve(jsonResponse(200, budgets));
    if (url.pathname === "/api/admin/membership/settings") {
      return Promise.resolve(jsonResponse(200, { registration_open: true }));
    }
    if (url.pathname === "/api/admin/megas4") return Promise.resolve(jsonResponse(200, { enabled: false }));
    if (url.pathname === "/api/app-version") {
      return Promise.resolve(jsonResponse(200, { revision: "a".repeat(64), version: "2.4.1" }));
    }
    return Promise.resolve(jsonResponse(404, {}));
  });
});

describe("admin grouped navigation", () => {
  it("opens users by default and only loads the view selected within a group", async () => {
    wrapper = shallowMount(AdminShell, { global: { plugins: [createPinia()] } });
    await flushPromises();
    expect(wrapper.findAll(".admin-main-nav a").map((link) => link.text())).toEqual(["使用者", "AI 設定", "系統管理"]);
    expect(wrapper.get("h1").text()).toBe("使用者管理");
    expect(fetchCalls.filter((call) => call.startsWith("GET /api/admin/"))).toEqual([
      "GET /api/admin/users", "GET /api/admin/membership/settings",
    ]);

    await wrapper.get('.admin-main-nav a[href="#errors"]').trigger("click");
    await flushPromises();
    expect(wrapper.get("h1").text()).toBe("服務錯誤紀錄");
    expect(wrapper.find('a[href="#backups"]').exists()).toBe(false);
    expect(wrapper.get('.admin-topic-nav a[href="#mega-s4"]').text()).toBe("影片儲存");

    await wrapper.get('.admin-topic-nav a[href="#mega-s4"]').trigger("click");
    await flushPromises();
    expect(fetchCalls).toContain("GET /api/admin/megas4");
    expect(fetchCalls).not.toContain("GET /api/admin/backups");

    window.history.back();
    await vi.waitFor(() => expect(wrapper?.get("h1").text()).toBe("服務錯誤紀錄"));
    window.history.forward();
    await vi.waitFor(() => expect(wrapper?.get("h1").text()).toBe("MEGA S4 儲存"));
  });

  it.each(["backups", "restic", "google-drive"])("falls back from a retired bookmark %s", async (section) => {
    window.history.replaceState(null, "", `/admin#${section}`);
    wrapper = shallowMount(AdminShell, { global: { plugins: [createPinia()] } });
    await flushPromises();
    expect(wrapper.get("h1").text()).toBe("使用者管理");
    expect(fetchCalls.filter((call) => call.startsWith("GET /api/admin/"))).toEqual([
      "GET /api/admin/users", "GET /api/admin/membership/settings",
    ]);
  });

  it("keeps the form draft when browser Forward supersedes a Back confirmation", async () => {
    capabilities.push("settings.write");
    window.history.replaceState(null, "", "/admin#errors");
    const shell = mount(AdminShell, { attachTo: document.body, global: { plugins: [createPinia()], stubs: { teleport: true } } });
    wrapper = shell;
    await flushPromises();
    await shell.get('.admin-topic-nav a[href="#audit"]').trigger("click");
    await shell.get('.admin-view-nav a[href="#retention"]').trigger("click");
    await vi.waitFor(() => expect(shell.find("#retention-usage_days").exists()).toBe(true));
    await shell.get<HTMLInputElement>("#retention-usage_days").setValue("120");

    window.history.back();
    await vi.waitFor(() => expect(shell.text()).toContain("放棄尚未儲存的保留政策？"));
    window.history.forward();
    await vi.waitFor(() => expect(shell.text()).not.toContain("放棄尚未儲存的保留政策？"));

    expect(window.location.hash).toBe("#retention");
    expect(shell.get<HTMLInputElement>("#retention-usage_days").element.value).toBe("120");
    expect(shell.get(".dirty-label").text()).toBe("有尚未儲存的變更");
    expect(fetchCalls.filter((call) => call === "GET /api/admin/retention")).toHaveLength(1);
  });

  it("loads the most recent owner budgets before opening the replace-all editor", async () => {
    capabilities.push("budgets.read", "budgets.write");
    budgets = { global_usd: "100", warn_percent: "80", per_owner_usd: {} };
    window.history.replaceState(null, "", "/admin#budgets");
    const shell = mount(AdminShell, { attachTo: document.body, global: { plugins: [createPinia()], stubs: { teleport: true } } });
    wrapper = shell;
    await flushPromises();
    const edit = shell.get(".panel-heading button");
    expect(edit.text()).toBe("編輯預算");

    budgets = { global_usd: "250", warn_percent: "85", per_owner_usd: { "member@vidora.test": "45" } };
    await edit.trigger("click");
    await vi.waitFor(() => expect(shell.find("#budget-global").exists()).toBe(true));

    expect(shell.get<HTMLInputElement>("#budget-global").element.value).toBe("250");
    expect(shell.get<HTMLTextAreaElement>("#budget-owners").element.value).toBe("member@vidora.test=45");
    expect(fetchCalls.filter((call) => call === "GET /api/admin/budgets")).toHaveLength(2);
  });

  it.each(["operator", "viewer"])("uses the first permitted view for a %s with a restricted bookmark", async (adminRole) => {
    role = adminRole;
    capabilities = readCapabilities;
    window.history.replaceState(null, "", "/admin#mega-s4");
    wrapper = shallowMount(AdminShell, { global: { plugins: [createPinia()] } });
    await flushPromises();
    expect(wrapper.get("h1").text()).toBe("使用者管理");
    expect(fetchCalls.filter((call) => call.startsWith("GET /api/admin/"))).toEqual(["GET /api/admin/users"]);
    await wrapper.get('.admin-main-nav a[href="#errors"]').trigger("click");
    await flushPromises();
    expect(wrapper.find('a[href="#backups"]').exists()).toBe(false);
    expect(wrapper.find('a[href="#feedback"]').exists()).toBe(false);
  });
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = null;
  document.body.replaceChildren();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("admin app version", () => {
  it("shows the version returned by the app-version endpoint", async () => {
    wrapper = shallowMount(AdminShell, { global: { plugins: [createPinia()] } });
    await flushPromises();

    expect(fetchCalls).toContain("GET /api/app-version");
    expect(wrapper.find(".app-version").text()).toBe("版本 2.4.1");
  });
});

it("invites selected accounts and requires confirmation before applying an evaluated prompt", async () => {
  window.history.replaceState(null, "", "/admin#ask-prompts");
  const base = "/api/admin/ask-prompts";
  const id = "learning-round";
  const roundPath = `${base}/rounds/${id}`;
  const reviewer = "guest@example.test";
  const revisions: unknown[] = [];
  const invitations: unknown[] = [];
  let invited = false;
  let phase = "development";
  let guidance = "";
  let revision = 0;
  const fetch = vi.fn((input: string | URL | Request, init?: RequestInit) => {
    const url = new URL(String(input), window.location.href);
    const method = init?.method ?? "GET";
    const round = { id, model: "mock", phase, status: "ready", created_at: "2026-01-02T03:00:00Z" };
    let status = 200;
    let data: unknown;
    switch (url.pathname) {
      case "/api/session":
        data = { authenticated: true, is_admin: true, admin_role: "admin", admin_capabilities: ["settings.read", "settings.write"] };
        break;
      case "/api/app-version":
        data = { version: "1.97.0", revision: "a".repeat(64) };
        break;
      case base:
        data = { active: { id: guidance ? id : "", guidance, revision }, versions: [], rounds: [round] };
        break;
      case roundPath:
        data = {
          round: { ...round, baseline_revision: 0, baseline_guidance: "", candidate: "引用有根據的字幕", report_revision: "a".repeat(64), requests: 28 },
          can_apply: phase === "holdout" && revision === 0, reviewers: invited ? [{ email: reviewer }] : [], votes: [], cases: [],
        };
        break;
      case "/api/admin/users":
        data = { items: [{ email: reviewer, display_name: "評選者" }] };
        expect(url.searchParams.get("enabled")).toBe("1");
        break;
      case `${roundPath}/reviewers`:
        expect(method).toBe("PUT");
        invitations.push(JSON.parse(String(init?.body)));
        invited = true;
        data = { ok: true };
        break;
      case `${roundPath}/validate`:
        expect(method).toBe("POST");
        phase = "holdout";
        status = 202;
        data = { id };
        break;
      case `${base}/active`:
        expect(method).toBe("PUT");
        revisions.push(JSON.parse(String(init?.body)));
        revision += 1;
        guidance = "引用有根據的字幕";
        data = { ok: true };
        break;
      default:
        status = 404;
        data = { error: "找不到測試路由" };
    }
    return Promise.resolve(jsonResponse(status, data));
  });
  vi.stubGlobal("fetch", fetch);
  const shell = mount(AdminShell, {
    attachTo: document.body, global: { plugins: [createPinia()], stubs: { teleport: true } },
  });
  wrapper = shell;
  const button = (label: string) => shell.findAll("button").find((node) => node.text() === label);
  const click = async (label: string) => {
    const target = button(label);
    expect(target, label).toBeDefined();
    await target?.trigger("click");
    await flushPromises();
  };
  await flushPromises();
  expect(shell.get("h1").text()).toBe("Ask AI Learning Loop");
  expect(button("套用為正式提示詞")).toBeUndefined();
  await shell.get("input[type='search']").setValue(reviewer);
  await click("搜尋");
  await shell.get("input[type='checkbox']").setValue(true);
  await click("儲存參與者名單");
  expect(invitations).toEqual([{ emails: [reviewer] }]);

  await click("驗證候選版本");
  expect(shell.get("[role='dialog']").text()).toContain("18 次 AI 請求");
  await click("開始驗證");
  await click("套用為正式提示詞");
  expect(revisions).toEqual([]);
  await click("確認套用");
  expect(revisions).toEqual([{ expected_revision: 0, version_id: id, action: "apply", report_revision: "a".repeat(64) }]);
});

it("requires a complete listen for each STT label and exports only saved approvals", async () => {
  window.history.replaceState(null, "", "/admin#stt");
  const model = "mlx-community/cohere-transcribe-2.0-bf16";
  const writes: unknown[] = [];
  const hint = "嗯我我先说一下刚才的情况，等一下再问。";
  const samples = ["a", "b"].map((id, i) => ({
    id, hint, speaker: "", start_ms: 1000 + 8000 * i, end_ms: 6500 + 8000 * i,
    review: { id, text: "", language: "", revision: 0, status: "pending" },
  }));
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const url = new URL(String(input), window.location.href);
    let data: unknown;
    switch (url.pathname) {
      case "/api/session":
        data = { authenticated: true, is_admin: true, admin_role: "admin", admin_capabilities: ["settings.read", "settings.write"] };
        break;
      case "/api/app-version":
        data = { revision: "a".repeat(64), version: "1.0.0" };
        break;
      case "/api/admin/stt":
        data = { local: true, model, more: false, videos: [{ id: "clip", title: "試聽", duration_ms: 16000 }] };
        break;
      case "/api/admin/stt/samples":
        expect(url.searchParams.get("video_id")).toBe("clip");
        if (init?.method === "PUT") {
          const row = JSON.parse(String(init.body)) as Record<string, unknown>;
          writes.push(row);
          data = { ...row, revision: 1 };
        } else data = { raw: true, model, samples, source_version: 1 };
        break;
      default: return Promise.resolve(jsonResponse(404, {}));
    }
    return Promise.resolve(jsonResponse(200, data));
  });
  vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue(undefined);
  vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => undefined);
  const shell = mount(AdminShell, { global: { plugins: [createPinia()] } });
  wrapper = shell;
  await vi.waitFor(() => expect(shell.find(".stt label select").exists()).toBe(true));
  await shell.get(".stt label select").setValue("clip");
  await flushPromises();
  const sound = shell.get<HTMLAudioElement>("audio");
  const replay = shell.get("article .line button");
  const accept = shell.get<HTMLButtonElement>("article button.primary");
  expect(shell.get("blockquote").text()).toBe(hint);
  expect(accept.element.disabled).toBe(true);
  await replay.trigger("click");
  expect(sound.element.currentTime).toBe(1);
  sound.element.currentTime = 6.6;
  await sound.trigger("timeupdate");
  expect(accept.element.disabled).toBe(true);
  Object.defineProperty(sound.element, "played", { value: { length: 1, start: () => 1, end: () => 6.6 } });
  await replay.trigger("click");
  sound.element.currentTime = 6.6;
  await sound.trigger("timeupdate");
  expect(accept.element.disabled).toBe(false);
  const edited = "嗯我我先說一下剛才的情況，等一下再問。";
  await shell.get("textarea").setValue(edited);
  expect(shell.find("a[download]").exists()).toBe(false);
  await accept.trigger("click");
  await flushPromises();
  expect(writes).toEqual([{ id: "a", text: edited, language: "zh", revision: 0, status: "approved" }]);
  expect(shell.get("a[download]").attributes("href")).toBe("/api/admin/stt/export?video_id=clip");
  expect(accept.element.disabled).toBe(true);
  expect(shell.text()).toContain("1 待核對");
});
