"use strict";
// 由 frontend/src/update-notice.ts 編譯產生 static/update-notice.js；請勿手動編輯 static/update-notice.js。
(() => {
    const REVISION = /^[a-f0-9]{64}$/;
    const RESUME_KEY = "vidora:update-resume:v1";
    const RESUME_TTL = 10 * 60 * 1000;
    const scriptRevision = document.currentScript?.dataset.appRevision || "";
    let baseline = REVISION.test(scriptRevision) ? scriptRevision : "";
    let latest = null;
    let disconnected = false;
    let reconnected = false;
    let dismissedRevision = "";
    let dismissedOffline = false;
    let timer;
    let checking = null;
    let refreshing = false;
    let banner = null;
    let bannerMessage = null;
    let refreshButton = null;
    const snapshots = new WeakMap();
    const reconnects = new Map();
    const restoring = new WeakMap();
    const restoredSources = new WeakMap();
    async function fingerprint(value) {
        if (!value || !window.crypto?.subtle)
            return "";
        try {
            const digest = await window.crypto.subtle.digest("SHA-256", new TextEncoder().encode(value));
            return Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, "0")).join("");
        }
        catch (_) {
            return "";
        }
    }
    function forgetResume() {
        try {
            window.sessionStorage.removeItem(RESUME_KEY);
        }
        catch (_) { /* Storage is optional. */ }
    }
    function validPosition(item) {
        if (!item || typeof item !== "object")
            return false;
        const value = item;
        return typeof value.id === "string" && /^[A-Za-z][\w-]{0,79}$/.test(value.id)
            && typeof value.time === "number" && Number.isFinite(value.time) && value.time >= 0
            && typeof value.rate === "number" && Number.isFinite(value.rate)
            && value.rate >= 0.25 && value.rate <= 4 && typeof value.paused === "boolean";
    }
    const resumeReady = (async () => {
        try {
            const saved = JSON.parse(window.sessionStorage.getItem(RESUME_KEY) || "null");
            if (!saved)
                return null;
            if (!REVISION.test(saved.page) || !Number.isFinite(saved.createdAt)
                || Date.now() - saved.createdAt < 0 || Date.now() - saved.createdAt > RESUME_TTL
                || !Array.isArray(saved.players) || saved.players.length > 10
                || !saved.players.every((item) => validPosition(item) && typeof item.source === "string" && REVISION.test(item.source))
                || saved.page !== await fingerprint(window.location.href)) {
                forgetResume();
                return null;
            }
            return saved;
        }
        catch (_) {
            forgetResume();
            return null;
        }
    })();
    function mediaSource(player) {
        const value = player.getAttribute("src");
        if (!value)
            return "";
        try {
            const url = new URL(value, window.location.href);
            if (player.currentSrc && new URL(player.currentSrc, window.location.href).href !== url.href)
                return "";
            return url.origin === window.location.origin ? url.href : "";
        }
        catch (_) {
            return "";
        }
    }
    function visiblePlayer(player) {
        return player?.tagName === "VIDEO" && player.isConnected !== false && !player.hidden
            && !player.closest?.("[hidden]") && Boolean(player.getAttribute("src"));
    }
    function resumeSource(player) {
        const source = player.getAttribute("src");
        if (!source)
            return "";
        try {
            const identity = new URL(player.dataset.playbackSource || source, window.location.href);
            return identity.origin === window.location.origin ? identity.href : "";
        }
        catch (_) {
            return "";
        }
    }
    function sameSource(player, position) {
        return Boolean(mediaSource(player)) && position?.identity === resumeSource(player);
    }
    function snapshot(player) {
        const source = mediaSource(player);
        if (!source || player.readyState < 1 || !Number.isFinite(player.currentTime))
            return null;
        return { id: player.id, identity: resumeSource(player), time: Math.max(0, player.currentTime),
            rate: player.playbackRate, paused: player.paused };
    }
    async function restorePlayer(player) {
        if (restoring.has(player))
            return restoring.get(player);
        const work = (async () => {
            if (!visiblePlayer(player) || player.readyState < 1 || !Number.isFinite(player.duration) || player.duration <= 0)
                return false;
            const source = mediaSource(player);
            const identity = resumeSource(player);
            if (!source || !identity)
                return false;
            if (restoredSources.get(player) === identity && !reconnects.has(player))
                return true;
            const saved = await resumeReady;
            let position = reconnects.get(player);
            let stored;
            if (position && position.identity !== identity) {
                reconnects.delete(player);
                position = undefined;
            }
            if (!position && saved) {
                const hashedIdentity = await fingerprint(identity);
                stored = saved.players.find((item) => item.id === player.id && item.source === hashedIdentity);
                position = stored;
            }
            if (!position || mediaSource(player) !== source || resumeSource(player) !== identity || !visiblePlayer(player))
                return false;
            player.currentTime = Math.min(position.time, Math.max(0, player.duration - 0.1));
            player.playbackRate = position.rate;
            restoredSources.set(player, identity);
            reconnects.delete(player);
            if (stored && saved) {
                saved.players = saved.players.filter((item) => item !== stored);
                try {
                    if (saved.players.length)
                        window.sessionStorage.setItem(RESUME_KEY, JSON.stringify(saved));
                    else
                        forgetResume();
                }
                catch (_) { /* An unavailable storage backend must not interrupt playback. */ }
            }
            if (position.paused)
                player.pause();
            else {
                try {
                    await player.play();
                }
                catch (_) { /* Autoplay policy may require the viewer to press play. */ }
            }
            snapshots.set(player, snapshot(player));
            renderNotice();
            return true;
        })();
        restoring.set(player, work);
        try {
            return await work;
        }
        finally {
            restoring.delete(player);
        }
    }
    function ensureNotice() {
        if (banner)
            return;
        const stylesheet = document.createElement("link");
        stylesheet.rel = "stylesheet";
        stylesheet.href = "/static/update-notice.css";
        document.head.append(stylesheet);
        banner = document.createElement("section");
        banner.className = "vidora-update-notice";
        banner.setAttribute("aria-label", "Vidora 更新與連線狀態");
        banner.setAttribute("role", "status");
        banner.setAttribute("aria-live", "polite");
        banner.addEventListener("keydown", (event) => event.stopPropagation());
        bannerMessage = document.createElement("p");
        const actions = document.createElement("div");
        actions.className = "vidora-update-actions";
        refreshButton = document.createElement("button");
        refreshButton.type = "button";
        refreshButton.textContent = "重新整理頁面";
        refreshButton.addEventListener("click", () => { void refresh(); });
        const later = document.createElement("button");
        later.type = "button";
        later.textContent = "繼續使用目前畫面";
        later.addEventListener("click", () => {
            dismissedRevision = latest?.revision || "";
            dismissedOffline = true;
            reconnected = false;
            renderNotice();
        });
        actions.append(refreshButton, later);
        banner.append(bannerMessage, actions);
        document.body.append(banner);
    }
    function renderNotice() {
        const changed = Boolean(latest && latest.revision !== baseline && latest.revision !== dismissedRevision);
        const offline = disconnected || reconnects.size > 0;
        if (!(offline && !dismissedOffline) && !changed && !reconnected) {
            if (banner)
                banner.hidden = true;
            return;
        }
        ensureNotice();
        banner.hidden = false;
        // 產品決策：更新提示只做簡短說明，不對使用者顯示版本號。
        const resumeHint = " 重新整理會嘗試保留播放位置、速度與暫停狀態；請先儲存尚未提交的編輯。";
        const message = offline
            ? `服務暫時無法連線，正在重連；目前畫面與播放位置會保留，不會自動重新整理。${resumeHint}`
            : changed
                ? "新版已就緒，可繼續使用目前畫面，由你決定何時重新整理；請先儲存尚未提交的編輯。"
                : `服務已重新連線；目前畫面與播放位置已保留，不需要立即重新整理。${resumeHint}`;
        if (bannerMessage.textContent !== message)
            bannerMessage.textContent = message;
        refreshButton.disabled = disconnected || refreshing;
    }
    function schedule(delay = disconnected || reconnects.size ? 5000 : 30000) {
        clearTimeout(timer);
        timer = setTimeout(() => { void checkNow(); }, delay);
    }
    function noteUnavailable() {
        disconnected = true;
        renderNotice();
        if (!checking)
            schedule(5000);
    }
    function isTransientError(error) {
        const failure = error;
        const status = Number(failure?.status || failure?.response?.status || 0);
        return status >= 500 || status === 408 || status === 429 || (!status && failure?.name !== "AbortError");
    }
    function recoverMedia() {
        for (const [player, position] of reconnects) {
            if (!visiblePlayer(player) || !sameSource(player, position)) {
                reconnects.delete(player);
                continue;
            }
            if (Date.now() - (position.lastAttempt || 0) < 5000)
                continue;
            position.lastAttempt = Date.now();
            player.load();
        }
    }
    function checkNow() {
        if (checking)
            return checking;
        clearTimeout(timer);
        checking = (async () => {
            const controller = new AbortController();
            const timeout = setTimeout(() => controller.abort(), 5000);
            try {
                const response = await fetch("/api/app-version", { credentials: "same-origin", cache: "no-store",
                    redirect: "error", headers: { Accept: "application/json" }, signal: controller.signal });
                if (!response.ok)
                    throw new Error("Version unavailable");
                const build = await response.json();
                if (!build || !REVISION.test(build.revision || "") || typeof build.version !== "string" || build.version.length > 128) {
                    throw new Error("Invalid version");
                }
                if (!baseline)
                    baseline = build.revision;
                latest = { revision: build.revision, version: build.version };
                if (disconnected)
                    reconnected = true;
                disconnected = false;
                recoverMedia();
                if (!reconnects.size)
                    dismissedOffline = false;
                renderNotice();
                return true;
            }
            catch (_) {
                disconnected = true;
                renderNotice();
                return false;
            }
            finally {
                clearTimeout(timeout);
                checking = null;
                schedule();
            }
        })();
        return checking;
    }
    async function refresh() {
        if (refreshing)
            return;
        refreshing = true;
        renderNotice();
        forgetResume();
        try {
            const players = Array.from(document.querySelectorAll("video")).filter(visiblePlayer);
            // Folder shares already support this safe, authorized resume selector.
            const page = new URL(window.location.href);
            if (/^\/s\/[A-Za-z0-9_-]+\/?$/.test(page.pathname)) {
                const prefix = page.pathname.replace(/\/$/, "") + "/videos/";
                for (const player of players) {
                    const value = mediaSource(player);
                    if (!value)
                        continue;
                    const source = new URL(value);
                    const match = source.pathname.startsWith(prefix) && /^([A-Za-z0-9-]{1,80})\/(?:media|playback\/[a-f0-9]{64}\.webm)$/.exec(source.pathname.slice(prefix.length));
                    if (match)
                        page.searchParams.set("resume", match[1]);
                }
                if (page.href !== window.location.href)
                    window.history.replaceState(null, "", page.href);
            }
            const positions = [];
            for (const player of players) {
                const position = reconnects.get(player) || snapshot(player);
                if (!position || !validPosition(position) || !sameSource(player, position))
                    continue;
                const source = await fingerprint(resumeSource(player));
                if (source)
                    positions.push({ id: position.id, source, time: position.time, rate: position.rate, paused: position.paused });
            }
            const identity = await fingerprint(window.location.href);
            if (identity && positions.length)
                window.sessionStorage.setItem(RESUME_KEY, JSON.stringify({ page: identity, createdAt: Date.now(), players: positions }));
        }
        catch (_) { /* Refresh remains usable when browser storage or crypto is blocked. */ }
        window.location.reload();
    }
    for (const event of ["timeupdate", "play", "pause", "ratechange"]) {
        document.addEventListener(event, ({ target }) => {
            const player = target;
            if (player?.tagName !== "VIDEO" || player.error)
                return;
            const position = snapshot(player);
            if (position)
                snapshots.set(player, position);
        }, true);
    }
    for (const event of ["loadedmetadata", "canplay"]) {
        document.addEventListener(event, ({ target }) => {
            const player = target;
            if (player?.tagName === "VIDEO")
                setTimeout(() => { void restorePlayer(player); }, 0);
        }, true);
    }
    document.addEventListener("emptied", ({ target }) => {
        const player = target;
        if (player?.tagName !== "VIDEO")
            return;
        restoredSources.delete(player);
        if (reconnects.get(player)?.identity !== resumeSource(player))
            reconnects.delete(player);
        if (!reconnects.has(player))
            snapshots.delete(player);
    }, true);
    document.addEventListener("error", ({ target }) => {
        const player = target;
        if (player?.tagName !== "VIDEO" || player.error?.code !== 2 || !visiblePlayer(player))
            return;
        const source = mediaSource(player);
        const position = snapshots.get(player) || snapshot(player) || { id: player.id, identity: resumeSource(player),
            time: Number.isFinite(player.currentTime) ? Math.max(0, player.currentTime) : 0,
            rate: player.playbackRate, paused: player.paused };
        if (!source || !validPosition(position) || !sameSource(player, position))
            return;
        if (!reconnects.has(player))
            reconnects.set(player, position);
        noteUnavailable();
    }, true);
    window.addEventListener("online", () => { void checkNow(); });
    document.addEventListener("visibilitychange", () => {
        if (!document.hidden)
            void checkNow();
    });
    window.addEventListener("pagehide", () => { clearTimeout(timer); });
    window.addEventListener("pageshow", () => { void checkNow(); });
    window.VidoraUpdates = Object.freeze({ checkNow, noteUnavailable, isTransientError, refresh, restorePlayer });
    void checkNow();
})();
