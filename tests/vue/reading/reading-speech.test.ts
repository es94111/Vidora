import { afterEach, describe, expect, it, vi } from "vitest";
import { mount } from "@vue/test-utils";
import { defineComponent, h, ref } from "vue";
import {
  MAX_SPEECH_CHUNK_LENGTH,
  readingSpeechText,
  readingSpeechVoice,
  useReadingSpeech,
} from "@/features/reading/readingSpeech";

type MockUtterance = {
  text: string;
  lang: string;
  rate: number;
  voice: SpeechSynthesisVoice | null;
  onend: ((event: Event) => void) | null;
  onerror: ((event: Event) => void) | null;
};

class FakeUtterance implements MockUtterance {
  lang = "";
  rate = 1;
  voice: SpeechSynthesisVoice | null = null;
  onend: ((event: Event) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;

  constructor(public text: string) {}
}

class FakeSpeechSynthesis extends EventTarget {
  voices: SpeechSynthesisVoice[] = [];
  utterances: FakeUtterance[] = [];
  cancelCalls = 0;
  pauseCalls = 0;
  resumeCalls = 0;
  throwOnPause = false;
  throwOnResume = false;
  addedVoiceListeners = 0;
  removedVoiceListeners = 0;

  getVoices(): SpeechSynthesisVoice[] {
    return this.voices;
  }

  speak(utterance: SpeechSynthesisUtterance): void {
    this.utterances.push(utterance as unknown as FakeUtterance);
  }

  cancel(): void {
    this.cancelCalls += 1;
  }

  pause(): void {
    this.pauseCalls += 1;
    if (this.throwOnPause) throw new Error("pause failed");
  }

  resume(): void {
    this.resumeCalls += 1;
    if (this.throwOnResume) throw new Error("resume failed");
  }

  override addEventListener(
    type: string,
    callback: EventListenerOrEventListenerObject | null,
    options?: boolean | AddEventListenerOptions,
  ): void {
    if (type === "voiceschanged") this.addedVoiceListeners += 1;
    super.addEventListener(type, callback, options);
  }

  override removeEventListener(
    type: string,
    callback: EventListenerOrEventListenerObject | null,
    options?: boolean | EventListenerOptions,
  ): void {
    if (type === "voiceschanged") this.removedVoiceListeners += 1;
    super.removeEventListener(type, callback, options);
  }

  finish(utterance: FakeUtterance): void {
    utterance.onend?.(new Event("end"));
  }

  error(utterance: FakeUtterance): void {
    utterance.onerror?.(new Event("error"));
  }

  updateVoices(voices: SpeechSynthesisVoice[]): void {
    this.voices = voices;
    this.dispatchEvent(new Event("voiceschanged"));
  }
}

type SpeechHarness = {
  text: string;
  kind: string;
  scope: string;
  supported: boolean;
  voices: SpeechSynthesisVoice[];
  voiceURI: string;
  rate: number;
  state: string;
  textLanguage: string;
  selectedVoice: SpeechSynthesisVoice | null;
  canSpeak: boolean;
  statusText: string;
  start: () => void;
  pause: () => void;
  resume: () => void;
  stop: () => void;
  setVoice: (value: string) => void;
  setRate: (value: number) => void;
};

function voice(name: string, lang: string, voiceURI: string, isDefault = false): SpeechSynthesisVoice {
  return { name, lang, voiceURI, default: isDefault, localService: true };
}

function mountSpeech(textValue = "Readable text", kindValue = "intro_original", scopeValue = "video-a") {
  const component = defineComponent({
    setup() {
      const text = ref(textValue);
      const kind = ref(kindValue);
      const scope = ref(scopeValue);
      return { text, kind, scope, ...useReadingSpeech(text, kind, scope) };
    },
    render: () => h("div"),
  });
  const wrapper = mount(component);
  return { wrapper, vm: wrapper.vm as unknown as SpeechHarness };
}

function installSpeechApi(synthesis: FakeSpeechSynthesis): void {
  vi.stubGlobal("speechSynthesis", synthesis);
  vi.stubGlobal("SpeechSynthesisUtterance", FakeUtterance);
}

function installUnsupportedApi(): void {
  vi.stubGlobal("speechSynthesis", undefined);
  vi.stubGlobal("SpeechSynthesisUtterance", undefined);
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("reading speech text", () => {
  it("speaks visible text, not Markdown markers, URLs, or block separators", () => {
    expect(readingSpeechText([
      "## **標題**",
      "",
      "保留 `程式字` 與 [連結文字](https://example.test/path)",
      "---",
      "- 清單項目",
    ].join("\n"), true)).toBe("標題\n保留 程式字 與 連結文字\n清單項目");
  });

  it("chunks long text without truncating or splitting Unicode characters", () => {
    const content = `${"字🎧".repeat(MAX_SPEECH_CHUNK_LENGTH)}。終`;
    installSpeechApi(new FakeSpeechSynthesis());
    const { wrapper, vm } = mountSpeech(content);
    expect(vm.canSpeak).toBe(true);
    vm.start();
    const synthesis = window.speechSynthesis as unknown as FakeSpeechSynthesis;
    let index = 0;
    while (vm.state === "speaking" && index < 10) {
      const utterance = synthesis.utterances[index];
      expect(Array.from(utterance.text).length).toBeLessThanOrEqual(MAX_SPEECH_CHUNK_LENGTH);
      synthesis.finish(utterance);
      index += 1;
    }
    expect(index).toBeGreaterThan(1);
    expect(synthesis.utterances.map((utterance) => utterance.text).join("")).toBe(content);
    wrapper.unmount();
  });
});

describe("automatic speech voice selection", () => {
  it("prefers the default voice within the matching language tier", () => {
    const first = voice("Samantha", "en-US", "en-us-samantha");
    const preferred = voice("English Default", "en-US", "en-us-default", true);
    expect(readingSpeechVoice([first, preferred], "en-US")).toBe(preferred);
  });

  it("skips Apple novelty and legacy voices before regular en-US voices", () => {
    const voices = [
      voice("Traditional Chinese", "zh-TW", "zh-tw", true),
      voice("Albert", "en-US", "albert"),
      voice("Bad News (English (United States))", "en-US", "bad-news"),
      voice("Eddy (English (United States))", "en-US", "eddy"),
      voice("Fred", "en-US", "fred"),
      voice("Samantha", "en-US", "samantha"),
    ];
    expect(readingSpeechVoice(voices, "en-US")).toBe(voices[5]);
  });

  it("skips localized legacy Eddy in ja-JP before Kyoko", () => {
    const voices = [
      voice("Eddy (Japanese (Japan))", "ja-JP", "eddy-ja"),
      voice("Kyoko", "ja-JP", "kyoko"),
    ];
    expect(readingSpeechVoice(voices, "ja-JP")).toBe(voices[1]);
  });

  it("uses Albert when it is the only matching voice", () => {
    const albert = voice("Albert", "en-US", "albert");
    expect(readingSpeechVoice([albert], "en-US")).toBe(albert);
  });

  it("still lets a default Albert outrank a regular voice", () => {
    const voices = [
      voice("Samantha", "en-US", "samantha"),
      voice("Albert", "en-US", "albert", true),
    ];
    expect(readingSpeechVoice(voices, "en-US")).toBe(voices[1]);
  });

  it("does not classify Frederica as a fallback voice", () => {
    const voices = [
      voice("Frederica", "en-US", "frederica"),
      voice("Samantha", "en-US", "samantha"),
    ];
    expect(readingSpeechVoice(voices, "en-US")).toBe(voices[0]);
  });

  it("prefers an exact tag over a default voice with only the same base language", () => {
    const voices = [
      voice("English UK", "en-GB", "en-gb", true),
      voice("English US", "en-US", "en-us"),
    ];
    expect(readingSpeechVoice(voices, "en-US")).toBe(voices[1]);
  });

  it("prefers zh-TW or Hant variants over zh-CN when exact zh-TW is missing", () => {
    const voices = [
      voice("Simplified Chinese", "zh-CN", "zh-cn", true),
      voice("Traditional Chinese", "zh-Hant", "zh-hant"),
    ];
    expect(readingSpeechVoice(voices, "zh-TW")).toBe(voices[1]);
  });

  it("returns null when no voice has a related language", () => {
    expect(readingSpeechVoice([voice("French", "fr-FR", "fr-fr")], "ja-JP")).toBeNull();
  });

  it("normalizes underscores in language tags", () => {
    const english = voice("English US", "en_US", "en-us");
    expect(readingSpeechVoice([english], "en-US")).toBe(english);
  });
});

describe("browser speech controls", () => {
  it("reports unsupported browsers without registering pagehide or attempting to speak", () => {
    installUnsupportedApi();
    const addEventListener = vi.spyOn(window, "addEventListener");
    const { wrapper, vm } = mountSpeech();
    expect(vm.supported).toBe(false);
    expect(vm.statusText).toContain("不支援");
    expect(addEventListener.mock.calls.some(([type]) => type === "pagehide")).toBe(false);
    vm.start();
    expect(vm.state).toBe("idle");
    wrapper.unmount();
  });

  it("stops on pagehide and removes the same handler during teardown", () => {
    const synthesis = new FakeSpeechSynthesis();
    installSpeechApi(synthesis);
    const addEventListener = vi.spyOn(window, "addEventListener");
    const removeEventListener = vi.spyOn(window, "removeEventListener");
    const { wrapper, vm } = mountSpeech();
    const registration = addEventListener.mock.calls.find(([type]) => type === "pagehide");
    if (!registration?.[1]) throw new Error("pagehide handler was not registered");
    const handler = registration[1];

    vm.start();
    const cancelCallsBeforePagehide = synthesis.cancelCalls;
    window.dispatchEvent(new Event("pagehide"));
    expect(synthesis.cancelCalls).toBe(cancelCallsBeforePagehide + 1);
    expect(vm.state).toBe("idle");

    wrapper.unmount();
    expect(removeEventListener).toHaveBeenCalledWith("pagehide", handler);
  });

  it("uses the active document language, matching voice, and selected rate", () => {
    const synthesis = new FakeSpeechSynthesis();
    const english = voice("English", "en-US", "en-us");
    const chinese = voice("Traditional Chinese", "zh-TW", "zh-tw");
    const alternateChinese = voice("Alternate Chinese", "zh-TW", "zh-tw-alt");
    synthesis.voices = [english, chinese, alternateChinese];
    installSpeechApi(synthesis);
    const { wrapper, vm } = mountSpeech("朗讀這段內容", "summary_zh");

    expect(vm.textLanguage).toBe("zh-TW");
    expect(vm.voices).toHaveLength(3);
    expect(vm.selectedVoice).toMatchObject(chinese);
    vm.setVoice(alternateChinese.voiceURI);
    vm.setRate(1.5);
    vm.start();

    expect(synthesis.utterances[0]).toMatchObject({
      text: "朗讀這段內容",
      lang: "zh-TW",
      rate: 1.5,
      voice: alternateChinese,
    });
    wrapper.unmount();
  });

  it("cancels on a document switch and ignores callbacks from the previous utterance", () => {
    const synthesis = new FakeSpeechSynthesis();
    synthesis.voices = [voice("English", "en-US", "en-us")];
    installSpeechApi(synthesis);
    const { wrapper, vm } = mountSpeech("First document", "intro_original");

    vm.start();
    const oldUtterance = synthesis.utterances[0];
    vm.scope = "video-b";
    vm.text = "第二份文件";
    expect(synthesis.cancelCalls).toBe(1);
    expect(vm.state).toBe("idle");

    vm.start();
    const newUtterance = synthesis.utterances[1];
    expect(newUtterance.lang).toBe("zh-TW");
    synthesis.finish(oldUtterance);
    synthesis.error(oldUtterance);
    expect(vm.state).toBe("speaking");
    expect(synthesis.utterances).toHaveLength(2);

    synthesis.finish(newUtterance);
    expect(vm.state).toBe("idle");
    wrapper.unmount();
  });

  it("pauses, resumes between chunks, and enters an error state on engine failure", () => {
    const synthesis = new FakeSpeechSynthesis();
    installSpeechApi(synthesis);
    const { wrapper, vm } = mountSpeech("a".repeat(MAX_SPEECH_CHUNK_LENGTH + 10));

    vm.start();
    const first = synthesis.utterances[0];
    vm.pause();
    expect(vm.state).toBe("paused");
    expect(synthesis.pauseCalls).toBe(1);
    synthesis.finish(first);
    expect(synthesis.utterances).toHaveLength(1);

    vm.resume();
    expect(vm.state).toBe("speaking");
    expect(synthesis.resumeCalls).toBe(1);
    expect(synthesis.utterances).toHaveLength(2);
    synthesis.error(synthesis.utterances[1]);
    expect(vm.state).toBe("error");
    expect(vm.statusText).toContain("遇到問題");
    expect(synthesis.cancelCalls).toBe(1);
    wrapper.unmount();
    expect(synthesis.cancelCalls).toBe(1);
  });

  it.each(["pause", "resume"] as const)("cancels active playback when %s throws", (operation) => {
    const synthesis = new FakeSpeechSynthesis();
    installSpeechApi(synthesis);
    const { wrapper, vm } = mountSpeech();

    vm.start();
    const activeUtterance = synthesis.utterances[0];
    if (operation === "resume") {
      vm.pause();
      synthesis.throwOnResume = true;
      vm.resume();
    } else {
      synthesis.throwOnPause = true;
      vm.pause();
    }

    expect(vm.state).toBe("error");
    expect(synthesis.cancelCalls).toBe(1);
    synthesis.finish(activeUtterance);
    synthesis.error(activeUtterance);
    expect(vm.state).toBe("error");
    expect(synthesis.utterances).toHaveLength(1);

    wrapper.unmount();
    expect(synthesis.cancelCalls).toBe(1);
    synthesis.finish(activeUtterance);
    synthesis.error(activeUtterance);
    expect(vm.state).toBe("idle");
    expect(synthesis.utterances).toHaveLength(1);
  });

  it("cancels playback and removes voiceschanged listeners on teardown", () => {
    const synthesis = new FakeSpeechSynthesis();
    installSpeechApi(synthesis);
    const { wrapper, vm } = mountSpeech();
    expect(synthesis.addedVoiceListeners).toBe(1);
    vm.start();
    wrapper.unmount();
    expect(synthesis.cancelCalls).toBe(1);
    expect(synthesis.removedVoiceListeners).toBe(1);
  });

  it("refreshes selectable voices when the browser reports voiceschanged", () => {
    const synthesis = new FakeSpeechSynthesis();
    installSpeechApi(synthesis);
    const { wrapper, vm } = mountSpeech("Text", "intro_original");
    expect(vm.voices).toHaveLength(0);
    synthesis.updateVoices([voice("French", "fr-FR", "fr-fr")]);
    expect(vm.voices).toHaveLength(1);
    wrapper.unmount();
  });
});
