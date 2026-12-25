import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import vm from "node:vm";

const source = readFileSync(new URL("../../static/login.js", import.meta.url), "utf8");

type LoginTestEvent = { preventDefault(): void };
type LoginTestWindowEvent = { persisted: boolean };
type LoginTestWindowHandler = (event?: LoginTestWindowEvent) => void;
type LoginTestElement = {
  attributes: Record<string, string>;
  handlers: Record<string, ((event: LoginTestEvent) => void) | undefined>;
  hidden: boolean;
  submissions: number;
  disabled?: boolean;
  textContent?: string;
  href?: string;
  action?: string;
  setAttribute(name: string, value: string): void;
  addEventListener(name: string, handler: (event: LoginTestEvent) => void): void;
  submit(): void;
};
type LoginTestScript = {
  src: string;
  onload: () => void;
  onerror: () => void;
};
type LoginTestTurnstileOptions = {
  sitekey: string;
  action: string;
  callback: (token: string) => void;
  "expired-callback": () => void;
  "error-callback": () => void;
};
type LoginTestAbortSignal = { aborted: boolean };
type LoginTestFetchConfig = {
  method?: string;
  body?: string;
  headers: Record<string, string>;
  signal: LoginTestAbortSignal;
  credentials?: string;
  cache?: string;
};
type LoginTestRequest = LoginTestFetchConfig & { path: string };
type LoginTestTokenFields = { "cf-turnstile-response"?: string };
type LoginTestFinish = () => void;
type LoginTestPageOptions = {
  enabled?: boolean;
  fail?: boolean;
  limited?: boolean;
  search?: string;
  shared?: boolean;
  pathname?: string;
  authorizationUrl?: string;
  oauthStatus?: number;
  oauthWait?: Promise<void> | null;
};
type LoginTestPage = {
  elements: Map<string, LoginTestElement>;
  scripts: LoginTestScript[];
  click(): boolean | undefined;
  requests: LoginTestRequest[];
  destinations: string[];
  advance(seconds: number): void;
  hide(): void;
  show(persisted: boolean): void;
  readonly reloads: number;
  readonly resets: number;
  readonly options: LoginTestTurnstileOptions;
};

async function page({enabled = true, fail = false, limited = false, search = "", shared = false,
  pathname = shared ? "/s/external_token/login" : "/login",
  authorizationUrl = "https://accounts.google.com/authorize", oauthStatus = limited ? 429 : 200, oauthWait = null}: LoginTestPageOptions = {}): Promise<LoginTestPage> {
  const elements = new Map<string, LoginTestElement>();
  const scripts: LoginTestScript[] = [];
  let options!: LoginTestTurnstileOptions;
  let now = 0;
  let tick!: (() => void) | null;
  let resets = 0;
  let reloads = 0;
  const events = new Map<string, LoginTestWindowHandler>();
  const requests: LoginTestRequest[] = [];
  const destinations: string[] = [];
  for (const id of ["googleLoginButton", "loginForm", "loginError", ...(shared ? ["shareLoginBack"] : [])]) {
    elements.set(id, {
      attributes: {}, handlers: {}, hidden: true, submissions: 0,
      setAttribute(this: LoginTestElement, name: string, value: string) { this.attributes[name] = value; },
      addEventListener(this: LoginTestElement, name: string, handler: (event: LoginTestEvent) => void) { this.handlers[name] = handler; },
      submit(this: LoginTestElement) { this.submissions += 1; },
    });
  }
  const context = {
    URL, URLSearchParams, AbortController,
    FormData: class { *[Symbol.iterator]() { if (enabled) yield ["cf-turnstile-response", "token"]; } },
    Date: {now: () => now},
    setInterval: (callback: () => void) => { tick = callback; return 1; },
    clearInterval: () => { tick = null; },
    window: {
      addEventListener(name: string, handler: LoginTestWindowHandler) { events.set(name, handler); },
      location: {pathname, search, assign: (url: string) => destinations.push(url), reload() { reloads += 1; }},
      turnstile: {
        render(selector: string, config: LoginTestTurnstileOptions) { assert.equal(selector, "#loginChallenge"); options = config; return "login-widget"; },
        reset(id: string) { assert.equal(id, "login-widget"); resets += 1; },
      },
    },
    document: {
      getElementById(id: string) { return elements.get(id); },
      createElement(): LoginTestScript { return {} as LoginTestScript; },
      head: {appendChild(script: LoginTestScript) { scripts.push(script); }},
    },
    fetch: async (path: string, config: LoginTestFetchConfig) => {
      assert.equal(config.credentials, "same-origin");
      assert.equal(config.cache, "no-store");
      if (path === "/api/auth/config") return {ok: !fail, json: async () => ({enabled, site_key: "public-site", action: "login", share_action: "share_login"})};
      assert.equal(path, shared ? "/s/external_token/google" : "/auth/google");
      assert.equal(config.method, enabled || shared ? "POST" : "GET");
      assert.equal(config.headers.Accept, "application/json");
      requests.push({path, ...config});
      if (oauthWait) await oauthWait;
      return {ok: oauthStatus === 200, status: oauthStatus, headers: {get: () => "30"},
        json: async () => oauthStatus === 429 ? {retry_after: 30} : oauthStatus === 200
          ? {authorization_url: authorizationUrl} : {error: "登入驗證失敗，請重新驗證。"}};
    },
  };
  vm.runInNewContext(source, context);
  const button = elements.get("googleLoginButton")!;
  const click = () => {
    let prevented = false;
    if (!button.handlers.click) return button.disabled;
    button.handlers.click({preventDefault() { prevented = true; }});
    return prevented;
  };
  assert.equal(button.disabled, true, "the native login button stays disabled while config loads");
  assert.equal(click(), true, "config loading must never enable login");
  let formPrevented = false;
  const submit = elements.get("loginForm")!.handlers.submit;
  if (submit) {
    submit({preventDefault() { formPrevented = true; }});
    assert.equal(formPrevented, true, "form submission must not bypass config loading");
  } else assert.equal(button.disabled, true, "an invalid share login path stays natively disabled");
  assert.equal(requests.length, 0);
  await new Promise((resolve) => setImmediate(resolve));
  return {elements, scripts, click, requests, destinations,
    advance(seconds: number) { now += seconds * 1000; tick?.(); },
    hide() { events.get("pagehide")!(); },
    show(persisted: boolean) { events.get("pageshow")!({persisted}); },
    get reloads() { return reloads; },
    get resets() { return resets; },
    get options() { return options; }};
}

const challenge = await page();
assert.equal(challenge.scripts.length, 1);
assert.match(challenge.scripts[0].src, /^https:\/\/challenges\.cloudflare\.com\/turnstile\//);
assert.equal(challenge.click(), true);
challenge.scripts[0].onload();
assert.equal(challenge.options.sitekey, "public-site");
assert.equal(challenge.options.action, "login");
challenge.options.callback("token");
assert.equal(challenge.elements.get("googleLoginButton")!.attributes["aria-disabled"], "false");
assert.equal(challenge.elements.get("googleLoginButton")!.disabled, false);
assert.equal(challenge.click(), true);
assert.equal(challenge.elements.get("googleLoginButton")!.disabled, true, "submission disables native input");
assert.equal(challenge.requests.length, 1);
challenge.click();
assert.equal(challenge.requests.length, 1, "double clicks must not resubmit");
challenge.options.callback("new-token");
challenge.options["expired-callback"]();
assert.equal(challenge.elements.get("googleLoginButton")!.disabled, true);
challenge.click();
assert.equal(challenge.requests.length, 1, "expired challenge must not submit");
await new Promise((resolve) => setImmediate(resolve));
assert.deepEqual(challenge.destinations, ["https://accounts.google.com/authorize"]);
challenge.options["error-callback"]();
assert.equal(challenge.elements.get("loginError")!.hidden, false);

const disabled = await page({enabled: false});
assert.equal(disabled.scripts.length, 0);
assert.equal(disabled.elements.get("googleLoginButton")!.disabled, false);
assert.equal(disabled.click(), true, "OAuth without Turnstile still uses the rate-limit-aware client");
assert.equal(disabled.requests.length, 1);
assert.equal(disabled.requests[0].body, undefined);
assert.equal(disabled.requests[0].headers["Content-Type"], undefined);
await new Promise((resolve) => setImmediate(resolve));
assert.deepEqual(disabled.destinations, ["https://accounts.google.com/authorize"]);

const disabledLimited = await page({enabled: false, limited: true});
disabledLimited.click();
await new Promise((resolve) => setImmediate(resolve));
assert.match(disabledLimited.elements.get("loginError")!.textContent!, /30/);
disabledLimited.click();
assert.equal(disabledLimited.requests.length, 1);
disabledLimited.advance(30);
assert.doesNotMatch(disabledLimited.elements.get("loginError")!.textContent!, /完成驗證/);
disabledLimited.click();
assert.equal(disabledLimited.requests.length, 2, "OAuth without Turnstile resumes after cooldown");
assert.equal(disabledLimited.scripts.length, 0);

const limited = await page({limited: true});
limited.scripts[0].onload();
limited.options.callback("token");
limited.click();
await new Promise((resolve) => setImmediate(resolve));
assert.match(limited.elements.get("loginError")!.textContent!, /30/);
assert.equal(limited.elements.get("googleLoginButton")!.disabled, true);
limited.options.callback("new-token");
assert.equal(limited.elements.get("googleLoginButton")!.disabled, true, "widget success must not enable input during cooldown");
limited.click();
assert.equal(limited.requests.length, 1, "challenge callback must not bypass cooling");
limited.advance(30);
limited.click();
assert.equal(limited.requests.length, 2, "admission resumes after cooldown");

const callbackCooling = await page({enabled: false, search: "?retry_after=30"});
callbackCooling.click();
assert.equal(callbackCooling.requests.length, 0);
callbackCooling.advance(30);
callbackCooling.click();
assert.equal(callbackCooling.requests.length, 1);

const broken = await page({fail: true});
assert.equal(broken.click(), true);
assert.equal(broken.elements.get("loginForm")!.submissions, 0);
assert.equal(broken.elements.get("googleLoginButton")!.disabled, true);
assert.equal(broken.elements.get("loginError")!.hidden, false);
assert.equal(broken.requests.length, 0);

const scriptFailure = await page();
scriptFailure.scripts[0].onerror();
assert.match(scriptFailure.elements.get("loginError")!.textContent!, /驗證無法載入/);
assert.equal(scriptFailure.elements.get("googleLoginButton")!.disabled, true);
scriptFailure.click();
assert.equal(scriptFailure.requests.length, 0, "failed verification script cannot start OAuth");
for (const enabled of [true, false]) {
  const shared = await page({shared: true, enabled, search: "?return_to=https://evil.example/&share_token=forged"});
  assert.equal(shared.elements.get("shareLoginBack")!.href, "/s/external_token/");
  assert.equal(shared.elements.get("loginForm")!.action, "/s/external_token/google");
  assert.equal(shared.scripts.length, enabled ? 1 : 0);
  if (enabled) {
    shared.click();
    assert.equal(shared.requests.length, 0, "a share cannot start OAuth before verification");
    shared.scripts[0].onload();
    assert.equal(shared.options.action, "share_login");
    shared.options.callback("token");
    shared.options["expired-callback"]();
    shared.click();
    assert.equal(shared.requests.length, 0, "expired share verification cannot start OAuth");
    shared.options["error-callback"]();
    assert.equal(shared.elements.get("googleLoginButton")!.disabled, true);
    assert.equal(shared.elements.get("loginError")!.hidden, false);
    shared.options.callback("token");
  }
  shared.click(); shared.click();
  assert.equal(shared.requests.length, 1, "share verification blocks double submissions");
  assert.equal(shared.elements.get("googleLoginButton")!.disabled, true);
  assert.equal(shared.requests[0].headers["Content-Type"], "application/json");
  assert.deepEqual(JSON.parse(shared.requests[0].body!) as LoginTestTokenFields, enabled ? {"cf-turnstile-response": "token"} : {});
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(shared.destinations, ["https://accounts.google.com/authorize"]);
  assert.equal(shared.resets, 0, "successful navigation must not reset its accepted challenge");
}

for (const enabled of [true, false]) {
  const cooling = await page({shared: true, enabled, limited: true});
  if (enabled) { cooling.scripts[0].onload(); cooling.options.callback("token"); }
  cooling.click();
  await new Promise((resolve) => setImmediate(resolve));
  assert.match(cooling.elements.get("loginError")!.textContent!, /30/);
  assert.equal(cooling.elements.get("googleLoginButton")!.disabled, true);
  assert.equal(cooling.resets, enabled ? 1 : 0);
  if (enabled) cooling.options.callback("new-token");
  cooling.click();
  assert.equal(cooling.requests.length, 1, "share verification cannot bypass a cooldown");
  cooling.advance(30); cooling.click();
  assert.equal(cooling.requests.length, 2);
}

const rejected = await page({shared: true, oauthStatus: 403});
rejected.scripts[0].onload(); rejected.options.callback("token"); rejected.click();
await new Promise((resolve) => setImmediate(resolve));
assert.equal(rejected.resets, 1);
assert.equal(rejected.elements.get("googleLoginButton")!.disabled, true);
assert.match(rejected.elements.get("loginError")!.textContent!, /重新驗證/);
rejected.click();
assert.equal(rejected.requests.length, 1, "failed share verification must require a new challenge");
assert.deepEqual(rejected.destinations, []);

for (const failure of ["config", "script"]) {
  const brokenShare = await page({shared: true, fail: failure === "config"});
  if (failure === "script") brokenShare.scripts[0].onerror();
  brokenShare.click();
  assert.equal(brokenShare.elements.get("googleLoginButton")!.disabled, true);
  assert.equal(brokenShare.elements.get("loginError")!.hidden, false);
  assert.equal(brokenShare.requests.length, 0);
  assert.deepEqual(brokenShare.destinations, []);
}

for (const authorizationUrl of ["https://evil.example/steal", "http://accounts.google.com/authorize",
  "https://accounts.google.com.evil.example/", "https://evil.example@accounts.google.com/", "javascript:alert(1)"]) {
  const unsafe = await page({shared: true, enabled: false, authorizationUrl});
  unsafe.click();
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(unsafe.destinations, [], "share login never follows an untrusted OAuth URL");
  assert.match(unsafe.elements.get("loginError")!.textContent!, /Google 驗證網址無效/);
}
for (const shared of [false, true]) {
  let finish!: LoginTestFinish;
  const oauthWait = new Promise<void>((resolve) => { finish = resolve as LoginTestFinish; });
  const leaving = await page({shared, oauthWait});
  leaving.scripts[0].onload(); leaving.options.callback("token"); leaving.click();
  assert.equal(leaving.requests.length, 1);
  leaving.hide();
  assert.equal(leaving.requests[0].signal.aborted, true);
  finish();
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(leaving.destinations, [], "a stale OAuth response cannot navigate after leaving login");
  assert.equal(leaving.resets, 0, "leaving must not touch the old challenge widget");
  leaving.click();
  assert.equal(leaving.requests.length, 1);
  leaving.show(false);
  assert.equal(leaving.reloads, 0);
  leaving.show(true);
  assert.equal(leaving.reloads, 1, "returning through browser history loads a fresh, unused challenge");
}

const invalidShare = await page({shared: true, pathname: "/static/share-login.html"});
assert.equal(invalidShare.elements.get("googleLoginButton")!.disabled, true);
assert.match(invalidShare.elements.get("loginError")!.textContent!, /分享連結無效/);
assert.equal(invalidShare.scripts.length, 0);
invalidShare.click();
assert.equal(invalidShare.requests.length, 0, "a share login page without its scoped path cannot start normal OAuth");
console.log("Login and shared-guest Turnstile runtime checks passed");
