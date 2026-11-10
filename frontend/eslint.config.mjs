/**
 * ESLint flat config for the Vue 3 migration tree.
 *
 * Scope: `frontend/vue/**` (`.ts` + `.vue`, covering SFC `<script>` and
 * `<template>`) and `tests/vue/**`. The legacy classic scripts in
 * `frontend/src` stay out of lint scope on purpose: they remain gated by the
 * strict `tsc` legacy build and `check:no-any` (遷移計畫書 P1 keeps their
 * tooling unchanged), and lint scope grows with the Vue migration.
 *
 * Run with an explicit `--config` from the repository root (see the `lint`
 * script): ESLint then uses the cwd as the flat-config base path, so both
 * `frontend/vue` and `tests/vue` are inside it. Patterns below are relative
 * to that base path.
 *
 * ── Classic-TypeScript runtime for the lint chain (vue/VERSION-MATRIX.md) ──
 * The pinned project compiler `typescript@7.0.2` is the Go-native compiler:
 * `require("typescript")` exports only `version`, and the classic compiler API
 * used by `@typescript-eslint/typescript-estree` / `ts-api-utils` is not part
 * of it (their load fails on `ts.TypeFlags`). The separately installed
 * `typescript-6` alias (npm:typescript@6.0.3 — inside every declared peer
 * range of the lint chain) provides that classic parser runtime. Node's CJS
 * module cache is seeded below so the lint chain's `require("typescript")`
 * resolves to it.
 *
 * This redirect affects the lint process only:
 *   - tsc / vue-tsc / Vite / Vitest keep using typescript@7.0.2 untouched;
 *   - no dependency is downgraded and nothing is installed with --force;
 *   - only syntactic (non type-aware) typescript-eslint rule sets are enabled,
 *     so lint verdicts do not depend on the parser runtime's TS version.
 */
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);

require("typescript-6"); // populate the classic runtime in the CJS cache
require.cache[require.resolve("typescript")] =
  require.cache[require.resolve("typescript-6")];

const js = require("@eslint/js");
const tseslint = require("typescript-eslint");
const pluginVue = require("eslint-plugin-vue");
const vueParser = require("vue-eslint-parser");

export default tseslint.config(
  {
    ignores: [
      "**/node_modules/**",
      "frontend/.build/**",
      "frontend/src/**",
      "tests/frontend/**",
      "scripts/**",
    ],
  },
  js.configs.recommended,
  // Basic typescript-eslint safety rules (syntactic only; no type-aware sets).
  ...tseslint.configs.recommended,
  // Basic Vue rules (error-prevention tier) for SFC templates and scripts.
  ...pluginVue.configs["flat/essential"],
  {
    files: ["**/*.vue"],
    languageOptions: {
      parser: vueParser,
      parserOptions: {
        parser: tseslint.parser,
        extraFileExtensions: [".vue"],
        sourceType: "module",
        ecmaVersion: 2022,
      },
    },
  },
  {
    files: ["**/*.ts", "**/*.vue"],
    rules: {
      // TS syntax needs the TS-aware variants; the core versions misread it.
      // Undefined identifiers are covered by vue-tsc/tsc type checking.
      "no-undef": "off",
      "no-unused-vars": "off",
      "@typescript-eslint/no-explicit-any": "error",
      "@typescript-eslint/no-unused-vars": "error",
    },
  },
  {
    files: ["**/*.vue"],
    rules: {
      // Page root components are intentionally single-word (home, share, ...).
      "vue/multi-word-component-names": "off",
      "vue/no-unused-vars": "error",
    },
  },
);
