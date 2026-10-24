import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import vm from "node:vm";

const source = readFileSync(new URL("../../static/login.js", import.meta.url), "utf8");

async function page({enabled = true, fail = false, limited = false, search = ""} = {}) {
  const elements = new Map();
  const scripts = [];
  let options;
  let now = 0;
  let tick;
  const requests = [];
  const destinations = [];
  for (const id of ["googleLoginButton", "loginForm", "loginError"]) {
    elements.set(id, {
      attributes: {}, handlers: {}, hidden: true, submissions: 0,
      setAttribute(name, value) { this.attributes[name] = value; },
      addEventListener(name, handler) { this.handlers[name] = handler; },
      submit() { this.submissions += 1; },
    });
  }
  const context = {
    URLSearchParams,
    FormData: class { *[Symbol.iterator]() { yield ["cf-turnstile-response", "token"]; } },
    Date: {now: () => now},
    setInterval: (callback) => { tick = callback; return 1; },
    clearInterval: () => { tick = null; },
    window: {
      location: {search, assign: (url) => destinations.push(url)},
      turnstile: {
        render(selector, config) { assert.equal(selector, "#loginChallenge"); options = config; },
        reset() {},
      },
    },
    document: {
      getElementById(id) { return elements.get(id); },
      createElement() { return {}; },
      head: {appendChild(script) { scripts.push(script); }},
    },
    fetch: async (path, config) => {
      assert.equal(config.credentials, "same-origin");
      assert.equal(config.cache, "no-store");
      if (path === "/api/auth/config") return {ok: !fail, json: async () => ({enabled, site_key: "public-site", action: "login"})};
      assert.equal(path, "/auth/google");
      assert.equal(config.method, enabled ? "POST" : "GET");
      assert.equal(config.headers.Accept, "application/json");
      requests.push(config);
      return {ok: !limited, status: limited ? 429 : 200, headers: {get: () => "30"},
        json: async () => limited ? {retry_after: 30} : {authorization_url: "https://accounts.google.com/authorize"}};
    },
  };
  vm.runInNewContext(source, context);
  const button = elements.get("googleLoginButton");
  const click = () => {
    let prevented = false;
    button.handlers.click({preventDefault() { prevented = true; }});
    return prevented;
  };
  assert.equal(click(), true, "config loading must never enable login");
  await new Promise((resolve) => setImmediate(resolve));
  return {elements, scripts, click, requests, destinations,
    advance(seconds) { now += seconds * 1000; tick?.(); },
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
assert.equal(challenge.elements.get("googleLoginButton").attributes["aria-disabled"], "false");
assert.equal(challenge.click(), true);
assert.equal(challenge.requests.length, 1);
challenge.click();
assert.equal(challenge.requests.length, 1, "double clicks must not resubmit");
challenge.options.callback("new-token");
challenge.options["expired-callback"]();
challenge.click();
assert.equal(challenge.requests.length, 1, "expired challenge must not submit");
await new Promise((resolve) => setImmediate(resolve));
assert.deepEqual(challenge.destinations, ["https://accounts.google.com/authorize"]);
challenge.options["error-callback"]();
assert.equal(challenge.elements.get("loginError").hidden, false);

const disabled = await page({enabled: false});
assert.equal(disabled.scripts.length, 0);
assert.equal(disabled.click(), true, "OAuth without Turnstile still uses the rate-limit-aware client");
assert.equal(disabled.requests.length, 1);
assert.equal(disabled.requests[0].body, undefined);
assert.equal(disabled.requests[0].headers["Content-Type"], undefined);
await new Promise((resolve) => setImmediate(resolve));
assert.deepEqual(disabled.destinations, ["https://accounts.google.com/authorize"]);

const disabledLimited = await page({enabled: false, limited: true});
disabledLimited.click();
await new Promise((resolve) => setImmediate(resolve));
assert.match(disabledLimited.elements.get("loginError").textContent, /30/);
disabledLimited.click();
assert.equal(disabledLimited.requests.length, 1);
disabledLimited.advance(30);
assert.doesNotMatch(disabledLimited.elements.get("loginError").textContent, /完成驗證/);
disabledLimited.click();
assert.equal(disabledLimited.requests.length, 2, "OAuth without Turnstile resumes after cooldown");
assert.equal(disabledLimited.scripts.length, 0);

const limited = await page({limited: true});
limited.scripts[0].onload();
limited.options.callback("token");
limited.click();
await new Promise((resolve) => setImmediate(resolve));
assert.match(limited.elements.get("loginError").textContent, /30/);
limited.options.callback("new-token");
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
assert.equal(broken.elements.get("loginForm").submissions, 0);
assert.equal(broken.elements.get("loginError").hidden, false);
console.log("Login runtime checks passed");
