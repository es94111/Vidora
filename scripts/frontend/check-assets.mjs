#!/usr/bin/env node
/**
 * Validates the staged Vue build (frontend/.build/vue) before publishing.
 *
 * Checks (遷移計畫書 4.1、4.2、4.4 + P1 契約):
 *   - the Vite manifest exists and every file it references exists in staging;
 *   - referenced files stay inside the allowed /static/vue/ subtrees (no `..`
 *     escapes, no unexpected top-level entries);
 *   - all seven page HTML files are emitted with the expected output names;
 *   - HTML asset URLs use the absolute /static/vue/ prefix and resolve;
 *   - the only leftover placeholders are __VIDORA_APP_REVISION__ and
 *     __VIDORA_VERSION__ (workspace index.html keeps the latter, every page
 *     keeps the former);
 *   - no dev artifacts: @vite/client, /@fs/, localhost/dev host addresses;
 *   - no raw .ts references in HTML or in emitted dynamic-import specifiers;
 *   - dynamic-import chunk URLs carry the /static/vue/ absolute prefix.
 *
 * Usage: node scripts/frontend/check-assets.mjs
 * Also imported by publish-assets.mjs (validateStaging).
 */
import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join, posix, relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
const stagingDir = join(root, "frontend", ".build", "vue");
const manifestPath = join(stagingDir, ".vite", "manifest.json");

export const ASSET_URL_PREFIX = "/static/vue/";
const ALLOWED_PLACEHOLDERS = ["__VIDORA_APP_REVISION__", "__VIDORA_VERSION__"];
const PAGE_NAMES = ["home", "index", "login", "share-login", "history", "share", "admin"];
const PRERENDERED_HEADINGS = new Map([["home", "hero-title"], ["login", "loginTitle"], ["share-login", "loginTitle"]]);
const FAVICON_SOURCE = join(root, "static", "favicon.svg");
const ALLOWED_TOP_LEVEL = new Set(["pages", "assets", ".vite"]);
const DEV_MARKERS = [
  "@vite/client",
  "/@fs/",
  "ws://",
  "http://localhost",
  "https://localhost",
  "localhost:5173",
  "127.0.0.1:5173",
  "[::1]:5173",
  "0.0.0.0:5173",
];

function listFiles(directory) {
  const files = [];
  for (const entry of readdirSync(directory)) {
    const path = join(directory, entry);
    if (statSync(path).isDirectory()) files.push(...listFiles(path));
    else files.push(path);
  }
  return files;
}

/** Normalizes a manifest/HTML-relative path and rejects escapes. */
function safeStagingPath(candidate, errors, context) {
  const normalized = posix.normalize(candidate.split(sep).join("/"));
  if (normalized.startsWith("..") || normalized.startsWith("/") || normalized.includes("/../")) {
    errors.push(`${context}: path escapes the staging root: ${candidate}`);
    return null;
  }
  return normalized;
}

export function validateStaging() {
  const errors = [];

  if (!existsSync(stagingDir)) {
    return [`${relative(root, stagingDir)} does not exist — run build:vue first`];
  }
  if (!existsSync(manifestPath)) {
    return [`${relative(root, manifestPath)} is missing — build.manifest must be enabled`];
  }

  const manifest = JSON.parse(readFileSync(manifestPath, "utf8"));
  const referenced = new Set();
  const faviconUrls = new Map();
  const expectedFavicon = readFileSync(FAVICON_SOURCE);
  for (const [key, value] of Object.entries(manifest)) {
    if (typeof value !== "object" || value === null || typeof value.file !== "string") {
      errors.push(`manifest entry "${key}" must be an object with a string "file"`);
      continue;
    }
    // file/css/assets are file paths; imports/dynamicImports are manifest keys.
    for (const ref of [value.file, ...(value.css ?? []), ...(value.assets ?? [])]) {
      const normalized = safeStagingPath(ref, errors, `manifest "${key}"`);
      if (normalized !== null) referenced.add(normalized);
    }
    for (const refKey of [...(value.imports ?? []), ...(value.dynamicImports ?? [])]) {
      const target = manifest[refKey];
      if (target === undefined || typeof target.file !== "string") {
        errors.push(`manifest "${key}" references unknown manifest key "${refKey}"`);
        continue;
      }
      const normalized = safeStagingPath(target.file, errors, `manifest "${refKey}"`);
      if (normalized !== null) referenced.add(normalized);
    }
    for (const field of ["imports", "dynamicImports", "css", "assets"]) {
      if (value[field] !== undefined && !Array.isArray(value[field])) {
        errors.push(`manifest entry "${key}".${field} must be an array when present`);
      }
    }
  }

  for (const ref of referenced) {
    const top = ref.split("/")[0];
    if (!ALLOWED_TOP_LEVEL.has(top)) {
      errors.push(`manifest reference outside the allowed ${ASSET_URL_PREFIX} subtrees: ${ref}`);
    }
    if (!existsSync(join(stagingDir, ...ref.split("/")))) {
      errors.push(`manifest reference does not exist in staging: ${ref}`);
    }
    if (ref.endsWith(".ts")) {
      errors.push(`manifest reference points at a raw .ts source: ${ref}`);
    }
  }

  // Emitted layout: pages/<name>.html + assets/ + .vite/manifest.json.
  for (const entry of readdirSync(stagingDir)) {
    if (!ALLOWED_TOP_LEVEL.has(entry)) {
      errors.push(`unexpected top-level output entry: ${entry}`);
    }
  }

  const pagesDir = join(stagingDir, "pages");
  for (const name of PAGE_NAMES) {
    if (!existsSync(join(pagesDir, `${name}.html`))) {
      errors.push(`missing page output: pages/${name}.html (input key names do not decide output names)`);
    }
  }

  for (const file of listFiles(stagingDir)) {
    const rel = relative(stagingDir, file).split(sep).join("/");
    const isHtml = rel.endsWith(".html");
    const isJs = rel.endsWith(".js") || rel.endsWith(".mjs");
    if (!isHtml && !isJs) continue;
    const text = readFileSync(file, "utf8");

    for (const marker of DEV_MARKERS) {
      if (text.includes(marker)) {
        errors.push(`${rel}: contains dev artifact "${marker}"`);
      }
    }
    if (isHtml && /(?:src|href)="[^"]*\.ts"/.test(text)) {
      errors.push(`${rel}: references a raw .ts source`);
    }

    // Placeholder scan applies to HTML (the Go replacement contract); JS may
    // legitimately contain symbols such as __VUE__.
    if (isHtml) {
      for (const match of text.matchAll(/__[A-Z][A-Z0-9_]*__/g)) {
        if (!ALLOWED_PLACEHOLDERS.includes(match[0])) {
          errors.push(`${rel}: leftover placeholder ${match[0]}`);
        }
      }
      if (!text.includes("__VIDORA_APP_REVISION__")) {
        errors.push(`${rel}: missing __VIDORA_APP_REVISION__ placeholder (Go replacement contract)`);
      }
      if (rel === "pages/index.html" && !text.includes("__VIDORA_VERSION__")) {
        errors.push(`${rel}: missing __VIDORA_VERSION__ placeholder (workspace contract)`);
      }
    }

    if (isHtml) {
      const pageName = rel.match(/^pages\/([^/]+)\.html$/)?.[1];
      if (pageName !== undefined && PAGE_NAMES.includes(pageName)) {
        const iconLinks = [...text.matchAll(/<link\b[^>]*>/gi)]
          .map(([tag]) => tag)
          .filter((tag) => /\brel=["']icon["']/i.test(tag));
        if (iconLinks.length !== 1) {
          errors.push(`${rel}: expected exactly one favicon link, found ${iconLinks.length}`);
        } else {
          const iconLink = iconLinks[0];
          const type = /\btype=["']([^"']+)["']/i.exec(iconLink)?.[1];
          if (type?.toLowerCase() !== "image/svg+xml") {
            errors.push(`${rel}: favicon link must declare type="image/svg+xml"`);
          }
          const href = /\bhref=["']([^"']+)["']/i.exec(iconLink)?.[1];
          if (href === undefined) {
            errors.push(`${rel}: favicon link is missing href`);
          } else if (!href.startsWith(ASSET_URL_PREFIX)) {
            errors.push(`${rel}: favicon must be an external ${ASSET_URL_PREFIX} asset, not ${href}`);
          } else {
            faviconUrls.set(pageName, href);
            const target = href.slice(ASSET_URL_PREFIX.length).split(/[?#]/)[0];
            const normalized = safeStagingPath(target, errors, `${rel} favicon`);
            if (normalized !== null) {
              const faviconPath = join(stagingDir, ...normalized.split("/"));
              if (existsSync(faviconPath) && !readFileSync(faviconPath).equals(expectedFavicon)) {
                errors.push(`${rel}: emitted favicon does not match ${relative(root, FAVICON_SOURCE)}`);
              }
            }
          }
        }
      }

      for (const [tag, element] of text.matchAll(/<([a-z][\w:-]*)\b[^>]*>/gi)) {
        for (const [, attribute, , url] of tag.matchAll(/\s(src|href)\s*=\s*(["'])([^"']+)\2/gi)) {
          // Prerendered markup also has navigation links and local SVG symbol references.
          if (attribute === "href" && (element === "a" && /^(?:\/(?!\/)|\.\/|#)/.test(url)
            || element === "use" && url.startsWith("#"))) continue;
          if (!url.startsWith(ASSET_URL_PREFIX)) {
            errors.push(`${rel}: asset URL must use the ${ASSET_URL_PREFIX} prefix: ${url}`);
            continue;
          }
          const target = url.slice(ASSET_URL_PREFIX.length).split(/[?#]/)[0];
          const normalized = safeStagingPath(target, errors, rel);
          if (normalized !== null && !existsSync(join(stagingDir, ...normalized.split("/")))) {
            errors.push(`${rel}: asset URL does not resolve in staging: ${url}`);
          }
        }
      }

      const heading = PRERENDERED_HEADINGS.get(pageName);
      if (heading) {
        if (!text.includes('<div id="app" data-prerendered>') || !text.includes(`<h1 id="${heading}">`)) {
          errors.push(`${rel}: missing prerendered main heading`);
        }
        if (!/<script src="\/static\/vue\/assets\/theme-boot-[\w-]{8}\.js"[^>]*><\/script>/.test(text)) {
          errors.push(`${rel}: missing the pre-paint theme script`);
        }
        if (pageName === "home" && !text.includes('href="/workspace"')) {
          errors.push(`${rel}: missing the workspace link in prerendered HTML`);
        }
        if (pageName !== "home" && !/<button\b[^>]*\bid="googleLoginButton"[^>]*\sdisabled(?=\s|>)/.test(text)) {
          errors.push(`${rel}: prerendered sign-in control must start disabled`);
        }
      }
    }

    if (isJs) {
      // Dynamic-import URL contract: every chunk URL must resolve under the
      // /static/vue/ absolute prefix (遷移計畫書 4.2「含 dynamic import」).
      // Vite 8/rolldown always emits inter-chunk import specifiers relative to
      // the importing chunk (absolute specifiers are not configurable — see
      // vue/VERSION-MATRIX.md), so a relative specifier is accepted only when
      // it resolves to a real file inside the staging tree, which the browser
      // resolves to /static/vue/assets/... at runtime. Absolute specifiers
      // must carry the /static/vue/ prefix literally.
      for (const match of text.matchAll(/\bimport\(\s*["']([^"']+)["']\s*\)/g)) {
        const url = match[1];
        if (/^[a-z][a-z0-9+.-]*:/i.test(url)) continue; // external URL
        if (url.endsWith(".ts")) {
          errors.push(`${rel}: dynamic import of a raw .ts source: ${url}`);
        }
        if (url.startsWith("/")) {
          if (!url.startsWith(ASSET_URL_PREFIX)) {
            errors.push(`${rel}: dynamic import must carry the ${ASSET_URL_PREFIX} absolute prefix: ${url}`);
          }
          continue;
        }
        const resolved = posix.normalize(posix.join(posix.dirname(rel), url.split(/[?#]/)[0]));
        if (resolved.startsWith("..")) {
          errors.push(`${rel}: dynamic import escapes the staging root: ${url}`);
        } else if (!existsSync(join(stagingDir, ...resolved.split("/")))) {
          errors.push(`${rel}: dynamic import does not resolve in staging: ${url}`);
        }
      }
    }
  }

  if (faviconUrls.size !== PAGE_NAMES.length) {
    errors.push(`expected favicon links in all ${PAGE_NAMES.length} Vue page shells, found ${faviconUrls.size}`);
  }
  if (new Set(faviconUrls.values()).size > 1) {
    errors.push("all Vue page shells must reference the same favicon asset");
  }

  return errors;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const errors = validateStaging();
  if (errors.length > 0) {
    console.error("ASSET_CHECK_FAILED");
    for (const error of errors) console.error(`  ${error}`);
    process.exit(1);
  }
  console.log("ASSET_CHECK_OK");
}
