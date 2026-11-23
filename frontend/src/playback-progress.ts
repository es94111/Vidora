interface PlaybackProgressTarget {
  videoId: string;
  mediaKey: string;
}

type PlaybackProgressResult = "saved" | "retry" | "stop";
type SavePlaybackPosition = (target: PlaybackProgressTarget, positionMs: number) => Promise<PlaybackProgressResult>;

interface PlaybackProgressWriter {
  save: SavePlaybackPosition;
  waitFor(videoId: string): Promise<void> | undefined;
}

interface PlaybackProgressTracker {
  setTarget(target: PlaybackProgressTarget | null): void;
  loading(): void;
  ready(): void;
  flush(): void;
  destroy(): void;
}

interface Window {
  VidoraPlaybackProgress: {
    createWriter(onSaved: (target: PlaybackProgressTarget, positionMs: number) => void): PlaybackProgressWriter;
    track(player: HTMLVideoElement, save: SavePlaybackPosition): PlaybackProgressTracker;
  };
}

(() => {
  const checkpointMs = 5000;

  // Keep at most one write in flight for each file, including on page exit.
  // Coalesce a pending checkpoint to the most recent position, even after a
  // backward seek. A write already dispatched can survive page exit via fetch keepalive.
  function createWriter(onSaved: (target: PlaybackProgressTarget, positionMs: number) => void): PlaybackProgressWriter {
    interface Write {
      target: PlaybackProgressTarget;
      latestMs: number;
      done: Promise<PlaybackProgressResult>;
    }
    const writes = new Map<string, Write>();

    async function send(target: PlaybackProgressTarget, positionMs: number): Promise<PlaybackProgressResult> {
      const controller = new AbortController();
      const timeout = setTimeout(() => controller.abort(), checkpointMs);
      try {
        const response = await fetch(`/api/videos/${encodeURIComponent(target.videoId)}`, {
          method: "PUT",
          credentials: "same-origin",
          redirect: "error",
          keepalive: true,
          signal: controller.signal,
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ last_played_ms: positionMs, playback_media_key: target.mediaKey }),
        });
        if (response.ok) return "saved";
        if (response.status === 408 || response.status === 429 || response.status >= 500) return "retry";
        return "stop";
      } catch {
        return "retry";
      } finally {
        clearTimeout(timeout);
      }
    }

    async function writeLatest(key: string, write: Write): Promise<PlaybackProgressResult> {
      try {
        for (;;) {
          const position = write.latestMs;
          const result = await send(write.target, position);
          if (result === "saved") onSaved(write.target, position);
          if (result === "stop" || write.latestMs === position) return result;
        }
      } finally {
        writes.delete(key);
      }
    }

    return {
      save(target, positionMs) {
        const key = JSON.stringify([target.videoId, target.mediaKey]);
        const writing = writes.get(key);
        if (writing) {
          writing.latestMs = positionMs;
          return writing.done;
        }
        const write: Write = { target, latestMs: positionMs, done: Promise.resolve("retry") };
        writes.set(key, write);
        write.done = writeLatest(key, write);
        return write.done;
      },
      waitFor(videoId) {
        const pending = [...writes.values()].filter((write) => write.target.videoId === videoId).map((write) => write.done);
        if (pending.length) return Promise.all(pending).then(() => undefined);
      },
    };
  }

  function track(player: HTMLVideoElement, save: SavePlaybackPosition): PlaybackProgressTracker {
    interface Session {
      target: PlaybackProgressTarget;
      observedMs: number | null;
      positionMs: number | null;
      offeredMs: number | null;
      playing: boolean;
      retry: boolean;
      disabled: boolean;
    }
    let session: Session | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;

    function currentPosition(): number | null {
      if (player.readyState < 1 || player.seeking || !Number.isFinite(player.currentTime)) return null;
      return Math.max(0, Math.round(player.currentTime * 1000));
    }

    function observe(position: number | null): void {
      if (!session || session.observedMs === null || position === null || position === session.observedMs) return;
      session.observedMs = position;
      session.positionMs = position;
    }

    function schedule(): void {
      if (timer === undefined) timer = setTimeout(flush, checkpointMs);
    }

    function flush(): void {
      clearTimeout(timer);
      timer = undefined;
      if (session?.playing) observe(currentPosition());
      const captured = session;
      const position = captured?.positionMs;
      if (!captured || captured.disabled || position == null || (captured.offeredMs === position && !captured.retry)) return;
      captured.offeredMs = position;
      captured.retry = false;
      void save(captured.target, position).then((result) => {
        if (captured !== session || captured.offeredMs !== position) return;
        captured.disabled = result === "stop";
        captured.retry = result === "retry";
        if (captured.retry) schedule();
      });
    }

    function onTime(): void {
      if (!session || player.paused || session.observedMs === null) return;
      session.playing = true;
      observe(currentPosition());
      if (session.positionMs !== session.offeredMs) schedule();
    }

    function onPlaying(): void {
      if (session && session.observedMs !== null) session.playing = true;
    }

    function onPause(): void {
      flush();
      if (session) session.playing = false;
    }

    function onSeeked(): void {
      observe(currentPosition());
      flush();
    }

    function onEnded(): void {
      observe(Number.isFinite(player.duration) && player.duration > 0
        ? Math.round(player.duration * 1000)
        : currentPosition());
      if (session) session.playing = false;
      flush();
    }

    function onEmptied(): void {
      if (session) {
        session.observedMs = null;
        session.playing = false;
      }
    }

    const onVisibility = (): void => { if (document.visibilityState === "hidden") flush(); };
    const mediaEvents = {
      playing: onPlaying, timeupdate: onTime, pause: onPause, seeked: onSeeked, ended: onEnded, emptied: onEmptied,
    };
    for (const [event, listener] of Object.entries(mediaEvents)) player.addEventListener(event, listener);
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener("pagehide", flush);

    return {
      setTarget(target) {
        if (target?.videoId === session?.target.videoId && target?.mediaKey === session?.target.mediaKey) return;
        flush();
        session = target ? {
          target, observedMs: null, positionMs: null, offeredMs: null, playing: false, retry: false, disabled: false,
        } : null;
      },
      loading() {
        flush();
        onEmptied();
      },
      ready() {
        if (session && player.readyState >= 1 && Number.isFinite(player.currentTime)) {
          // currentTime already reflects the restore seek even while seeking.
          session.observedMs = Math.max(0, Math.round(player.currentTime * 1000));
        }
      },
      flush,
      destroy() {
        flush();
        session = null;
        for (const [event, listener] of Object.entries(mediaEvents)) player.removeEventListener(event, listener);
        document.removeEventListener("visibilitychange", onVisibility);
        window.removeEventListener("pagehide", flush);
      },
    };
  }

  window.VidoraPlaybackProgress = { createWriter, track };
})();
