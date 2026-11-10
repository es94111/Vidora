<script setup lang="ts">
/**
 * WebSearchPanel — 網路搜尋 (admin.ts:3266-3331 renderWebSearch).
 *
 * M03/X16: provider keys are write-only ("留空以保留現有金鑰"), shown as
 * status + fingerprint only, and cleared from this component on save,
 * cancel and unmount. They are never persisted anywhere in the browser.
 */
import { computed, onBeforeUnmount, reactive, ref, watch, type ComputedRef } from "vue";
import { payloadOf, usePanelContext } from "../../panel";
import { can } from "../../sections";
import type { AdminWebSearchData } from "../../types";

const { store, ui } = usePanelContext();

const data: ComputedRef<AdminWebSearchData | null> = computed(() => payloadOf(store.sectionResult, "web-search"));
const canWrite = computed(() => can(store.session, "settings.write"));
const busy = ref(false);

const form = reactive({
  provider: "",
  fallbackEnabled: false,
  keys: {} as Record<string, string>,
  clears: {} as Record<string, boolean>,
});

watch(data, (value) => {
  if (!value) return;
  form.provider = value.provider;
  form.fallbackEnabled = value.fallbackEnabled;
  for (const key of Object.keys(form.keys)) delete form.keys[key];
  for (const key of Object.keys(form.clears)) delete form.clears[key];
  for (const item of value.providers) {
    form.keys[item.id] = "";
    form.clears[item.id] = false;
  }
}, { immediate: true });

function clearSecrets(): void {
  // M03/M12: typed key material never survives save/cancel/unmount.
  for (const key of Object.keys(form.keys)) form.keys[key] = "";
}

async function save(): Promise<void> {
  if (busy.value || !canWrite.value || !data.value) return;
  busy.value = true;
  try {
    const body: Record<string, string | boolean> = {
      provider: form.provider,
      fallback_enabled: form.fallbackEnabled,
    };
    for (const item of data.value.providers) {
      const value = (form.keys[item.id] ?? "").trim();
      if (value) body[`${item.id}_key`] = value;
      if (form.clears[item.id]) body[`clear_${item.id}`] = true;
    }
    await ui.api.saveWebSearch(body);
    clearSecrets();
    store.showNotice("網路搜尋設定已儲存，下一次 Ask AI 即會使用。");
    await store.loadSection();
  } catch (cause) {
    store.showNotice(cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。", true);
  } finally {
    clearSecrets();
    busy.value = false;
  }
}

onBeforeUnmount(() => {
  clearSecrets();
});
</script>

<template>
  <div v-if="data" class="retention-layout">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>搜尋供應商與金鑰</h2>
          <p>資料庫中的加密金鑰優先於環境變數；儲存後下一次 Ask AI 即生效。</p>
        </div>
      </div>
      <p v-if="data.notice" class="form-error">{{ data.notice }}</p>
      <p v-if="!data.encryptionReady" class="form-error">目前無法加密金鑰，請確認部署已設定 VIDORA_KEY_ENCRYPTION_KEY；仍可調整供應商與備援。</p>
      <form class="retention-form" @submit.prevent="save">
        <div class="form-fields">
          <div class="form-field">
            <label for="web-search-provider">主要供應商</label>
            <select id="web-search-provider" v-model="form.provider" :disabled="!canWrite || busy">
              <option v-for="item in data.providers" :key="item.id" :value="item.id">{{ item.label }}</option>
            </select>
          </div>
          <label class="check-field">
            <input v-model="form.fallbackEnabled" type="checkbox" :disabled="!canWrite || busy">
            主要供應商無法使用時，自動改用另一個供應商
          </label>

          <div v-for="item in data.providers" :key="item.id">
            <h3>{{ item.label }}</h3>
            <p class="panel-copy">狀態：{{ item.configured ? '已設定' : '未設定' }}｜來源：{{ item.source === 'database' ? '資料庫（加密）' : item.source === 'environment' ? '環境變數' : '未設定' }}{{ item.fingerprint ? `｜指紋：${item.fingerprint}` : '' }}{{ item.environmentConfigured ? '｜環境變數亦有設定' : '' }}</p>
            <p v-if="item.error" class="form-error">{{ item.error }}</p>
            <div class="form-field">
              <label :for="`web-search-${item.id}-key`">{{ item.label }} API 金鑰</label>
              <input
                :id="`web-search-${item.id}-key`"
                v-model="form.keys[item.id]"
                type="password"
                maxlength="512"
                autocomplete="new-password"
                :placeholder="item.configured ? '留空以保留現有金鑰' : '貼上 API 金鑰'"
                :disabled="!canWrite || !data.encryptionReady || busy"
              >
              <p class="field-help">也可由部署環境的 {{ item.env }} 提供；留空不會變更目前已儲存的金鑰。</p>
            </div>
            <label class="check-field">
              <input v-model="form.clears[item.id]" type="checkbox" :disabled="!canWrite || !item.stored || busy">
              清除已儲存的 {{ item.label }} 金鑰
            </label>
          </div>

          <p class="panel-copy">
            <a href="https://serpkite.com/docs" target="_blank" rel="noreferrer">SerpKite 文件</a>、<a href="https://exa.ai/docs" target="_blank" rel="noreferrer">Exa 文件</a>。金鑰僅以加密形式儲存，畫面不會回讀明文。
          </p>
        </div>
        <div class="form-actions">
          <button type="submit" class="button primary" :disabled="!canWrite || busy">儲存網路搜尋設定</button>
        </div>
      </form>
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
