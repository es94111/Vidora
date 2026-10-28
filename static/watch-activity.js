(() => {
  "use strict";
  const HEARTBEAT_MS = 15000;
  const SESSION_MS = 23 * 60 * 60 * 1000;

  function create({ player }) {
    let source = null;
    let session = null;
    let playingSince = null;
    let timer = null;
    let queue = Promise.resolve();
    const listeners = [];
    const now = () => performance.now();
    const listen = (node, name, callback) => {
      node.addEventListener(name, callback);
      listeners.push(() => node.removeEventListener(name, callback));
    };
    const id = () => window.crypto?.randomUUID?.() || `watch_${Date.now().toString(36)}_${Math.random().toString(36).slice(2)}_${Math.random().toString(36).slice(2)}`;

    function accrue() {
      if (session && playingSince !== null) session.seconds += Math.max(0, (now() - playingSince) / 1000);
      if (playingSince !== null) playingSince = now();
    }

    function record(event) {
      if (!source || source.disabled || !session) return;
      const target = source;
      const payload = {
        session_id: session.id, event,
        position: Number.isFinite(player.currentTime) ? Math.max(0, player.currentTime) : 0,
        duration: Number.isFinite(player.duration) ? Math.max(0, player.duration) : 0,
        watch_seconds: session.seconds,
      };
      queue = queue.then(async () => {
        if (target.disabled) return;
        try {
          const response = await fetch(target.url, {
            method: "POST", credentials: "same-origin", keepalive: true,
            headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
          });
          if (!response.ok && [400, 401, 403, 404, 409, 410, 429].includes(response.status)) target.disabled = true;
        } catch (_) { /* Playback remains available when telemetry cannot be delivered. */ }
      });
    }

    function stop(event = "pause") {
      clearInterval(timer);
      timer = null;
      const wasPlaying = playingSince !== null;
      accrue();
      playingSince = null;
      if (session && (wasPlaying || event === "ended")) record(event);
      if (event === "ended") session = null;
    }

    function start() {
      if (!source || source.disabled || player.paused || player.ended || player.seeking || playingSince !== null) return;
      if (session && now() - session.created >= SESSION_MS) stop("ended");
      if (!session) session = { id: id(), seconds: 0, created: now() };
      playingSince = now();
      record("start");
      timer = setInterval(() => {
        if (player.paused || player.ended || player.seeking) { stop(player.ended ? "ended" : "pause"); return; }
        if (now() - session.created >= SESSION_MS) { stop("ended"); start(); return; }
        accrue();
        record("heartbeat");
      }, HEARTBEAT_MS);
    }

    function setSource(videoId, url) {
      if (source?.videoId === videoId && source?.url === url) return;
      stop("ended");
      source = videoId && url ? { videoId, url, disabled: false } : null;
    }

    listen(player, "playing", start);
    listen(player, "pause", () => stop());
    listen(player, "ended", () => stop("ended"));
    ["waiting", "seeking", "emptied", "error"].forEach((name) => listen(player, name, () => stop()));
    listen(window, "pagehide", () => { stop("ended"); });
    return {
      setSource,
      destroy() { stop("ended"); source = null; listeners.forEach((remove) => remove()); },
    };
  }

  window.VidoraWatch = { create };
})();
