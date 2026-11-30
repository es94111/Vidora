import { fileURLToPath, URL } from "node:url";
import vue from "@vitejs/plugin-vue";
import { defineConfig } from "vitest/config";

/** Resolves a path relative to this config file (frontend/). */
const fromFrontend = (relativePath: string): string =>
  fileURLToPath(new URL(relativePath, import.meta.url));

/**
 * Vitest unit/component config (遷移計畫書 3.2、11.2).
 *
 * - jsdom environment: DOM-level tests only; media decode/layout capability
 *   claims belong to real-browser tests (計畫 G25 note).
 * - `@` alias mirrors vite.config.mts so imports resolve identically.
 * - Root is the repo root so `tests/vue` is inside the module root. Tests live
 *   outside `frontend/`, whose `node_modules` holds the toolchain; the exact-
 *   name aliases below route their bare imports into it. New runtime deps
 *   imported from tests need a matching alias entry.
 * - Coverage skeleton (v8 provider): reports new Vue sources; thresholds are
 *   set once P2 defines the real component surface (計畫 8.4).
 */
export default defineConfig({
  // Repo root: keeps tests/vue inside the module root (outside-root test files
  // fail module resolution through the /@fs/ bridge).
  root: fromFrontend(".."),
  // Keep tool caches/coverage inside the gitignored frontend/.build tree so a
  // repo-root run never litters node_modules/ or coverage/ at the root.
  cacheDir: fromFrontend("./.build/vite-cache"),
  plugins: [vue()],
  resolve: {
    alias: [
      { find: /^@vue\/test-utils$/, replacement: fromFrontend("./node_modules/@vue/test-utils") },
      { find: /^pinia$/, replacement: fromFrontend("./node_modules/pinia") },
      { find: /^vue$/, replacement: fromFrontend("./node_modules/vue") },
      { find: /^@\/(.*)$/, replacement: fromFrontend("./vue/src/$1") },
    ],
  },
  test: {
    environment: "jsdom",
    // plugin-vue links an external <style src> file to its SFC only in process memory,
    // so reusing a persisted SFC transform breaks the re-transform of a second external
    // style block after that CSS file changes. Disabling the cache also keeps Vitest from
    // writing node_modules/.vitest-cache at the repository root.
    fsModuleCache: false,
    include: ["tests/vue/**/*.test.ts", "tests/vue/**/*.spec.ts"],
    coverage: {
      provider: "v8",
      include: ["frontend/vue/src/**"],
      reporter: ["text", "html"],
      reportsDirectory: fromFrontend("./.build/coverage"),
    },
  },
});
