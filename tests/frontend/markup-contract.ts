// Static markup, copy and script contracts that used to live in
// tests/test_sharing_frontend.py and tests/test_frontend_contract.py.
//
// These assertions encode product decisions, not incidental formatting:
//   * the viewer-facing pages never re-add watch-event or Ask AI retention
//     disclosures (see AGENTS.md),
//   * every element a script touches exists in its page,
//   * the light/dark theme switch stays wired and every palette keeps its
//     contrast (the workspace no longer pins "dark in every OS theme"),
//   * the shared workspace theme and caption engine stay wired.
// Usage: node tests/frontend/markup-contract.ts
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "..", "..");
const read = (...parts: string[]) => readFileSync(join(root, ...parts), "utf8");
const STATIC = (...name: string[]) => read("static", ...name);

type MarkupContractAttributes = Record<string, string>;
type MarkupContractNode = { tag: string; attrs: MarkupContractAttributes };
type MarkupContractTag = MarkupContractNode & { ancestors: MarkupContractNode[]; raw: string };
type MarkupContractTagList = { tags: MarkupContractTag[] };
type MarkupContractParseResult = MarkupContractTagList & { stack: MarkupContractNode[]; problems: string[] };
type MarkupContractCase = { name: string; fn: () => void };
type MarkupContractCaptionSchemaField = { key: string; label: string; type: string };
type MarkupContractCaptionSchema = { groups: string[]; fields: MarkupContractCaptionSchemaField[] };

const VOID_ELEMENTS = new Set([
  "area", "base", "br", "col", "embed", "hr", "img", "input",
  "link", "meta", "param", "source", "track", "wbr",
]);

const TAG = /<(\/?)([a-zA-Z][a-zA-Z0-9-]*)((?:[^>"']|"[^"]*"|'[^']*')*?)(\/?)>/g;

function stripBodies(html: string) {
  return html
    .replace(/<!--[\s\S]*?-->/g, "")
    .replace(/<(script|style)\b((?:[^>"']|"[^"]*"|'[^']*')*)>[\s\S]*?<\/\1>/gi, "<$1$2></$1>");
}

function parseAttributes(text: string) {
  const attrs: MarkupContractAttributes = {};
  const pattern = /([^\s=/"']+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g;
  for (const match of text.matchAll(pattern)) {
    attrs[match[1].toLowerCase()] = match[2] ?? match[3] ?? match[4] ?? "";
  }
  return attrs;
}

/** Parses markup into the tag list plus balance problems, mirroring TagBalanceParser. */
function parseMarkup(html: string): MarkupContractParseResult {
  const source = stripBodies(html);
  const tags: MarkupContractTag[] = [];
  const stack: MarkupContractNode[] = [];
  const problems: string[] = [];
  for (const match of source.matchAll(TAG)) {
    const [whole, closing, rawTag, rawAttrs, selfClosing] = match;
    const tag = rawTag.toLowerCase();
    const attrs = parseAttributes(rawAttrs);
    if (closing) {
      if (VOID_ELEMENTS.has(tag)) continue;
      const opened = stack.pop();
      if (!opened) {
        problems.push(`</${tag}> without an opening tag`);
      } else if (opened.tag !== tag) {
        problems.push(`</${tag}> closes <${opened.tag}>`);
      }
      continue;
    }
    tags.push({ tag, attrs, ancestors: [...stack], raw: whole });
    if (!VOID_ELEMENTS.has(tag) && !selfClosing) stack.push({ tag, attrs });
  }
  return { tags, stack, problems };
}

const byId = (markup: MarkupContractTagList, id: string) => markup.tags.find((node: MarkupContractTag) => node.attrs.id === id);
const classesOf = (node: MarkupContractNode) => new Set((node.attrs.class || "").split(/\s+/).filter(Boolean));
const inside = (node: MarkupContractTag, className: string) => node.ancestors.some((parent: MarkupContractNode) => classesOf(parent).has(className));
const idsOf = (markup: MarkupContractTagList) => new Set(markup.tags.map((node: MarkupContractTag) => node.attrs.id).filter(Boolean));

function cssFontSizes(css: string) {
  return [...css.matchAll(/font-size:(\d+(?:\.\d+)?)px/g)].map((match) => Number(match[1]));
}

/** Reads `--token:#hex` declarations out of the first block opened by `marker`. */
function palette(css: string, marker: string): Record<string, string> {
  const start = css.indexOf(marker);
  assert.ok(start >= 0, `missing ${marker}`);
  const open = css.indexOf("{", start);
  const block = css.slice(open + 1, css.indexOf("}", open));
  const values: Record<string, string> = {};
  for (const match of block.matchAll(/(--[a-z0-9-]+):\s*(#[0-9a-fA-F]{3,8})/g)) values[match[1]] = match[2];
  return values;
}

/** WCAG relative luminance of a #rgb / #rrggbb / #rrggbbaa colour. */
function luminance(hex: string): number {
  const full = hex.length === 4 ? "#" + [...hex.slice(1)].map((c) => c + c).join("") : hex.slice(0, 7);
  const channels = [1, 3, 5]
    .map((offset) => parseInt(full.slice(offset, offset + 2), 16) / 255)
    .map((channel) => (channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4));
  return 0.2126 * channels[0] + 0.7152 * channels[1] + 0.0722 * channels[2];
}

/** WCAG contrast ratio between two colours. */
function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

const cases: MarkupContractCase[] = [];
const test = (name: string, fn: () => void) => cases.push({ name, fn });

test("both players offer only none, chinese and bilingual in order", () => {
  const expected = [["none", "無"], ["translated", "中文"], ["bilingual", "雙語"]];
  for (const [page, attribute, selectId] of [
    ["index.html", "data-caption-mode", "captionModeSelect"],
    ["share.html", "data-share-caption-mode", "shareCaptions"],
  ]) {
    const source = STATIC(page);
    const buttons = [...source.matchAll(new RegExp(`<button\\b[^>]*${attribute}="([^"]+)"[^>]*>([^<]+)</button>`, "g"))]
      .map((match) => [match[1], match[2]]);
    assert.deepEqual(buttons, expected, `${page} caption mode buttons`);
    const select = new RegExp(`<select\\b[^>]*id="${selectId}"[^>]*>([\\s\\S]*?)</select>`).exec(source);
    assert.ok(select, `${page} is missing #${selectId}`);
    const options = [...select[1].matchAll(/<option value="([^"]+)"[^>]*>([^<]+)<\/option>/g)]
      .map((match) => [match[1], match[2]]);
    assert.deepEqual(options, expected, `${page} ${selectId} options`);
  }
});

test("viewer copy omits duplicate information but preserves access guidance", () => {
  const page = STATIC("share.html");
  const script = STATIC("share.js");
  for (const removed of ["shareVideoMeta", "shareListCurrent", "shareListHelp"]) {
    assert.ok(!page.includes(`id="${removed}"`), `share.html still defines #${removed}`);
    assert.ok(!script.includes(`$("${removed}")`), `share.js still queries #${removed}`);
    assert.ok(!script.includes(`message("${removed}"`), `share.js still shows #${removed}`);
  }
  assert.ok(!script.includes("WebM 串流播放。"), "duplicate playback note came back");
  assert.ok(!script.includes("驗證成功，可以開始觀看。"), "duplicate success note came back");
  assert.ok(!page.includes("影片字幕是主要回答來源"), "duplicate answer-source note came back");
  for (const control of ["sharePrivacy", "shareSelectionHint", "shareAskMemory", "shareAskQuota"]) {
    assert.ok(page.includes(`id="${control}"`), `share.html lost #${control}`);
  }
  assert.ok(page.includes("切換影片不另計次"), "quota guidance must stay viewer-facing");
});

test("balanced markup, unique ids and resolved label references", () => {
  for (const page of ["index.html", "share.html", "share-login.html"] as const) {
    const markup = parseMarkup(STATIC(page));
    assert.deepEqual(markup.problems, [], `${page} has unbalanced or misordered tags`);
    assert.deepEqual(markup.stack.map((node) => node.tag), [], `${page} leaves elements unclosed`);
    const ids = markup.tags.map((node) => node.attrs.id).filter(Boolean);
    assert.equal(new Set(ids).size, ids.length, `${page} repeats an element id`);
    for (const node of markup.tags) {
      for (const attribute of ["for", "aria-labelledby", "aria-describedby", "aria-controls"]) {
        for (const reference of (node.attrs[attribute] || "").split(/\s+/).filter(Boolean)) {
          assert.ok(ids.includes(reference), `${page} ${attribute}="${reference}" points nowhere`);
        }
      }
    }
    const scriptName = { "index.html": "app.js", "share.html": "share.js", "share-login.html": "login.js" }[page];
    const script = STATIC(scriptName);
    const referenced = new Set([...script.matchAll(/\$\("([\w-]+)"\)/g)].map((match) => match[1]));
    const missing = [...referenced].filter((id) => !ids.includes(id));
    assert.deepEqual(missing, [], `${scriptName} touches ids ${page} never defines`);
  }
});

test("the guest login page reuses the shared challenge", () => {
  const source = STATIC("share-login.html");
  const markup = parseMarkup(source);
  const controls = new Map(markup.tags.filter((node) => node.attrs.id).map((node) => [node.attrs.id, node] as const));
  const button = controls.get("googleLoginButton")!;
  assert.equal(button.tag, "button");
  assert.equal(button.attrs.type, "submit");
  assert.ok("disabled" in button.attrs, "the button must start disabled until the challenge loads");
  assert.equal(button.attrs["aria-disabled"], "true");
  assert.equal(controls.get("loginForm")!.attrs.method, "post");
  assert.ok(!source.includes('action="/auth/google"'), "the form must not post before the challenge is ready");
  assert.ok(controls.has("loginChallenge"));
  assert.equal(controls.get("shareLoginBack")!.attrs.href, "./");
  const scripts = markup.tags.filter((node) => node.tag === "script" && node.attrs.src).map((node) => node.attrs.src);
  assert.deepEqual(scripts, ["/static/theme-boot.js", "/static/theme.js", "/static/login.js"]);
  assert.ok(source.includes('name="referrer" content="no-referrer"'));
  assert.ok(!source.includes("加入允許名單"), "allow-list copy is not part of the guest flow");
  const script = STATIC("share.js");
  assert.ok(script.includes('window.location.assign(base + "login")'));
  assert.ok(!script.includes('request("google"'), "guest login must leave the page instead of calling the API");
});

test("the share manager uses the existing dialog helpers", () => {
  const index = STATIC("index.html");
  const app = STATIC("app.js");
  assert.ok(index.indexOf('src="/static/share-manager.js"') < index.indexOf('src="/static/app.js"'),
    "share-manager.js must load before app.js");
  assert.ok(index.includes('href="/static/share-manager.css"'));
  assert.ok(app.includes("window.VidoraSharing?.init({"));
  assert.ok(app.includes(
    'request, getVideo: () => state.video, openDialog, closeDialog, dialog: $("#shareManagerDialog")'));
  assert.ok(index.includes('aria-labelledby="shareManagerTitle"'));
  assert.ok(!index.includes("無法再次取得完整網址"));
  assert.ok(index.includes("可隨時查看、複製完整網址"));
  const script = STATIC("share-manager.js");
  assert.ok(!script.includes(".showModal("), "dialogs must go through the shared helper");
  assert.ok(script.includes("hooks.openDialog(dialog,"));
  assert.ok(script.includes("hooks.closeDialog(dialog)"));
  assert.ok(script.includes('dialog.addEventListener("cancel"'));
  assert.ok(!/share\??\.password\b/.test(script), "share secrets must never be rendered");
});

test("the guest page is a separate local read-only page", () => {
  const source = STATIC("share.html");
  const markup = parseMarkup(source);
  assert.ok(source.includes('lang="zh-Hant"'));
  const scripts = markup.tags.filter((node) => node.tag === "script" && node.attrs.src).map((node) => node.attrs.src);
  assert.deepEqual(scripts, [
    "/static/theme-boot.js", "/static/timezone.js", "/static/update-notice.js", "/static/theme.js",
    "/static/captions.js", "/static/chapters.js", "/static/player-controls.js", "/static/watch-activity.js",
    "/static/share.js",
  ]);
  assert.ok(source.includes('href="/static/captions.css" data-vidora-captions'));
  const links = markup.tags.filter((node) => node.tag === "a").map((node) => node.attrs.href);
  assert.deepEqual(links, ["/history"],
    "guests get only the personal-history navigation link, never private-library controls");
  assert.ok(source.includes('id="shareSnapshotCanvas"'));
  assert.ok(source.includes('id="shareViewingFields" disabled'));
  for (const control of ["shareCaptionStylePanel", "shareCaptionFormat", "shareCaptionSource",
    "shareCaptionTranslation", "shareCaptionNote"]) {
    assert.ok(source.includes(`id="${control}"`), `share.html lost #${control}`);
  }
  const schema = JSON.parse(read("tests", "frontend", "fixtures", "captions-schema.json")) as MarkupContractCaptionSchema;
  assert.equal(schema.groups.length, 14, "the caption style schema groups are part of the page contract");
  assert.equal(schema.fields.length, 52, "the caption style schema fields are part of the page contract");
  assert.ok(source.includes('id="shareSaveSnapshot"'));
  const ids = idsOf(markup);
  for (const privateId of ["askForm", "studyView", "videoList", "newVideoButton", "subtitleEditorDialog",
    "readingDialog", "downloadVideoLink"]) {
    assert.ok(!ids.has(privateId), `the guest page must not expose #${privateId}`);
  }
  for (const required of ["shareUnlockForm", "sharePlayback"]) {
    assert.ok(ids.has(required), `share.html lost #${required}`);
  }
  assert.ok(!ids.has("shareWatermark"), "the viewer page must not render a visual watermark");
  const video = markup.tags.find((node) => node.tag === "video")!;
  for (const name of ["controls", "playsinline", "disablepictureinpicture", "disableremoteplayback"]) {
    assert.ok(name in video.attrs, `<video> lost the ${name} attribute`);
  }
  assert.equal(video.attrs.controlslist, "nodownload noremoteplayback");
  assert.ok(!("src" in video.attrs), "the source arrives after the unlock");
  assert.ok(!source.includes("此頁僅供授權觀看"));
  assert.ok(!source.includes("share-notice"));
  assert.ok(source.includes('name="referrer" content="no-referrer"'));
  for (const node of markup.tags) {
    if (node.tag !== "link" && node.tag !== "script") continue;
    const url = node.attrs.href ?? node.attrs.src;
    if (!url) continue; // only non-asset nodes lack a URL; every asset must stay a local /static file
    assert.ok(url.startsWith("/static/"), `guest assets must be local: ${url}`);
    assert.ok(readFileSync(join(root, url.replace(/^\//, ""))), `missing asset ${url}`);
  }
  const script = STATIC("share.js");
  assert.ok(!script.includes("/api/"), "the guest script may only use its scoped share endpoints");
  assert.ok(!script.includes("/login"));
  assert.ok(script.includes("VidoraCaptions.create({"));
  assert.ok(script.includes("scope.video_id === payload.id"));
  assert.ok(script.includes("vidora:share-captions:v1:${scope.share_id}:${scope.video_id}"));
  assert.ok(!/(?:getItem|setItem|removeItem)\([^)]*(?:token|password|challenge|cookie|base)\b/.test(script),
    "share secrets must never reach localStorage");
  assert.ok(script.includes("wrapper.requestFullscreen()"));
});

test("the owner folder picker keeps the open-ended expiry copy", () => {
  const source = STATIC("index.html");
  assert.ok(source.includes(
    'id="shareFolderVideos" class="folder-share-choices" role="group" aria-label="選擇可分享的影片"'));
  assert.ok(source.includes("未填寫即代表此連結不會過期，直到你手動取消"));
  assert.ok(source.includes('aria-describedby="shareExpiryHelp shareTimezone"'));
  const script = STATIC("share-manager.js");
  for (const token of ["folder-share-search", "folder-share-select-all-input", "folder-share-selection-count",
    "folder-share-video-list", "folder-share-video-meta", "indeterminate", "__vidoraPicker"]) {
    assert.ok(script.includes(token), `share-manager.js lost ${token}`);
  }
  assert.ok(script.includes("values: () =>"));
  assert.ok(!/function renderFolderChoices/.test(script));
  const css = STATIC("share-manager.css");
  assert.ok(css.includes(":has(input:checked)"));
  assert.ok(css.includes("@media(prefers-reduced-motion:reduce)"));
});

test("the viewer reuses the workspace and permission scoped tools", () => {
  const source = STATIC("share.html");
  const markup = parseMarkup(source);
  assert.ok(source.indexOf('href="/static/app.css"') < source.indexOf('href="/static/share.css"'),
    "the shared workspace theme must load first");
  const shared = {
    sharePage: "app-shell", shareFolder: "sidebar", shareStudyView: "study-view",
    shareWorkspaceToolbar: "workspace-toolbar", sharePlayback: "study-content",
    shareFolderVideos: "video-nav", sharePlayerWrap: "player-wrap",
    shareCaptionBar: "caption-bar", shareDock: "assistant-column",
    shareAsk: "assistant-card", shareCaptionSettings: "settings-card",
  };
  for (const [id, className] of Object.entries(shared)) {
    assert.ok(classesOf(byId(markup, id)!).has(className), `#${id} must keep the shared .${className}`);
  }
  for (const id of ["shareWorkspaceToolbar", "shareAskToggleButton", "shareCaptionSettingsButton",
    "shareDockTabAsk", "shareDockTabStyle", "shareCaptionBar", "shareDock",
    "shareHistoryLink", "shareActionsMenu"]) {
    assert.ok("hidden" in byId(markup, id)!.attrs, `#${id} must start hidden until the share payload arrives`);
  }
  const toggle = byId(markup, "shareListToggle")!;
  assert.equal(toggle.tag, "button");
  assert.equal(toggle.attrs.type, "button");
  assert.equal(toggle.attrs["aria-controls"], "shareFolder");
  assert.equal(toggle.attrs["aria-expanded"], "false");
  assert.ok("hidden" in toggle.attrs);
  assert.equal(byId(markup, "shareSidebarToggle")!.attrs["aria-controls"], "shareListContent");
  assert.equal(byId(markup, "shareFolderVideos")!.tag, "ul");
  assert.equal(byId(markup, "shareDockTabStyle")!.attrs.role, "tab");
  assert.equal(byId(markup, "shareCaptionSettings")!.attrs.role, "tabpanel");
  const modes = new Set(markup.tags.filter((node) => "data-share-caption-mode" in node.attrs)
    .map((node) => node.attrs["data-share-caption-mode"]));
  assert.deepEqual([...modes].sort(), ["bilingual", "none", "translated"]);
  const css = STATIC("share.css");
  assert.ok(css.includes(".share-page:not([data-view]) .main-area{margin-left:0}"));
  assert.ok(css.includes("grid-auto-flow:column;grid-auto-columns:1fr"));
  assert.ok(!css.includes(":root{"), "guest overrides must not replace the shared workspace theme");
  const script = STATIC("share.js");
  assert.ok(script.includes("(max-width: 860px)"));
  assert.ok(!script.includes("shareListToggleAction"));
});

test("the share Ask AI policy and viewer controls stay wired", () => {
  const source = STATIC("share.html");
  const markup = parseMarkup(source);
  const ids = idsOf(markup);
  for (const id of ["shareAsk", "shareAskQuota", "shareAskMemory", "shareAskHistory", "shareAskIntro",
    "shareAskSuggestions", "shareAskForm", "shareAskQuestion", "shareAskCapture",
    "shareAskIncludeFrame", "shareAskSubmit", "shareAskStop", "shareAskClear",
    "shareAskNotice", "shareAskSources", "shareAskTime", "shareAskWebSearchToggle", "shareAskWebSearch"]) {
    assert.ok(ids.has(id), `share.html lost #${id}`);
  }
  const form = byId(markup, "shareAskForm")!;
  assert.ok(classesOf(form).has("ask-form"));
  const history = byId(markup, "shareAskHistory")!;
  assert.ok(classesOf(history).has("chat-messages"));
  assert.equal(history.attrs.role, "log");
  assert.equal(history.attrs["aria-live"], "polite");
  const questions = (page: string) => [...parseMarkup(STATIC(page)).tags
    .filter((node) => node.tag === "button" && node.attrs["data-question"])
    .map((node) => node.attrs["data-question"])];
  const guest = questions("share.html");
  assert.equal(guest.length, 4, "the viewer gets four starter questions");
  assert.deepEqual(guest, questions("index.html"), "the guest suggestions must match the workspace ones");
  const section = byId(markup, "shareAsk")!;
  assert.ok("hidden" in section.attrs, "Ask AI stays hidden until the share policy enables it");
  assert.equal(section.attrs["aria-labelledby"], "shareAskTitle");
  assert.equal(section.attrs["aria-describedby"], "shareAskQuota");
  const script = STATIC("share.js");
  for (const token of ["videos/${encodeURIComponent(selectedVideo)}/ai", 'askPath() + "/stop"',
    "window.crypto?.randomUUID?.()", "request_id: askRequestId", "snapshot_time_ms:",
    "frame_data_url: frame", "sequence !== askSeq", "status === 409", "status === 429 || status === 403",
    "requestDelete(", 'method: "DELETE"', "normalizeAskMemory", "applyShareAi",
    "appendAskMessage", "normalizeAskMessages(result.messages)", "chat-message", "chat-answer",
    "chat-usage", "chat-copy-button", "source-list"]) {
    assert.ok(script.includes(token), `share.js lost ${token}`);
  }
  assert.ok(!script.split("askHistory")[0].split("shareAi").pop()!.includes("localStorage"),
    "the Ask AI state must not persist viewer questions");
  const manager = STATIC("share-manager.js");
  for (const token of ["allow_ai", "ai_anonymous_limit", "ai_anonymous_used", "ai_revision",
    "expected_revision", 'method: "PUT"', "留空表示不開放匿名提問",
    'limit.value = share.ai_anonymous_limit == null ? "" : String(share.ai_anonymous_limit)']) {
    assert.ok(manager.includes(token), `share-manager.js lost ${token}`);
  }
  assert.ok(!manager.includes("ai_anonymous_limit || 10"));
  assert.ok(!manager.includes("ai_anonymous_limit ?? 10"));
  assert.ok(manager.includes("匿名上限採累計次數，調高不會重設已用量"));
  const css = STATIC("share.css");
  for (const selector of [".share-ask", ".share-ask-help", ".share-ask .chat-usage"]) {
    assert.ok(css.includes(selector), `share.css lost ${selector}`);
  }
  const sizes = cssFontSizes(css);
  assert.ok(sizes.length);
  assert.ok(Math.min(...sizes) >= 13, "分享頁補充說明文字不得小於 13px");
  const sharedCss = STATIC("app.css");
  for (const selector of [".assistant-heading", ".ai-badge", ".suggestion-chips", ".chat-messages",
    ".chat-message", ".chat-answer", ".chat-copy-button", ".chat-usage", ".source-list",
    ".source-link", ".ask-form", ".ask-context-controls", ".privacy-note", ".ask-bottom"]) {
    assert.ok(sharedCss.includes(selector), `app.css lost the shared ${selector}`);
  }
  assert.ok(!css.includes(".chat-message.user{"), "chat bubbles keep the owner workspace theme");
  const managerCss = STATIC("share-manager.css");
  assert.ok(managerCss.includes(".share-ai-settings"));
  assert.ok(managerCss.includes("font-size: max(0.78rem, 12px)"));
});

test("the Ask AI settings use the dark theme tokens", () => {
  const managerCss = STATIC("share-manager.css");
  const block = managerCss.slice(managerCss.indexOf(".share-ai-settings"));
  assert.ok(!/#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?)\(/.test(block),
    "Ask AI 設定區塊須使用深色主題 token，不可寫死淺色色碼");
  for (const token of ["var(--raised)", "var(--line-strong)", "var(--control-line)", "var(--warn-ink)"]) {
    assert.ok(block.includes(token), `.share-ai-settings lost ${token}`);
  }
  assert.ok(block.includes(".share-manager-dialog .share-ai-status"),
    "the status rule must out-rank the shared dialog help text");
});

test("scripts render text safely and styles stay responsive", () => {
  for (const name of ["share-manager.js", "share.js"]) {
    const source = STATIC(name);
    assert.ok(!/\b(?:innerHTML|outerHTML|insertAdjacentHTML|sessionStorage)\b/.test(source),
      `${name} would let stored text become markup`);
    if (name === "share-manager.js") {
      assert.ok(!source.includes("localStorage"), "the owner manager stores no viewer state");
    } else {
      assert.deepEqual([...new Set([...source.matchAll(/localStorage\.(\w+)\((\w+)/g)]
        .map((match) => `${match[1]}:${match[2]}`))].sort(),
      ["getItem:key", "removeItem:key", "setItem:key"],
      "only the caption preference may be persisted on the shared page");
      for (const prefix of ["vidora:share-captions:v1:", "vidora:share-caption-last:v1:"]) {
        assert.ok(source.includes(prefix), `${name} persists caption preferences under ${prefix}`);
      }
    }
    assert.ok(!source.includes("document.write"), `${name} must not stream markup`);
    assert.ok(source.includes('credentials: "same-origin"'));
    assert.ok(source.includes('cache: "no-store"'));
  }
  for (const name of ["share-manager.css", "share.css"]) {
    const source = STATIC(name);
    assert.equal(source.split("{").length, source.split("}").length, `${name} has unbalanced braces`);
    for (const required of ["[hidden]", "focus-visible", "@media(max-width:640px)"]) {
      assert.ok(source.includes(required), `${name} lost ${required}`);
    }
    assert.ok(!source.includes("@import"), `${name} must not pull in remote CSS`);
    assert.ok(!/url\(["']?https?:\/\//.test(source), `${name} must not load remote assets`);
  }
});

test("the workspace page keeps its copy and library hooks", () => {
  const page = STATIC("index.html");
  const script = STATIC("app.js");
  for (const removed of ["videoMeta", "readingSubtitle"]) {
    assert.ok(!page.includes(`id="${removed}"`), `index.html still defines #${removed}`);
    assert.ok(!script.includes(`$("#${removed}")`), `app.js still queries #${removed}`);
  }
  assert.ok(!script.includes("renderVideoMeta"));
  assert.ok(!script.includes("WebM 串流播放。"));
  assert.ok(!page.includes("影片字幕是主要回答來源"));
  assert.ok(!page.includes("準備好時，直接問我"));
  assert.ok(page.includes('id="captionFormatNote" hidden'));
  assert.ok(page.includes('id="questionInput"'));
  assert.ok(page.includes('id="jobCenterNote"'));
  for (const hook of ["tagEditor", "tagFilterBar", "folderDialog", "jobCenterDialog", "activeJobBadge"]) {
    assert.ok(page.includes(`id="${hook}"`), `index.html lost #${hook}`);
  }
  for (const hook of ["askForm", "questionInput", "askTimeBadge", "askResetTimeButton",
    "includeFrameInput", "googleSearchInput", "stopGenerationButton"]) {
    assert.ok(page.includes(`id="${hook}"`), `index.html lost #${hook}`);
  }
  const questions = [...page.matchAll(/<button[^>]*data-question="([^"]+)"[^>]*>([^<]+)<\/button>/g)];
  assert.deepEqual(questions.map((match) => match[2]), ["核心內容", "目前畫面", "關鍵步驟", "常見問題"]);
  assert.ok(!page.includes("ask-suggestions.js"));
  assert.ok(!STATIC("app.css").includes("ask-followups"));
});

test("the workspace player keeps its caption and history contracts", () => {
  const script = STATIC("app.js");
  for (const token of ["language_mode:", "function previousSubtitleLayout()",
    "function activeCaptionLanguageDefault()", "function subtitleLayoutLanguageMode(value)",
    "return activeCaptionLanguageDefault();", "const language = activeCaptionLanguageDefault();",
    'languageMode !== "translated"', 'languageMode !== "original"']) {
    assert.ok(script.includes(token), `app.js lost ${token}`);
  }
  const blockOf = (signature: string) => {
    const start = script.indexOf(signature);
    assert.ok(start >= 0, `app.js lost ${signature}`);
    return script.slice(start, script.indexOf("\n}\n", start) + 3);
  };
  assert.ok(!blockOf("function captionLanguageDefault()").includes("caption_mode"),
    "the none mode must not drive the output language");
  assert.ok(!blockOf("function downloadExport(format)").includes("caption_mode"),
    "the export must not depend on the caption mode");
  for (const token of ["function videoTitleText(", "translated_title", "video?.title",
    "renderVideoTitle", '$("#videoOriginalTitle")']) {
    if (token.startsWith("function ")) continue;
    assert.ok(script.includes(token), `app.js lost ${token}`);
  }
  const title = blockOf("function videoTitleText(");
  assert.ok(title.indexOf("translated_title") < title.indexOf("video?.title"),
    "the translated title must win when it exists");
  assert.ok(script.includes("caption_timeline?.segments ?? activeSegments()"));
  assert.ok(script.includes("caption_timeline?.translation_cues ?? activeTranslationCues()"));
  assert.ok(STATIC("index.html").includes('id="videoOriginalTitle"'));
  assert.ok(STATIC("app.css").includes(".video-original-title"));
  for (const token of ["renderReadingInto", "appendInlineMarkdown", "function copyChatMessage",
    "function htmlOf", "appendTimestampNode", "inline-timestamp", "timestampWithinVideo",
    "function chatModelLine", "state.activeGenerationId", "function setGenerating",
    "input.disabled = Boolean(active)", "submit.disabled = Boolean(active)",
    "chip.disabled = Boolean(active)", "renderChatPlaceholder", "retry", "askResetTimeButton",
    "clearAskFixedTime", "ask-typing", "new URLSearchParams", 'params.set("tags"',
    'params.set("q"', "logs?download=1", '"cancel"', '"retry"']) {
    assert.ok(script.includes(token), `app.js lost ${token}`);
  }
  for (const removed of ["function chatUsageLine", "用量未提供", "function chatContextLine",
    "正在搜尋影片字幕"]) {
    assert.ok(!script.includes(removed), `app.js still contains ${removed}`);
  }
  assert.ok(STATIC("app.css").includes("@keyframes ask-typing-dot"));
});

test("the workspace page tags and stylesheets stay balanced", () => {
  const markup = parseMarkup(STATIC("index.html"));
  assert.deepEqual(markup.problems, []);
  assert.deepEqual(markup.stack.map((node) => node.tag), [], "unclosed elements remain");
  for (const name of ["app.css", "captions.css"]) {
    const css = STATIC(name);
    assert.equal(css.split("{").length, css.split("}").length, `${name} has unbalanced braces`);
    assert.equal(css.split("/*").length, css.split("*/").length, `${name} has unbalanced comments`);
  }
});

test("both pages self-host the shared caption engine", () => {
  const page = STATIC("index.html");
  const main = STATIC("app.js");
  const shared = STATIC("captions.js");
  assert.ok(page.indexOf('src="/static/captions.js"') < page.indexOf('src="/static/app.js"'));
  assert.ok(page.includes('href="/static/captions.css" data-vidora-captions'));
  assert.ok(main.includes("VidoraCaptions.create({"));
  assert.ok(main.includes("captionEngine.render();"));
  assert.ok(main.includes("captionEngine.readControls()"));
  assert.ok(!main.includes("function nativeVttCaptionPayload("));
  assert.ok(!main.includes("function renderCaptionLines("));
  assert.ok(!page.includes("nativeCaptionStyle"));
  for (const forbidden of ['createElement("style")', ".cssText", "eval(", "fetch("]) {
    assert.ok(!shared.includes(forbidden), `captions.js must stay dependency free (${forbidden})`);
  }
  assert.ok(!STATIC("app.css").includes(".caption-overlay"));
  assert.ok(page.indexOf('id="captionTranslation"') < page.indexOf('id="captionSource"'),
    "the translation must be the first caption line");
  const start = shared.indexOf("function nativePayload(");
  assert.ok(start >= 0);
  const opening = shared.indexOf("{", start);
  let depth = 0;
  let end = opening;
  for (; end < shared.length; end += 1) {
    if (shared[end] === "{") depth += 1;
    if (shared[end] === "}") {
      depth -= 1;
      if (depth === 0) break;
    }
  }
  const body = shared.slice(start, end + 1);
  assert.ok(body.indexOf("<c.translation>") < body.indexOf("<c.source>"),
    "native VTT cues must render the translation first");
  const captionCss = STATIC("captions.css");
  const rules = [...captionCss.matchAll(/\.caption-overlay>span\{([^}]*)\}/g)].map((match) => match[1]);
  assert.ok(rules.length, ".caption-overlay>span needs a rule");
  for (const declaration of ["overflow-wrap:anywhere", "line-break:strict", "text-wrap:balance"]) {
    assert.ok(rules[rules.length - 1].includes(declaration), `caption overlay lost ${declaration}`);
  }
});

test("a closed dialog is never given a display", () => {
  const css = STATIC("app.css");
  const page = STATIC("index.html");
  for (const match of page.matchAll(/<dialog[^>]*class="([^"]*)"/g)) {
    for (const name of match[1].split(/\s+/).filter(Boolean)) {
      for (const declaration of [...css.matchAll(new RegExp(`\\.${name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\{([^}]*)\\}`, "g"))]) {
        assert.ok(!declaration[1].includes("display:"), `.${name} would reveal a closed dialog`);
      }
    }
  }
});

test("every page wires the dialogs and ids its script touches", () => {
  const page = STATIC("index.html");
  const script = STATIC("app.js");
  const markup = parseMarkup(page);
  const ids = idsOf(markup);
  const touched = new Set([...script.matchAll(/\$\(\s*["']#([A-Za-z0-9_-]+)["']\s*\)/g)].map((match) => match[1]));
  assert.deepEqual([...touched].filter((id) => !ids.has(id)).sort(), [],
    "app.js references elements the page does not define");
  const hooks = new Set([...script.matchAll(/querySelectorAll\(\s*["']\[([a-z-]+)\]/g)].map((match) => match[1]));
  assert.deepEqual([...hooks].filter((hook) => !new RegExp(`\\b${hook}\\b`).test(page)).sort(), [],
    "app.js queries data attributes the page never sets");
  const dialogs = new Set([...page.matchAll(/<dialog[^>]*\bid=["']([A-Za-z0-9_-]+)["']/g)].map((match) => match[1]));
  const opened = new Set([...script.matchAll(/(?:open|close)DialogById\(\s*["']#([A-Za-z0-9_-]+)["']/g)]
    .map((match) => match[1]));
  assert.deepEqual([...dialogs].filter((id) => !touched.has(id) && !opened.has(id)).sort(), [],
    "dialogs that the script never opens or closes");
  assert.ok(script.includes("showModal"));
  assert.ok(page.includes("/static/app.js"));
  assert.ok(page.includes("/static/app.css"));
  assert.ok(markup.tags.some((node) => node.tag === "dialog"));
});

test("the login and history pages keep the challenge contract", () => {
  const page = STATIC("login.html");
  const script = STATIC("login.js");
  assert.ok(page.includes('method="post" action="/auth/google"'));
  assert.match(page, /<button[^>]+id="googleLoginButton"[^>]+type="submit"[^>]+disabled\b/);
  assert.ok(!page.includes('href="/auth/google"'));
  assert.ok(page.includes('src="/static/login.js"'));
  assert.ok(page.includes('href="/static/app.css"'));
  assert.ok(!page.includes("http://"));
  assert.ok(!page.includes("https://"));
  const ids = new Set([...page.matchAll(/\bid=["']([A-Za-z0-9_-]+)["']/g)].map((match) => match[1]));
  const touched = new Set([...script.matchAll(/\$\(\s*["']#([A-Za-z0-9_-]+)["']\s*\)/g)].map((match) => match[1]));
  assert.deepEqual([...touched].filter((id) => !ids.has(id)), [], "login.js touches missing elements");
  assert.ok(script.includes("auth_error"));
  for (const name of ["index.html", "admin.html"]) {
    const markup = STATIC(name);
    assert.ok(markup.includes('href="/login"'), `${name} must use the challenge page`);
    assert.ok(!markup.includes('href="/auth/google"'), `${name} must not link straight to Google`);
  }
  assert.ok(STATIC("index.html").includes('<a class="text-button" href="/history">觀看紀錄</a>'));
  assert.ok(STATIC("share.html").includes('href="/history"'));
});

test("the admin console keeps manual refresh beside the auto-refresh picker", () => {
  // Product decision: 自動重新整理 is an opt-in interval picker next to the
  // manual 「↻ 重新整理」 button, which must never be replaced or hidden.
  const page = STATIC("admin.html");
  const script = STATIC("admin.js");
  assert.match(page, /<button[^>]+id="refreshButton"[^>]*><span aria-hidden="true">↻<\/span> 重新整理<\/button>/);
  const select = /<select[^>]+id="autoRefreshSelect"[^>]*>([\s\S]*?)<\/select>/.exec(page);
  assert.ok(select, "admin.html is missing #autoRefreshSelect");
  const options = [...select[1].matchAll(/<option value="([^"]+)"[^>]*>([^<]+)<\/option>/g)]
    .map((match) => [match[1], match[2]]);
  assert.deepEqual(options, [["0", "關閉"], ["15", "每 15 秒"], ["30", "每 30 秒"], ["60", "每 1 分鐘"], ["300", "每 5 分鐘"]]);
  assert.match(select[1], /<option value="30"[^>]*selected/, "auto refresh defaults to every 30 秒");
  assert.ok(page.includes('for="autoRefreshSelect"'), "the interval picker keeps its label");
  assert.ok(script.includes("vidora.admin-auto-refresh"), "the interval choice must persist");
  assert.ok(script.includes("scheduleAutoRefresh"), "admin.js must keep driving the timer");
  assert.ok(script.includes("inlineFormsDirty"), "auto refresh must defer to unsubmitted input");
});

test("the workspace layout keeps its readable type scale and toolbar", () => {
  const css = STATIC("app.css");
  const script = STATIC("app.js");
  const elements = parseMarkup(STATIC("index.html")).tags;
  for (const name of ["app.css", "share-manager.css"]) {
    const sizes = cssFontSizes(STATIC(name));
    assert.ok(sizes.length, `${name} declares no font sizes`);
    assert.ok(Math.min(...sizes) >= 12, `${name} has text under 12px`);
  }
  const tokens = [...css.matchAll(/--fs-\d+:(\d+)px/g)].map((match) => Number(match[1]));
  assert.ok(Math.min(...tokens) >= 12, "the type scale must not go below 12px");
  assert.ok(css.includes("--h-control:40px"));
  const coarse = /@media \(pointer:coarse\)\{\s*:root\{([^}]*)\}/.exec(css);
  assert.ok(coarse, "coarse pointers need their own control height");
  assert.ok(coarse[1].includes("--h-control:44px"));
  assert.match(css, /@media \(max-width:720px\),\(pointer:coarse\)\{[^}]*font-size:16px/);
  for (const magic of ["top:86px", "top:126px", "top:138px", "calc(100% - 86px)",
    "calc(100% - 126px)", "calc(100% - 138px)"]) {
    assert.ok(!css.includes(magic), `${magic} breaks as soon as the header changes height`);
  }
  assert.match(css, /\.study-grid\{[^}]*grid-template-columns:minmax\(0,1fr\) auto/);
  assert.match(css, /\.player-wrap\{[^}]*aspect-ratio:16\/9/);
  assert.ok(!/\.player-wrap\{[^}]*(?<!aspect-)(?<!min-)height:/.test(css),
    "the player must follow the video ratio instead of a fixed height");
  const primary = ["readingButton", "chaptersButton", "shareVideoButton", "askAiToggleButton", "moreActionsButton"];
  const toolbar = elements
    .filter((node) => node.tag === "button" && inside(node, "workspace-toolbar") && primary.includes(node.attrs.id))
    .map((node) => node.attrs.id);
  assert.deepEqual(toolbar, primary, "the five primary tools must stay in one row");
  const mode = elements.find((node) => classesOf(node).has("caption-mode-segments"));
  assert.ok(mode, "the caption mode segmented control must exist");
  assert.ok(inside(mode, "player-card"), "the caption mode belongs with the video");
  assert.ok(!inside(mode, "topbar"));
  const ids = idsOf({ tags: elements });
  const actions = elements.filter((node) => inside(node, "video-actions-menu")
    && ["button", "a", "select"].includes(node.tag) && !("data-format" in node.attrs));
  assert.ok(actions.length >= 20, "the actions menu lost entries");
  for (const node of actions) {
    const group = [...node.ancestors].reverse().find((parent) => classesOf(parent).has("menu-group"));
    assert.ok(group, `${node.attrs.id} is outside any menu group`);
    const label = group.attrs["aria-labelledby"];
    assert.ok((label && ids.has(label)) || group.attrs["aria-label"],
      `${node.attrs.id} sits in an unlabelled group`);
  }
  const remove = elements.find((node) => node.attrs.id === "deleteVideoButton")!;
  assert.ok(inside(remove, "menu-danger-zone"));
  const lastAction = actions.filter((node) => ["button", "a"].includes(node.tag)).pop()!;
  assert.equal(lastAction.attrs.id, "deleteVideoButton", "the destructive entry comes last");
});

test("short desktop windows compact the sidebar instead of crushing the library", () => {
  const css = STATIC("app.css");
  assert.match(css, /@media \(pointer:fine\) and \(max-height:800px\)\{/,
    "low-resolution screens (short windows) need a compact sidebar mode");
  const block = /@media \(pointer:fine\) and \(max-height:800px\)\{([\s\S]*?)\n\}/.exec(css);
  assert.ok(block, "the compact sidebar block must close on its own line");
  const rules = block[1];
  assert.ok(rules.includes(".sidebar-bottom{gap:var(--sp-1);padding-block:var(--sp-2)}"),
    "the sidebar foot must yield its padding and gaps to the library");
  assert.ok(rules.includes(".sidebar-bottom>.timezone-toggle select{min-height:var(--h-control-sm)}"),
    "the time-zone select may shrink only inside this fine-pointer block");
  assert.ok(rules.includes(".tool-tile{min-height:44px"),
    "the tool tiles compact but keep 44px targets");
  assert.ok(rules.includes(".folder-nav{max-height:"),
    "the folder list must cap its height so video rows stay in view");
  assert.ok(rules.includes(".app-version{display:none}"),
    "the version line is the first chrome to go");
  assert.ok(!rules.includes("font-size"),
    "compaction must not shrink the 12px type floor");
});

test("the workspace dock and dialogs share one theme shell", () => {
  const css = STATIC("app.css");
  const script = STATIC("app.js");
  const elements = parseMarkup(STATIC("index.html")).tags;
  const tabs = new Map(elements
    .filter((node) => node.attrs.role === "tab" && (node.attrs.id || "").startsWith("dockTab"))
    .map((node) => [node.attrs.id, node] as const));
  assert.deepEqual([...tabs.keys()].sort(), ["dockTabAsk", "dockTabChapters", "dockTabStyle"]);
  for (const [tabId, panelId] of [["dockTabAsk", "assistantCard"], ["dockTabChapters", "chaptersCard"],
    ["dockTabStyle", "settingsCard"]]) {
    assert.equal(tabs.get(tabId)!.attrs["aria-controls"], panelId);
    const panel = elements.find((node) => node.attrs.id === panelId)!;
    assert.equal(panel.attrs.role, "tabpanel");
    assert.equal(panel.attrs["aria-labelledby"], tabId);
  }
  const settings = elements.find((node) => node.attrs.id === "settingsCard")!;
  assert.ok("hidden" in settings.attrs, "the chat is the default tab");
  assert.ok(!STATIC("share-manager.css").includes("color-scheme"),
    "the share dialog must follow the page theme instead of forcing one");
  const dialogs = elements.filter((node) => node.tag === "dialog");
  assert.ok(dialogs.length >= 12);
  for (const node of dialogs) {
    if (node.attrs.id === "shareManagerDialog") continue; // styled by share-manager.css with the same tokens
    assert.ok(classesOf(node).has("app-dialog"), `${node.attrs.id} must use the shared dialog shell`);
  }
  assert.match(css, /\.app-dialog\{[^}]*background:var\(--surface\)/);
  assert.ok(script.includes('$("#libraryBulkActions").dataset.count'));
  assert.ok(css.includes('#libraryBulkActions[data-count="0"]{display:none}'));
  const version = elements.find((node) => classesOf(node).has("app-version"))!;
  assert.ok(inside(version, "sidebar-bottom"), "the floating version pill used to cover the content");
  assert.ok(!/\.app-version\{[^}]*position:fixed/.test(css));
  const phone = css.slice(css.indexOf("@media (max-width:720px){\n  .study-view"));
  assert.ok(phone.length, "the phone layout block must stay last");
  assert.match(phone, /\.workspace-toolbar\{position:fixed;right:0;bottom:0;left:0/);
  assert.ok(phone.includes("env(safe-area-inset-bottom)"));
  assert.ok(phone.includes("grid-template-columns:repeat(5,1fr)"));
});

test("the reading dialog hides the kept old versions", () => {
  // Product decision: the 摘要與逐字稿 dialog no longer exposes 保留的舊版本.
  // The server keeps retaining readable copies (GET reading-versions); the
  // viewer-facing dialog simply has no entry for them.
  const ids = idsOf({ tags: parseMarkup(STATIC("index.html")).tags });
  assert.ok(!ids.has("readingVersions"), "the reading dialog must not host a kept-versions row");
  assert.ok(!ids.has("readingVersionList"), "the reading dialog must not host kept-version chips");
  const script = STATIC("app.js");
  assert.ok(!script.includes("reading-versions"), "the dialog must not fetch kept versions");
  assert.ok(!script.includes("readingVersionList"), "the dialog must not build kept-version chips");
});

test("the workspace scripts avoid unsafe HTML sinks", () => {
  const script = STATIC("app.js");
  for (const sink of ["innerHTML", "outerHTML", "document.write", "insertAdjacentHTML", "eval("]) {
    assert.ok(!script.includes(sink), `${sink} would let transcript or model text become markup`);
  }
  assert.ok(script.split("textContent =").length - 1 >= 10, "user text must be inserted as text");
  assert.ok(script.includes("encodeURIComponent"));
  assert.ok(STATIC("app.css").includes("#2f3a32"), "the light theme body text must be dark enough");
  assert.ok(STATIC("app.css").includes("#e4eeee"), "the dark theme body text must be light enough");
  const css = STATIC("app.css");
  const assistant = [...css.matchAll(/\.chat-message\.assistant\{([^}]*)\}/g)].map((match) => match[1]);
  assert.ok(assistant.length, "the assistant message needs a readable colour");
  const dark = css.slice(css.indexOf("--surface:#12191b"));
  assert.ok(dark.length, "the dark theme must exist");
  for (const selector of [".chat-message", ".chat-usage", ".chat-notice"]) {
    assert.match(dark, new RegExp(`${selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\{[^}]*color:`));
  }
  for (const selector of ["\\.chat-message", "\\.chat-notice", "\\.source-link"]) {
    const sizes = [...css.matchAll(new RegExp(`${selector}\\{[^}]*font-size:(\\d+)px`, "g"))]
      .map((match) => Number(match[1]));
    assert.ok(sizes.length, `${selector} needs a readable size`);
    assert.ok(Math.min(...sizes) >= 12, `${selector} is too small to read`);
  }
});

test("every page switches theme with the browser and keeps its contrast", () => {
  // Product decision: each page offers one 自動 / 亮色 / 暗色 switch (自動 follows
  // the browser's colour scheme live). The dark palette must carry no light
  // surfaces, the light palette no dark ones, and body text keeps >= 4.5:1 on
  // every surface it sits on in both palettes.
  const pages = ["home.html", "index.html", "share.html", "admin.html", "login.html", "share-login.html", "history.html"];
  for (const name of pages) {
    const source = STATIC(name);
    assert.ok(source.includes('href="/static/theme.css"'), `${name} must load theme.css`);
    assert.ok(source.includes('src="/static/theme.js"'), `${name} must load theme.js`);
    assert.ok(source.includes("data-theme-toggle"), `${name} needs the theme switch button`);
    const boot = source.indexOf('src="/static/theme-boot.js"');
    assert.ok(boot >= 0 && boot < source.indexOf("<body"),
      `${name} must load theme-boot.js in <head>, before first paint`);
    assert.ok(!/<script[^>]*src="\/static\/theme-boot\.js"[^>]*(?:defer|async)/.test(source),
      `${name} theme-boot.js must stay synchronous so it runs before first paint`);
  }
  const bootScript = STATIC("theme-boot.js");
  assert.ok(bootScript.includes('localStorage.getItem("vidora-theme")'),
    "theme-boot.js must apply the saved theme before first paint");
  assert.ok(bootScript.includes("(prefers-color-scheme: light)"),
    "theme-boot.js must follow the browser while the mode is 自動");
  const script = STATIC("theme.js");
  for (const sink of ["innerHTML", "outerHTML", "document.write", "insertAdjacentHTML", "eval("]) {
    assert.ok(!script.includes(sink), `theme.js must not use ${sink}`);
  }
  assert.ok(script.includes('matchMedia("(prefers-color-scheme: light)")'),
    "theme.js must live-sync with the browser while the mode is 自動");
  assert.ok(script.includes('addEventListener("change"'), "theme.js must follow OS theme changes");
  assert.ok(script.includes('"vidora-theme"'), "the theme preference must persist under vidora-theme");

  const dark = palette(STATIC("app.css"), ":root{");
  const light = palette(STATIC("theme.css"), 'html[data-theme="light"]{');
  for (const token of ["--bg", "--panel", "--surface", "--raised", "--field", "--sunken",
    "--chip", "--bubble", "--code-bg", "--toast-bg"]) {
    assert.ok(luminance(dark[token]) < 0.2, `暗色模式 ${token}=${dark[token]} must stay a dark surface, never white`);
    assert.ok(luminance(light[token]) > 0.6, `亮色模式 ${token}=${light[token]} must stay a light surface, never dark`);
  }
  for (const token of ["--text", "--text-2", "--text-3", "--text-body"]) {
    assert.ok(luminance(dark[token]) > 0.25, `暗色模式 ${token} must be light ink on dark surfaces`);
    assert.ok(luminance(light[token]) < 0.25, `亮色模式 ${token} must be dark ink on light surfaces`);
  }
  const pairs: Array<[string, string]> = [
    ["--text", "--bg"], ["--text", "--panel"], ["--text", "--surface"], ["--text", "--raised"], ["--text", "--field"],
    ["--text-2", "--bg"], ["--text-2", "--panel"], ["--text-2", "--surface"], ["--text-2", "--raised"],
    ["--text-3", "--bg"], ["--text-3", "--panel"], ["--text-3", "--surface"], ["--text-3", "--raised"],
    ["--text-body", "--bubble"], ["--text-info", "--tint"], ["--on-soft", "--accent-soft"], ["--on-accent", "--accent-solid"],
    ["--link-ink", "--surface"], ["--accent-ink", "--panel"], ["--danger-text", "--danger-bg"], ["--warn-text", "--warn-bg"],
    ["--ok-ink", "--tint"], ["--mark-ink", "--mark-bg"], ["--missing-ink", "--bubble"],
  ];
  for (const [mode, values] of [["暗色", dark], ["亮色", light]] as Array<[string, Record<string, string>]>) {
    for (const [ink, surface] of pairs) {
      const ratio = contrast(values[ink], values[surface]);
      assert.ok(ratio >= 4.5, `${mode} ${ink}=${values[ink]} on ${surface}=${values[surface]} is only ${ratio.toFixed(2)}:1`);
    }
  }
});

test("the viewer-facing pages never disclose watch-event retention", () => {
  // AGENTS.md: the 90-day watch-event and Ask AI records are an administrator
  // feature and must not be advertised on the pages a viewer can see. admin.js
  // is exempt because the administrator UI is where the records are explained.
  // The share Ask AI panel copy removed by product decision guards here too,
  // so none of it is re-added to a viewer-facing page. The removed share change
  // summary sentence is guarded the same way.
  const forbidden = ["觀看事件", "管理紀錄", "本次觀看有效至", "保存 90 天", "活動紀錄",
    "已登入：使用自己的每月 AI 額度", "已登入：個人對話保存在這個分享連結",
    "個人對話與管理提問紀錄分開保存", "送出時自動附上整部逐字稿",
    "目前未登入：個人對話只留在這一頁",
    "分享內容曾變更", "僅顯示目前獲准觀看的影片"];
  for (const name of ["index.html", "share.html", "app.js", "share.js", "share-manager.js", "app.css", "share.css"]) {
    const body = STATIC(name);
    for (const token of forbidden) {
      assert.ok(!body.includes(token), `${name} must not mention ${token}`);
    }
  }
  assert.ok(STATIC("admin.js").includes("觀看事件"), "the administrator UI still explains the records");
});

let failures = 0;
for (const { name, fn } of cases) {
  try {
    fn();
    console.log(`ok   ${name}`);
  } catch (error) {
    failures += 1;
    console.error(`FAIL ${name}\n${(error as Error).message}\n`);
  }
}
if (failures) {
  console.error(`${failures} of ${cases.length} markup contracts failed.`);
  process.exit(1);
}
console.log(`\nSHARING_MARKUP_OK ${cases.length}`);
