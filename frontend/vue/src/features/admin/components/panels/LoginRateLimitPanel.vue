<script setup lang="ts">
/**
 * LoginRateLimitPanel — 登入限流 (admin.ts:2946-2986 renderLoginRateLimit).
 */
import { computed, ref, watch, type ComputedRef } from "vue";
import { payloadOf, usePanelContext } from "../../panel";
import { can } from "../../sections";
import { opsInteger } from "../../validate";
import type { AdminLoginRateLimitData } from "../../types";

const { store, ui } = usePanelContext();

const data: ComputedRef<AdminLoginRateLimitData | null> = computed(() => payloadOf(store.sectionResult, "login-rate-limit"));
const canWrite = computed(() => can(store.session, "settings.write"));

const form = ref({ attempts: "", windowSeconds: "", cooldownSeconds: "" });
const busy = ref(false);

watch(data, (value) => {
  if (!value) return;
  form.value = {
    attempts: value.attempts === null ? "" : String(value.attempts),
    windowSeconds: value.windowSeconds === null ? "" : String(value.windowSeconds),
    cooldownSeconds: value.cooldownSeconds === null ? "" : String(value.cooldownSeconds),
  };
}, { immediate: true });

async function save(): Promise<void> {
  if (busy.value || !canWrite.value) return;
  busy.value = true;
  try {
    await ui.api.saveLoginRateLimit({
      attempts: opsInteger(form.value.attempts, "時間窗內允許次數", 1, 100),
      window_seconds: opsInteger(form.value.windowSeconds, "時間窗（秒）", 60, 3600),
      cooldown_seconds: opsInteger(form.value.cooldownSeconds, "冷卻（秒）", 30, 86400),
    });
    store.showNotice("登入限流政策已儲存，後續要求立即套用。");
    await store.loadSection();
  } catch (cause) {
    store.showNotice(cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。", true);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div v-if="data">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>全站登入限流</h2>
          <p>成功與失敗都計數；登入啟動與 callback 各自計算，超限請求不延長冷卻。</p>
        </div>
      </div>
      <p class="panel-copy">預設以 TCP 來源 IP 分組，代理訪客共享額度；部署者可依文件明確啟用可信代理來源 IP，依訪客分開計數。政策存於加密資料庫，下一次要求生效；既有冷卻不提前解除。</p>
      <form class="retention-form" @submit.prevent="save">
        <div class="form-fields">
          <div class="form-field">
            <label for="login-limit-attempts">時間窗內允許次數</label>
            <input id="login-limit-attempts" v-model="form.attempts" type="number" min="1" max="100" step="1" required :disabled="!canWrite || busy">
            <p class="field-help">1–100</p>
          </div>
          <div class="form-field">
            <label for="login-limit-window">時間窗（秒）</label>
            <input id="login-limit-window" v-model="form.windowSeconds" type="number" min="60" max="3600" step="1" required :disabled="!canWrite || busy">
            <p class="field-help">60–3600</p>
          </div>
          <div class="form-field">
            <label for="login-limit-cooldown">冷卻（秒）</label>
            <input id="login-limit-cooldown" v-model="form.cooldownSeconds" type="number" min="30" max="86400" step="1" required :disabled="!canWrite || busy">
            <p class="field-help">30–86400</p>
          </div>
        </div>
        <div class="form-actions">
          <button type="submit" class="button primary" :disabled="!canWrite || busy">儲存登入限流</button>
        </div>
      </form>
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
