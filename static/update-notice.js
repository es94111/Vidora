(() => {
  "use strict";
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
  let timer = null;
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
    if (!value || !window.crypto?.subtle) return "";
    try {
      const digest = await window.crypto.subtle.digest("SHA-256", new TextEncoder().encode(value));
      return Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, "0")).join("");
    } catch (_) { return ""; }
  }
  function forgetResume() {
    try { window.sessionStorage.removeItem(RESUME_KEY); } catch (_) { /* Storage is optional. */ }
  }
  function validPosition(item) {
    return item && typeof item.id === "string" && /^[A-Za-z][\w-]{0,79}$/.test(item.id)
      && Number.isFinite(item.time) && item.time >= 0 && Number.isFinite(item.rate)
      && item.rate >= 0.25 && item.rate <= 4 && typeof item.paused === "boolean";
  }
  const resumeReady = (async () => {
    try {
      const saved = JSON.parse(window.sessionStorage.getItem(RESUME_KEY) || "null");
      if (!saved) return null;
      if (!REVISION.test(saved.page) || !Number.isFinite(saved.createdAt)
        || Date.now() - saved.createdAt < 0 || Date.now() - saved.createdAt > RESUME_TTL
        || !Array.isArray(saved.players) || saved.players.length > 10
        || !saved.players.every((item) => validPosition(item) && REVISION.test(item.source))
        || saved.page !== await fingerprint(window.location.href)) {
        forgetResume();
        return null;
      }
      return saved;
    } catch (_) { forgetResume(); return null; }
  })();

  function mediaSource(player) {
    const value = player.getAttribute("src");
    if (!value) return "";
    try {
      const url = new URL(value, window.location.href);
      if (player.currentSrc && new URL(player.currentSrc, window.location.href).href !== url.href) return "";
      return url.origin === window.location.origin ? url.href : "";
    } catch (_) { return ""; }
  }
  function visiblePlayer(player) {
    return player?.tagName === "VIDEO" && player.isConnected !== false && !player.hidden
      && !player.closest?.("[hidden]") && Boolean(player.getAttribute("src"));
  }
  function resumeSource(player) {
    const source = player.getAttribute("src");
    if (!source) return "";
    try {
      const identity = new URL(player.dataset.playbackSource || source, window.location.href);
      return identity.origin === window.location.origin ? identity.href : "";
    } catch (_) { return ""; }
  }
  function sameSource(player, position) {
    return Boolean(mediaSource(player)) && position?.identity === resumeSource(player);
  }
  function snapshot(player) {
    const source = mediaSource(player);
    if (!source || player.readyState < 1 || !Number.isFinite(player.currentTime)) return null;
    return { id: player.id, identity: resumeSource(player), time: Math.max(0, player.currentTime),
      rate: player.playbackRate, paused: player.paused };
  }
  async function restorePlayer(player) {
    if (restoring.has(player)) return restoring.get(player);
    const work = (async () => {
      if (!visiblePlayer(player) || player.readyState < 1 || !Number.isFinite(player.duration) || player.duration <= 0) return false;
      const source = mediaSource(player);
      const identity = resumeSource(player);
      if (!source || !identity) return false;
      if (restoredSources.get(player) === identity && !reconnects.has(player)) return true;
      const saved = await resumeReady;
      let position = reconnects.get(player);
      let stored = null;
      if (position && position.identity !== identity) {
        reconnects.delete(player);
        position = null;
      }
      if (!position && saved) {
        const hashedIdentity = await fingerprint(identity);
        stored = saved.players.find((item) => item.id === player.id && item.source === hashedIdentity);
        position = stored;
      }
      if (!position || mediaSource(player) !== source || resumeSource(player) !== identity || !visiblePlayer(player)) return false;
      player.currentTime = Math.min(position.time, Math.max(0, player.duration - 0.1));
      player.playbackRate = position.rate;
      restoredSources.set(player, identity);
      reconnects.delete(player);
      if (stored) {
        saved.players = saved.players.filter((item) => item !== stored);
        try {
          if (saved.players.length) window.sessionStorage.setItem(RESUME_KEY, JSON.stringify(saved));
          else forgetResume();
        } catch (_) { /* An unavailable storage backend must not interrupt playback. */ }
      }
      if (position.paused) player.pause();
      else {
        try { await player.play(); } catch (_) { /* Autoplay policy may require the viewer to press play. */ }
      }
      snapshots.set(player, snapshot(player));
      renderNotice();
      return true;
    })();
    restoring.set(player, work);
    try { return await work; } finally { restoring.delete(player); }
  }

  function ensureNotice() {
    if (banner) return;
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
    const changed = latest && latest.revision !== baseline && latest.revision !== dismissedRevision;
    const offline = disconnected || reconnects.size > 0;
    if (!(offline && !dismissedOffline) && !changed && !reconnected) {
      if (banner) banner.hidden = true;
      return;
    }
    ensureNotice();
    banner.hidden = false;
    const text = offline
      ? "服務暫時無法連線，正在重連；目前畫面與播放位置會保留，不會自動重新整理。"
      : changed
        ? `新版 Vidora ${latest.version || ""} 已就緒。可繼續使用目前畫面，由你決定何時重新整理。`
        : "服務已重新連線；目前畫面與播放位置已保留，不需要立即重新整理。";
    const message = `${text} 重新整理會嘗試保留播放位置、速度與暫停狀態；請先儲存尚未提交的編輯。`;
    if (bannerMessage.textContent !== message) bannerMessage.textContent = message;
    refreshButton.disabled = disconnected || refreshing;
  }
  function schedule(delay = disconnected || reconnects.size ? 5000 : 30000) {
    clearTimeout(timer);
    timer = setTimeout(() => { void checkNow(); }, delay);
  }
  function noteUnavailable() {
    disconnected = true;
    renderNotice();
    if (!checking) schedule(5000);
  }
  function isTransientError(error) {
    const status = Number(error?.status || error?.response?.status || 0);
    return status >= 500 || status === 408 || status === 429 || (!status && error?.name !== "AbortError");
  }
  function recoverMedia() {
    for (const [player, position] of reconnects) {
      if (!visiblePlayer(player) || !sameSource(player, position)) {
        reconnects.delete(player);
        continue;
      }
      if (Date.now() - (position.lastAttempt || 0) < 5000) continue;
      position.lastAttempt = Date.now();
      player.load();
    }
  }
  function checkNow() {
    if (checking) return checking;
    clearTimeout(timer);
    checking = (async () => {
      const controller = new AbortController();
      const timeout = setTimeout(() => controller.abort(), 5000);
      try {
        const response = await fetch("/api/app-version", { credentials: "same-origin", cache: "no-store",
          redirect: "error", headers: { Accept: "application/json" }, signal: controller.signal });
        if (!response.ok) throw new Error("Version unavailable");
        const build = await response.json();
        if (!build || !REVISION.test(build.revision) || typeof build.version !== "string" || build.version.length > 128) {
          throw new Error("Invalid version");
        }
        if (!baseline) baseline = build.revision;
        latest = build;
        if (disconnected) reconnected = true;
        disconnected = false;
        recoverMedia();
        if (!reconnects.size) dismissedOffline = false;
        renderNotice();
        return true;
      } catch (_) {
        disconnected = true;
        renderNotice();
        return false;
      } finally {
        clearTimeout(timeout);
        checking = null;
        schedule();
      }
    })();
    return checking;
  }
  async function refresh() {
    if (refreshing) return;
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
          if (!value) continue;
          const source = new URL(value);
          const match = source.pathname.startsWith(prefix) && /^([A-Za-z0-9-]{1,80})\/(?:media|playback\/[a-f0-9]{64}\.webm)$/.exec(source.pathname.slice(prefix.length));
          if (match) page.searchParams.set("resume", match[1]);
        }
        if (page.href !== window.location.href) window.history.replaceState(null, "", page.href);
      }
      const positions = [];
      for (const player of players) {
        const position = reconnects.get(player) || snapshot(player);
        if (!validPosition(position) || !sameSource(player, position)) continue;
        const source = await fingerprint(resumeSource(player));
        if (source) positions.push({ id: position.id, source, time: position.time, rate: position.rate, paused: position.paused });
      }
      const identity = await fingerprint(window.location.href);
      if (identity && positions.length) window.sessionStorage.setItem(RESUME_KEY,
        JSON.stringify({ page: identity, createdAt: Date.now(), players: positions }));
    } catch (_) { /* Refresh remains usable when browser storage or crypto is blocked. */ }
    window.location.reload();
  }

  for (const event of ["timeupdate", "play", "pause", "ratechange"]) {
    document.addEventListener(event, ({ target }) => {
      if (target?.tagName !== "VIDEO" || target.error) return;
      const position = snapshot(target);
      if (position) snapshots.set(target, position);
    }, true);
  }
  for (const event of ["loadedmetadata", "canplay"]) {
    document.addEventListener(event, ({ target }) => {
      if (target?.tagName === "VIDEO") setTimeout(() => { void restorePlayer(target); }, 0);
    }, true);
  }
  document.addEventListener("emptied", ({ target }) => {
    if (target?.tagName !== "VIDEO") return;
    restoredSources.delete(target);
    if (reconnects.get(target)?.identity !== resumeSource(target)) reconnects.delete(target);
    if (!reconnects.has(target)) snapshots.delete(target);
  }, true);
  document.addEventListener("error", ({ target }) => {
    if (target?.tagName !== "VIDEO" || target.error?.code !== 2 || !visiblePlayer(target)) return;
    const source = mediaSource(target);
    const position = snapshots.get(target) || snapshot(target) || { id: target.id, identity: resumeSource(target),
      time: Number.isFinite(target.currentTime) ? Math.max(0, target.currentTime) : 0,
      rate: target.playbackRate, paused: target.paused };
    if (!source || !validPosition(position) || !sameSource(target, position)) return;
    if (!reconnects.has(target)) reconnects.set(target, position);
    noteUnavailable();
  }, true);
  window.addEventListener("online", () => { void checkNow(); });
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) void checkNow();
  });
  window.addEventListener("pagehide", () => { clearTimeout(timer); });
  window.addEventListener("pageshow", () => { void checkNow(); });
  window.VidoraUpdates = Object.freeze({ checkNow, noteUnavailable, isTransientError, refresh, restorePlayer });
  void checkNow();
})();
