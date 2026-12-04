<script setup lang="ts">
/**
 * TunnelPanel — Cloudflare Tunnel 整合設定。
 *
 * 比照 MegaS4Panel 的 token 處理：tunnel token 是 write-only（「留空以
 * 保留現有 token」），只顯示是否已設定，絕不持久化到瀏覽器。與 MEGA
 * S4 不同，設定儲存後立即生效、不需重啟：啟用會啟動 supervisor（本機
 * 健康檢查通過才真正拉起 cloudflared），停用會立刻停止 cloudflared。
 * supervisor 的即時狀態以輕量輪詢更新（只合併狀態欄位，不經
 * store.loadSection，避免把管理員正在輸入的 token 每幾秒吃掉）。
 */
import { computed, onBeforeUnmount, reactive, ref, watch, type ComputedRef } from "vue";
import { errorPresentation } from "../../../../api/errors";
import { payloadOf, usePanelContext } from "../../panel";
import { can } from "../../sections";
import type { AdminTunnelStatus } from "../../types";

const { store, ui, clock } = usePanelContext();

const data: ComputedRef<AdminTunnelStatus | null> = computed(() => payloadOf(store.sectionResult, "cloudflare-tunnel"));
const canWrite = computed(() => can(store.session, "settings.write"));
const busy = ref(false);

const form = reactive({
  enabled: false,
  token: "",
});

watch(data, (value) => {
  if (!value) return;
  form.enabled = value.enabled;
  form.token = "";
}, { immediate: true });

function clearToken(): void {
  form.token = "";
}

function formBody(): Record<string, unknown> {
  const body: Record<string, unknown> = { enabled: form.enabled };
  const token = form.token.trim();
  if (token) body.token = token;
  return body;
}

function failure(cause: unknown): string {
  const presentation = errorPresentation(cause);
  if (presentation.quiet) return "";
  if (cause instanceof Error) return cause.message;
  return presentation.message;
}

function notifyFailure(cause: unknown): void {
  const message = failure(cause);
  if (message) store.showNotice(message, true);
}

async function save(): Promise<void> {
  if (busy.value || !canWrite.value || !data.value) return;
  busy.value = true;
  try {
    await ui.api.saveTunnel(formBody());
    clearToken();
    store.showNotice("Cloudflare Tunnel 設定已儲存，立即生效（不需重啟）。");
    await store.loadSection();
  } catch (cause) {
    notifyFailure(cause);
  } finally {
    busy.value = false;
  }
}

// 即時狀態有自己的顯示狀態：輪詢走 getTunnel 輕量讀取、只合併狀態欄
// 位，不觸發上面的 watch(data) 重置表單。
const liveView = reactive({
  state: "",
  lastError: "",
});

function applyLiveStatus(status: AdminTunnelStatus): void {
  liveView.state = status.state;
  liveView.lastError = status.lastError;
}

watch(data, (value) => {
  if (value) applyLiveStatus(value);
}, { immediate: true });

async function pollStatus(): Promise<void> {
  try {
    applyLiveStatus(await ui.api.getTunnel());
  } catch {
    // 輪詢失敗不打擾使用者：狀態暫停更新，下一輪再試。
  }
}

const statusPoll = window.setInterval(() => {
  if (!document.hidden) void pollStatus();
}, 5000);

const stateLabel = computed(() => {
  switch (liveView.state) {
    case "running": return "運行中（cloudflared 在線）";
    case "suspended-unhealthy": return "已暫停（本機健康檢查失敗，tunnel 已中斷）";
    case "ineligible": return "未參與（部署角色非 active，這台不加入 tunnel）";
    case "stopped": return "已停止（等待本機健康檢查通過）";
    case "error": return "錯誤";
    case "disabled": return "未啟用";
    default: return liveView.state || "—";
  }
});

onBeforeUnmount(() => {
  clearToken();
  window.clearInterval(statusPoll);
});
</script>

<template>
  <div v-if="data" class="retention-layout">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>Cloudflare Tunnel 連線設定</h2>
          <p>目前狀態：{{ stateLabel }}；tunnel token 只顯示是否已設定，不回讀。</p>
        </div>
      </div>
      <p class="panel-copy">啟用後，Vidora 會以子程序方式管理 cloudflared（remotely-managed tunnel），讓這台 Vidora 成為 tunnel 的一個 replica。supervisor 每 10 秒檢查本機 /readyz：連續 3 次失敗就停止 cloudflared，這台 replica 隨即從 tunnel 下線，Cloudflare 改把流量送到其他健康的 replica；連續 2 次恢復後自動重新上線。設定儲存立即生效，不需重啟。</p>
      <form class="retention-form" @submit.prevent="save">
        <div class="form-fields">
          <label class="check-field">
            <input v-model="form.enabled" type="checkbox" :disabled="!canWrite || busy">
            啟用 Cloudflare Tunnel 整合
          </label>
          <div class="form-field">
            <label for="tunnel-token">Tunnel Token</label>
            <input
              id="tunnel-token"
              v-model="form.token"
              type="password"
              maxlength="4096"
              autocomplete="new-password"
              :placeholder="data.hasToken ? '留空以保留現有 token' : '貼上 Cloudflare 提供的 tunnel token'"
              :disabled="!canWrite || busy"
            >
            <p class="field-help">狀態：{{ data.hasToken ? '已設定（加密保存）' : '未設定' }}。Token 加密存放在資料庫，不會回傳到瀏覽器；請勿把 token 貼到聊天或日誌。</p>
          </div>
        </div>
        <div class="form-actions">
          <button type="submit" class="button primary" :disabled="!canWrite || busy">儲存設定</button>
        </div>
      </form>
      <div class="form-fields">
        <p v-if="liveView.lastError" class="form-error">最後錯誤：{{ liveView.lastError }}</p>
        <p v-if="data.updatedAt" class="panel-copy">設定最後更新：{{ clock.format(data.updatedAt) }}</p>
      </div>
      <p class="inline-note">開通步驟：在 Cloudflare 後台建立 remotely-managed tunnel、把 public hostname 指向 localhost 上 Vidora 的連接埠，再把 token 貼到這裡。完整說明見 docs/cloudflare-tunnel.md。</p>
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
