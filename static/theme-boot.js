"use strict";
// 由 frontend/src/theme-boot.ts 編譯產生 static/theme-boot.js；請勿手動編輯 static/theme-boot.js。
// 在首次繪圖前套用儲存的主題，頁面就不會閃過錯誤主題；theme.js 負責後續的即時同步。
// 各頁面以 <head> 內的同步 <script src="/static/theme-boot.js"></script> 載入，不可加 defer／async。
(() => {
    let mode = "auto";
    try {
        mode = window.localStorage.getItem("vidora-theme") || "auto";
        if (mode !== "light" && mode !== "dark" && mode !== "auto")
            mode = "auto";
    }
    catch (_) { /* An unavailable storage backend must not block painting. */
        mode = "auto";
    }
    const root = document.documentElement;
    root.dataset.themeMode = mode;
    root.dataset.theme = mode === "auto"
        ? (window.matchMedia && window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark")
        : mode;
})();
