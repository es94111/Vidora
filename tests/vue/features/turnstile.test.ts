import { afterEach, describe, expect, it } from "vitest";
import {
  mountTurnstile,
  TURNSTILE_SCRIPT_URL,
  type TurnstileHandlers,
  type TurnstileHost,
  type TurnstileOptions,
  type TurnstileWidget,
} from "@/features/auth/turnstile";

// A03：Turnstile 成功、失敗、過期、重複掛載 —— 只有一個有效 widget／提交；
// 可重試且清理完整（render 回呼不被重繪觸發第二次）。

interface RenderRecord {
  target: string | HTMLElement;
  options: TurnstileOptions;
}

interface FakeApi extends TurnstileWidget {
  renders: RenderRecord[];
  resets: number;
  removed: Array<string | number | HTMLElement | undefined>;
}

function fakeTurnstile(): FakeApi {
  const api: FakeApi = {
    renders: [],
    resets: 0,
    removed: [],
    render(target, options) {
      api.renders.push({ target, options });
      return "widget-1";
    },
    reset(id) {
      expect(id).toBe("widget-1");
      api.resets += 1;
    },
    remove(widget) {
      api.removed.push(widget);
    },
  };
  return api;
}

function fakeHandlers(): TurnstileHandlers & { calls: string[] } {
  const calls: string[] = [];
  return {
    calls,
    onReady: () => calls.push("ready"),
    onExpired: () => calls.push("expired"),
    onError: () => calls.push("error"),
    onScriptError: () => calls.push("script-error"),
  };
}

const appended: HTMLScriptElement[] = [];

function currentScript(): HTMLScriptElement | null {
  const script = document.querySelector<HTMLScriptElement>(`script[src="${TURNSTILE_SCRIPT_URL}"]`);
  if (script && !appended.includes(script)) appended.push(script);
  return script;
}

afterEach(() => {
  for (const script of appended) script.remove();
  appended.length = 0;
  document.head.querySelectorAll(`script[src="${TURNSTILE_SCRIPT_URL}"]`).forEach((node) => node.remove());
  document.body.innerHTML = "";
});

describe("features/auth/turnstile（A03 生命週期）", () => {
  it("renders exactly one widget with the legacy callback shape", () => {
    const api = fakeTurnstile();
    const handlers = fakeHandlers();
    const target = document.createElement("div");
    const controller = mountTurnstile({
      target,
      siteKey: "site-key",
      action: "login",
      handlers,
      host: { turnstile: api },
    });
    expect(api.renders).toHaveLength(1);
    expect(api.renders[0].target).toBe(target);
    expect(api.renders[0].options.sitekey).toBe("site-key");
    expect(api.renders[0].options.action).toBe("login");

    // 成功／過期／失敗三條回呼（login.ts:133-140）。
    api.renders[0].options.callback();
    api.renders[0].options["expired-callback"]();
    api.renders[0].options["error-callback"]();
    expect(handlers.calls).toEqual(["ready", "expired", "error"]);
    controller.dispose();
  });

  it("never renders a second widget from re-entry and removes the widget on dispose", () => {
    const api = fakeTurnstile();
    const target = document.createElement("div");
    const controller = mountTurnstile({
      target,
      siteKey: "site-key",
      action: "login",
      handlers: fakeHandlers(),
      host: { turnstile: api },
    });
    // Vue 重繪重跑掛載路徑：同一 controller 內的 render 只發生一次。
    controller.reset();
    expect(api.renders).toHaveLength(1);
    expect(api.resets).toBe(1);
    controller.dispose();
    expect(api.removed).toEqual(["widget-1"]);
  });

  it("fences late callbacks after dispose (掛載/卸載清理完整)", () => {
    const api = fakeTurnstile();
    const handlers = fakeHandlers();
    const controller = mountTurnstile({
      target: document.createElement("div"),
      siteKey: "site-key",
      action: "login",
      handlers,
      host: { turnstile: api },
    });
    const options = api.renders[0].options;
    controller.dispose();
    options.callback();
    options["expired-callback"]();
    options["error-callback"]();
    expect(handlers.calls).toEqual([]);
  });

  it("keeps one live widget across a remount and ignores the disposed load", () => {
    const api = fakeTurnstile();
    const host: TurnstileHost = {};
    const handlers = fakeHandlers();
    const first = mountTurnstile({
      target: document.createElement("div"),
      siteKey: "site-key",
      action: "login",
      handlers,
      host,
    });
    const script = currentScript();
    first.dispose();
    host.turnstile = api;
    // 舊 controller 的 script onload 不得再渲染出 widget。
    script?.dispatchEvent(new Event("load"));
    expect(api.renders).toHaveLength(0);

    const second = mountTurnstile({
      target: document.createElement("div"),
      siteKey: "site-key",
      action: "login",
      handlers: fakeHandlers(),
      host,
    });
    expect(api.renders).toHaveLength(1);
    second.dispose();
  });

  it("clears a script that loaded without providing a widget API", async () => {
    const handlers = fakeHandlers();
    const controller = mountTurnstile({
      target: document.createElement("div"),
      siteKey: "site-key",
      action: "login",
      handlers,
      host: {},
    });
    currentScript()?.dispatchEvent(new Event("load"));
    await Promise.resolve();
    expect(handlers.calls).toEqual(["script-error"]);
    expect(currentScript()).toBeNull();
    controller.dispose();
  });

  it("reports script load failure through onScriptError (login.ts:138-139)", async () => {
    const host: TurnstileHost = {};
    const handlers = fakeHandlers();
    const controller = mountTurnstile({
      target: document.createElement("div"),
      siteKey: "site-key",
      action: "login",
      handlers,
      host,
    });
    currentScript()?.dispatchEvent(new Event("error"));
    await Promise.resolve();
    expect(handlers.calls).toEqual(["script-error"]);
    controller.dispose();
  });

  it("reuses the existing script tag instead of mounting a duplicate challenge script", () => {
    const host: TurnstileHost = {};
    const handlers = fakeHandlers();
    mountTurnstile({
      target: document.createElement("div"),
      siteKey: "site-key",
      action: "login",
      handlers,
      host,
    });
    mountTurnstile({
      target: document.createElement("div"),
      siteKey: "site-key",
      action: "login",
      handlers: fakeHandlers(),
      host,
    });
    const scripts = document.head.querySelectorAll(`script[src="${TURNSTILE_SCRIPT_URL}"]`);
    expect(scripts).toHaveLength(1);
  });
});

describe("features/auth/turnstile script retry（A03）", () => {
  it("removes the failed script tag so an in-document retry mounts a fresh one", async () => {
    const host: TurnstileHost = {};
    mountTurnstile({
      target: document.createElement("div"),
      siteKey: "site-key",
      action: "login",
      handlers: fakeHandlers(),
      host,
    });
    currentScript()?.dispatchEvent(new Event("error"));
    await Promise.resolve();
    expect(document.querySelector(`script[src="${TURNSTILE_SCRIPT_URL}"]`)).toBeNull(); // dead tag removed

    // A retry must create a fresh script and render once the API arrives —
    // never hang on the dead tag's already-fired events.
    const api = fakeTurnstile();
    const handlers = fakeHandlers();
    const controller = mountTurnstile({
      target: document.createElement("div"),
      siteKey: "site-key",
      action: "login",
      handlers,
      host,
    });
    const script = currentScript();
    expect(script).not.toBeNull();
    Reflect.set(host, "turnstile", api);
    script?.dispatchEvent(new Event("load"));
    await Promise.resolve();
    expect(api.renders).toHaveLength(1);
    controller.dispose();
  });
});
