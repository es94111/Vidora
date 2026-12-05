import { computed, onBeforeUnmount, onMounted, ref, watch, type Ref } from "vue";
import { parseReadingBlocks, type InlineNode } from "./readingMarkdown";

export const READING_SPEECH_RATES = [0.75, 1, 1.25, 1.5, 2] as const;
export const MAX_SPEECH_CHUNK_LENGTH = 1800;

export type ReadingSpeechState = "idle" | "speaking" | "paused" | "error";

function inlineText(nodes: readonly InlineNode[]): string {
  return nodes.map((node) => node.text).join("");
}

/** Extract only the text represented by the active reading document's rendered blocks. */
export function readingSpeechText(body: string, markdown: boolean): string {
  if (!markdown) {
    return body.replace(/^\[\d{2,}:\d{2}:\d{2}\.\d{3}\][ \t]+/gm, "")
      .split(/\r\n?|\n/).filter((line) => line.trim() !== "（尚未翻譯）").join("\n").trim();
  }
  return parseReadingBlocks(body, markdown).map((block) => {
    switch (block.kind) {
      case "heading":
      case "quote":
      case "paragraph":
        return inlineText(block.inline);
      case "code":
        return block.body;
      case "list":
        return block.items.map(inlineText).join("\n");
      case "rule":
        return "";
    }
  }).filter(Boolean).join("\n").trim();
}

/** Keep each utterance below browser/OS limits without splitting surrogate pairs. */
export function chunkReadingSpeech(text: string, maxLength = MAX_SPEECH_CHUNK_LENGTH): string[] {
  const normalized = text.replace(/\s+/g, " ").trim();
  if (!normalized) return [];

  const remaining = Array.from(normalized);
  const chunks: string[] = [];
  const limit = Math.max(1, Math.floor(maxLength));
  const preferredBreak = /[。！？!?；;，,、\s]/;

  while (remaining.length > limit) {
    const window = remaining.slice(0, limit);
    let breakAt = -1;
    for (let index = window.length - 1; index >= Math.floor(limit * 0.6); index -= 1) {
      if (preferredBreak.test(window[index])) {
        breakAt = index + 1;
        break;
      }
    }
    if (breakAt <= 0) breakAt = limit;

    const chunk = remaining.slice(0, breakAt).join("").trim();
    if (chunk) chunks.push(chunk);
    remaining.splice(0, breakAt);
    while (remaining[0] === " ") remaining.shift();
  }

  const last = remaining.join("").trim();
  if (last) chunks.push(last);
  return chunks;
}

function browserSpeechLanguage(): string {
  if (typeof navigator === "undefined") return "en-US";
  return navigator.language || "en-US";
}

/** Map common scripts and the translated reading kinds to a voice-selection hint. */
export function readingSpeechLanguage(kind: string, text: string, fallback = browserSpeechLanguage()): string {
  if (kind.endsWith("_zh") || kind === "transcript_bilingual") return "zh-TW";
  if (/[\u3040-\u30ff]/u.test(text)) return "ja-JP";
  if (/[\uac00-\ud7af]/u.test(text)) return "ko-KR";
  if (/[\u3400-\u9fff]/u.test(text)) return "zh-TW";

  // The workspace chrome is traditionally zh-Hant; it is not a useful hint
  // for an original-language document, so use English as a safe default there.
  const language = fallback.trim();
  return language && !/^(zh|ja|ko)(-|$)/i.test(language) ? language : "en-US";
}

function languageTag(value: string): string {
  return value.replace(/_/g, "-").toLowerCase();
}

// Apple novelty, legacy, and Eloquence voices can precede regular voices (for example, Albert before Samantha).
const FALLBACK_VOICE_NAMES = [
  "Albert", "Bad News", "Bahh", "Bells", "Boing", "Bubbles", "Cellos", "Good News", "Jester", "Organ",
  "Superstar", "Trinoids", "Whisper", "Wobble", "Zarvox", "Fred", "Junior", "Kathy", "Ralph", "Eddy",
  "Flo", "Grandma", "Grandpa", "Reed", "Rocko", "Sandy", "Shelley",
] as const;

function isFallbackVoice(voice: SpeechSynthesisVoice): boolean {
  return FALLBACK_VOICE_NAMES.some((name) => voice.name === name || voice.name.startsWith(`${name} (`));
}

function preferredVoice(tier: readonly SpeechSynthesisVoice[]): SpeechSynthesisVoice | null {
  return tier.find((voice) => voice.default === true)
    ?? tier.find((voice) => !isFallbackVoice(voice))
    ?? tier[0]
    ?? null;
}

/** Choose the best available browser voice from the first matching language tier. */
export function readingSpeechVoice(
  voices: readonly SpeechSynthesisVoice[],
  language: string,
): SpeechSynthesisVoice | null {
  const wanted = languageTag(language);
  const exact = voices.filter((voice) => languageTag(voice.lang) === wanted);
  if (exact.length) return preferredVoice(exact);

  const baseLanguage = wanted.split("-")[0];
  const sameLanguage = voices.filter((voice) => languageTag(voice.lang).split("-")[0] === baseLanguage);
  if (baseLanguage === "zh") {
    const traditional = sameLanguage.filter((voice) => /(?:^|-)tw(?:-|$)|hant/i.test(voice.lang));
    if (traditional.length) return preferredVoice(traditional);
  }
  return preferredVoice(sameLanguage);
}

interface SpeechRuntime {
  synthesis: SpeechSynthesis;
  Utterance: typeof SpeechSynthesisUtterance;
}

function resolveSpeechRuntime(): SpeechRuntime | null {
  if (typeof window === "undefined") return null;
  const synthesis = window.speechSynthesis;
  const Utterance = window.SpeechSynthesisUtterance;
  if (!synthesis || typeof synthesis.speak !== "function" || typeof synthesis.cancel !== "function"
    || typeof Utterance !== "function") return null;
  return { synthesis, Utterance };
}

export function useReadingSpeech(
  text: Ref<string>,
  kind: Ref<string>,
  scope: Ref<string>,
) {
  const runtime = resolveSpeechRuntime();
  const supported = ref(Boolean(runtime));
  const voices = ref<SpeechSynthesisVoice[]>([]);
  const voiceURI = ref("");
  const rate = ref<number>(1);
  const state = ref<ReadingSpeechState>("idle");
  const textLanguage = computed(() => readingSpeechLanguage(kind.value, text.value));
  const utteranceChunks = computed(() => chunkReadingSpeech(text.value));
  const canSpeak = computed(() => supported.value && utteranceChunks.value.length > 0);
  const isActive = computed(() => state.value === "speaking" || state.value === "paused");
  const defaultVoice = computed(() => readingSpeechVoice(voices.value, textLanguage.value));
  const selectedVoice = computed(() =>
    voices.value.find((voice) => voice.voiceURI === voiceURI.value) ?? defaultVoice.value);

  let generation = 0;
  let chunkIndex = 0;
  let pendingNextChunk = false;
  let ownsPlayback = false;
  let voicesChangedListener: (() => void) | null = null;
  let pagehideListener: (() => void) | null = null;

  function refreshVoices(): void {
    if (!runtime) return;
    try {
      voices.value = runtime.synthesis.getVoices();
      if (voiceURI.value && !voices.value.some((voice) => voice.voiceURI === voiceURI.value)) {
        voiceURI.value = "";
      }
    } catch {
      voices.value = [];
    }
  }

  function cancelOwnedPlayback(): void {
    if (!runtime || !ownsPlayback) return;
    ownsPlayback = false;
    try {
      runtime.synthesis.cancel();
    } catch {
      // Some browser speech engines can reject cancellation while shutting down.
    }
  }

  function stop(): void {
    generation += 1;
    cancelOwnedPlayback();
    chunkIndex = 0;
    pendingNextChunk = false;
    state.value = "idle";
  }

  function fail(): void {
    generation += 1;
    cancelOwnedPlayback();
    chunkIndex = 0;
    pendingNextChunk = false;
    state.value = "error";
  }

  function speakCurrentChunk(token: number): void {
    if (!runtime || token !== generation) return;
    const chunk = utteranceChunks.value[chunkIndex];
    if (!chunk) {
      ownsPlayback = false;
      pendingNextChunk = false;
      state.value = "idle";
      return;
    }

    try {
      const utterance = new runtime.Utterance(chunk);
      utterance.lang = textLanguage.value;
      utterance.rate = rate.value;
      const voice = selectedVoice.value;
      if (voice) utterance.voice = voice;
      utterance.onend = () => {
        if (token !== generation) return;
        chunkIndex += 1;
        if (state.value === "paused") {
          pendingNextChunk = true;
          return;
        }
        speakCurrentChunk(token);
      };
      utterance.onerror = () => {
        if (token !== generation) return;
        fail();
      };
      runtime.synthesis.speak(utterance);
    } catch {
      if (token === generation) fail();
    }
  }

  function start(): void {
    if (!runtime || !canSpeak.value) return;
    stop();
    chunkIndex = 0;
    const token = generation;
    ownsPlayback = true;
    state.value = "speaking";
    speakCurrentChunk(token);
  }

  function pause(): void {
    if (!runtime || state.value !== "speaking") return;
    try {
      runtime.synthesis.pause();
      state.value = "paused";
    } catch {
      fail();
    }
  }

  function resume(): void {
    if (!runtime || state.value !== "paused") return;
    try {
      runtime.synthesis.resume();
      state.value = "speaking";
      if (pendingNextChunk) {
        pendingNextChunk = false;
        speakCurrentChunk(generation);
      }
    } catch {
      fail();
    }
  }

  function setVoice(value: string): void {
    voiceURI.value = value;
  }

  function setRate(value: number): void {
    if (READING_SPEECH_RATES.includes(value as (typeof READING_SPEECH_RATES)[number])) {
      rate.value = value;
    }
  }

  watch([text, kind, scope], () => {
    stop();
    voiceURI.value = "";
  }, { flush: "sync" });

  onMounted(() => {
    if (!runtime) return;
    pagehideListener = () => stop();
    window.addEventListener("pagehide", pagehideListener);
    refreshVoices();
    voicesChangedListener = refreshVoices;
    runtime.synthesis.addEventListener("voiceschanged", voicesChangedListener);
  });

  onBeforeUnmount(() => {
    stop();
    if (runtime && voicesChangedListener) {
      runtime.synthesis.removeEventListener("voiceschanged", voicesChangedListener);
      voicesChangedListener = null;
    }
    if (pagehideListener) {
      window.removeEventListener("pagehide", pagehideListener);
      pagehideListener = null;
    }
  });

  const statusText = computed(() => {
    if (!supported.value) return "此瀏覽器不支援語音朗讀。";
    if (state.value === "error") return "朗讀遇到問題，請確認瀏覽器語音設定後重試。";
    if (state.value === "paused") return "朗讀已暫停。";
    if (state.value === "speaking") return "正在朗讀。";
    if (!canSpeak.value) return "目前文件沒有可朗讀的文字。";
    if (!voices.value.length) return "沒有找到可選語音，將使用瀏覽器預設語音。";
    return "語音由瀏覽器提供；可用語音與處理方式依瀏覽器和所選語音而異。";
  });

  return {
    supported,
    voices,
    voiceURI,
    rate,
    state,
    textLanguage,
    selectedVoice,
    canSpeak,
    isActive,
    statusText,
    start,
    pause,
    resume,
    stop,
    setVoice,
    setRate,
  };
}
