"use strict";
// 由 frontend/src/home.ts 編譯產生 static/home.js；請勿手動編輯 static/home.js。
// Keep previously shared private-video links working after the workspace move.
(() => {
    const hash = window.location.hash;
    if (/^#video=[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/.test(hash)) {
        window.location.replace(`/workspace${hash}`);
    }
})();
