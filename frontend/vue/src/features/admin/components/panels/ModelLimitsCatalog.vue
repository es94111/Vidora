<script setup lang="ts">
/**
 * ModelLimitsCatalog — admin.ts:2505-2601 renderModelLimitsCatalog: the
 * structured RPM/TPM/RPD catalog editor above the services list. The JSON
 * file stays the durable copy; blank values mean 原廠未公布 and fall back
 * to per-service figures (X28: never faked as 0).
 */
import { ref, type Ref } from "vue";
import { usePanelContext } from "../../panel";
import { limitsAnchorSafe, limitsTierLabel, number } from "../../format";
import type { AdminLimitsCatalog, AdminLimitsDocument, AdminLimitsEntry } from "../../types";

const props = defineProps<{
  catalog: AdminLimitsCatalog;
  editable: boolean;
}>();

const emit = defineEmits<{
  saved: [];
}>();

const { ui, store } = usePanelContext();

const doc: Ref<AdminLimitsDocument | null> = ref(props.catalog.document ? structuredCopy(props.catalog.document) : null);
const busy = ref(false);
const error: Ref<string> = ref("");

function structuredCopy(document: AdminLimitsDocument): AdminLimitsDocument {
  return JSON.parse(JSON.stringify(document)) as AdminLimitsDocument;
}

function entryOf(modelId: string, providerId: string, tierId: string): AdminLimitsEntry {
  const document = doc.value;
  if (!document) return { rpm: null, tpm: null, rpd: null };
  const provider = document.providers.find((item) => item.id === providerId);
  const model = provider?.models.find((item) => item.id === modelId);
  return model?.limits[tierId] ?? { rpm: null, tpm: null, rpd: null };
}

function setValue(modelId: string, providerId: string, tierId: string, field: "rpm" | "tpm" | "rpd", raw: string): void {
  const document = doc.value;
  if (!document) return;
  const provider = document.providers.find((item) => item.id === providerId);
  const model = provider?.models.find((item) => item.id === modelId);
  if (!model) return;
  const entry = model.limits[tierId] ?? { rpm: null, tpm: null, rpd: null };
  if (raw.trim() === "") {
    entry[field] = null;
  } else {
    const parsed = Number(raw);
    entry[field] = Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : null;
  }
  model.limits[tierId] = entry;
}

function inputOf(modelId: string, providerId: string, tierId: string, field: "rpm" | "tpm" | "rpd"): string {
  const value = entryOf(modelId, providerId, tierId)[field];
  return value === null ? "" : String(value);
}

function modelLine(model: { id: string; name?: string; kind?: string; match?: string[]; note?: string }): string {
  return `${model.id}${model.kind ? ` · ${model.kind === "chat" ? "對話" : "語音轉錄"}` : ""}${model.match?.length ? ` · 對應 ${model.match.join("、")}` : ""}`;
}

async function save(): Promise<void> {
  const document = doc.value;
  if (!document || busy.value || !props.editable) return;
  busy.value = true;
  error.value = "";
  try {
    for (const provider of document.providers) {
      for (const model of provider.models) {
        for (const tier of provider.tiers) {
          const entry = model.limits[tier.id];
          if (!entry) continue;
          for (const field of ["rpm", "tpm", "rpd"] as const) {
            const value = entry[field];
            if (value !== null && (!Number.isSafeInteger(value) || value < 0)) {
              throw new Error("限額必須是 0 以上的整數，或留白代表未公布。");
            }
          }
        }
      }
    }
    document.updatedAt = new Date().toISOString().slice(0, 10);
    await ui.api.saveModelLimits(document);
    store.showNotice("限額目錄已儲存；新的數值對下一次呼叫生效。");
    emit("saved");
    await store.loadSection();
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  } finally {
    busy.value = false;
  }
}

function tierLabel(reference: string): string {
  return limitsTierLabel(reference, doc.value ?? undefined);
}

void tierLabel;
</script>

<template>
  <section class="panel model-limits-catalog">
    <div class="panel-heading">
      <div>
        <h2>AI 限額目錄（RPM／TPM／RPD）</h2>
        <p>各付費等級的限額數值取自原廠官方文件（每列附來源連結）；資料存於結構化 JSON 檔，可在此修改或直接編輯檔案，儲存後對下一次呼叫生效。留白代表原廠未公布，套用時沿用服務自訂值。</p>
      </div>
    </div>
    <p v-if="catalog.error" class="inline-note warning">目錄檔案讀取失敗：{{ catalog.error }}。目前以最後一次成功讀取的內容運作；請修正檔案後重新整理。</p>
    <p class="inline-note">檔案路徑：{{ catalog.path }}。也可直接編輯該 JSON 檔（重新整理或重啟後生效）。https://models.dev/ 沒有 RPM／TPM／RPD 資料，數值來自 OpenAI、Anthropic、Google、Azure 的原廠文件。</p>
    <template v-if="doc">
      <details v-for="provider in doc.providers" :key="provider.id" class="limits-provider">
        <summary>{{ provider.name }} · {{ provider.tiers.map((tier) => tier.name).join('／') }}</summary>
        <p class="cell-secondary">{{ provider.tiers.map((tier) => `${tier.name}${tier.qualify ? `（${tier.qualify}）` : ''}`).join('；') }}</p>
        <p v-if="provider.docs" class="cell-secondary">
          官方限額文件：<a v-if="limitsAnchorSafe(provider.docs)" :href="limitsAnchorSafe(provider.docs) ?? undefined" target="_blank" rel="noopener noreferrer">{{ provider.docs }}</a>
          <span v-else>{{ provider.docs }}</span>
        </p>
        <div class="limits-models">
          <section v-for="model in provider.models" :key="model.id" class="limits-model">
            <h3>{{ model.name || model.id }}</h3>
            <p class="cell-secondary">{{ modelLine(model) }}</p>
            <p v-if="model.note" class="cell-secondary">{{ model.note }}</p>
            <div v-for="tier in provider.tiers" :key="tier.id" class="limits-tier-row">
              <span class="limits-tier-name">{{ tier.name }}{{ tier.note ? `（${tier.note}）` : '' }}</span>
              <label v-for="field in ['rpm', 'tpm', 'rpd']" :key="field" class="limits-value-field">
                {{ field.toUpperCase() }}
                <input
                  class="limits-value"
                  type="number"
                  min="0"
                  step="1"
                  placeholder="未公布"
                  :value="inputOf(model.id, provider.id, tier.id, field)"
                  :disabled="!editable || busy"
                  :aria-label="`${model.name || model.id} ${tier.name} ${field.toUpperCase()}`"
                  @input="setValue(model.id, provider.id, tier.id, field, ($event.target as HTMLInputElement).value)"
                >
              </label>
            </div>
            <p class="cell-secondary">
              <template v-if="model.source?.url && limitsAnchorSafe(model.source.url)">
                <a :href="limitsAnchorSafe(model.source.url) ?? undefined" target="_blank" rel="noopener noreferrer">來源</a>
                <template v-if="model.source.retrieved"> 取得 {{ model.source.retrieved }}</template>
                <template v-if="model.source.note"> · {{ model.source.note }}</template>
              </template>
              <template v-else>來源未記錄</template>
            </p>
          </section>
        </div>
      </details>
    </template>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <button v-if="editable" type="button" class="button primary small" :disabled="busy" @click="save">儲存限額目錄</button>
    <span hidden>{{ number(0) }}</span>
  </section>
</template>
