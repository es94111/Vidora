interface PlayerStoryboard {
  status_url: string;
  url: string;
  state: string;
  retry_after?: number;
  frames?: number;
  cols?: number;
  rows?: number;
  duration_ms?: number;
}

interface PlayerControlChapter {
  start_ms: number;
  end_ms: number;
  title: string;
}

interface PlayerControlSegment {
  start: number;
  end: number;
  title: string;
  node: HTMLSpanElement;
  hoverFill: HTMLSpanElement;
  fill: HTMLSpanElement;
}

interface PlayerControlOptions {
  player: HTMLVideoElement;
  container: HTMLElement;
  enabled?: () => boolean;
  canInteract?: () => boolean;
  groupedControls?: boolean;
  onFullscreen?: () => Promise<void> | void;
  canFullscreen?: () => unknown;
  onError?: (message: string) => void;
  storyboards?: () => PlayerStoryboard | null;
  fetchStoryboard?: (url: string) => Promise<{ storyboard?: PlayerStoryboard } | PlayerStoryboard | null>;
}

interface PlayerControlsHandle {
  sync: () => void;
  toggleFullscreen: () => Promise<void>;
  setChapters: (value: unknown) => void;
}

interface HTMLElement {
  webkitRequestFullscreen?: () => Promise<void>;
}

interface Document {
  webkitFullscreenElement?: Element | null;
  webkitExitFullscreen?: () => Promise<void>;
}

interface Window {
  VidoraPlayerControls: { create: (options: PlayerControlOptions) => PlayerControlsHandle };
}

// 由 frontend/src/player-controls.ts 編譯產生 static/player-controls.js；請勿手動編輯 static/player-controls.js。
(() => {
  "use strict";
  function element<T extends keyof HTMLElementTagNameMap>(tag: T, className: string, text?: string): HTMLElementTagNameMap[T] {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }
  function time(seconds: number) {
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
  function icon(name: keyof typeof paths) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("focusable", "false");
    const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
    path.setAttribute("d", paths[name]);
    svg.append(path);
    return svg;
  }
  let audioGroupCount = 0;

  function create({ player, container, enabled = () => true, canInteract = () => true,
    groupedControls = false, onFullscreen, canFullscreen, onError = () => {}, storyboards, fetchStoryboard }: PlayerControlOptions): PlayerControlsHandle {
    const controls = element("div", "player-controls");
    controls.setAttribute("role", "group");
    controls.setAttribute("aria-label", "影片播放控制");
    const timeline = element("div", "player-timeline");
    const track = element("div", "player-chapter-track");
    track.setAttribute("aria-hidden", "true");
    const slider = element("input", "player-seek");
    slider.type = "range"; slider.min = "0"; slider.max = "0"; slider.step = "0.1"; slider.value = "0";
    slider.setAttribute("aria-label", "影片播放進度");
    const preview = element("output", "player-seek-preview");
    preview.setAttribute("aria-hidden", "true");
    preview.hidden = true;
    const frame = element("span", "player-seek-frame");
    frame.hidden = true;
    const titleLabel = element("span", "player-seek-title");
    const timeLabel = element("span", "player-seek-time");
    const label = element("span", "player-seek-label");
    label.append(titleLabel, timeLabel);
    preview.append(frame, label);
    const playhead = element("span", "player-playhead");
    playhead.setAttribute("aria-hidden", "true");
    timeline.append(track, playhead, slider, preview);
    const row = element("div", "player-control-row");
    function button(label: string, handler: () => unknown) {
      const node = element("button", "player-control-button");
      node.type = "button";
      node.setAttribute("aria-label", label); node.title = label;
      node.addEventListener("click", () => { if (!node.disabled && canInteract()) return handler(); });
      return node;
    }
    const play = button("播放", togglePlayback);
    const mute = button("靜音", () => { player.muted = !player.muted; sync(); });
    const volume = element("input", "player-volume");
    volume.type = "range"; volume.min = "0"; volume.max = "1"; volume.step = groupedControls ? "0.01" : "0.05";
    volume.setAttribute("aria-label", "播放音量");
    const clock = element("span", "player-clock");
    const chapter = element("span", "player-current-chapter");
    const speed = element("select", "player-speed");
    speed.setAttribute("aria-label", "播放速度");
    for (const rate of [0.25, 0.5, 0.75, 1, 1.25, 1.5, 1.75, 2, 2.25, 2.5, 2.75, 3]) {
      const option = element("option", "", `${rate}×`); option.value = String(rate); speed.append(option);
    }
    const fullscreen = button("全螢幕", toggleFullscreen);
    fullscreen.append(icon("fullscreen"));
    const audio = groupedControls ? buildAudioGroup() : null;
    if (audio) {
      row.classList.add("player-control-row-grouped");
      row.append(play, clock, chapter, audio.group, speed, fullscreen);
    } else {
      row.append(play, mute, volume, clock, chapter, speed, fullscreen);
    }
    controls.append(timeline, row);
    container.append(controls);
    let chapters: PlayerControlChapter[] = [];
    let segments: PlayerControlSegment[] = [];
    let previewSegment: PlayerControlSegment | undefined;
    let duration = -1;
    let signature = "";
    let scrubbing = false;
    let playIcon = "";
    let muteIcon = "";
    // YouTube-style auto hide: while playing, the bar and cursor fade out after
    // a few idle seconds and any pointer activity brings them back. hideDeadline
    // is the timestamp for the fade; timeupdate drives the check, so no timer
    // outlives the page.
    let chromeHidden = false;
    let hideDeadline = 0;
    let pointerOnControls = false;
    let focusOnControls = false;
    let board: PlayerStoryboard | null = null;
    let boardSprite: { url: string; loaded: boolean; failed?: boolean } | null = null;
    let boardTimer: ReturnType<typeof setTimeout> | undefined = undefined;
    let boardAttempts = 0;
    let boardHosted: PlayerStoryboard | null | undefined;

    function buildAudioGroup() {
      const group = element("div", "player-audio");
      const panel = element("div", "player-audio-panel");
      panel.id = `player-audio-${++audioGroupCount}`;
      const toggle = button("音量設定", () => setOpen(!group.classList.contains("open")));
      toggle.classList.add("player-audio-toggle");
      toggle.setAttribute("aria-controls", panel.id);
      toggle.setAttribute("aria-expanded", "false");
      panel.append(mute, volume);
      group.append(toggle, panel);

      function setOpen(open: boolean) {
        group.classList.toggle("open", open);
        toggle.setAttribute("aria-expanded", String(open));
      }

      group.addEventListener("keydown", (event) => {
        if (event.key !== "Escape" || !group.classList.contains("open")) return;
        event.preventDefault();
        event.stopPropagation();
        setOpen(false);
        toggle.focus();
      });
      group.addEventListener("focusout", (event) => {
        if (!(event.relatedTarget instanceof Node) || !group.contains(event.relatedTarget)) setOpen(false);
      });
      document.addEventListener("click", (event) => {
        if (event.target instanceof Node && !group.contains(event.target)) setOpen(false);
      });

      return { group, toggle, close: () => setOpen(false) };
    }

    function adoptStoryboard(next: PlayerStoryboard | null) {
      board = next || null;
      boardSprite = null;
      boardAttempts = 0;
      frame.hidden = true;
      clearTimeout(boardTimer); boardTimer = undefined;
      if (board?.url) preloadBoard();
      scheduleBoardPoll(board?.retry_after);
    }
    function adoptHostedStoryboard(next: PlayerStoryboard | null) {
      // Only a different video (or a ready url the poll has not seen) resets
      // the adopted meta, so the host's idle payload never discards progress.
      if (next && board && next.status_url === board.status_url
        && !(next.state === "ready" && next.url && next.url !== board.url)) return;
      adoptStoryboard(next);
    }
    function preloadBoard() {
      boardSprite = { url: board!.url, loaded: true };
      if (typeof Image !== "function") return;
      const image = new Image();
      boardSprite = { url: board!.url, loaded: false };
      image.onload = () => { if (boardSprite?.url === board!.url) boardSprite.loaded = true; };
      image.onerror = () => {
        if (boardSprite?.url !== board!.url) return;
        boardSprite!.failed = true;
        boardAttempts = 0;
        scheduleBoardPoll(30);
      };
      image.src = board!.url;
    }
    function boardPollable() {
      if (!board?.status_url) return false;
      if (!["idle", "preparing", "busy", "failed", "ready"].includes(board.state)) return false;
      if (board.state !== "ready") return true;
      // A ready sprite is done; only a failed preload warrants one more poll.
      return Boolean(boardSprite?.failed);
    }
    const available = () => enabled() && !player.hidden && Boolean(player.src);
    const mediaDuration = () => Number.isFinite(player.duration) && player.duration > 0 ? player.duration : 0;
    const timelineDuration = () => mediaDuration() || Math.max(0, ...chapters.map((item) => item.end_ms / 1000));
    function renderTrack() {
      duration = timelineDuration();
      hidePreview();
      segments = [];
      track.replaceChildren();
      let cursor = 0;
      function segment(start: number, end: number, title = "") {
        if (end <= start) return;
        const node = element("span", "player-chapter-segment");
        node.style.left = `${duration ? start / duration * 100 : 0}%`;
        node.style.width = `${duration ? (end - start) / duration * 100 : 100}%`;
        const hoverFill = element("span", "player-chapter-preview-fill");
        const fill = element("span", "player-chapter-fill");
        node.append(hoverFill, fill); track.append(node);
        segments.push({ start, end, title, node, hoverFill, fill });
      }
      chapters.forEach((item) => {
        const start = Math.max(cursor, Math.min(duration, item.start_ms / 1000));
        const end = Math.min(duration, item.end_ms / 1000);
        segment(cursor, start);
        segment(start, end, item.title);
        cursor = Math.max(cursor, end);
      });
      segment(cursor, duration);
      if (!segments.length) segment(0, 1);
    }
    function chapterAt(position: number) {
      return segments.find((item, index) => position >= item.start
        && (position < item.end || (index === segments.length - 1 && position === item.end)));
    }
    function updateProgress(position: number) {
      playhead.style.left = `${duration ? Math.max(0, Math.min(100, position / duration * 100)) : 0}%`;
      const current = chapterAt(position);
      segments.forEach((item) => {
        const width = `${Math.max(0, Math.min(100, (position - item.start) / (item.end - item.start) * 100))}%`;
        // Past and upcoming fills stay constant between ticks; only rewrite
        // the value that actually moved so playback does not restyle the track.
        if (item.fill.style.width !== width) item.fill.style.width = width;
        item.node.classList.toggle("is-current", item === current);
      });
      const title = current?.title || "";
      if (chapter.textContent !== title || chapter.title !== title) { chapter.textContent = title; chapter.title = title; }
      const clockText = `${time(position)} / ${time(duration)}`;
      const ariaText = `${clockText}${title ? ` · ${title}` : ""}`;
      if (clock.textContent !== clockText) clock.textContent = clockText;
      if (slider.getAttribute("aria-valuetext") !== ariaText) slider.setAttribute("aria-valuetext", ariaText);
    }
    const CHROME_HIDE_DELAY_MS = 3000;
    function activity() {
      hideDeadline = available() && !player.paused && !player.ended ? Date.now() + CHROME_HIDE_DELAY_MS : 0;
      showChrome();
    }
    function showChrome() {
      if (!chromeHidden) return;
      chromeHidden = false;
      container.classList.remove("controls-hidden");
    }
    function updateChrome() {
      const playing = available() && !player.paused && !player.ended;
      if (!playing) hideDeadline = 0;
      if (!playing || scrubbing || pointerOnControls || focusOnControls) { showChrome(); return; }
      if (!hideDeadline) return;
      const hidden = Date.now() >= hideDeadline;
      if (chromeHidden !== hidden) {
        chromeHidden = hidden;
        container.classList.toggle("controls-hidden", hidden);
      }
    }
    function sync() {
      const usable = available();
      controls.hidden = !usable;
      container.classList.toggle("has-player-controls", usable);
      const hosted = typeof storyboards === "function" ? storyboards() : null;
      if (hosted !== boardHosted) { boardHosted = hosted; adoptHostedStoryboard(hosted); }
      if (timelineDuration() !== duration) renderTrack();
      slider.disabled = !usable || !mediaDuration() || player.readyState < 1;
      slider.max = String(Math.max(0, mediaDuration()));
      const position = Math.max(0, Math.min(duration, Number(player.currentTime) || 0));
      if (!scrubbing) slider.value = String(position);
      updateProgress(scrubbing ? Number(slider.value) : position);
      play.disabled = mute.disabled = volume.disabled = speed.disabled = !usable;
      if (audio) audio.toggle.disabled = !usable;
      fullscreen.disabled = !usable || !(canFullscreen ? canFullscreen()
        : onFullscreen || container.requestFullscreen || container.webkitRequestFullscreen);
      const playing = !player.paused && !player.ended;
      const nextPlay = playing ? "pause" : "play";
      if (nextPlay !== playIcon) { play.replaceChildren(icon(nextPlay)); playIcon = nextPlay; }
      play.setAttribute("aria-label", playing ? "暫停" : "播放"); play.title = playing ? "暫停（空白鍵）" : "播放（空白鍵）";
      const silent = player.muted || player.volume === 0;
      const nextMute = silent ? "muted" : "volume";
      if (nextMute !== muteIcon) {
        mute.replaceChildren(icon(nextMute));
        audio?.toggle.replaceChildren(icon(nextMute));
        muteIcon = nextMute;
      }
      mute.setAttribute("aria-label", silent ? "取消靜音" : "靜音"); mute.title = silent ? "取消靜音（M）" : "靜音（M）";
      mute.setAttribute("aria-pressed", String(silent));
      volume.value = String(player.muted ? 0 : player.volume);
      speed.value = String(player.playbackRate);
      const full = document.fullscreenElement === container || document.webkitFullscreenElement === container;
      fullscreen.setAttribute("aria-label", full ? "離開全螢幕" : "全螢幕");
      fullscreen.title = full ? "離開全螢幕（F）" : "全螢幕（F）";
      if (!usable) { hidePreview(); scrubbing = false; audio?.close(); }
      updateChrome();
    }
    async function togglePlayback() {
      if (!available() || !canInteract()) return;
      try { if (player.paused || player.ended) await player.play(); else player.pause(); }
      catch (_) { onError("影片暫時無法播放，請稍後再試。"); }
      sync();
    }
    async function toggleFullscreen() {
      if (!available() || !canInteract()) return;
      try {
        if (onFullscreen) await onFullscreen();
        else if (document.fullscreenElement === container) await document.exitFullscreen();
        else if (document.webkitFullscreenElement === container) await document.webkitExitFullscreen!();
        else if (container.requestFullscreen) await container.requestFullscreen();
        else if (container.webkitRequestFullscreen) await container.webkitRequestFullscreen();
      } catch (_) { onError("無法開啟全螢幕，請繼續使用頁內播放器。"); }
      sync();
    }
    function hidePreview() {
      preview.hidden = true;
      previewSegment?.node.classList.toggle("is-previewed", false);
      previewSegment = undefined;
    }
    function showPreview(position: number, fraction: number) {
      const current = chapterAt(position);
      if (current !== previewSegment) {
        previewSegment?.node.classList.toggle("is-previewed", false);
        current?.node.classList.toggle("is-previewed", true);
        previewSegment = current;
      }
      if (current) current.hoverFill.style.width = `${(position - current.start) / (current.end - current.start) * 100}%`;
      const title = current?.title || "";
      if (titleLabel.textContent !== title) titleLabel.textContent = title;
      titleLabel.hidden = !title;
      const previewTime = time(position);
      if (timeLabel.textContent !== previewTime) timeLabel.textContent = previewTime;
      const cell = boardCell(position);
      preview.classList.toggle("has-frame", Boolean(cell));
      frame.hidden = !cell;
      if (cell) {
        const cols = cell.cols, row = Math.floor(cell.index / cols), col = cell.index % cols;
        frame.style.backgroundImage = `url("${boardSprite!.url}")`;
        frame.style.backgroundSize = `${cols * 100}% ${cell.rows * 100}%`;
        frame.style.backgroundPosition = `${cols > 1 ? col / (cols - 1) * 100 : 0}% ${cell.rows > 1 ? row / (cell.rows - 1) * 100 : 0}%`;
      }
      preview.hidden = false;
      const width = timeline.getBoundingClientRect().width;
      const half = Math.min(width, preview.getBoundingClientRect().width) / 2;
      preview.style.left = `${Math.max(half, Math.min(width - half, fraction * width))}px`;
    }
    function boardCell(position: number) {
      if (!boardSprite?.loaded || !board) return null;
      const frames = Math.floor(Number(board.frames) || 0);
      const cols = Math.floor(Number(board.cols) || 0);
      const rows = Math.floor(Number(board.rows) || 0);
      if (frames <= 0 || cols <= 0 || rows <= 0) return null;
      const total = Number(board.duration_ms) > 0 ? Number(board.duration_ms) / 1000 : duration;
      if (total <= 0) return null;
      const index = Math.max(0, Math.min(frames - 1, Math.floor(position / (total / frames))));
      return { index, cols, rows };
    }
    function scheduleBoardPoll(delay?: number) {
      clearTimeout(boardTimer); boardTimer = undefined;
      if (typeof fetchStoryboard !== "function" || !boardPollable() || boardAttempts >= 24) return;
      const seconds = Math.max(2, Math.min(300, Math.floor(Number(delay) || 2)));
      boardTimer = setTimeout(() => { void pollBoard(); }, seconds * 1000);
    }
    async function pollBoard() {
      if (!boardPollable()) return;
      boardAttempts += 1;
      let next: PlayerStoryboard | null;
      try {
        const payload = await fetchStoryboard!(board!.status_url);
        next = payload && typeof payload === "object"
          ? ((payload as { storyboard?: PlayerStoryboard }).storyboard || (payload as PlayerStoryboard))
          : null;
        if (!next || next.status_url !== board!.status_url) return;
      } catch (_) {
        scheduleBoardPoll(30);
        return;
      }
      if (next.state !== board!.state || next.url !== board!.url) adoptStoryboard(next);
      else scheduleBoardPoll(Number(next.retry_after) >= 0 ? next.retry_after : 5);
    }
    timeline.addEventListener("pointermove", (event) => {
      if (slider.disabled || (event.pointerType === "touch" && !scrubbing)) return;
      const rect = slider.getBoundingClientRect();
      if (!rect.width) return;
      const fraction = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
      showPreview(fraction * duration, fraction);
    });
    timeline.addEventListener("pointerleave", () => { if (!scrubbing) hidePreview(); });
    slider.addEventListener("input", () => {
      if (slider.disabled || !available() || !canInteract()) { scrubbing = false; sync(); return; }
      const position = Math.max(0, Math.min(mediaDuration(), Number(slider.value) || 0));
      scrubbing = true;
      activity();
      player.currentTime = position;
      updateProgress(position);
      showPreview(position, position / duration);
    });
    function finishScrubbing() { scrubbing = false; hidePreview(); activity(); sync(); }
    ["change", "blur", "pointercancel", "lostpointercapture"].forEach((event) => slider.addEventListener(event, finishScrubbing));
    volume.addEventListener("input", () => {
      if (volume.disabled || !canInteract()) return;
      player.volume = Math.max(0, Math.min(1, Number(volume.value) || 0)); player.muted = false; activity(); sync();
    });
    speed.addEventListener("change", () => {
      if (speed.disabled || !canInteract()) return;
      player.playbackRate = Math.max(0.25, Math.min(3, Number(speed.value) || 1)); activity(); sync();
    });
    player.addEventListener("click", togglePlayback);
    player.addEventListener("play", activity);
    player.addEventListener("seeking", activity);
    container.addEventListener("pointermove", activity);
    container.addEventListener("pointerdown", activity);
    container.addEventListener("pointerleave", (event) => {
      pointerOnControls = false;
      if (scrubbing || focusOnControls) return;
      // A mouse leaving a playing player hides the bar at once; touch pointers
      // "leave" on every release, so a tap just re-arms the idle fade instead.
      if (event.pointerType === "mouse") hideDeadline = Date.now();
      else activity();
      updateChrome();
    });
    controls.addEventListener("pointerenter", () => { pointerOnControls = true; activity(); });
    controls.addEventListener("pointerleave", () => { pointerOnControls = false; activity(); });
    controls.addEventListener("focusin", () => { focusOnControls = true; activity(); });
    controls.addEventListener("focusout", () => { focusOnControls = false; activity(); });
    ["loadedmetadata", "durationchange", "timeupdate", "play", "pause", "ended", "seeking", "seeked", "volumechange", "ratechange"]
      .forEach((event) => player.addEventListener(event, sync));
    ["loadstart", "emptied", "error"].forEach((event) => player.addEventListener(event, () => {
      scrubbing = false; hidePreview(); audio?.close(); sync();
    }));
    ["fullscreenchange", "webkitfullscreenchange"].forEach((event) => document.addEventListener(event, sync));
    sync();
    // Keep native controls in the markup as a fallback until setup succeeds.
    player.controls = false;
    return {
      sync, toggleFullscreen,
      setChapters(value: unknown) {
        const list = (Array.isArray(value) ? value : []).filter((item) => item && Number.isFinite(item.start_ms)
          && Number.isFinite(item.end_ms) && item.start_ms >= 0 && item.end_ms > item.start_ms)
          .map((item) => ({ start_ms: item.start_ms, end_ms: item.end_ms, title: String(item.title || "") }))
          .sort((a, b) => a.start_ms - b.start_ms);
        const next = JSON.stringify(list);
        if (next !== signature) { chapters = list; signature = next; renderTrack(); }
        sync();
      },
    };
  }
  window.VidoraPlayerControls = { create };
})();
