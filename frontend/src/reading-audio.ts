export const CLOUD_READING_VOICES = { openai: "OpenAI", elevenlabs: "ElevenLabs", gemini: "Gemini" } as const;

export type CloudReadingVoice = keyof typeof CLOUD_READING_VOICES;

export function isCloudReadingVoice(value: string): value is CloudReadingVoice {
  return value === "openai" || value === "elevenlabs" || value === "gemini";
}

export interface CloudVoiceOption {
  id: string;
  name: string;
}

export async function loadReadingVoices(videoId: string, provider: CloudReadingVoice, signal: AbortSignal) {
  const response = await fetch(`/api/videos/${encodeURIComponent(videoId)}/reading/voices?provider=${provider}`, {
    credentials: "same-origin",
    cache: "no-store",
    redirect: "error",
    headers: { Accept: "application/json" },
    signal,
  });
  if (!response.ok) throw new Error("無法載入音色清單。");
  const data: unknown = await response.json();
  if (!data || typeof data !== "object" || !("voices" in data) || !Array.isArray(data.voices)) {
    throw new Error("音色清單格式不正確。");
  }
  const voices = data.voices.filter((voice: unknown): voice is CloudVoiceOption =>
    Boolean(voice && typeof voice === "object" &&
      "id" in voice && typeof voice.id === "string" && voice.id &&
      "name" in voice && typeof voice.name === "string" && voice.name));
  const notice = "notice" in data && typeof data.notice === "string" ? data.notice : "";
  const defaultVoiceId = "default_voice_id" in data && typeof data.default_voice_id === "string"
    ? data.default_voice_id
    : "";
  return { voices, notice, defaultVoiceId };
}

export const READING_VOICE_SETTINGS_CHANGED = "vidora-reading-voice-settings-changed";
export const ELEVENLABS_VOICE_LOAD_ERROR = "無法載入音色，請重新選擇朗讀服務後再試。";

export function availableReadingVoice(voices: CloudVoiceOption[], voiceId: string): string {
  return voices.some(({ id }) => id === voiceId) ? voiceId : "";
}

export function elevenLabsDefaultLabel(voices: CloudVoiceOption[], defaultVoiceId: string): string {
  const name = voices.find(({ id }) => id === defaultVoiceId)?.name;
  return name ? `預設音色（${name}）` : "選擇音色";
}

export async function readingResponseError(response: Response, fallback: string): Promise<string> {
  const data: unknown = await response.json().catch(() => null);
  if (!data || typeof data !== "object") return fallback;
  const message = "error" in data && typeof data.error === "string" ? data.error : fallback;
  const nextStep = "next_step" in data && typeof data.next_step === "string" ? data.next_step : "";
  const eventId = "event_id" in data && typeof data.event_id === "string" ? data.event_id : "";
  const errorId = "error_id" in data && typeof data.error_id === "string" ? data.error_id : "";
  const reference = eventId || errorId;
  return message + (nextStep ? ` ${nextStep}` : "") + (reference ? `（事件編號 ${reference}）` : "");
}

export const READING_VOICE_LOAD_ERROR = "無法載入音色清單，可先使用預設音色。";

type CloudReadingState = "idle" | "loading" | "speaking" | "paused" | "ready" | "waiting" | "retry" | "error";

export function readingAudioActive(state: CloudReadingState): boolean {
  return state !== "idle" && state !== "error";
}

export function readingAudioBusy(state: CloudReadingState): boolean {
  return state === "loading" || state === "waiting";
}

export function readingAudioLabel(state: CloudReadingState): string {
  switch (state) {
    case "speaking": return "暫停";
    case "paused": return "繼續朗讀";
    case "ready": return "播放朗讀";
    case "loading": return "處理中…";
    case "waiting": return "等待重試";
    case "retry": return "重試目前段落";
    default: return "開始朗讀";
  }
}

export interface CloudReadingStatus {
  state: CloudReadingState;
  message: string;
}

export interface ReadingAudioTarget {
  videoId: string;
  kind: string;
  provider: CloudReadingVoice;
  voice?: string;
  revision: string;
  generationId?: string;
}

interface ReadingPlayback {
  target: ReadingAudioTarget;
  controller?: AbortController;
  rate: number;
  part: number;
  resolvedVoice?: string;
  /** Logical-action id shared by every part and retry of this playback, so
   * the admin log groups them under one request. */
  requestId: string;
}

/** One browser-side failure kind the event endpoint accepts. */
type ReadingClientEventKind = "network_error" | "timeout" | "decode_error" | "playback_error" | "load_error";

export function newReadingRequestId(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
  return `reading-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;
}

/** Plays one private reading document in order, fetching a part only when needed. */
export function createReadingAudio(onStatus: (status: CloudReadingStatus) => void) {
  let audio: HTMLAudioElement | undefined;
  let objectURL: string | undefined;
  let playback: ReadingPlayback | undefined;
  /** The one client-failure annotation still in flight, bound to the exact
   * failure (playback + message) it belongs to — never just "the latest
   * playback", so a late answer cannot be pasted onto a newer failure. */
  let pendingAnnotation: { active: ReadingPlayback; message: string } | undefined;
  let retryTimer: ReturnType<typeof setTimeout> | undefined;
  let state: CloudReadingState = "idle";
  let lastMessage = "";

  function report(next: CloudReadingState, message = ""): void {
    state = next;
    lastMessage = message;
    onStatus({ state, message });
  }

  function clearAudio(): void {
    if (!audio || !objectURL) return;
    audio.onended = null;
    audio.onerror = null;
    audio.pause();
    audio.removeAttribute("src");
    audio.load();
    URL.revokeObjectURL(objectURL);
    objectURL = undefined;
  }

  function stop(): void {
    playback?.controller?.abort();
    playback = undefined;
    // A replaced or stopped playback takes its pending annotation with
    // it: the event code belongs to a failure that is no longer visible.
    pendingAnnotation = undefined;
    clearTimeout(retryTimer);
    retryTimer = undefined;
    clearAudio();
    report("idle");
  }

  function fail(message: string): void {
    stop();
    report("error", message);
  }

  /**
   * Reports one browser-side failure to the event endpoint and, once the
   * server answers, annotates the still-visible status with the event code
   * the listener can quote to an administrator. The report is retried once;
   * if it never lands, the annotation says so instead of inventing a code.
   * Pause, stop, page changes and autoplay blocks never reach this path.
   */
  function reportClientFailure(active: ReadingPlayback, kind: ReadingClientEventKind, message: string): void {
    // fail() clears `playback`, so the annotation keys off this record
    // instead; callers therefore show the failure first (fail/offerRetry)
    // and call this second, so the stop() inside fail() cannot invalidate
    // the annotation being created. The annotation is bound to the
    // specific failure — this playback and this message — because neither
    // guard alone is enough: stop()/start()
    // invalidate it when playback is replaced, and the message check
    // below keeps it from landing on a different failure of the same or a
    // newer playback (a server synthesis error never passes through
    // here, so without the binding a late answer would overwrite that
    // error's own message and event code with this older failure's).
    const annotation = { active, message };
    pendingAnnotation = annotation;
    void sendClientEvent(active, kind).then((note) => {
      if (pendingAnnotation !== annotation || !note) return;
      if (state !== "error" && state !== "retry" && state !== "waiting") return;
      if (!lastMessage.startsWith(message)) return;
      report(state, `${message}${note}`);
    });
  }

  async function sendClientEvent(active: ReadingPlayback, kind: ReadingClientEventKind): Promise<string> {
    const body = JSON.stringify({
      kind,
      event_key: `${active.requestId}-${active.part}-${kind}`,
      request_id: active.requestId,
      provider: active.target.provider,
    });
    for (let attempt = 0; attempt < 2; attempt++) {
      const controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), 8_000);
      try {
        const response = await fetch(`/api/videos/${encodeURIComponent(active.target.videoId)}/reading/client-events`, {
          method: "POST",
          credentials: "same-origin",
          cache: "no-store",
          redirect: "error",
          headers: { "Content-Type": "application/json", Accept: "application/json" },
          body,
          signal: controller.signal,
        });
        if (response.ok) {
          const data: unknown = await response.json().catch(() => null);
          const code = data && typeof data === "object" && "event_id" in data && typeof data.event_id === "string"
            ? data.event_id
            : "";
          return code ? `（事件編號 ${code}）` : "";
        }
        if (response.status < 500) return ""; // refused (e.g. throttled): claim nothing
      } catch {
        // fall through to the single retry
      } finally {
        clearTimeout(timer);
      }
    }
    return "（事件回報未送達）";
  }

  function offerRetry(active: ReadingPlayback, message: string, delay = 0): void {
    clearAudio();
    if (delay > 0) {
      report("waiting", `${message} ${delay} 秒後可接續朗讀。`);
      retryTimer = setTimeout(() => {
        retryTimer = undefined;
        if (playback === active) report("retry", message);
      }, delay * 1_000);
    } else {
      report("retry", message);
    }
  }

  async function play(active: ReadingPlayback): Promise<void> {
    const source = objectURL;
    if (!audio || !source || playback !== active) return;
    report("loading", "準備播放…");
    try {
      await audio.play();
      if (playback === active && objectURL === source) report("speaking", "正在朗讀。");
    } catch (cause) {
      if (playback !== active || objectURL !== source) return;
      if (cause instanceof DOMException && cause.name === "NotAllowedError") {
        // An autoplay block is the browser asking for a gesture, not a
        // failure: it is never reported as one.
        report("ready", "語音已就緒，請按播放朗讀。");
      } else {
        offerRetry(active, "音訊無法播放，請重試。");
        reportClientFailure(active, "playback_error", "音訊無法播放，請重試。");
      }
    }
  }

  async function loadPart(active: ReadingPlayback, part: number): Promise<void> {
    const { target, rate } = active;
    const controller = active.controller = new AbortController();
    active.part = part;
    report("loading", target.generationId ? "正在載入已存語音…" : "正在生成語音…");
    clearAudio();
    let timedOut = false;
    const timer = setTimeout(() => {
      timedOut = true;
      controller.abort();
    }, 70_000);
    try {
      const endpoint = "/api/videos/" + encodeURIComponent(target.videoId) + "/reading/speech";
      const saved = target.generationId ? endpoint + "/generations/" + encodeURIComponent(target.generationId) : undefined;
      const response = await fetch(saved ? saved + "/parts/" + part : endpoint, {
        method: saved ? "GET" : "POST",
        credentials: "same-origin",
        cache: "no-store",
        redirect: "error",
        headers: saved
          ? { "X-Reading-Request-Id": active.requestId, Accept: "audio/mpeg, application/json" }
          : { "Content-Type": "application/json", Accept: "audio/mpeg, application/json" },
        body: saved ? undefined : JSON.stringify({
          kind: target.kind, provider: target.provider, voice: target.voice || active.resolvedVoice,
          revision: target.revision, part, request_id: active.requestId,
        }),
        signal: controller.signal,
      });
      if (!response.ok) {
        if (saved && response.status === 409) {
          const progress = await fetch(saved, {
            credentials: "same-origin", cache: "no-store", redirect: "error", signal: controller.signal,
          });
          const current: unknown = progress.ok ? await progress.json() : null;
          if (playback !== active) return;
          if (current && typeof current === "object" && "status" in current && current.status === "generating") {
            report("waiting", "正在等待下一段語音…");
            retryTimer = setTimeout(() => {
              retryTimer = undefined;
              if (playback === active) void loadPart(active, part);
            }, 1500);
            return;
          }
        }
        const message = await readingResponseError(response, "語音生成失敗，請稍後再試。");
        if (playback !== active) return;
        if (response.status === 429 || response.status >= 500) {
          const seconds = Number(response.headers.get("Retry-After"));
          const delay = Number.isSafeInteger(seconds) && seconds > 0 ? Math.min(seconds, 86_400) : 0;
          offerRetry(active, message, delay);
        } else {
          fail(message);
        }
        return;
      }
      const total = Number(response.headers.get("X-Reading-Speech-Parts"));
      if (!Number.isSafeInteger(total) || total <= part ||
          response.headers.get("Content-Type")?.split(";")[0] !== "audio/mpeg") {
        if (playback === active) {
          fail("伺服器回傳的音訊格式不正確。");
          reportClientFailure(active, "decode_error", "伺服器回傳的音訊格式不正確。");
        }
        return;
      }
      const blob = await response.blob();
      clearTimeout(timer);
      if (playback !== active) return;
      controller.signal.throwIfAborted();
      if (!blob.size) {
        fail("伺服器回傳的音訊為空。");
        reportClientFailure(active, "decode_error", "伺服器回傳的音訊為空。");
        return;
      }
      if (target.provider === "elevenlabs" && !target.voice && !active.resolvedVoice) {
        // The server resolves the current default at the start. Subsequent
        // parts and retries keep that voice even if the account default changes.
        const voiceId = response.headers.get("X-Reading-Voice-Id");
        if (voiceId && /^[A-Za-z0-9_-]{1,80}$/.test(voiceId)) active.resolvedVoice = voiceId;
      }
      const player = audio ??= new Audio();
      objectURL = URL.createObjectURL(blob);
      player.src = objectURL;
      player.playbackRate = rate;
      player.onended = () => {
        if (playback !== active || !player.ended) return;
        if (part + 1 < total) void loadPart(active, part + 1);
        else stop();
      };
      player.onerror = () => {
        if (playback === active && player.error) {
          offerRetry(active, "音訊無法播放，請重試。");
          reportClientFailure(active, "playback_error", "音訊無法播放，請重試。");
        }
      };
      await play(active);
    } catch {
      if (playback === active) {
        const message = timedOut ? "語音生成逾時，請稍後再試。" : "無法載入語音，請檢查網路後再試。";
        offerRetry(active, message);
        reportClientFailure(active, timedOut ? "timeout" : "network_error", message);
      }
    } finally {
      clearTimeout(timer);
    }
  }

  function start(target: ReadingAudioTarget, rate = 1, requestId = newReadingRequestId()): void {
    stop();
    const active: ReadingPlayback = { target, rate, part: 0, requestId };
    playback = active;
    void loadPart(active, 0);
  }

  function pause(): void {
    if (state !== "speaking" || !audio) return;
    audio.pause();
    report("paused", "朗讀已暫停。");
  }

  function resume(): void {
    if (!playback) return;
    if (state === "retry") void loadPart(playback, playback.part);
    else if (state === "paused" || state === "ready") void play(playback);
  }

  return { start, pause, resume, stop };
}
