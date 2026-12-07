<script setup lang="ts">
import { nextTick, ref, watch } from "vue";
import { READING_VOICE_SETTINGS_CHANGED } from "../../../../src/reading-audio";
import {
  createReadingVoiceSettingsAPI,
  readingVoiceInput,
  type ReadingVoicePreferences,
  type ReadingVoicePreset,
} from "../../../../src/reading-voice-settings-api";
import BaseDialog from "../../components/BaseDialog.vue";

const props = defineProps<{ open: boolean }>();
const emit = defineEmits<{ "request-close": [] }>();

const section = ref<HTMLElement | null>(null);
const labelField = ref<HTMLInputElement | null>(null);
const voiceIdField = ref<HTMLInputElement | null>(null);
const statusRegion = ref<HTMLElement | null>(null);
const reloadButton = ref<HTMLButtonElement | null>(null);
const audio = ref<HTMLAudioElement | null>(null);

const preferences = ref<ReadingVoicePreferences | null>(null);
const editing = ref("");
const label = ref("");
const voiceId = ref("");
const audioUrl = ref("");
const pending = ref(false);
const canReload = ref(false);
const status = ref("");
let request: AbortController | undefined;

function resetForm(): void {
  editing.value = "";
  label.value = "";
  voiceId.value = "";
}

function clearPreview(): void {
  if (!audioUrl.value) return;
  audio.value?.pause();
  URL.revokeObjectURL(audioUrl.value);
  audioUrl.value = "";
}

type SettingsAPI = ReturnType<typeof createReadingVoiceSettingsAPI>;

async function run(message: string, action: (api: SettingsAPI, signal: AbortSignal) => Promise<void>): Promise<void> {
  const signal = request?.signal;
  if (!signal || signal.aborted || pending.value) return;
  const focused = document.activeElement;
  status.value = message;
  if (focused instanceof HTMLElement && section.value?.contains(focused)) statusRegion.value?.focus();
  pending.value = true;
  canReload.value = false;
  try {
    await action(createReadingVoiceSettingsAPI(signal), signal);
  } catch (error) {
    if (signal.aborted) return;
    status.value = error instanceof Error ? error.message : "朗讀語音設定暫時無法使用。";
    canReload.value = true;
  } finally {
    if (!signal.aborted) {
      pending.value = false;
      await nextTick();
      if (document.activeElement === statusRegion.value) {
        if (focused instanceof HTMLElement && focused.isConnected && !focused.closest("[hidden]")) focused.focus();
        if (document.activeElement === statusRegion.value) {
          (preferences.value ? labelField.value : reloadButton.value)?.focus();
        }
      }
    }
  }
}

function load(): void {
  void run("正在載入音色…", async (api, signal) => {
    const loaded = await api.load();
    if (signal.aborted) return;
    preferences.value = loaded;
    status.value = "";
  });
}

function save(action: (api: SettingsAPI) => Promise<ReadingVoicePreferences>, message: string, reset = false): void {
  void run("正在儲存…", async (api, signal) => {
    const updated = await action(api);
    if (signal.aborted) return;
    preferences.value = updated;
    if (reset) resetForm();
    status.value = message;
    window.dispatchEvent(new Event(READING_VOICE_SETTINGS_CHANGED));
  });
}

function submit(): void {
  const input = readingVoiceInput(voiceId.value, label.value);
  if ("error" in input) {
    status.value = input.error;
    (input.field === "voice_id" ? voiceIdField.value : labelField.value)?.focus();
    return;
  }
  save((api) => api.save(editing.value, input.value), "已儲存音色。", true);
}

function edit(preset: ReadingVoicePreset): void {
  editing.value = preset.voice_id;
  label.value = preset.label;
  voiceId.value = preset.voice_id;
  labelField.value?.focus();
}

function toggleDefault(voice: string, isDefault: boolean): void {
  save((api) => api.setDefault(isDefault ? "" : voice),
    isDefault ? "已取消帳號預設音色。" : "已更新帳號預設音色。");
}

function remove(voice: string): void {
  save((api) => api.remove(voice), "已刪除音色。", editing.value === voice);
}

function preview(voice: string): void {
  void run("正在產生試聽音訊…", async (api, signal) => {
    clearPreview();
    const blob = await api.preview(voice);
    if (signal.aborted) return;
    audioUrl.value = URL.createObjectURL(blob);
    status.value = "試聽音訊已就緒。";
    await nextTick();
    if (!signal.aborted) void audio.value?.play().catch(() => undefined);
  });
}

watch(() => props.open, (open, _, onCleanup) => {
  if (!open) return;
  const controller = new AbortController();
  request = controller;
  onCleanup(() => {
    controller.abort();
    clearPreview();
  });
  preferences.value = null;
  pending.value = false;
  resetForm();
  load();
}, { flush: "post", immediate: true });
</script>

<template>
  <BaseDialog :open="open" label="設定" @request-close="emit('request-close')">
    <section ref="section" class="reading-voice-settings" aria-labelledby="readingVoiceSettingsHeading">
      <h3 id="readingVoiceSettingsHeading">朗讀語音</h3>
      <p>從 ElevenLabs 的 My Voices 複製 Voice ID。儲存時只檢查格式，試聽會使用 ElevenLabs 額度。</p>
      <form @submit.prevent="submit">
        <fieldset :disabled="pending || !preferences">
          <label>名稱 <input ref="labelField" v-model="label" name="label" required></label>
          <label>ElevenLabs Voice ID <input ref="voiceIdField" v-model="voiceId" name="voice_id" required autocomplete="off" spellcheck="false"></label>
          <div class="reading-voice-actions">
            <button class="small-primary" type="submit">{{ editing ? "儲存變更" : "新增音色" }}</button>
            <button v-if="editing" class="text-button" type="button" @click="resetForm(); labelField?.focus()">取消編輯</button>
          </div>
        </fieldset>
      </form>
      <fieldset :disabled="pending || !preferences">
        <legend>已儲存音色</legend>
        <ul v-if="preferences?.presets.length">
          <li v-for="preset in preferences.presets" :key="preset.voice_id">
            <strong>{{ preset.label }}{{ preset.voice_id === preferences.default_voice_id ? "（預設）" : "" }}</strong>
            <code>{{ preset.voice_id }}</code>
            <div class="reading-voice-actions">
              <button class="text-button" type="button" :aria-label="`試聽：${preset.label}`" @click="preview(preset.voice_id)">試聽</button>
              <button class="text-button" type="button" :aria-label="`編輯：${preset.label}`" @click="edit(preset)">編輯</button>
              <button
                v-if="preset.voice_id === preferences.default_voice_id"
                class="text-button" type="button" :aria-label="`取消預設：${preset.label}`"
                @click="toggleDefault(preset.voice_id, true)"
              >取消預設</button>
              <button
                v-else class="text-button" type="button" :aria-label="`設為預設：${preset.label}`"
                @click="toggleDefault(preset.voice_id, false)"
              >設為預設</button>
              <button class="text-button" type="button" :aria-label="`刪除：${preset.label}`" @click="remove(preset.voice_id)">刪除</button>
            </div>
          </li>
        </ul>
        <p v-else-if="preferences">尚未儲存音色。</p>
      </fieldset>
      <p ref="statusRegion" role="status" aria-live="polite" tabindex="-1">{{ status }}</p>
      <button v-if="canReload" ref="reloadButton" class="text-button" type="button" @click="load">重新載入</button>
      <audio ref="audio" :src="audioUrl || undefined" :hidden="!audioUrl" controls aria-label="音色試聽"></audio>
    </section>
  </BaseDialog>
</template>

<style src="../../../../../static/reading-voice-settings.css"></style>
