"use strict";
// 由 frontend/src/watch-activity.ts 編譯產生 static/watch-activity.js；請勿手動編輯 static/watch-activity.js。
(() => {
    const HEARTBEAT_MS = 15000;
    const SESSION_MS = 23 * 60 * 60 * 1000;
    function create({ player }) {
        let source = null;
        let session = null;
        let playingSince = null;
        let timer;
        let destroyed = false;
        const targets = new Set();
        const listeners = [];
        const now = () => performance.now();
        const listen = (node, name, callback) => {
            node.addEventListener(name, callback);
            listeners.push(() => node.removeEventListener(name, callback));
        };
        const id = () => window.crypto?.randomUUID?.() || `watch_${Date.now().toString(36)}_${Math.random().toString(36).slice(2)}_${Math.random().toString(36).slice(2)}`;
        function accrue() {
            if (session && playingSince !== null)
                session.seconds += Math.max(0, (now() - playingSince) / 1000);
            if (playingSince !== null)
                playingSince = now();
        }
        function metadata(target) {
            if (target === source && Number.isFinite(player.duration) && player.duration > 0)
                target.duration = player.duration;
            if (target.duration)
                target.pending.forEach(({ payload }) => { if (!payload.duration)
                    payload.duration = target.duration; });
        }
        async function pump(target) {
            if (target.sending || target.retry || target.disabled || !target.pending.length)
                return;
            metadata(target);
            const job = target.pending[0];
            if (!job.payload.duration)
                return;
            target.sending = true;
            let delay = 0;
            const controller = new AbortController();
            const timeout = setTimeout(() => controller.abort(), 10000);
            try {
                const response = await fetch(target.url, {
                    method: "POST", credentials: "same-origin", keepalive: true, signal: controller.signal,
                    headers: { "Content-Type": "application/json" }, body: JSON.stringify(job.payload),
                });
                if (response.ok) {
                    target.pending.shift();
                    target.failures = 0;
                }
                else if ([401, 403, 404, 410].includes(response.status)) {
                    target.disabled = true;
                    target.pending.length = 0;
                    if (source === target) {
                        clearInterval(timer);
                        timer = undefined;
                        playingSince = null;
                        session = null;
                    }
                }
                else {
                    delay = Math.min(60000, 1000 * 2 ** Math.min(6, target.failures++));
                    if ([400, 409, 422].includes(response.status)) {
                        // A rejected/expired session must not permanently disable this video.
                        target.pending = target.pending.filter((entry) => entry.session !== job.session);
                        if (source === target && session === job.session) {
                            clearInterval(timer);
                            timer = undefined;
                            playingSince = null;
                            session = null;
                        }
                    }
                    else {
                        const retryAfter = Number(response.headers?.get("Retry-After"));
                        if (Number.isFinite(retryAfter) && retryAfter > 0)
                            delay = Math.max(delay, Math.min(300000, retryAfter * 1000));
                    }
                }
            }
            catch (_) {
                delay = Math.min(60000, 1000 * 2 ** Math.min(6, target.failures++));
            }
            finally {
                clearTimeout(timeout);
                target.sending = false;
            }
            if (delay) {
                if (!destroyed)
                    target.retry = setTimeout(() => {
                        target.retry = undefined;
                        if (source === target && !session)
                            start();
                        void pump(target);
                    }, delay);
            }
            else {
                if (!target.pending.length && target !== source)
                    targets.delete(target);
                void pump(target);
            }
        }
        function record(event) {
            if (!source || source.disabled || !session)
                return;
            metadata(source);
            source.pending.push({ session, payload: {
                    session_id: session.id, sequence: session.sequence++, event,
                    occurred_at: session.epoch + Math.max(0, now() - session.created),
                    position: Number.isFinite(player.currentTime) ? Math.max(0, player.currentTime) : 0,
                    duration: source.duration || null,
                    watch_seconds: session.seconds,
                } });
            void pump(source);
        }
        function stop(event = "pause") {
            clearInterval(timer);
            timer = undefined;
            const wasPlaying = playingSince !== null;
            accrue();
            playingSince = null;
            if (session && (wasPlaying || event === "ended"))
                record(event);
            if (event === "ended")
                session = null;
        }
        function start() {
            if (destroyed || !source || source.disabled || player.paused || player.ended || player.seeking || player.readyState < 3 || playingSince !== null)
                return;
            if (session && (now() - session.created >= SESSION_MS || session.sequence >= 9500))
                stop("ended");
            if (!session)
                session = { id: id(), seconds: 0, created: now(), epoch: Date.now(), sequence: 0 };
            playingSince = now();
            record("start");
            timer = setInterval(() => {
                if (player.paused || player.ended || player.seeking) {
                    stop(player.ended ? "ended" : "pause");
                    return;
                }
                if (now() - session.created >= SESSION_MS || session.sequence >= 9500) {
                    stop("ended");
                    start();
                    return;
                }
                accrue();
                record("heartbeat");
            }, HEARTBEAT_MS);
        }
        function setSource(videoId, url) {
            if (source?.videoId === videoId && source?.url === url && !source.disabled)
                return;
            stop("ended");
            if (source && !source.duration) {
                source.pending.length = 0;
                targets.delete(source);
            }
            source = videoId && url ? { videoId, url, disabled: false, pending: [], failures: 0, retry: undefined, sending: false, duration: null } : null;
            if (source)
                targets.add(source);
        }
        listen(player, "playing", start);
        listen(player, "pause", () => stop());
        listen(player, "ended", () => stop("ended"));
        listen(player, "seeked", () => {
            const resumed = playingSince !== null;
            if (resumed)
                stop();
            record("seek");
            if (resumed)
                start();
        });
        ["waiting", "seeking", "emptied", "error"].forEach((name) => listen(player, name, () => stop()));
        ["loadedmetadata", "durationchange"].forEach((name) => listen(player, name, () => {
            if (source) {
                metadata(source);
                void pump(source);
            }
        }));
        listen(window, "online", () => {
            targets.forEach((target) => { clearTimeout(target.retry); target.retry = undefined; void pump(target); });
            if (!session)
                start();
        });
        listen(window, "pagehide", () => stop("ended"));
        listen(window, "pageshow", start);
        return {
            setSource,
            destroy() {
                stop("ended");
                destroyed = true;
                source = null;
                targets.forEach((target) => { clearTimeout(target.retry); target.retry = undefined; });
                listeners.forEach((remove) => remove());
            },
        };
    }
    window.VidoraWatch = { create };
})();
