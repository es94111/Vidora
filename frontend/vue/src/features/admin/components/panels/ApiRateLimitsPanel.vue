<script setup lang="ts">
/**
 * ApiRateLimitsPanel — API 限流 (admin.ts:3204-3264 renderApiRateLimits).
 */
import { computed, reactive, ref, watch, type ComputedRef } from "vue";
import { payloadOf, usePanelContext } from "../../panel";
import { number } from "../../format";
import { can } from "../../sections";
import { opsInteger } from "../../validate";
import type { AdminApiRateLimitsData, AdminApiRatePolicy } from "../../types";

const { store, ui } = usePanelContext();

const data: ComputedRef<AdminApiRateLimitsData | null> = computed(() => payloadOf(store.sectionResult, "api-rate-limits"));
const canWrite = computed(() => can(store.session, "settings.write"));
const busy = ref(false);

interface PolicyForm {
  enabled: boolean;
  attempts: string;
  windowSeconds: string;
  cooldownSeconds: string;
  concurrency: string;
}

const controls: Record<string, PolicyForm> = reactive({});

watch(data, (value) => {
  if (!value) return;
  for (const key of Object.keys(controls)) delete controls[key];
  for (const policy of value.policies) {
    controls[policy.id] = {
      enabled: policy.enabled,
      attempts: policy.attempts === null ? "" : String(policy.attempts),
      windowSeconds: policy.windowSeconds === null ? "" : String(policy.windowSeconds),
      cooldownSeconds: policy.cooldownSeconds === null ? "" : String(policy.cooldownSeconds),
      concurrency: policy.concurrency === null || policy.concurrency === undefined ? "" : String(policy.concurrency),
    };
  }
}, { immediate: true });

async function save(): Promise<void> {
  if (busy.value || !canWrite.value || !data.value) return;
  busy.value = true;
  try {
    const body: Record<string, Record<string, number | boolean>> = {};
    for (const policy of data.value.policies) {
      const values = controls[policy.id];
      body[policy.id] = { enabled: values.enabled };
      for (const key of ["attempts", "windowSeconds", "cooldownSeconds", "concurrency"] as const) {
        const wireKey = key === "windowSeconds" ? "window_seconds" : key === "cooldownSeconds" ? "cooldown_seconds" : key;
        body[policy.id][wireKey] = policy.concurrencySupported || key !== "concurrency"
          ? opsInteger(values[key], labelFor(policy, key), minFor(key), maxFor(key))
          : 0;
      }
    }
    await ui.api.saveApiRateLimits(body);
    store.showNotice("API 限流政策已儲存，後續要求立即套用。");
    await store.loadSection();
  } catch (cause) {
    store.showNotice(cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。", true);
  } finally {
    busy.value = false;
  }
}

function labelFor(policy: AdminApiRatePolicy, key: string): string {
  if (key === "attempts") return "時間窗內允許次數";
  if (key === "windowSeconds") return "時間窗（秒）";
  if (key === "cooldownSeconds") return "冷卻（秒）";
  return `同時進行上限（${policy.id}）`;
}

function minFor(key: string): number {
  return key === "attempts" ? 1 : key === "windowSeconds" ? 10 : key === "cooldownSeconds" ? 10 : 0;
}

function maxFor(key: string): number {
  return key === "attempts" ? 10000 : key === "windowSeconds" ? 86400 : key === "cooldownSeconds" ? 86400 : 5;
}
</script>

<template>
  <div v-if="data" class="retention-layout">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>高耗能與機敏 API 限流</h2>
          <p>政策存於加密資料庫，下一次要求生效；超限請求不會延長既有冷卻。</p>
        </div>
      </div>
      <form class="retention-form" @submit.prevent="save">
        <div v-for="policy in data.policies" :key="policy.id">
          <h3>{{ policy.title }}</h3>
          <p class="panel-copy">{{ policy.description }}</p>
          <div class="form-fields">
            <label class="check-field">
              <input v-model="controls[policy.id].enabled" type="checkbox" :disabled="!canWrite || busy">
              啟用此政策
            </label>
            <div class="form-field">
              <label :for="`api-limit-${policy.id}-attempts`">時間窗內允許次數</label>
              <input :id="`api-limit-${policy.id}-attempts`" v-model="controls[policy.id].attempts" type="number" min="1" max="10000" step="1" required :disabled="!canWrite || busy">
              <p class="field-help">1–10000</p>
            </div>
            <div class="form-field">
              <label :for="`api-limit-${policy.id}-window`">時間窗（秒）</label>
              <input :id="`api-limit-${policy.id}-window`" v-model="controls[policy.id].windowSeconds" type="number" min="10" max="86400" step="1" required :disabled="!canWrite || busy">
              <p class="field-help">10–86400</p>
            </div>
            <div class="form-field">
              <label :for="`api-limit-${policy.id}-cooldown`">冷卻（秒）</label>
              <input :id="`api-limit-${policy.id}-cooldown`" v-model="controls[policy.id].cooldownSeconds" type="number" min="10" max="86400" step="1" required :disabled="!canWrite || busy">
              <p class="field-help">10–86400</p>
            </div>
            <div v-if="policy.concurrencySupported" class="form-field">
              <label :for="`api-limit-${policy.id}-concurrency`">同時進行上限</label>
              <input :id="`api-limit-${policy.id}-concurrency`" v-model="controls[policy.id].concurrency" type="number" min="0" max="5" step="1" required :disabled="!canWrite || busy">
              <p class="field-help">0–5</p>
            </div>
          </div>
        </div>
        <div class="form-actions">
          <button type="submit" class="button primary" :disabled="!canWrite || busy">儲存 API 限流</button>
        </div>
      </form>
    </section>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>最近 24 小時</h2>
          <p>僅統計被拒絕的請求</p>
        </div>
      </div>
      <p class="panel-copy">冷卻期間共記錄 {{ number(data.recentBlocks) }} 次超限請求。連續觸發會進入「異常通知」的 API 限流警示。</p>
      <p class="panel-copy">限流以單一程序內的記憶體計數為準；Vidora 重啟後計數歸零，設定與告警紀錄仍保留。</p>
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
