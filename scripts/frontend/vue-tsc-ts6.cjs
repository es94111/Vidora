#!/usr/bin/env node
/**
 * vue-tsc launcher pinned to the TS 6 *checker runtime* (approved temporary
 * adjustment — see frontend/vue/VERSION-MATRIX.md §7).
 *
 * `typescript@7.0.2` is the Go-native compiler: `require("typescript")` only
 * exports `version`, and the `./lib/tsc` subpath Volar/vue-tsc loads does not
 * exist (ERR_PACKAGE_PATH_NOT_EXPORTED). This launcher redirects every
 * `typescript` / `typescript/...` module resolution to the `typescript-6` npm
 * alias (6.0.3) BEFORE vue-tsc boots. The project compiler stays 7.0.2 for
 * tsc / Vite / Vitest / the legacy build — only the SFC type-checker runs on
 * TS 6 semantics (documented limitation; re-enable the direct
 * `typecheck:vue` once vue-tsc supports TS 7).
 */
"use strict";

const Module = require("module");
const path = require("path");
const { createRequire } = require("node:module");

// Anchor resolution to frontend/: the alias lives in frontend/node_modules,
// not next to this launcher.
const localRequire = createRequire(path.resolve(__dirname, "..", "..", "frontend", "package.json"));
const ts6Main = localRequire.resolve("typescript-6");
const ts6Root = path.dirname(localRequire.resolve("typescript-6/package.json"));

const originalResolve = Module._resolveFilename;
Module._resolveFilename = function resolveTypescript6(request, ...rest) {
  if (request === "typescript") {
    return originalResolve.call(this, ts6Main, ...rest);
  }
  if (request.startsWith("typescript/")) {
    return originalResolve.call(
      this,
      path.join(ts6Root, request.slice("typescript/".length)),
      ...rest,
    );
  }
  return originalResolve.call(this, request, ...rest);
};

const vueTscBin = path.join(
  path.dirname(localRequire.resolve("vue-tsc/package.json")),
  "bin",
  "vue-tsc.js",
);
require(vueTscBin);
