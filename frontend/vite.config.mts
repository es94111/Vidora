import { fileURLToPath, URL } from "node:url";
import vue from "@vitejs/plugin-vue";
import { defineConfig } from "vite";

/** Resolves a path relative to this config file (frontend/). */
const fromFrontend = (relativePath: string): string =>
  fileURLToPath(new URL(relativePath, import.meta.url));

/**
 * Vue 3 MPA build (遷移計畫書 3.4、4.1、4.2、4.4):
 *
 * - Seven HTML entries under `vue/pages/`. Output HTML names follow the source
 *   file names (`vue/pages/<name>.html` -> `<outDir>/pages/<name>.html`); the
 *   `input` object keys are labels only and do NOT determine output file
 *   names — `check:assets` verifies the actual output paths.
 * - `base: "/static/vue/"` keeps every emitted asset URL under the absolute
 *   prefix, including dynamic-import chunk URLs.
 * - Output goes to `frontend/.build/vue` staging ONLY; `publish:assets` copies
 *   it into `static/vue/` after validation.
 * - DANGER (計畫 4.1): never point `outDir` at `../static` while
 *   `emptyOutDir` is on — `static/` holds version-controlled HTML/CSS/
 *   favicons that a wipe would delete. `emptyOutDir: true` below is safe
 *   because outDir is the staging directory inside `frontend/.build/`.
 * - No `publicDir: ../static`: copying output back over its own sources is
 *   forbidden (計畫 4.2). No public files are needed by the Vue MPA.
 */
export default defineConfig(({ isSsrBuild }) => ({
  root: fromFrontend("./vue"),
  base: "/static/vue/",
  publicDir: false,
  plugins: [vue()],
  resolve: {
    alias: { "@": fromFrontend("./vue/src") },
  },
  build: {
    // The build-only renderer never goes into the published directory.
    outDir: fromFrontend(isSsrBuild ? "./.build/prerender" : "./.build/vue"),
    // Safe: clears only the selected staging dir, never static/.
    emptyOutDir: true,
    // Emit .vite/manifest.json for the Go-side asset inventory (計畫 4.2).
    manifest: !isSsrBuild,
    // Conservative browser target per 計畫 14.2 — do not silently drop older
    // browsers via Vite's default (`baseline-widely-available` = Chrome/Edge
    // 111+, Firefox 114+, Safari 16.4+). Syntax transpilation only; Web APIs
    // are not polyfilled.
    target: ["es2020", "edge88", "firefox78", "chrome87", "safari14"],
    // modulepreload polyfill: keep Vite's default (build.modulePreload = true).
    rolldownOptions: isSsrBuild ? {
      output: { entryFileNames: "render-public-pages.mjs" },
    } : {
      preserveEntrySignatures: "exports-only",
      output: {
        // The legacy workspace imports this bridge on demand, through its stable URL.
        entryFileNames: (entry) => ["audio-picker", "review-rounds"].includes(entry.name) ? "assets/[name].js" : "assets/[name]-[hash].js",
      },
      input: {
        "theme-boot": fromFrontend("./vue/src/entries/publicBoot.ts"),
        "review-rounds": fromFrontend("./vue/src/entries/reviewRounds.ts"),
        "audio-picker": fromFrontend("./vue/src/entries/audioPicker.ts"),
        home: fromFrontend("./vue/pages/home.html"),
        index: fromFrontend("./vue/pages/index.html"),
        login: fromFrontend("./vue/pages/login.html"),
        "share-login": fromFrontend("./vue/pages/share-login.html"),
        history: fromFrontend("./vue/pages/history.html"),
        share: fromFrontend("./vue/pages/share.html"),
        admin: fromFrontend("./vue/pages/admin.html"),
      },
    },
  },
}));
