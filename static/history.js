"use strict";
// 由 frontend/src/history.ts 編譯產生 static/history.js；請勿手動編輯 static/history.js。
(() => {
    const status = document.getElementById("historyStatus");
    const error = document.getElementById("historyError");
    const list = document.getElementById("historyItems");
    const account = document.getElementById("historyAccount");
    const email = document.getElementById("historyEmail");
    const logout = document.getElementById("historyLogout");
    function safeSharePath(value) {
        if (typeof value !== "string")
            return "";
        try {
            const url = new URL(value, window.location.origin);
            if (url.origin !== window.location.origin || url.hash || url.searchParams.size !== 1 ||
                !/^[A-Za-z0-9-]+$/.test(url.searchParams.get("resume") || "") ||
                !/^\/s\/[A-Za-z0-9_-]+\/$/.test(url.pathname))
                return "";
            return `${url.pathname}?resume=${encodeURIComponent(url.searchParams.get("resume"))}`;
        }
        catch (_) {
            return "";
        }
    }
    function formatDate(value) {
        return window.VidoraTime.format(value, { withZone: true, empty: "時間未知" });
    }
    async function load() {
        try {
            const sessionResponse = await fetch("/api/session", {
                credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" },
            });
            const session = await sessionResponse.json();
            if (!sessionResponse.ok || !session.authenticated || !session.email) {
                window.location.assign("/login");
                return;
            }
            email.textContent = session.display_name ? `${session.display_name} (${session.email})` : session.email;
            account.hidden = false;
            const response = await fetch("/api/user/history", {
                credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" },
            });
            const result = await response.json();
            if (!response.ok)
                throw new Error(result.error || "無法載入個人觀看紀錄。");
            const items = Array.isArray(result.items) ? result.items : [];
            const fragment = document.createDocumentFragment();
            items.forEach((item) => {
                const href = safeSharePath(item.path);
                if (!href)
                    return;
                const entry = document.createElement("li");
                const link = document.createElement("a");
                link.href = href;
                link.textContent = "繼續觀看分享影片";
                const time = document.createElement("time");
                time.dateTime = String(item.updated_at || "");
                window.VidoraTime.watch(time, () => { time.textContent = formatDate(item.updated_at); });
                entry.append(link, time);
                fragment.append(entry);
            });
            list.replaceChildren(fragment);
            status.textContent = list.childElementCount ? "以下紀錄只屬於目前登入帳號。" : "目前沒有仍有效的分享觀看紀錄。";
        }
        catch (cause) {
            status.textContent = "無法載入觀看紀錄。";
            error.textContent = cause instanceof Error ? cause.message : "請重新登入後再試。";
            error.hidden = false;
        }
    }
    logout.addEventListener("click", async () => {
        logout.disabled = true;
        try {
            const response = await fetch("/auth/logout", {
                method: "POST", credentials: "same-origin", cache: "no-store",
                headers: { Accept: "application/json", "Content-Type": "application/json" }, body: "{}",
            });
            const result = await response.json();
            if (!response.ok)
                throw new Error(result.error || "登出失敗，請重試。");
            window.location.assign("/login");
        }
        catch (cause) {
            error.textContent = cause instanceof Error ? cause.message : "登出失敗，請重試。";
            error.hidden = false;
            logout.disabled = false;
        }
    });
    load();
})();
