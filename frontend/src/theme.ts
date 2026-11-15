/*
 * Theme controller: 自動（跟隨瀏覽器）/ 亮色 / 暗色.
 *
 * The inline boot snippet in each page head already applied the saved mode
 * before first paint; this script wires every [data-theme-toggle] button,
 * re-resolves the theme whenever the browser's colour scheme changes while the
 * mode is "auto", mirrors changes across tabs via the storage event, and keeps
 * <meta name="theme-color"> matching the active palette.
 *
 * Contracts pinned by tests/frontend/markup-contract.ts: the preference lives
 * in localStorage under "vidora-theme" and the button never builds HTML sinks.
 */
(() => {
  const STORAGE_KEY = "vidora-theme";
  type ThemeMode = "auto" | "light" | "dark";
  type ResolvedTheme = "light" | "dark";

  const root = document.documentElement;
  const media = typeof window.matchMedia === "function"
    ? window.matchMedia("(prefers-color-scheme: light)")
    : null;

  const NEXT_MODE: Record<ThemeMode, ThemeMode> = { auto: "light", light: "dark", dark: "auto" };
  const MODE_LABEL: Record<ThemeMode, string> = { auto: "跟隨系統", light: "亮色", dark: "暗色" };

  const readMode = (): ThemeMode => {
    try {
      const stored = window.localStorage.getItem(STORAGE_KEY);
      return stored === "light" || stored === "dark" || stored === "auto" ? stored : "auto";
    } catch (_) {
      return "auto"; // Storage can be blocked; the page still follows the browser.
    }
  };

  const resolve = (mode: ThemeMode): ResolvedTheme =>
    mode === "auto" ? (media && media.matches ? "light" : "dark") : mode;

  const syncMeta = () => {
    const meta = document.querySelector('meta[name="theme-color"]');
    if (!meta || typeof window.getComputedStyle !== "function") return;
    const bg = window.getComputedStyle(root).getPropertyValue("--bg").trim();
    if (bg) meta.setAttribute("content", bg);
  };

  const syncButtons = (mode: ThemeMode) => {
    for (const button of document.querySelectorAll("[data-theme-toggle]")) {
      const label = `切換顯示主題，目前：${MODE_LABEL[mode]}，點擊切換為${MODE_LABEL[NEXT_MODE[mode]]}`;
      button.setAttribute("aria-label", label);
      button.setAttribute("title", label);
      button.setAttribute("data-mode", mode);
    }
  };

  // Applied mode tracker: readMode() falls back to "auto" when storage is
  // blocked, so cycling/OS-follow must read what this page actually applied.
  let current: ThemeMode = "auto";

  const apply = (mode: ThemeMode) => {
    current = mode;
    root.dataset.themeMode = mode;
    root.dataset.theme = resolve(mode);
    syncButtons(mode);
    syncMeta();
  };

  const init = () => {
    for (const button of document.querySelectorAll("[data-theme-toggle]")) {
      button.addEventListener("click", () => {
        const mode = NEXT_MODE[current];
        try { window.localStorage.setItem(STORAGE_KEY, mode); } catch (_) { /* the click still switches this page */ }
        apply(mode);
      });
    }
    apply(readMode());
  };

  if (media) {
    media.addEventListener("change", () => { if (current === "auto") apply("auto"); });
  }
  window.addEventListener("storage", (event) => {
    if (event.key === STORAGE_KEY || event.key === null) apply(readMode());
  });

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init, { once: true });
  } else {
    init();
  }
})();
