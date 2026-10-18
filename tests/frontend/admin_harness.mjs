/** Exercises the real administrator page in an installed Chromium browser, without npm dependencies. */
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, rmSync } from "node:fs";
import { createServer } from "node:http";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { setTimeout as sleep } from "node:timers/promises";

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
const browser = [
  process.env.VIDORA_TEST_BROWSER,
  process.env.PROGRAMFILES && join(process.env.PROGRAMFILES, "Google", "Chrome", "Application", "chrome.exe"),
  process.env["PROGRAMFILES(X86)"] && join(process.env["PROGRAMFILES(X86)"], "Microsoft", "Edge", "Application", "msedge.exe"),
  process.env.PROGRAMFILES && join(process.env.PROGRAMFILES, "Microsoft", "Edge", "Application", "msedge.exe"),
  "/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/bin/google-chrome",
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
].find((path) => path && existsSync(path));
if (!browser) {
  console.log("ADMIN_BROWSER_UNAVAILABLE: set VIDORA_TEST_BROWSER to an installed Chromium browser");
  process.exit(0);
}
if (typeof WebSocket !== "function") {
  console.log("ADMIN_BROWSER_UNAVAILABLE: Node.js 22 or later is required for native WebSocket");
  process.exit(0);
}

const stamp = "2026-06-15T12:30:00Z";
const malicious = '<img src=x onerror="window.__injected=true">';
const admin = { authenticated: true, is_admin: true, email: "admin@example.test" };
const users = [
  { email: "admin@example.test", display_name: "部署管理員", enabled: true, is_admin: true, source: "environment", monthly_limit: null, month_used: 2, video_count: 1, last_login_at: stamp, created_at: stamp },
  { email: "user+tag@example.test", display_name: malicious, enabled: true, is_admin: false, source: "database", monthly_limit: 10, month_used: 3, video_count: 2, last_login_at: stamp, created_at: stamp },
];
const keys = [
  { id: "key-1", name: "團隊金鑰", masked: "••••••••", fingerprint: "1234abcd", enabled: true, read_only: false, source: "database", service_count: 1, created_at: stamp, last_used_at: stamp },
  { id: "environment:chat", name: "環境對話金鑰", masked: "已設定", fingerprint: "", enabled: true, read_only: true, source: "environment", service_count: 0, created_at: "", last_used_at: null },
];
const services = [
  { id: "service-1", name: "主要對話", kind: "chat", base_url: "https://api.example.test/v1", model: "test-model", key_id: "key-1", enabled: true, is_default: true, source: "database", read_only: false, key_available: true, effective: true },
  { id: "env-transcription", name: "環境轉錄", kind: "transcription", base_url: "https://voice.example.test/v1", model: "test-voice", key_id: "environment:chat", enabled: true, is_default: true, source: "environment", read_only: true, key_available: true, effective: true },
];
const usage = Array.from({ length: 28 }, (_, index) => ({
  id: `usage-${index}`, owner: index % 2 ? "admin@example.test" : "user+tag@example.test", service_id: "service-1", service_name: "主要對話", kind: "chat", model: "test-model", operation: "chat", video_id: "video-1", job_id: null, status: "success", input_tokens: index === 0 ? null : 10, output_tokens: index === 0 ? null : 5, duration_ms: 1500, error: "", created_at: stamp,
}));
const errors = [{ id: "error-1", owner: "user+tag@example.test", source: "ai", operation: "chat", service_id: "service-1", job_id: null, video_id: "video-1", message: malicious, resolved: false, created_at: stamp }];
const audit = [{ id: "audit-1", actor: admin.email, action: "user.update", target: "user+tag@example.test", detail: { enabled: true }, created_at: stamp }];
const jobs = [
  { id: "job-1", video_id: "video-1", owner: "user+tag@example.test", video_title: "測試影片", kind: "process", status: "running", step: "transcription", progress: 40, attempt: 1, error: "", created_at: stamp, updated_at: stamp },
  { id: "job-2", video_id: "video-2", owner: "other@example.test", video_title: "另一部影片", kind: "process", status: "failed", step: "chat", progress: 50, attempt: 2, error: "服務暫時不可用", created_at: stamp, updated_at: stamp },
];
const logs = Array.from({ length: 102 }, (_, index) => ({ id: index + 1, level: "info", stage: "process", message: `日誌 ${index + 1}`, created_at: stamp }));
let retention = { usage_days: 90, error_days: 90, audit_days: 365, minimum_audit_days: 30, last_cleanup_at: "" };
const health = { status: "ok", checked_at: stamp, checks: [{ name: "SQLite", status: "ok", detail: "本機設定正常" }], storage: { total_bytes: 1024 ** 3, free_bytes: 1024 ** 2, database_bytes: 2048 } };
const requests = [];
let session = { ...admin };
let fault = null;
let keyPaging = false;
const delays = new Map();
const runtimeErrors = [];

function response(res, data, status = 200, type = "application/json") {
  if (res.destroyed) return;
  res.writeHead(status, { "Content-Type": type, "Cache-Control": "no-store" });
  res.end(type.includes("json") ? JSON.stringify(data) : String(data));
}
function listed(items, url) {
  const limit = Number(url.searchParams.get("limit") || 25);
  const offset = Number(url.searchParams.get("offset") || 0);
  return { items: items.slice(offset, offset + limit), total: items.length, limit, offset };
}
function fixture(path, url, method, body) {
  if (path === "/api/session") return session;
  if (path === "/api/admin/overview") return { period_days: 30, stats: { users: users.length, enabled_users: 2, requests: 28, errors: 1, success_rate: 96.43, input_tokens: null, output_tokens: 140, active_jobs: 1 }, trend: [{ day: "2026-06-14", requests: 12, errors: 1 }, { day: "2026-06-15", requests: 16, errors: 0 }], services };
  if (path === "/api/admin/health") return health;
  if (path === "/api/admin/retention") {
    if (method === "PUT") retention = { ...retention, ...body };
    return retention;
  }
  if (path === "/api/admin/retention/cleanup") return { deleted: { usage: 2, errors: 1, audit: 0 } };
  if (/\/services\/[^/]+\/test$/.test(path)) return { ok: true, message: "測試連線完成", latency_ms: 123 };
  if (/\/jobs\/[^/]+\/logs$/.test(path)) {
    const after = Number(url.searchParams.get("after") || 0);
    return listed(logs.filter((row) => row.id > after), url);
  }
  if (/\/users\/[^/]+\/revoke-sessions$/.test(path)) return { revoked: 1 };
  if (/\/jobs\/[^/]+\/(retry|cancel)$/.test(path)) return { job: { id: path.split("/")[4] } };
  const match = /^\/api\/admin\/(users|services|keys|usage|errors|audit|jobs)(?:\/([^/]+))?$/.exec(path);
  if (!match) return {};
  const [, section, identifier] = match;
  let items = { users, services, keys, usage, errors, audit, jobs }[section];
  if (keyPaging && section === "keys") items = [...keys, ...Array.from({ length: 103 }, (_, id) => ({ ...keys[0], id: `extra-key-${id}`, name: `金鑰 ${id}` }))];
  if (method === "GET") {
    if (url.searchParams.has("owner")) items = items.filter((row) => row.owner === url.searchParams.get("owner"));
    if (url.searchParams.has("resolved")) items = items.filter((row) => Boolean(row.resolved) === (url.searchParams.get("resolved") === "1"));
    return listed(items, url);
  }
  if (method === "PUT" && identifier) {
    const item = items.find((row) => String(row.id || row.email) === decodeURIComponent(identifier));
    if (item) {
      const safe = { ...body };
      delete safe.secret;
      Object.assign(item, safe);
    }
  }
  if (method === "POST") {
    const safe = { ...body };
    delete safe.secret;
    items.push({ id: `${section}-created`, ...safe, source: "database", read_only: false, masked: "••••••••", fingerprint: "", service_count: 0, month_used: 0, video_count: 0 });
  }
  return { ok: true };
}

const server = createServer(async (req, res) => {
  try {
    const url = new URL(req.url, "http://127.0.0.1");
    const path = url.pathname;
    const assets = { "/admin": ["admin.html", "text/html; charset=utf-8"], "/static/admin.js": ["admin.js", "text/javascript; charset=utf-8"], "/static/admin.css": ["admin.css", "text/css; charset=utf-8"], "/static/favicon.svg": ["favicon.svg", "image/svg+xml"] };
    if (assets[path]) {
      res.writeHead(200, { "Content-Type": assets[path][1] });
      res.end(readFileSync(join(ROOT, "static", assets[path][0])));
      return;
    }
    let text = "";
    for await (const chunk of req) text += chunk;
    const body = text ? JSON.parse(text) : undefined;
    const method = req.method;
    requests.push({ path, url, method, body, headers: req.headers });
    const injected = fault && fault.path === path && (!fault.method || fault.method === method) ? fault : null;
    if (injected) fault = null;
    const delay = delays.get(path);
    if (delay) { delays.delete(path); await sleep(delay); }
    if (injected) return response(res, injected.payload ?? { error: "測試操作失敗" }, injected.status || 200, injected.type || "application/json");
    if (method !== "GET" && req.headers["content-type"] !== "application/json") return response(res, { error: "JSON required" }, 415);
    if (!path.startsWith("/api/")) return response(res, "not found", 404, "text/plain");
    response(res, fixture(path, url, method, body));
  } catch (error) { response(res, { error: error.message }, 500); }
});
await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
const base = `http://127.0.0.1:${server.address().port}`;
const profile = join(ROOT, "tests", "frontend", `.admin-browser-${process.pid}`);
mkdirSync(profile);
let processHandle;
let cdp;

class CDP {
  constructor(socket) {
    this.socket = socket;
    this.nextId = 1;
    this.pending = new Map();
    socket.addEventListener("close", () => {
      for (const pending of this.pending.values()) pending.reject(new Error("Browser disconnected"));
      this.pending.clear();
    });
    socket.addEventListener("message", ({ data }) => {
      const message = JSON.parse(String(data));
      if (message.method === "Runtime.exceptionThrown") runtimeErrors.push(message.params.exceptionDetails);
      if (!message.id) return;
      const pending = this.pending.get(message.id);
      if (!pending) return;
      this.pending.delete(message.id);
      if (message.error) pending.reject(new Error(JSON.stringify(message.error)));
      else pending.resolve(message.result);
    });
  }
  send(method, params = {}) {
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.socket.send(JSON.stringify({ id, method, params }));
    });
  }
  async evaluate(expression) {
    const result = await this.send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true, userGesture: true });
    if (result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
    return result.result.value;
  }
}

async function waitFor(expression, label = expression, timeout = 6000) {
  const start = Date.now();
  while (Date.now() - start < timeout) {
    if (await cdp.evaluate(`(() => { try { return Boolean(${expression}); } catch (_) { return false; } })()`)) return;
    await sleep(25);
  }
  throw new Error(`Timed out: ${label}\n${await cdp.evaluate('document.body.innerText.slice(-2000)')}`);
}
async function waitRequest(predicate) {
  const start = Date.now();
  while (Date.now() - start < 4000) {
    if (requests.some(predicate)) return;
    await sleep(20);
  }
  throw new Error("Expected request was not sent");
}
let reloadCount = 0;
async function reload(hash = "overview") {
  await cdp.evaluate("globalThis.__oldAdminDocument = true");
  await cdp.send("Page.navigate", { url: `${base}/admin?test=${++reloadCount}#${hash}` });
  await waitFor('!globalThis.__oldAdminDocument && typeof adminState !== "undefined" && !document.querySelector("#retryAuthButton").disabled', "bootstrap completes");
}
const text = (selector) => cdp.evaluate(`document.querySelector(${JSON.stringify(selector)}).textContent`);
const lastMutation = (path) => requests.filter((row) => row.path === path && row.method !== "GET").at(-1);
async function clickText(label, scope = "#pageContent") {
  const found = await cdp.evaluate(`(() => { const button = [...document.querySelectorAll(${JSON.stringify(`${scope} button`)})].find(node => node.textContent.trim() === ${JSON.stringify(label)}); if (!button) return false; button.click(); return true; })()`);
  assert.equal(found, true, `button ${label} exists in ${scope}`);
}
async function confirm(accepted = true) {
  await waitFor('document.querySelector("#confirmDialog").open', "confirmation opens");
  await cdp.evaluate(`document.querySelector(${JSON.stringify(accepted ? "#confirmProceedButton" : "#confirmCancelButton")}).click()`);
}
async function submitEditor(values) {
  await cdp.evaluate(`(() => { const form = document.querySelector("#editorForm"); for (const [key, value] of Object.entries(${JSON.stringify(values)})) { const input = form.elements.namedItem(key); if (input.type === "checkbox") input.checked = value; else input.value = value; } form.requestSubmit(); })()`);
}
async function editorClosed() {
  await waitFor('!document.querySelector("#editorDialog").open && !document.querySelector("#refreshButton").disabled', "editor saves and list refreshes");
}

try {
  processHandle = spawn(browser, ["--headless=new", "--disable-gpu", "--disable-extensions", "--disable-background-networking", "--disable-sync", "--disable-component-update", "--no-first-run", "--no-default-browser-check", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "about:blank"], {
    stdio: ["ignore", "ignore", "pipe"],
    env: { ...process.env, TEMP: profile, TMP: profile, TMPDIR: profile },
  });
  const endpoint = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(() => reject(new Error(`Browser start timed out: ${output.slice(-1000)}`)), 20000);
    processHandle.once("error", (error) => { clearTimeout(timeout); reject(error); });
    processHandle.once("exit", (code) => { clearTimeout(timeout); reject(new Error(`Browser exited ${code}: ${output.slice(-1000)}`)); });
    processHandle.stderr.on("data", (chunk) => {
      output += chunk;
      const match = /DevTools listening on (ws:\/\/[^\s]+)/.exec(output);
      if (match) { clearTimeout(timeout); resolve(match[1]); }
    });
  });
  const debuggerBase = endpoint.replace(/^ws:/, "http:").split("/devtools/")[0];
  const targets = await (await fetch(`${debuggerBase}/json/list`)).json();
  const page = targets.find((target) => target.type === "page");
  const socket = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => { socket.addEventListener("open", resolve, { once: true }); socket.addEventListener("error", reject, { once: true }); });
  cdp = new CDP(socket);
  await cdp.send("Runtime.enable");
  await cdp.send("Page.enable");

  for (const denied of [{ authenticated: false, is_admin: false }, { authenticated: true, is_admin: false }, { authenticated: true, is_admin: "true" }]) {
    session = denied;
    const start = requests.length;
    await reload();
    assert.equal(await cdp.evaluate('document.querySelector("#adminShell").hidden'), true);
    assert.equal(await cdp.evaluate('document.querySelector("#authGate").hidden'), false);
    assert.equal(requests.slice(start).some((row) => row.path.startsWith("/api/admin/")), false, "denied session does not request administrator data");
    assert.match(await text("#authMessage"), /VIDORA_ADMIN_EMAILS/);
  }
  session = { ...admin };
  await reload();
  assert.equal(await cdp.evaluate('document.querySelector("#adminShell").hidden'), false);
  assert.match(await text("#pageContent"), /96\.43%/);
  assert.equal(await cdp.evaluate('document.querySelectorAll(".trend-column").length'), 2);
  assert.match(await text(".chart-data"), /2026-06-14.*12.*1/);

  for (const section of ["users", "services", "keys", "usage", "errors", "audit", "jobs", "health", "retention"]) {
    await cdp.evaluate(`navigate(${JSON.stringify(section)})`);
    assert.equal(await cdp.evaluate('document.querySelector("#pageContent").getAttribute("aria-busy")'), "false");
    assert.equal(await cdp.evaluate('document.querySelector(".failure-state") !== null'), false, `${section} renders`);
    assert.equal(await cdp.evaluate(`document.querySelector('[data-section="${section}"]').getAttribute("aria-current")`), "page");
    assert.equal(await cdp.evaluate('window.__injected === true'), false);
    assert.equal(await cdp.evaluate('document.querySelector("#pageContent img") !== null'), false, "untrusted API strings remain text");
  }

  await cdp.evaluate("navigate('usage')");
  assert.match(await text("tbody tr:first-child"), /— \/ —/);
  await clickText("下一頁 →");
  await waitFor('document.querySelector(".list-summary").textContent.includes("26–28")');
  assert.equal(requests.filter((row) => row.path === "/api/admin/usage").at(-1).url.searchParams.get("offset"), "25");
  await cdp.evaluate('document.querySelector(".filter-bar [name=from]").value="2026-06-20"; document.querySelector(".filter-bar [name=to]").value="2026-06-01"; document.querySelector(".filter-bar").requestSubmit()');
  assert.match(await text(".filter-validation"), /起始日期不能晚於結束日期/);
  await cdp.evaluate('document.querySelector(".filter-bar [name=owner]").value="user+tag@example.test"; document.querySelector(".filter-bar [name=q]").value="test&model"; document.querySelector(".filter-bar [name=from]").value="2026-06-01"; document.querySelector(".filter-bar [name=to]").value="2026-06-30"; document.querySelector(".filter-bar").requestSubmit()');
  await waitFor('document.querySelector(".list-summary").textContent.includes("14")');
  const exportUrl = new URL(await cdp.evaluate('document.querySelector("a[download]").href'));
  assert.equal(exportUrl.pathname, "/api/admin/export/usage");
  assert.equal(exportUrl.searchParams.get("q"), "test&model");
  assert.equal(exportUrl.searchParams.get("owner"), "user+tag@example.test");
  assert.equal(exportUrl.searchParams.get("from"), "2026-06-01");
  assert.equal(exportUrl.searchParams.has("offset"), false);
  assert.match(await text(".export-note"), /10,000/);
  await clickText("檢視");
  assert.match(await text("#detailContent"), /輸入 Token—/);
  await cdp.evaluate("closeDetail()");

  await cdp.evaluate("(async () => { await navigate('users'); openUserEditor(); })()");
  await submitEditor({ email: "new@example.test", display_name: "新使用者", monthly_limit: "" });
  await editorClosed();
  assert.equal(lastMutation("/api/admin/users").body.monthly_limit, null);
  assert.equal(Object.hasOwn(lastMutation("/api/admin/users").body, "is_admin"), false);
  await cdp.evaluate("openUserEditor()");
  await submitEditor({ email: "blocked@example.test", monthly_limit: "0" });
  await editorClosed();
  assert.equal(lastMutation("/api/admin/users").body.monthly_limit, 0);
  await clickText("編輯");
  assert.equal(await cdp.evaluate('document.querySelector("#editorForm [name=enabled]").disabled'), true, "admin cannot be disabled");
  assert.equal(await cdp.evaluate('document.querySelector("#editorForm [name=email]").disabled'), true);
  await cdp.evaluate("closeEditor()");

  await cdp.evaluate("openUserEditor({email:'user+tag@example.test', enabled:true, monthly_limit:10})");
  await submitEditor({ enabled: false });
  await confirm(false);
  await waitFor("!adminState.editorBusy");
  assert.equal(await cdp.evaluate('document.querySelector("#editorForm [name=enabled]").disabled'), false);
  const userPath = "/api/admin/users/user%2Btag%40example.test";
  delays.set(userPath, 250);
  await submitEditor({ enabled: false });
  await confirm();
  await waitRequest((row) => row.path === userPath && row.method === "PUT");
  assert.equal(await cdp.evaluate('document.querySelector("#editorForm [name=display_name]").disabled'), true, "save freezes editable fields");
  await editorClosed();
  assert.equal(lastMutation(userPath).body.enabled, false);
  await clickText("撤銷登入");
  await confirm(false);
  await waitFor("adminState.pending.size === 0");

  await cdp.evaluate("(async () => { await navigate('keys'); openKeyEditor(); })()");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-secret").type'), "password");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-secret").autocomplete'), "new-password");
  await cdp.evaluate('globalThis.closedSecretField=document.querySelector("#editor-secret"); closedSecretField.value="unsaved-test-secret"; void requestCloseEditor()');
  await confirm();
  assert.equal(await cdp.evaluate("closedSecretField.value"), "", "discard clears even detached password input");
  assert.equal(await cdp.evaluate('document.querySelector("#editorFields").childElementCount'), 0);
  await cdp.evaluate("openKeyEditor()");
  await submitEditor({ name: "新的金鑰", secret: "new-test-secret" });
  await editorClosed();
  assert.equal(lastMutation("/api/admin/keys").body.secret, "new-test-secret");
  assert.equal(await cdp.evaluate('document.body.textContent.includes("new-test-secret")'), false);
  await clickText("編輯 / 輪替");
  await submitEditor({ name: "更新名稱", secret: "" });
  await editorClosed();
  assert.equal(Object.hasOwn(lastMutation("/api/admin/keys/key-1").body, "secret"), false, "blank rotation leaves existing secret unchanged");
  const environmentRow = await cdp.evaluate('[...document.querySelectorAll("tbody tr")].find(row => row.textContent.includes("環境對話金鑰")).querySelectorAll("button").length');
  assert.equal(environmentRow, 0, "environment key metadata is read-only");
  fault = { path: "/api/admin/keys/key-1", method: "DELETE", status: 409, payload: { error: "金鑰使用中，請先解除綁定" } };
  await clickText("刪除");
  await confirm();
  await waitFor('!document.querySelector("#pageNotice").hidden');
  assert.match(await text("#pageNotice"), /金鑰使用中/);
  assert.equal(lastMutation("/api/admin/keys/key-1").headers["content-type"], "application/json");
  assert.equal(lastMutation("/api/admin/keys/key-1").body, undefined);

  await cdp.evaluate("navigate('services')");
  assert.match(await text("#pageContent"), /不會自動改回環境服務/);
  keyPaging = true;
  const keyRequestStart = requests.length;
  await clickText("建立自訂設定");
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await text("#editorTitle"), "建立自訂服務設定");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-key_id").options.length'), keys.length + 104);
  assert.equal(requests.slice(keyRequestStart).filter((row) => row.path === "/api/admin/keys").length, 2, "service key selector loads all metadata pages");
  await submitEditor({ base_url: "https://secret@example.test/v1?key=not-allowed" });
  await waitFor('!document.querySelector("#editorError").hidden');
  assert.match(await text("#editorError"), /不可包含帳號密碼/);
  const beforeUnsafeEndpoint = requests.length;
  await submitEditor({ base_url: "http://voice.example.test/v1" });
  await waitFor('!document.querySelector("#editorError").hidden && !adminState.editorBusy');
  assert.match(await text("#editorError"), /僅支援 HTTPS/);
  assert.equal(requests.length, beforeUnsafeEndpoint, "HTTP endpoints are rejected before sending key bindings");
  await submitEditor({ base_url: "https://voice.example.test/v1", name: "自訂轉錄", key_id: "key-1" });
  await confirm();
  await editorClosed();
  assert.equal(lastMutation("/api/admin/services").body.kind, "transcription");
  assert.equal(Object.hasOwn(lastMutation("/api/admin/services").body, "read_only"), false);
  keyPaging = false;
  await clickText("編輯");
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await cdp.evaluate('document.querySelector("#editor-kind").disabled'), true, "managed service kind cannot change");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-base_url").maxLength'), 1000);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-model").maxLength'), 160);
  await cdp.evaluate("closeEditor()");
  await cdp.evaluate("openServiceEditor()");
  await waitFor('document.querySelector("#editorDialog").open');
  await submitEditor({ name: "備用服務", base_url: "https://backup.example.test/v1", model: "backup-model", key_id: "key-1", is_default: false });
  await waitFor('document.querySelector("#confirmDialog").open');
  assert.match(await text("#confirmMessage"), /沒有啟用中的預設服務/);
  await confirm(false);
  await waitFor("!adminState.editorBusy");
  await cdp.evaluate("closeEditor()");
  await clickText("測試連線");
  await waitFor('document.querySelector(".test-result") !== null');
  assert.match(await text("#detailContent"), /僅 GET models.*連線成功/s);
  assert.equal(lastMutation("/api/admin/services/service-1/test").headers["content-type"], "application/json");
  await cdp.evaluate("closeDetail()");

  delays.set("/api/admin/services/service-1/test", 250);
  const serviceTestStart = requests.length;
  await clickText("測試連線");
  await waitRequest((row, index) => index >= serviceTestStart && row.path === "/api/admin/services/service-1/test");
  await cdp.evaluate("showRecord('另一份紀錄', [['狀態', '保留此內容']])");
  await sleep(350);
  assert.equal(await text("#detailContent"), "狀態保留此內容", "late connection tests do not replace another detail view");
  await cdp.evaluate("closeDetail()");

  await cdp.evaluate("navigate('errors')");
  await cdp.evaluate('document.querySelector(".filter-bar [name=resolved]").value="0"; document.querySelector(".filter-bar").requestSubmit()');
  await waitFor('document.querySelector(".list-summary") !== null');
  assert.equal(requests.filter((row) => row.path === "/api/admin/errors").at(-1).url.searchParams.get("resolved"), "0");
  await clickText("標記已處理");
  await waitFor("adminState.pending.size === 0");
  assert.equal(lastMutation("/api/admin/errors/error-1").body.resolved, true);
  assert.equal(await cdp.evaluate('document.querySelector(".empty-state") !== null'), true);

  await cdp.evaluate("navigate('jobs')");
  await clickText("詳情 / 日誌");
  await waitFor('document.querySelectorAll(".log-list li").length === 100');
  await clickText("載入較後的日誌", "#detailContent");
  await waitFor('document.querySelectorAll(".log-list li").length === 102');
  assert.equal(requests.filter((row) => /\/logs$/.test(row.path)).at(-1).url.searchParams.get("after"), "100");
  await cdp.evaluate("closeDetail()");
  await clickText("取消");
  await confirm();
  await waitFor("adminState.pending.size === 0");
  assert.equal(lastMutation("/api/admin/jobs/job-1/cancel").headers["content-type"], "application/json");
  await clickText("重試");
  await confirm();
  await waitFor("adminState.pending.size === 0");
  assert.ok(lastMutation("/api/admin/jobs/job-2/retry"));

  await cdp.evaluate("navigate('retention')");
  await cdp.evaluate('document.querySelector("#retention-usage_days").value="60"; document.querySelector("#retention-usage_days").dispatchEvent(new Event("input", {bubbles:true}))');
  assert.equal(await cdp.evaluate("adminState.retentionDirty"), true);
  await cdp.evaluate("void navigate('health')");
  await confirm(false);
  assert.equal(await cdp.evaluate("adminState.active"), "retention");
  await cdp.evaluate('document.querySelector(".retention-form").requestSubmit()');
  await waitFor('document.querySelector("#confirmDialog").open');
  assert.equal(await cdp.evaluate('document.querySelector("#retention-usage_days").disabled'), true);
  await confirm();
  await waitFor('!adminState.retentionBusy && !adminState.retentionDirty && document.querySelector("#retention-usage_days").value === "60"');
  assert.equal(lastMutation("/api/admin/retention").body.usage_days, 60);
  await clickText("立即清理過期紀錄");
  await confirm();
  await waitFor("!adminState.retentionBusy");
  assert.match(await text("#toast"), /使用 2 筆、錯誤 1 筆、稽核 0 筆/);
  assert.match(await text("#pageContent"), /不會因清理而重新取得額度/);

  const usageStart = requests.length;
  delays.set("/api/admin/usage", 350);
  await cdp.evaluate("void navigate('usage')");
  await waitRequest((row, index) => index >= usageStart && row.path === "/api/admin/usage");
  await cdp.evaluate("navigate('health')");
  await sleep(450);
  assert.match(await text("#pageContent"), /本機系統檢查正常/);
  assert.equal(await cdp.evaluate("adminState.active"), "health", "stale list responses do not repaint a new section");

  fault = { path: "/api/admin/health", status: 503, payload: { error: malicious } };
  await cdp.evaluate("loadSection()");
  assert.match(await text(".failure-state"), /<img src=x/);
  assert.equal(await cdp.evaluate('document.querySelector("#pageContent img") !== null'), false);
  fault = { path: "/api/admin/health", type: "text/html", payload: "<html>not JSON</html>" };
  await cdp.evaluate("loadSection()");
  assert.match(await text(".failure-state"), /資料格式不正確/);
  await cdp.evaluate("loadSection()");

  await cdp.send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await waitFor('document.querySelector("#adminSidebar").inert');
  assert.equal(await cdp.evaluate("document.documentElement.scrollWidth > window.innerWidth"), false, "mobile page does not horizontally overflow");
  await cdp.evaluate('document.querySelector("#openNavButton").click()');
  assert.equal(await cdp.evaluate('document.querySelector("#mainContent").inert'), true);
  assert.equal(await cdp.evaluate('document.querySelector("#adminSidebar").inert'), false);
  await cdp.evaluate('document.querySelector("#closeNavButton").click()');
  assert.equal(await cdp.evaluate('document.querySelector("#mainContent").inert'), false);
  assert.equal(await cdp.evaluate('document.querySelector("#adminSidebar").inert'), true);
  await cdp.send("Emulation.clearDeviceMetricsOverride");

  await cdp.evaluate("(async () => { await navigate('keys'); openKeyEditor(); })()");
  fault = { path: "/api/admin/keys", method: "POST", status: 503, payload: { error: "請設定 VIDORA_KEY_ENCRYPTION_KEY" } };
  await submitEditor({ name: "設定檢查", secret: "never-display-test-secret" });
  await waitFor('!document.querySelector("#editorError").hidden');
  assert.match(await text("#editorError"), /VIDORA_KEY_ENCRYPTION_KEY/);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-secret").disabled'), false);
  fault = { path: "/api/admin/keys", method: "POST", status: 401, payload: { error: "session expired" } };
  await cdp.evaluate('globalThis.expiringSecretField=document.querySelector("#editor-secret"); document.querySelector("#editorForm").requestSubmit()');
  await waitFor('!document.querySelector("#authGate").hidden');
  assert.equal(await cdp.evaluate('document.querySelector("#adminShell").hidden'), true);
  assert.equal(await cdp.evaluate('document.querySelector("#pageContent").childElementCount'), 0);
  assert.equal(await cdp.evaluate('document.querySelector("dialog[open]") !== null'), false);
  assert.equal(await cdp.evaluate("expiringSecretField.value"), "", "expired sessions clear password fields");
  assert.equal(await cdp.evaluate("adminState.authorized"), false);
  await cdp.evaluate("bootstrap()");
  fault = { path: "/api/admin/keys", status: 403, payload: { error: "forbidden" } };
  await cdp.evaluate("loadSection()");
  assert.match(await text("#authMessage"), /無法在前台自行提升權限/);

  for (const request of requests.filter((row) => row.method !== "GET")) {
    assert.equal(request.headers["content-type"], "application/json", `${request.method} ${request.path} sends JSON content type`);
  }
  assert.deepEqual(runtimeErrors, [], "no browser runtime exceptions");
  console.log(`ADMIN_FRONTEND_HARNESS_OK (${requests.length} requests; auth, all sections, forms, filters, paging, keys, actions, races, mobile, expiry)`);
} finally {
  if (cdp) {
    try { await cdp.send("Browser.close"); } catch (_) { /* Closing can disconnect before the acknowledgement. */ }
    cdp.socket.close();
  }
  if (processHandle && processHandle.exitCode === null) {
    await Promise.race([new Promise((resolve) => processHandle.once("exit", resolve)), sleep(3000)]);
    if (processHandle.exitCode === null) processHandle.kill();
  }
  await new Promise((resolve) => server.close(resolve));
  for (let attempt = 0; attempt < 8; attempt++) {
    try { rmSync(profile, { recursive: true, force: true }); break; }
    catch (error) { if (attempt === 7) throw error; await sleep(250); }
  }
}
