import { readingResponseError } from "./reading-audio.js";

const PRESETS = "/api/user/reading-voice-presets";

export interface ReadingVoicePreset {
  voice_id: string;
  label: string;
}

export interface ReadingVoicePreferences {
  presets: ReadingVoicePreset[];
  default_voice_id: string;
}

export function readingVoiceInput(rawId: string, rawLabel: string):
  { value: ReadingVoicePreset } | { field: keyof ReadingVoicePreset; error: string } {
  const voice_id = rawId.trim();
  const label = rawLabel.trim();
  if (!/^[A-Za-z0-9_-]{1,80}$/.test(voice_id)) {
    return { field: "voice_id", error: "音色代碼須為 1 至 80 個英文字母、數字、連字號或底線。" };
  }
  if (!label || Array.from(label).length > 80 || /[\u0000-\u001f\u007f-\u009f]/.test(label)) {
    return { field: "label", error: "名稱須為 1 至 80 個字元，且不可包含控制字元。" };
  }
  return { value: { voice_id, label } };
}

export function createReadingVoiceSettingsAPI(signal: AbortSignal) {
  async function request(path: string, method: string, payload?: ReadingVoicePreset | { voice_id: string }): Promise<Response> {
    const headers = new Headers({ Accept: "application/json, audio/mpeg" });
    if (payload) headers.set("Content-Type", "application/json");
    const response = await fetch(path, {
      method, signal, headers,
      body: payload && JSON.stringify(payload),
      credentials: "same-origin", cache: "no-store", redirect: "error",
    });
    if (!response.ok) throw new Error(await readingResponseError(response, "朗讀語音設定暫時無法使用。"));
    return response;
  }

  async function preferences(path: string, method: string, payload?: ReadingVoicePreset | { voice_id: string }): Promise<ReadingVoicePreferences> {
    const response = await request(path, method, payload);
    return await response.json() as ReadingVoicePreferences;
  }

  return {
    load: () => preferences(PRESETS, "GET"),
    save: (previousId: string, input: ReadingVoicePreset) => previousId
      ? preferences(`${PRESETS}/${encodeURIComponent(previousId)}`, "PUT", input)
      : preferences(PRESETS, "POST", input),
    remove: (voiceId: string) => preferences(`${PRESETS}/${encodeURIComponent(voiceId)}`, "DELETE"),
    setDefault: (voiceId: string) => preferences("/api/user/reading-voice-default", "PUT", { voice_id: voiceId }),
    async preview(voiceId: string): Promise<Blob> {
      const response = await request("/api/user/reading-voice-preview", "POST", { voice_id: voiceId });
      if (response.headers.get("Content-Type")?.split(";")[0] !== "audio/mpeg") {
        throw new Error("伺服器回傳的試聽音訊格式不正確。");
      }
      return await response.blob();
    },
  };
}
