"use strict";
// 由 frontend/src/player-controls.ts 編譯產生 static/player-controls.js；請勿手動編輯 static/player-controls.js。
(() => {
    "use strict";
    function element(tag, className, text) {
        const node = document.createElement(tag);
        if (className)
            node.className = className;
        if (text !== undefined)
            node.textContent = text;
        return node;
    }
    function time(seconds) {
        const total = Math.max(0, Math.floor(Number(seconds) || 0));
        const hours = Math.floor(total / 3600);
        return `${hours ? `${hours}:` : ""}${String(Math.floor(total / 60) % 60).padStart(hours ? 2 : 1, "0")}:${String(total % 60).padStart(2, "0")}`;
    }
    const paths = {
        play: "M8 5v14l11-7Z", pause: "M8 5v14M16 5v14",
        volume: "M11 5 6 9H3v6h3l5 4ZM15 8q6 4 0 8M18 5q10 7 0 14",
        muted: "M11 5 6 9H3v6h3l5 4ZM16 9l6 6M22 9l-6 6",
        fullscreen: "M9 3H3v6M15 3h6v6M3 15v6h6M21 15v6h-6",
    };
    function icon(name) {
        const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
        svg.setAttribute("viewBox", "0 0 24 24");
        svg.setAttribute("aria-hidden", "true");
        svg.setAttribute("focusable", "false");
        const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
        path.setAttribute("d", paths[name]);
        svg.append(path);
        return svg;
    }
    function create({ player, container, enabled = () => true, canInteract = () => true, onFullscreen, canFullscreen, onError = () => { }, storyboards, fetchStoryboard }) {
        const controls = element("div", "player-controls");
        controls.setAttribute("role", "group");
        controls.setAttribute("aria-label", "影片播放控制");
        const timeline = element("div", "player-timeline");
        const track = element("div", "player-chapter-track");
        track.setAttribute("aria-hidden", "true");
        const slider = element("input", "player-seek");
        slider.type = "range";
        slider.min = "0";
        slider.max = "0";
        slider.step = "0.1";
        slider.value = "0";
        slider.setAttribute("aria-label", "影片播放進度");
        const preview = element("output", "player-seek-preview");
        preview.setAttribute("aria-hidden", "true");
        preview.hidden = true;
        const frame = element("span", "player-seek-frame");
        frame.hidden = true;
        const label = element("span", "player-seek-label");
        preview.append(frame, label);
        const playhead = element("span", "player-playhead");
        playhead.setAttribute("aria-hidden", "true");
        timeline.append(track, playhead, slider, preview);
        const row = element("div", "player-control-row");
        function button(label, handler) {
            const node = element("button", "player-control-button");
            node.type = "button";
            node.setAttribute("aria-label", label);
            node.title = label;
            node.addEventListener("click", () => { if (!node.disabled && canInteract())
                return handler(); });
            return node;
        }
        const play = button("播放", togglePlayback);
        const mute = button("靜音", () => { player.muted = !player.muted; sync(); });
        const volume = element("input", "player-volume");
        volume.type = "range";
        volume.min = "0";
        volume.max = "1";
        volume.step = "0.05";
        volume.setAttribute("aria-label", "播放音量");
        const clock = element("span", "player-clock");
        const chapter = element("span", "player-current-chapter");
        const speed = element("select", "player-speed");
        speed.setAttribute("aria-label", "播放速度");
        for (const rate of [0.25, 0.5, 0.75, 1, 1.25, 1.5, 1.75, 2, 2.25, 2.5, 2.75, 3]) {
            const option = element("option", "", `${rate}×`);
            option.value = String(rate);
            speed.append(option);
        }
        const fullscreen = button("全螢幕", toggleFullscreen);
        fullscreen.append(icon("fullscreen"));
        row.append(play, mute, volume, clock, chapter, speed, fullscreen);
        controls.append(timeline, row);
        container.append(controls);
        let chapters = [];
        let segments = [];
        let duration = -1;
        let signature = "";
        let scrubbing = false;
        let playIcon = "";
        let muteIcon = "";
        let board = null;
        let boardSprite = null;
        let boardTimer = undefined;
        let boardAttempts = 0;
        let boardHosted;
        function adoptStoryboard(next) {
            board = next || null;
            boardSprite = null;
            boardAttempts = 0;
            frame.hidden = true;
            clearTimeout(boardTimer);
            boardTimer = undefined;
            if (board?.url)
                preloadBoard();
            scheduleBoardPoll(board?.retry_after);
        }
        function adoptHostedStoryboard(next) {
            // Only a different video (or a ready url the poll has not seen) resets
            // the adopted meta, so the host's idle payload never discards progress.
            if (next && board && next.status_url === board.status_url
                && !(next.state === "ready" && next.url && next.url !== board.url))
                return;
            adoptStoryboard(next);
        }
        function preloadBoard() {
            boardSprite = { url: board.url, loaded: true };
            if (typeof Image !== "function")
                return;
            const image = new Image();
            boardSprite = { url: board.url, loaded: false };
            image.onload = () => { if (boardSprite?.url === board.url)
                boardSprite.loaded = true; };
            image.onerror = () => {
                if (boardSprite?.url !== board.url)
                    return;
                boardSprite.failed = true;
                boardAttempts = 0;
                scheduleBoardPoll(30);
            };
            image.src = board.url;
        }
        function boardPollable() {
            if (!board?.status_url)
                return false;
            if (!["idle", "preparing", "busy", "failed", "ready"].includes(board.state))
                return false;
            if (board.state !== "ready")
                return true;
            // A ready sprite is done; only a failed preload warrants one more poll.
            return Boolean(boardSprite?.failed);
        }
        const available = () => enabled() && !player.hidden && Boolean(player.src);
        const mediaDuration = () => Number.isFinite(player.duration) && player.duration > 0 ? player.duration : 0;
        const timelineDuration = () => mediaDuration() || Math.max(0, ...chapters.map((item) => item.end_ms / 1000));
        function renderTrack() {
            duration = timelineDuration();
            segments = [];
            track.replaceChildren();
            let cursor = 0;
            function segment(start, end, title = "") {
                if (end <= start)
                    return;
                const node = element("span", "player-chapter-segment");
                node.style.left = `${duration ? start / duration * 100 : 0}%`;
                node.style.width = `${duration ? (end - start) / duration * 100 : 100}%`;
                const fill = element("span", "player-chapter-fill");
                node.append(fill);
                track.append(node);
                segments.push({ start, end, title, node, fill });
            }
            chapters.forEach((item) => {
                const start = Math.max(cursor, Math.min(duration, item.start_ms / 1000));
                const end = Math.min(duration, item.end_ms / 1000);
                segment(cursor, start);
                segment(start, end, item.title);
                cursor = Math.max(cursor, end);
            });
            segment(cursor, duration);
            if (!segments.length)
                segment(0, 1);
        }
        function chapterAt(position) {
            return segments.find((item, index) => position >= item.start
                && (position < item.end || (index === segments.length - 1 && position === item.end)));
        }
        function updateProgress(position) {
            playhead.style.left = `${duration ? Math.max(0, Math.min(100, position / duration * 100)) : 0}%`;
            const current = chapterAt(position);
            segments.forEach((item) => {
                item.fill.style.width = `${Math.max(0, Math.min(100, (position - item.start) / (item.end - item.start) * 100))}%`;
                item.node.classList.toggle("is-current", item === current);
            });
            const title = current?.title || "";
            chapter.textContent = title;
            chapter.title = title;
            clock.textContent = `${time(position)} / ${time(duration)}`;
            slider.setAttribute("aria-valuetext", `${time(position)} / ${time(duration)}${title ? ` · ${title}` : ""}`);
        }
        function sync() {
            const usable = available();
            controls.hidden = !usable;
            container.classList.toggle("has-player-controls", usable);
            const hosted = typeof storyboards === "function" ? storyboards() : null;
            if (hosted !== boardHosted) {
                boardHosted = hosted;
                adoptHostedStoryboard(hosted);
            }
            if (timelineDuration() !== duration)
                renderTrack();
            slider.disabled = !usable || !mediaDuration() || player.readyState < 1;
            slider.max = String(Math.max(0, mediaDuration()));
            const position = Math.max(0, Math.min(duration, Number(player.currentTime) || 0));
            if (!scrubbing)
                slider.value = String(position);
            updateProgress(scrubbing ? Number(slider.value) : position);
            play.disabled = mute.disabled = volume.disabled = speed.disabled = !usable;
            fullscreen.disabled = !usable || !(canFullscreen ? canFullscreen()
                : onFullscreen || container.requestFullscreen || container.webkitRequestFullscreen);
            const playing = !player.paused && !player.ended;
            const nextPlay = playing ? "pause" : "play";
            if (nextPlay !== playIcon) {
                play.replaceChildren(icon(nextPlay));
                playIcon = nextPlay;
            }
            play.setAttribute("aria-label", playing ? "暫停" : "播放");
            play.title = playing ? "暫停（空白鍵）" : "播放（空白鍵）";
            const silent = player.muted || player.volume === 0;
            const nextMute = silent ? "muted" : "volume";
            if (nextMute !== muteIcon) {
                mute.replaceChildren(icon(nextMute));
                muteIcon = nextMute;
            }
            mute.setAttribute("aria-label", silent ? "取消靜音" : "靜音");
            mute.title = silent ? "取消靜音（M）" : "靜音（M）";
            mute.setAttribute("aria-pressed", String(silent));
            volume.value = String(player.muted ? 0 : player.volume);
            speed.value = String(player.playbackRate);
            const full = document.fullscreenElement === container || document.webkitFullscreenElement === container;
            fullscreen.setAttribute("aria-label", full ? "離開全螢幕" : "全螢幕");
            fullscreen.title = full ? "離開全螢幕（F）" : "全螢幕（F）";
            if (!usable) {
                preview.hidden = true;
                scrubbing = false;
            }
        }
        async function togglePlayback() {
            if (!available() || !canInteract())
                return;
            try {
                if (player.paused || player.ended)
                    await player.play();
                else
                    player.pause();
            }
            catch (_) {
                onError("影片暫時無法播放，請稍後再試。");
            }
            sync();
        }
        async function toggleFullscreen() {
            if (!available() || !canInteract())
                return;
            try {
                if (onFullscreen)
                    await onFullscreen();
                else if (document.fullscreenElement === container)
                    await document.exitFullscreen();
                else if (document.webkitFullscreenElement === container)
                    await document.webkitExitFullscreen();
                else if (container.requestFullscreen)
                    await container.requestFullscreen();
                else if (container.webkitRequestFullscreen)
                    await container.webkitRequestFullscreen();
            }
            catch (_) {
                onError("無法開啟全螢幕，請繼續使用頁內播放器。");
            }
            sync();
        }
        function showPreview(position, fraction) {
            const current = chapterAt(position);
            label.textContent = `${current?.title ? `${current.title} · ` : ""}${time(position)}`;
            const cell = boardCell(position);
            preview.classList.toggle("has-frame", Boolean(cell));
            frame.hidden = !cell;
            if (cell) {
                const cols = cell.cols, row = Math.floor(cell.index / cols), col = cell.index % cols;
                frame.style.backgroundImage = `url("${boardSprite.url}")`;
                frame.style.backgroundSize = `${cols * 100}% ${cell.rows * 100}%`;
                frame.style.backgroundPosition = `${cols > 1 ? col / (cols - 1) * 100 : 0}% ${cell.rows > 1 ? row / (cell.rows - 1) * 100 : 0}%`;
            }
            preview.hidden = false;
            const width = timeline.getBoundingClientRect().width;
            const half = Math.min(width, preview.getBoundingClientRect().width) / 2;
            preview.style.left = `${Math.max(half, Math.min(width - half, fraction * width))}px`;
        }
        function boardCell(position) {
            if (!boardSprite?.loaded || !board)
                return null;
            const frames = Math.floor(Number(board.frames) || 0);
            const cols = Math.floor(Number(board.cols) || 0);
            const rows = Math.floor(Number(board.rows) || 0);
            if (frames <= 0 || cols <= 0 || rows <= 0)
                return null;
            const total = Number(board.duration_ms) > 0 ? Number(board.duration_ms) / 1000 : duration;
            if (total <= 0)
                return null;
            const index = Math.max(0, Math.min(frames - 1, Math.floor(position / (total / frames))));
            return { index, cols, rows };
        }
        function scheduleBoardPoll(delay) {
            clearTimeout(boardTimer);
            boardTimer = undefined;
            if (typeof fetchStoryboard !== "function" || !boardPollable() || boardAttempts >= 24)
                return;
            const seconds = Math.max(2, Math.min(300, Math.floor(Number(delay) || 2)));
            boardTimer = setTimeout(() => { void pollBoard(); }, seconds * 1000);
        }
        async function pollBoard() {
            if (!boardPollable())
                return;
            boardAttempts += 1;
            let next;
            try {
                const payload = await fetchStoryboard(board.status_url);
                next = payload && typeof payload === "object"
                    ? (payload.storyboard || payload)
                    : null;
                if (!next || next.status_url !== board.status_url)
                    return;
            }
            catch (_) {
                scheduleBoardPoll(30);
                return;
            }
            if (next.state !== board.state || next.url !== board.url)
                adoptStoryboard(next);
            else
                scheduleBoardPoll(Number(next.retry_after) >= 0 ? next.retry_after : 5);
        }
        timeline.addEventListener("pointermove", (event) => {
            if (slider.disabled)
                return;
            const rect = slider.getBoundingClientRect();
            if (!rect.width)
                return;
            const fraction = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
            showPreview(fraction * duration, fraction);
        });
        timeline.addEventListener("pointerleave", () => { if (!scrubbing)
            preview.hidden = true; });
        slider.addEventListener("input", () => {
            if (slider.disabled || !available() || !canInteract()) {
                scrubbing = false;
                sync();
                return;
            }
            const position = Math.max(0, Math.min(mediaDuration(), Number(slider.value) || 0));
            scrubbing = true;
            player.currentTime = position;
            updateProgress(position);
            showPreview(position, position / duration);
        });
        function finishScrubbing() { scrubbing = false; preview.hidden = true; sync(); }
        ["change", "blur", "pointercancel", "lostpointercapture"].forEach((event) => slider.addEventListener(event, finishScrubbing));
        volume.addEventListener("input", () => {
            if (volume.disabled || !canInteract())
                return;
            player.volume = Math.max(0, Math.min(1, Number(volume.value) || 0));
            player.muted = false;
            sync();
        });
        speed.addEventListener("change", () => {
            if (speed.disabled || !canInteract())
                return;
            player.playbackRate = Math.max(0.25, Math.min(3, Number(speed.value) || 1));
            sync();
        });
        player.addEventListener("click", togglePlayback);
        ["loadedmetadata", "durationchange", "timeupdate", "play", "pause", "ended", "seeking", "seeked", "volumechange", "ratechange"]
            .forEach((event) => player.addEventListener(event, sync));
        ["loadstart", "emptied", "error"].forEach((event) => player.addEventListener(event, () => {
            scrubbing = false;
            preview.hidden = true;
            sync();
        }));
        ["fullscreenchange", "webkitfullscreenchange"].forEach((event) => document.addEventListener(event, sync));
        sync();
        // Keep native controls in the markup as a fallback until setup succeeds.
        player.controls = false;
        return {
            sync, toggleFullscreen,
            setChapters(value) {
                const list = (Array.isArray(value) ? value : []).filter((item) => item && Number.isFinite(item.start_ms)
                    && Number.isFinite(item.end_ms) && item.start_ms >= 0 && item.end_ms > item.start_ms)
                    .map((item) => ({ start_ms: item.start_ms, end_ms: item.end_ms, title: String(item.title || "") }))
                    .sort((a, b) => a.start_ms - b.start_ms);
                const next = JSON.stringify(list);
                if (next !== signature) {
                    chapters = list;
                    signature = next;
                    preview.hidden = true;
                    scrubbing = false;
                    renderTrack();
                }
                sync();
            },
        };
    }
    window.VidoraPlayerControls = { create };
})();
