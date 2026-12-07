import { newReadingRequestId, readingResponseError, type CloudReadingVoice, type ReadingAudioTarget } from "./reading-audio";

export interface SavedReadingTarget {
  videoId: string;
  kind: string;
  revision: string;
  provider?: CloudReadingVoice;
  voice?: string;
}

type SavedSpeechStatus = "not_generated" | "generating" | "completed" | "partial" | "failed" | "needs_update" | "needs_repair";

export interface SavedSpeechVersion {
  id: string;
  status: SavedSpeechStatus;
  revision: string;
  provider: CloudReadingVoice;
  voice: string;
  voice_label: string;
  completed_at: string;
  ready_parts: number;
  total_parts: number;
  first_part_ready: boolean;
  current: boolean;
  problem?: string;
  event_code?: string;
  retry_requires_confirmation: boolean;
}

interface SavedSpeechLookup {
  status: SavedSpeechStatus;
  revision: string;
  can_generate: boolean;
  active: SavedSpeechVersion | null;
  candidate: SavedSpeechVersion | null;
}

export interface SavedSpeechState {
  lookup?: SavedSpeechLookup;
  busy: boolean;
  error: string;
  provider?: CloudReadingVoice;
}

interface SavedSpeechAction {
  kind: "play" | "start" | "replace" | "retry" | "clear" | "refresh";
  label: string;
  version?: SavedSpeechVersion;
}

const progressLabels: Record<SavedSpeechStatus, string> = {
  not_generated: "尚未生成朗讀音檔",
  generating: "背景生成中",
  completed: "已有朗讀音檔",
  partial: "部分完成",
  failed: "生成失敗",
  needs_update: "音檔版本需更新",
  needs_repair: "已存音檔需修復",
};

const speechProblems: Record<string, string> = {
  saved_audio_damaged: "已存音檔遺失或校驗失敗。",
  storage_failed: "暫時無法保存或讀取音檔。",
  provider_unavailable: "伺服器目前無法使用選定的朗讀服務。",
  timeout: "供應商可能已受理，重試可能再次計費。",
  network_error: "供應商可能已受理，重試可能再次計費。",
  invalid_audio: "供應商回傳的音訊無法使用。",
};

export function savedSpeechPresentation(state: SavedSpeechState) {
  const { lookup } = state;
  const actions: SavedSpeechAction[] = [];
  if (!lookup) {
    if (state.error) actions.push({ kind: "refresh", label: "重新查詢" });
    return { message: state.error || "正在查詢朗讀音檔…", actions };
  }
  const { active, candidate } = lookup;
  const currentCandidate = candidate?.current ? candidate : null;
  const displayed = currentCandidate || active || candidate;
  const prefix = active?.first_part_ready && currentCandidate ? "已有朗讀音檔。" : "";
  const timestamp = active?.completed_at && new Date(active.completed_at);
  const recordedAt = timestamp && Number.isFinite(timestamp.valueOf()) ? timestamp.toLocaleString("zh-TW") : "";
  const summary = displayed
    ? [progressLabels[lookup.status], displayed.voice_label || displayed.voice, `${displayed.ready_parts}／${displayed.total_parts} 段`]
    : [progressLabels[lookup.status]];
  if (recordedAt) summary.push(`上次完成 ${recordedAt}`);
  let message = prefix + summary.join(" · ");
  if (displayed?.problem) message += `。${speechProblems[displayed.problem] ?? "目前無法完成此段。"}`;
  if (displayed?.event_code) message += `（事件編號 ${displayed.event_code}）`;
  if (state.error) message += ` ${state.error}`;
  if (active?.first_part_ready && active.ready_parts === active.total_parts) {
    actions.push({ kind: "play", label: active.current && !currentCandidate ? "播放已存語音" : "播放上一版", version: active });
  }
  if (currentCandidate?.first_part_ready) {
    actions.push({ kind: "play", label: active ? "播放新版已完成段落" : "播放已完成段落", version: currentCandidate });
  }
  const unfinished = currentCandidate || (active?.current && active.ready_parts < active.total_parts ? active : null);
  if (unfinished && ["partial", "failed", "needs_repair"].includes(unfinished.status)) {
    actions.push({
      kind: "retry",
      label: unfinished.status === "needs_repair" ? "修復音檔" : "續做",
      version: unfinished,
    });
  }
  if (lookup.can_generate && (!currentCandidate || currentCandidate.status === "needs_update")) {
    actions.push(active || candidate
      ? { kind: "replace", label: "重新生成語音" }
      : { kind: "start", label: "生成朗讀語音" });
  }
  if (active || candidate) actions.push({ kind: "clear", label: "清除音檔" });
  if (!displayed && !state.provider) message += "。選擇朗讀服務即可生成。";
  return { message, actions };
}

function endpoint(target: SavedReadingTarget): string {
  return `/api/videos/${encodeURIComponent(target.videoId)}/reading/speech/generations`;
}

function lookupQuery(target: SavedReadingTarget): string {
  const query = new URLSearchParams({ kind: target.kind });
  if (target.provider) query.set("provider", target.provider);
  if (target.voice) query.set("voice", target.voice);
  return query.toString();
}

/** A controller per open reading surface. Saved playback only reads files. */
export function createSavedSpeechSession(
  onChange: (state: SavedSpeechState) => void,
  onPlay: (target: ReadingAudioTarget, requestId: string) => void,
) {
  let scope: { target: SavedReadingTarget; controller: AbortController } | undefined;
  let state: SavedSpeechState = { busy: false, error: "" };
  let timer: ReturnType<typeof setTimeout> | undefined;
  let ticket = 0;
  let autoPlay: { id: string; requestId: string } | undefined;

  async function read<T>(url: string, signal: AbortSignal, method = "GET", body?: object): Promise<T> {
    const response = await fetch(url, {
      method,
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
      headers: body ? { Accept: "application/json", "Content-Type": "application/json" } : { Accept: "application/json" },
      body: body ? JSON.stringify(body) : undefined,
      signal,
    });
    if (!response.ok) throw new Error(await readingResponseError(response, "無法取得朗讀音檔資訊，請再試一次。"));
    return response.status === 204 ? undefined as T : await response.json() as T;
  }

  function publish(next: SavedSpeechState): void {
    state = next;
    onChange(state);
  }

  function startPlayback(version: SavedSpeechVersion, requestId: string): void {
    if (!scope) return;
    onPlay({ ...scope.target, revision: version.revision, provider: version.provider, voice: version.voice, generationId: version.id }, requestId);
  }

  async function refresh(): Promise<void> {
    const current = scope;
    if (!current || state.busy) return;
    const sequence = ++ticket;
    clearTimeout(timer);
    const { target, controller } = current;
    try {
      const lookup = await read<SavedSpeechLookup>(`${endpoint(target)}?${lookupQuery(target)}`, controller.signal);
      if (scope !== current || sequence !== ticket) return;
      if (target.revision && target.revision !== lookup.revision) lookup.can_generate = false;
      publish({ ...state, lookup, error: "", provider: target.provider });
      if (autoPlay) {
        const version = [lookup.active, lookup.candidate].find((item) => item?.id === autoPlay?.id);
        if (version?.first_part_ready) {
          const { requestId } = autoPlay;
          autoPlay = undefined;
          startPlayback(version, requestId);
        }
      }
      if (lookup.candidate?.status === "generating" || lookup.active?.status === "generating") {
        timer = setTimeout(() => void refresh(), 1_500);
      }
    } catch (cause) {
      if (scope === current && sequence === ticket) {
        publish({ ...state, error: cause instanceof Error ? cause.message : "無法查詢朗讀音檔。" });
      }
    }
  }

  function setTarget(target: SavedReadingTarget | undefined): void {
    if (JSON.stringify(scope?.target) === JSON.stringify(target)) return;
    scope?.controller.abort();
    clearTimeout(timer);
    autoPlay = undefined;
    scope = target ? { target, controller: new AbortController() } : undefined;
    publish({ busy: false, error: "", provider: target?.provider });
    void refresh();
  }

  async function dispatch(action: SavedSpeechAction): Promise<void> {
    if (!scope || state.busy) return;
    if (action.kind === "refresh") {
      await refresh();
      return;
    }
    if (action.kind === "play" && action.version) {
      autoPlay = undefined;
      startPlayback(action.version, newReadingRequestId());
      return;
    }
    const current = scope;
    const { target, controller } = current;
    const id = newReadingRequestId();
    if (action.kind === "replace" && !window.confirm("重新生成會再次送出全文，可能增加語音用量。確定繼續嗎？")) return;
    if (action.kind === "retry" && action.version?.retry_requires_confirmation &&
        !window.confirm("重試可能重新呼叫語音服務並增加用量。確定繼續嗎？")) return;
    if (action.kind === "clear" && !window.confirm("確定清除這份文件的已存朗讀音檔？")) return;
    clearTimeout(timer);
    const sequence = ++ticket;
    publish({ ...state, busy: true, error: "" });
    try {
      const route = endpoint(target);
      if (action.kind === "clear") {
        await read<undefined>(`${route}?${lookupQuery(target)}`, controller.signal, "DELETE");
        autoPlay = undefined;
      } else if (action.kind === "retry" && action.version) {
        await read<SavedSpeechVersion>(`${route}/${encodeURIComponent(action.version.id)}/retry`, controller.signal, "POST", {
          request_id: id, confirmed: action.version.retry_requires_confirmation,
        });
      } else if (action.kind === "start" || action.kind === "replace") {
        const version = await read<SavedSpeechVersion>(route, controller.signal, "POST", {
          kind: target.kind, provider: target.provider, voice: target.voice,
          revision: state.lookup?.revision, request_id: id,
          mode: action.kind === "replace" ? "regenerate" : "reuse",
          expected_generation_id: state.lookup?.active?.id ?? state.lookup?.candidate?.id,
          confirmed: action.kind === "replace",
        });
        if (scope === current && sequence === ticket && action.kind === "start") autoPlay = { id: version.id, requestId: id };
      }
    } catch (cause) {
      if (scope === current && sequence === ticket) {
        publish({ ...state, busy: false, error: cause instanceof Error ? cause.message : "朗讀操作失敗。" });
      }
      return;
    }
    if (scope !== current || sequence !== ticket) return;
    publish({ ...state, busy: false });
    await refresh();
  }

  return { setTarget, refresh, dispatch, cancelAutoplay: () => { autoPlay = undefined; } };
}
