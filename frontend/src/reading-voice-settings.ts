import { READING_VOICE_SETTINGS_CHANGED, readingResponseError } from "./reading-audio.js";

const PRESETS = "/api/user/reading-voice-presets";
const DEFAULT_VOICE = "/api/user/reading-voice-default";
const PREVIEW = "/api/user/reading-voice-preview";

interface ReadingVoicePreset {
  voice_id: string;
  label: string;
}

interface ReadingVoicePreferences {
  presets: ReadingVoicePreset[];
  default_voice_id: string;
}

async function voiceRequest(
  path: string, method: string, signal: AbortSignal, payload?: Record<string, string>,
): Promise<Response> {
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

// Both workspaces mount this form within their own accessible dialog shell.
export function mountReadingVoiceSettings(root: HTMLElement, signal: AbortSignal): void {
  if (signal.aborted) return;
  root.innerHTML = `
    <section class="reading-voice-settings" aria-labelledby="readingVoiceSettingsHeading">
      <h3 id="readingVoiceSettingsHeading">朗讀語音</h3>
      <p>從 ElevenLabs 的 My Voices 複製 Voice ID。儲存時只檢查格式，試聽會使用 ElevenLabs 額度。</p>
      <form>
        <fieldset>
          <label>名稱 <input name="label" required></label>
          <label>ElevenLabs Voice ID <input name="voice_id" required autocomplete="off" spellcheck="false"></label>
          <div class="reading-voice-actions">
            <button class="small-primary" type="submit">新增音色</button>
            <button class="text-button" type="button" data-cancel hidden>取消編輯</button>
          </div>
        </fieldset>
      </form>
      <fieldset data-saved>
        <legend>已儲存音色</legend>
        <ul></ul>
        <p data-empty hidden>尚未儲存音色。</p>
      </fieldset>
      <p role="status" aria-live="polite" tabindex="-1"></p>
      <button class="text-button" type="button" data-reload hidden>重新載入</button>
      <audio controls hidden aria-label="音色試聽"></audio>
    </section>
  `;
  const form = root.querySelector("form")!;
  const formFields = form.querySelector("fieldset")!;
  const labelInput = form.querySelector<HTMLInputElement>('input[name="label"]')!;
  const voiceInput = form.querySelector<HTMLInputElement>('input[name="voice_id"]')!;
  const submit = form.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  const cancel = form.querySelector<HTMLButtonElement>("[data-cancel]")!;
  const saved = root.querySelector<HTMLFieldSetElement>("[data-saved]")!;
  const list = saved.querySelector("ul")!;
  const empty = saved.querySelector<HTMLElement>("[data-empty]")!;
  const status = root.querySelector<HTMLElement>('[role="status"]')!;
  const reload = root.querySelector<HTMLButtonElement>("[data-reload]")!;
  const audio = root.querySelector("audio")!;
  let editing = "";
  let loading = false;
  let loaded = false;
  let audioURL = "";

  function clearAudio(): void {
    if (!audioURL) return;
    audio.pause();
    audio.removeAttribute("src");
    audio.hidden = true;
    URL.revokeObjectURL(audioURL);
    audioURL = "";
  }

  function resetForm(): void {
    form.reset();
    editing = "";
    cancel.hidden = true;
    submit.textContent = "新增音色";
  }

  async function run(message: string, action: () => Promise<void>): Promise<void> {
    if (loading || signal.aborted) return;
    loading = true;
    const focused = document.activeElement;
    status.textContent = message;
    if (focused instanceof HTMLElement && root.contains(focused)) status.focus();
    formFields.disabled = true;
    saved.disabled = true;
    reload.hidden = true;
    try {
      await action();
    } catch (error) {
      if (signal.aborted) return;
      status.textContent = error instanceof Error ? error.message : "朗讀語音設定暫時無法使用。";
      reload.hidden = false;
    } finally {
      if (!signal.aborted) {
        loading = false;
        formFields.disabled = !loaded;
        saved.disabled = !loaded;
        if (document.activeElement === status) {
          if (focused instanceof HTMLElement && focused.isConnected && !focused.closest("[hidden]")) focused.focus();
          if (document.activeElement === status) (loaded ? labelInput : reload).focus();
        }
      }
    }
  }

  function render({ presets, default_voice_id: defaultVoiceId }: ReadingVoicePreferences): void {
    list.replaceChildren();
    empty.hidden = presets.length !== 0;
    for (const preset of presets) {
      const voice = preset.voice_id;
      const path = `${PRESETS}/${encodeURIComponent(voice)}`;
      const isDefault = voice === defaultVoiceId;
      const row = document.createElement("li");
      const name = document.createElement("strong");
      name.textContent = isDefault ? `${preset.label}（預設）` : preset.label;
      const id = document.createElement("code");
      id.textContent = voice;
      const actions = document.createElement("div");
      actions.className = "reading-voice-actions";
      const button = (label: string, onClick: () => void): HTMLButtonElement => {
        const control = document.createElement("button");
        control.type = "button";
        control.className = "text-button";
        control.textContent = label;
        control.setAttribute("aria-label", `${label}：${preset.label}`);
        control.addEventListener("click", onClick);
        return control;
      };
      actions.append(
        button("試聽", () => void preview(voice)),
        button("編輯", () => {
          editing = voice;
          labelInput.value = preset.label;
          voiceInput.value = voice;
          cancel.hidden = false;
          submit.textContent = "儲存變更";
          labelInput.focus();
        }),
        button(isDefault ? "取消預設" : "設為預設", () => void save(
          DEFAULT_VOICE, "PUT", isDefault ? "已取消帳號預設音色。" : "已更新帳號預設音色。",
          { voice_id: isDefault ? "" : voice },
        )),
        button("刪除", () => void save(path, "DELETE", "已刪除音色。", undefined, editing === voice)),
      );
      row.append(name, id, actions);
      list.append(row);
    }
  }

  async function load(): Promise<void> {
    await run("正在載入音色…", async () => {
      const response = await voiceRequest(PRESETS, "GET", signal);
      const preferences = await response.json() as ReadingVoicePreferences;
      if (signal.aborted) return;
      render(preferences);
      loaded = true;
      status.textContent = "";
    });
  }

  async function save(
    path: string, method: string, message: string, payload?: Record<string, string>, reset = false,
  ): Promise<void> {
    await run("正在儲存…", async () => {
      const response = await voiceRequest(path, method, signal, payload);
      const preferences = await response.json() as ReadingVoicePreferences;
      if (signal.aborted) return;
      render(preferences);
      if (reset) resetForm();
      status.textContent = message;
      window.dispatchEvent(new Event(READING_VOICE_SETTINGS_CHANGED));
    });
  }

  async function preview(voiceID: string): Promise<void> {
    await run("正在產生試聽音訊…", async () => {
      clearAudio();
      const response = await voiceRequest(PREVIEW, "POST", signal, { voice_id: voiceID });
      if (response.headers.get("Content-Type")?.split(";")[0] !== "audio/mpeg") {
        throw new Error("伺服器回傳的試聽音訊格式不正確。");
      }
      const blob = await response.blob();
      if (signal.aborted) return;
      audioURL = URL.createObjectURL(blob);
      audio.src = audioURL;
      audio.hidden = false;
      status.textContent = "試聽音訊已就緒。";
      // Browser autoplay policies may require a second click on the audio control.
      void audio.play().catch(() => undefined);
    });
  }

  form.addEventListener("submit", (event) => {
    event.preventDefault();
    if (loading || !loaded) return;
    const voice_id = voiceInput.value.trim();
    const label = labelInput.value.trim();
    if (!/^[A-Za-z0-9_-]{1,80}$/.test(voice_id)) {
      status.textContent = "音色代碼須為 1 至 80 個英文字母、數字、連字號或底線。";
      voiceInput.focus();
      return;
    }
    if (!label || Array.from(label).length > 80) {
      status.textContent = "名稱須為 1 至 80 個字元。";
      labelInput.focus();
      return;
    }
    const path = editing ? `${PRESETS}/${encodeURIComponent(editing)}` : PRESETS;
    void save(path, editing ? "PUT" : "POST", "已儲存音色。", { voice_id, label }, true);
  });
  cancel.addEventListener("click", () => {
    resetForm();
    labelInput.focus();
  });
  reload.addEventListener("click", () => void load());
  signal.addEventListener("abort", () => {
    clearAudio();
    root.replaceChildren();
  }, { once: true });
  void load();
}
