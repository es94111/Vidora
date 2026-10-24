import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import vm from "node:vm";

const source = readFileSync(new URL("../../static/login.js", import.meta.url), "utf8");

async function page({enabled = true, fail = false} = {}) {
  const elements = new Map();
  const scripts = [];
  let options;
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
    window: {
      location: {search: ""},
      turnstile: {render(selector, config) { assert.equal(selector, "#loginChallenge"); options = config; }},
    },
    document: {
      getElementById(id) { return elements.get(id); },
      createElement() { return {}; },
      head: {appendChild(script) { scripts.push(script); }},
    },
    fetch: async (path, config) => {
      assert.equal(path, "/api/auth/config");
      assert.equal(config.credentials, "same-origin");
      assert.equal(config.cache, "no-store");
      return {ok: !fail, json: async () => ({enabled, site_key: "public-site", action: "login"})};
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
  return {elements, scripts, click, get options() { return options; }};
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
assert.equal(challenge.elements.get("loginForm").submissions, 1);
challenge.click();
assert.equal(challenge.elements.get("loginForm").submissions, 1, "double clicks must not resubmit");
challenge.options.callback("new-token");
challenge.options["expired-callback"]();
challenge.click();
assert.equal(challenge.elements.get("loginForm").submissions, 1, "expired challenge must not submit");
challenge.options["error-callback"]();
assert.equal(challenge.elements.get("loginError").hidden, false);

const disabled = await page({enabled: false});
assert.equal(disabled.scripts.length, 0);
assert.equal(disabled.click(), false, "explicit local bypass keeps the ordinary login link");

const broken = await page({fail: true});
assert.equal(broken.click(), true);
assert.equal(broken.elements.get("loginForm").submissions, 0);
assert.equal(broken.elements.get("loginError").hidden, false);
console.log("Login runtime checks passed");
