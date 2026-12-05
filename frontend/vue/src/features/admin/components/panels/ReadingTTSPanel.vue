<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, watch } from "vue";
import { payloadOf, usePanelContext } from "../../panel";
import { can } from "../../sections";

const { store, ui, runAction } = usePanelContext();
const data = computed(() => payloadOf(store.sectionResult, "reading-tts"));
const canWrite = computed(() => can(store.session, "settings.write"));
const busy = computed(() => store.isPending("reading-tts-save"));
const keys = reactive<Record<string, string>>({});
const clears = reactive<Record<string, boolean>>({});
const dirty = computed(() => Object.values(keys).some((key) => key.trim()) || Object.values(clears).some(Boolean));
watch(dirty, (value) => { store.guards.formDirty = value; });

function clearInputs(): void {
  for (const id of Object.keys(keys)) delete keys[id];
  for (const id of Object.keys(clears)) delete clears[id];
}

async function save(): Promise<void> {
  if (busy.value || !canWrite.value || !data.value) return;
  const body: Record<string, string | boolean> = {};
  for (const item of data.value.providers) {
    const key = keys[item.id]?.trim();
    if (clears[item.id]) body[`clear_${item.id}`] = true;
    else if (key) body[`${item.id}_key`] = key;
  }
  if (!Object.keys(body).length) return;
  await runAction("reading-tts-save", {
    call: () => ui.api.saveReadingTTS(body),
    success: "朗讀語音設定已儲存。",
    reload: false,
    after: async () => {
      clearInputs();
      if (store.activeSection === "reading-tts") await store.loadSection();
    },
  });
}

onBeforeUnmount(() => {
  clearInputs();
  store.guards.formDirty = false;
});
</script>

<template>
  <section v-if="data" class="panel">
    <div class="panel-heading">
      <div>
        <h2>朗讀服務與金鑰</h2>
        <p>金鑰加密儲存。使用者可在閱讀視窗選擇已設定的服務與音色。</p>
      </div>
    </div>
    <p v-if="!data.encryptionReady" class="form-error">請先在伺服器設定 VIDORA_KEY_ENCRYPTION_KEY，即可由後台儲存金鑰。</p>
    <form class="retention-form" @submit.prevent="save">
      <div class="form-fields">
        <div v-for="item in data.providers" :key="item.id">
          <h3>{{ item.label }}</h3>
          <p class="panel-copy">
            {{ item.configured ? '已設定' : '未設定' }}
            <template v-if="item.source">｜{{ item.source === 'database' ? '資料庫（加密）' : '環境變數' }}</template>
            <template v-if="item.fingerprint">｜指紋 {{ item.fingerprint }}</template>
          </p>
          <p v-if="item.error" class="form-error">{{ item.error }}</p>
          <div class="form-field">
            <label :for="'reading-tts-key-' + item.id">{{ item.label }} API 金鑰</label>
            <input
              :id="'reading-tts-key-' + item.id"
              v-model="keys[item.id]"
              type="password"
              maxlength="512"
              autocomplete="new-password"
              :placeholder="item.configured ? '留空以保留現有金鑰' : '貼上 API 金鑰'"
              :disabled="!canWrite || !data.encryptionReady || busy || clears[item.id]"
            >
          </div>
          <label v-if="item.stored" class="check-field">
            <input v-model="clears[item.id]" type="checkbox" :disabled="!canWrite || busy">
            {{ item.environmentConfigured ? '清除已儲存的金鑰，改用環境變數' : '清除已儲存的金鑰' }}
          </label>
        </div>
      </div>
      <div class="form-actions">
        <button type="submit" class="button primary" :disabled="!canWrite || busy || !dirty">儲存朗讀語音設定</button>
      </div>
    </form>
  </section>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
