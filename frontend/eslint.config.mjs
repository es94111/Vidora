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
 */
import js from "@eslint/js";
import { defineConfig } from "eslint/config";
import pluginVue from "eslint-plugin-vue";
import tseslint from "typescript-eslint";
import vueParser from "vue-eslint-parser";

// These syntactic rules use the classic TypeScript API provided by the
// TypeScript 6 peer. Project compiler commands explicitly run TypeScript 7.
export default defineConfig(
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
