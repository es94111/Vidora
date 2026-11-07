interface MediaPosition {
  id: string;
  identity?: string;
  source?: string;
  time: number;
  rate: number;
  paused: boolean;
  lastAttempt?: number;
}

interface ResumeState {
  page: string;
  createdAt: number;
  players: MediaPosition[];
}

interface AppVersion {
  revision: string;
  version: string;
}

interface UpdateApi {
  checkNow: () => Promise<boolean>;
  noteUnavailable: () => void;
  isTransientError: (error: unknown) => boolean;
  refresh: () => Promise<void>;
  restorePlayer: (player: HTMLVideoElement) => Promise<boolean>;
}

interface Window {
  VidoraUpdates: UpdateApi;
}

// 由 frontend/src/update-notice.ts 編譯產生 static/update-notice.js；請勿手動編輯 static/update-notice.js。
(() => {
  const REVISION = /^[a-f0-9]{64}$/;
  const RESUME_KEY = "vidora:update-resume:v1";
  const RESUME_TTL = 10 * 60 * 1000;
  const RECONNECT_CONFIRM_AFTER = 8000;
  const RECONNECT_NOTICE_MS = 10000;
  const scriptRevision = document.currentScript?.dataset.appRevision || "";
  let baseline = REVISION.test(scriptRevision) ? scriptRevision : "";
  let latest: AppVersion | null = null;
  let disconnected = false;
  let disconnectedSince = 0;
  let reconnected = false;
  let dismissedRevision = "";
  let dismissedOffline = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let confirmTimer: ReturnType<typeof setTimeout> | undefined;
  let checking: Promise<boolean> | null = null;
  let refreshing = false;
  let banner: HTMLElement | null = null;
  let bannerMessage: HTMLElement | null = null;
  let refreshButton: HTMLButtonElement | null = null;
  const snapshots = new WeakMap<HTMLVideoElement, MediaPosition | null>();
  const reconnects = new Map<HTMLVideoElement, MediaPosition>();
  const restoring = new WeakMap<HTMLVideoElement, Promise<boolean>>();
  const restoredSources = new WeakMap<HTMLVideoElement, string>();

  async function fingerprint(value: string): Promise<string> {
    if (!value || !window.crypto?.subtle) return "";
    try {
      const digest = await window.crypto.subtle.digest("SHA-256", new TextEncoder().encode(value));
      return Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, "0")).join("");
    } catch (_) { return ""; }
  }
  function forgetResume(): void {
    try { window.sessionStorage.removeItem(RESUME_KEY); } catch (_) { /* Storage is optional. */ }
  }
  function validPosition(item: unknown): item is MediaPosition {
    if (!item || typeof item !== "object") return false;
    const value = item as Record<string, unknown>;
    return typeof value.id === "string" && /^[A-Za-z][\w-]{0,79}$/.test(value.id)
      && typeof value.time === "number" && Number.isFinite(value.time) && value.time >= 0
      && typeof value.rate === "number" && Number.isFinite(value.rate)
      && value.rate >= 0.25 && value.rate <= 4 && typeof value.paused === "boolean";
  }
  const resumeReady: Promise<ResumeState | null> = (async () => {
    try {
      const saved = JSON.parse(window.sessionStorage.getItem(RESUME_KEY) || "null") as ResumeState | null;
      if (!saved) return null;
      if (!REVISION.test(saved.page) || !Number.isFinite(saved.createdAt)
        || Date.now() - saved.createdAt < 0 || Date.now() - saved.createdAt > RESUME_TTL
        || !Array.isArray(saved.players) || saved.players.length > 10
        || !saved.players.every((item) => validPosition(item) && typeof item.source === "string" && REVISION.test(item.source))
        || saved.page !== await fingerprint(window.location.href)) {
        forgetResume();
        return null;
      }
      return saved;
    } catch (_) { forgetResume(); return null; }
  })();

  function mediaSource(player: HTMLVideoElement): string {
    const value = player.getAttribute("src");
    if (!value) return "";
    try {
      const url = new URL(value, window.location.href);
      if (player.currentSrc && new URL(player.currentSrc, window.location.href).href !== url.href) return "";
      return url.origin === window.location.origin ? url.href : "";
    } catch (_) { return ""; }
  }
  function visiblePlayer(player: HTMLVideoElement | null): boolean {
    return player?.tagName === "VIDEO" && player.isConnected !== false && !player.hidden
      && !player.closest?.("[hidden]") && Boolean(player.getAttribute("src"));
  }
  function resumeSource(player: HTMLVideoElement): string {
    const source = player.getAttribute("src");
    if (!source) return "";
    try {
      const identity = new URL(player.dataset.playbackSource || source, window.location.href);
      return identity.origin === window.location.origin ? identity.href : "";
    } catch (_) { return ""; }
  }
  function sameSource(player: HTMLVideoElement, position: MediaPosition | undefined): boolean {
    return Boolean(mediaSource(player)) && position?.identity === resumeSource(player);
  }
  function snapshot(player: HTMLVideoElement): MediaPosition | null {
    const source = mediaSource(player);
    if (!source || player.readyState < 1 || !Number.isFinite(player.currentTime)) return null;
    return { id: player.id, identity: resumeSource(player), time: Math.max(0, player.currentTime),
      rate: player.playbackRate, paused: player.paused };
  }
  async function restorePlayer(player: HTMLVideoElement): Promise<boolean> {
    if (restoring.has(player)) return restoring.get(player)!;
    const work = (async (): Promise<boolean> => {
      if (!visiblePlayer(player) || player.readyState < 1 || !Number.isFinite(player.duration) || player.duration <= 0) return false;
      const source = mediaSource(player);
      const identity = resumeSource(player);
      if (!source || !identity) return false;
      if (restoredSources.get(player) === identity && !reconnects.has(player)) return true;
      const saved = await resumeReady;
      let position: MediaPosition | undefined = reconnects.get(player);
      let stored: MediaPosition | undefined;
      if (position && position.identity !== identity) {
        reconnects.delete(player);
        position = undefined;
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
      if (stored && saved) {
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

  function ensureNotice(): void {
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
  function renderNotice(): void {
    const changed = Boolean(latest && latest.revision !== baseline && latest.revision !== dismissedRevision);
    const offline = disconnected || reconnects.size > 0;
    if (!(offline && !dismissedOffline) && !changed && !reconnected) {
      clearTimeout(confirmTimer);
      confirmTimer = undefined;
      if (banner) banner.hidden = true;
      return;
    }
    ensureNotice();
    banner!.hidden = false;
    // 產品決策：更新提示只做簡短說明，不對使用者顯示版本號。
    const resumeHint = " 重新整理會嘗試保留播放位置、速度與暫停狀態；請先儲存尚未提交的編輯。";
    const message = offline
      ? `服務暫時無法連線，正在重連；目前畫面與播放位置會保留，不會自動重新整理。${resumeHint}`
      : changed
        ? "新版已就緒，可繼續使用目前畫面，由你決定何時重新整理；請先儲存尚未提交的編輯。"
        : `服務已重新連線；目前畫面與播放位置已保留，不需要立即重新整理。${resumeHint}`;
    if (bannerMessage!.textContent !== message) bannerMessage!.textContent = message;
    refreshButton!.disabled = disconnected || refreshing;
    // 「服務已重新連線」只是告知，長時間停留反而像錯誤訊息；顯示後自行收起。
    clearTimeout(confirmTimer);
    confirmTimer = undefined;
    if (!offline && !changed && reconnected) {
      confirmTimer = setTimeout(() => { reconnected = false; renderNotice(); }, RECONNECT_NOTICE_MS);
    }
  }
  function schedule(delay: number = disconnected || reconnects.size ? 5000 : 30000): void {
    clearTimeout(timer);
    timer = setTimeout(() => { void checkNow(); }, delay);
  }
  function noteUnavailable(): void {
    if (!disconnected) disconnectedSince = Date.now();
    disconnected = true;
    renderNotice();
    if (!checking) schedule(5000);
  }
  function isTransientError(error: unknown): boolean {
    const failure = error as { status?: number; name?: string; response?: { status?: number } } | null;
    const status = Number(failure?.status || failure?.response?.status || 0);
    return status >= 500 || status === 408 || status === 429 || (!status && failure?.name !== "AbortError");
  }
  function recoverMedia(): void {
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
  function checkNow(): Promise<boolean> {
    if (checking) return checking;
    clearTimeout(timer);
    checking = (async (): Promise<boolean> => {
      const controller = new AbortController();
      const timeout = setTimeout(() => controller.abort(), 5000);
      try {
        const response = await fetch("/api/app-version", { credentials: "same-origin", cache: "no-store",
          redirect: "error", headers: { Accept: "application/json" }, signal: controller.signal });
        if (!response.ok) throw new Error("Version unavailable");
        const build = await response.json() as Partial<AppVersion>;
        if (!build || !REVISION.test(build.revision || "") || typeof build.version !== "string" || build.version.length > 128) {
          throw new Error("Invalid version");
        }
        if (!baseline) baseline = build.revision!;
        latest = { revision: build.revision!, version: build.version };
        // 一閃而過的探測失敗（休眠喚醒、切回分頁、瞬間網路抖動）恢復後維持安靜；
        // 只有持續可見的中斷結束時，才顯示「已重新連線」確認。
        if (disconnected && Date.now() - disconnectedSince >= RECONNECT_CONFIRM_AFTER) reconnected = true;
        disconnected = false;
        disconnectedSince = 0;
        recoverMedia();
        if (!reconnects.size) dismissedOffline = false;
        renderNotice();
        return true;
      } catch (_) {
        if (!disconnected) disconnectedSince = Date.now();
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
  async function refresh(): Promise<void> {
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
      const positions: MediaPosition[] = [];
      for (const player of players) {
        const position = reconnects.get(player) || snapshot(player);
        if (!position || !validPosition(position) || !sameSource(player, position)) continue;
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
      const player = target as HTMLVideoElement | null;
      if (player?.tagName !== "VIDEO" || player.error) return;
      const position = snapshot(player);
      if (position) snapshots.set(player, position);
    }, true);
  }
  for (const event of ["loadedmetadata", "canplay"]) {
    document.addEventListener(event, ({ target }) => {
      const player = target as HTMLVideoElement | null;
      if (player?.tagName === "VIDEO") setTimeout(() => { void restorePlayer(player); }, 0);
    }, true);
  }
  document.addEventListener("emptied", ({ target }) => {
    const player = target as HTMLVideoElement | null;
    if (player?.tagName !== "VIDEO") return;
    restoredSources.delete(player);
    if (reconnects.get(player)?.identity !== resumeSource(player)) reconnects.delete(player);
    if (!reconnects.has(player)) snapshots.delete(player);
  }, true);
  document.addEventListener("error", ({ target }) => {
    const player = target as HTMLVideoElement | null;
    if (player?.tagName !== "VIDEO" || player.error?.code !== 2 || !visiblePlayer(player)) return;
    const source = mediaSource(player);
    const position = snapshots.get(player) || snapshot(player) || { id: player.id, identity: resumeSource(player),
      time: Number.isFinite(player.currentTime) ? Math.max(0, player.currentTime) : 0,
      rate: player.playbackRate, paused: player.paused };
    if (!source || !validPosition(position) || !sameSource(player, position)) return;
    if (!reconnects.has(player)) reconnects.set(player, position);
    noteUnavailable();
  }, true);
  function resumeOutageClock(): void {
    // 使用者回到頁面（喚醒、切回分頁、網路恢復）時重新起算中斷時間；
    // 離開期間累積的失敗不該在回到頁面後變成「已重新連線」提示。
    if (disconnected) disconnectedSince = Date.now();
  }
  window.addEventListener("online", () => { resumeOutageClock(); void checkNow(); });
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) { resumeOutageClock(); void checkNow(); }
  });
  window.addEventListener("pagehide", () => { clearTimeout(timer); clearTimeout(confirmTimer); });
  window.addEventListener("pageshow", () => { resumeOutageClock(); void checkNow(); });
  window.VidoraUpdates = Object.freeze({ checkNow, noteUnavailable, isTransientError, refresh, restorePlayer });
  void checkNow();
})();
