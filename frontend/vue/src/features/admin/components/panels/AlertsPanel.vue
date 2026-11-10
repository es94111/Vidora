<script setup lang="ts">
/**
 * AlertsPanel — 異常通知 (admin-operations.ts:250 note, :299-345 rows,
 * :715-783 alert settings).
 *
 * M08: 確認 (acknowledge) is a single-shot PUT per alert id ("已確認此通知；
 * 後續再次發生時會重新提醒。"); the settings editor keeps the webhook URL
 * write-only — it is never read back (M03/X16) and clearing it requires
 * Webhook to be off first.
 */
import { computed, ref, watch, type ComputedRef, type Ref } from "vue";
import AdminTable from "../AdminTable.vue";
import AdminFilters from "../AdminFilters.vue";
import AdminPagination from "../AdminPagination.vue";
import AdminEditorDialog from "../AdminEditorDialog.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { alertRow, ALERT_HEADERS } from "../../rows";
import { alertFields } from "../../detail";
import { detailText } from "../../format";
import { FILTERS, SECTIONS, can } from "../../sections";
import { opsInteger } from "../../validate";
import type { AdminTableModel } from "../../rowModel";
import type { AdminAlertRow, AdminAlertSettings, AdminListPayload } from "../../types";

const { store, ui, clock, runAction } = usePanelContext();

const data: ComputedRef<AdminListPayload<AdminAlertRow> | null> = computed(() => payloadOf(store.sectionResult, "alerts"));
const page = computed(() => store.pageState("alerts"));
const canSettings = computed(() => can(store.session, "settings.write"));

const handlers = {
  show(alert: AdminAlertRow) {
    const metadataText = alert.metadata === undefined ? "唯讀角色不顯示中繼資料。" : detailText(alert.metadata);
    ui.detail.show("通知詳情", alertFields(alert, metadataText, clock));
  },
  acknowledge(alert: AdminAlertRow) {
    void runAction(`alert-ack:${alert.id}`, {
      call: () => ui.api.acknowledgeAlert(alert.id),
      success: "已確認此通知；後續再次發生時會重新提醒。",
    });
  },
};

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: SECTIONS.alerts.title,
  headers: ALERT_HEADERS,
  rows: (data.value?.items ?? []).map((alert) => alertRow(alert, { clock, capabilities: store.session?.adminCapabilities ?? [] }, handlers)),
}));

/* ── settings editor (admin-operations.ts:715-783) ───────────────────── */

interface SettingsState {
  enabled: boolean;
  failureEnabled: boolean;
  failureLookback: string;
  failureThreshold: string;
  failureSamples: string;
  stuckEnabled: boolean;
  stuckMinutes: string;
  quotaEnabled: boolean;
  quotaPercent: string;
  rateLimitEnabled: boolean;
  rateLimitSamples: string;
  loginRiskEnabled: boolean;
  loginRiskEvents: string;
  budgetEnabled: boolean;
  cooldown: string;
  webhookEnabled: boolean;
  webhookUrl: string;
  clearWebhookUrl: boolean;
  webhookUrlConfigured: boolean;
  webhookSecretReady: boolean;
  baseline: string;
}

const editorOpen = ref(false);
const editorBusy = ref(false);
const editorError: Ref<string> = ref("");
const editor: Ref<SettingsState | null> = ref(null);

function snapshot(state: SettingsState): string {
  // URL is snapshotted as presence only — never captured (X16).
  return JSON.stringify([
    state.enabled, state.failureEnabled, state.failureLookback, state.failureThreshold,
    state.failureSamples, state.stuckEnabled, state.stuckMinutes, state.quotaEnabled,
    state.quotaPercent, state.rateLimitEnabled, state.rateLimitSamples, state.loginRiskEnabled,
    state.loginRiskEvents, state.budgetEnabled, state.cooldown, state.webhookEnabled,
    Boolean(state.webhookUrl), state.clearWebhookUrl,
  ]);
}

async function openEditor(): Promise<void> {
  if (!canSettings.value || editorOpen.value) return;
  try {
    const settings: AdminAlertSettings = await ui.api.getAlertSettings();
    const state: SettingsState = {
      enabled: settings.enabled,
      failureEnabled: settings.failureEnabled,
      failureLookback: String(settings.failureLookbackMinutes ?? ""),
      failureThreshold: String(settings.failureThresholdPercent ?? ""),
      failureSamples: String(settings.failureMinSamples ?? ""),
      stuckEnabled: settings.stuckEnabled,
      stuckMinutes: String(settings.stuckMinutes ?? ""),
      quotaEnabled: settings.quotaEnabled,
      quotaPercent: String(settings.quotaPercent ?? ""),
      rateLimitEnabled: settings.rateLimitEnabled,
      rateLimitSamples: String(settings.rateLimitMinSamples ?? ""),
      loginRiskEnabled: settings.loginRiskEnabled,
      loginRiskEvents: String(settings.loginRiskMinEvents ?? ""),
      budgetEnabled: settings.budgetEnabled,
      cooldown: String(settings.cooldownMinutes ?? ""),
      webhookEnabled: settings.webhookEnabled,
      webhookUrl: "",
      clearWebhookUrl: false,
      webhookUrlConfigured: settings.webhookUrlConfigured,
      webhookSecretReady: settings.webhookSecretReady,
      baseline: "",
    };
    state.baseline = snapshot(state);
    editor.value = state;
    editorError.value = "";
    editorOpen.value = true;
    store.guards.editorOpen = true;
  } catch (cause) {
    store.showNotice(cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。", true);
  }
}

/** admin-operations.ts:757-761 syncClear — clearing needs Webhook off. */
const clearDisabled = computed(() => editor.value?.webhookEnabled ?? true);

watch(() => editor.value?.webhookEnabled, (enabled) => {
  if (enabled && editor.value) {
    editor.value.clearWebhookUrl = false;
  }
});

async function requestClose(): Promise<void> {
  if (editorBusy.value) return;
  if (editor.value && snapshot(editor.value) !== editor.value.baseline) {
    const accepted = await ui.confirm.confirm(
      "放棄尚未儲存的變更？",
      "這些變更尚未送出，離開後需要重新輸入。新輸入的金鑰也會被清除。",
      "放棄變更",
    );
    if (!accepted) return;
  }
  closeEditor();
}

function closeEditor(): void {
  if (editor.value) editor.value.webhookUrl = "";
  editorOpen.value = false;
  store.guards.editorOpen = false;
  editor.value = null;
  editorError.value = "";
}

async function save(): Promise<void> {
  const state = editor.value;
  if (!state || editorBusy.value) return;
  editorBusy.value = true;
  store.guards.editorBusy = true;
  editorError.value = "";
  try {
    const url = state.webhookUrl.trim();
    if (url && state.clearWebhookUrl) throw new Error("請勿同時輸入新 URL 與勾選清除。");
    if (state.clearWebhookUrl && state.webhookEnabled) throw new Error("請先停用 Webhook，才能清除已設定的 URL。");
    const body: Record<string, unknown> = {
      enabled: state.enabled,
      failure_enabled: state.failureEnabled,
      failure_lookback_minutes: opsInteger(state.failureLookback, "失敗率回看區間", 1, 10080),
      failure_threshold_percent: opsInteger(state.failureThreshold, "失敗率門檻", 1, 100),
      failure_min_samples: opsInteger(state.failureSamples, "最少完成樣本數", 1, 100000),
      stuck_enabled: state.stuckEnabled,
      stuck_minutes: opsInteger(state.stuckMinutes, "工作停滯門檻", 1, 10080),
      quota_enabled: state.quotaEnabled,
      quota_percent: opsInteger(state.quotaPercent, "額度警示比例", 1, 100),
      rate_limit_enabled: state.rateLimitEnabled,
      rate_limit_min_samples: opsInteger(state.rateLimitSamples, "API 限流最少拒絕次數", 1, 100000),
      login_risk_enabled: state.loginRiskEnabled,
      login_risk_min_events: opsInteger(state.loginRiskEvents, "高風險登入最少事件數", 1, 1000),
      budget_enabled: state.budgetEnabled,
      cooldown_minutes: opsInteger(state.cooldown, "再次提醒間隔", 1, 10080),
      webhook_enabled: state.webhookEnabled,
    };
    if (url) body.webhook_url = url;
    else if (state.clearWebhookUrl) body.webhook_url = "";
    if (state.webhookEnabled && !url && !state.webhookUrlConfigured) {
      throw new Error("啟用 Webhook 前請先設定公開 HTTPS URL。");
    }
    await ui.api.saveAlertSettings(body);
    state.webhookUrl = "";
    closeEditor();
    store.showNotice("變更已儲存。");
    await store.loadSection();
  } catch (cause) {
    editorError.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  } finally {
    if (editor.value) editor.value.webhookUrl = "";
    editorBusy.value = false;
    store.guards.editorBusy = false;
  }
}

/** AdminShell leave gate (panel.ts): resolves true only when actually closed. */
async function discardGuard(): Promise<boolean> {
  await requestClose();
  return !editorOpen.value;
}

defineExpose({ discardGuard });
</script>

<template>
  <div>
    <p class="inline-note">通知會保留於後台，Webhook 為選用功能。URL 不會回讀，簽章密鑰由部署環境設定；Webhook 採 at-least-once 傳遞，接收端請以 Idempotency-Key 去重。唯讀角色只會看見遮蔽後的內容。</p>
    <section class="panel">
      <AdminFilters
        section="alerts"
        :specs="FILTERS.alerts"
        :values="page.filters"
        :label="SECTIONS.alerts.title"
        @apply="(values) => { store.setFilters('alerts', values); store.loadSection(); }"
        @reset="store.resetFilters('alerts'); store.loadSection()"
      />
      <div class="list-toolbar">
        <p class="list-summary">共 {{ (data?.total ?? 0).toLocaleString('zh-TW') }} 筆</p>
        <div class="row-actions">
          <button v-if="canSettings" type="button" class="button secondary small" @click="openEditor">通知設定</button>
        </div>
      </div>
      <div v-if="!data || !data.items.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>目前沒有符合條件的通知</h2>
        <p>系統會依設定定期檢查失敗率、停滯工作、請求配額與月預算；調整篩選條件或稍後重新整理。</p>
      </div>
      <AdminTable v-else :model="tableModel" :heading-for="(label) => label" :display-value="(value) => value" />
      <AdminPagination
        v-if="data"
        :label="SECTIONS.alerts.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('alerts', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('alerts', offset); store.loadSection(); }"
      />
    </section>

    <AdminEditorDialog
      :open="editorOpen && editor !== null"
      title="通知設定"
      description="調整後台通知條件與選用 Webhook。儲存會立即套用；Webhook URL 不會回讀，亦不會存入瀏覽器。"
      :busy="editorBusy"
      :error="editorError"
      @save="save"
      @request-close="requestClose"
      @clear-sensitive="() => { if (editor) editor.webhookUrl = ''; }"
    >
      <template v-if="editor">
        <label class="check-field"><input v-model="editor.enabled" type="checkbox" :disabled="editorBusy">啟用通知評估</label>
        <label class="check-field"><input v-model="editor.failureEnabled" type="checkbox" :disabled="editorBusy">檢查 AI 失敗率</label>
        <div class="form-field">
          <label for="alert-lookback">失敗率回看區間（分鐘）</label>
          <input id="alert-lookback" v-model="editor.failureLookback" type="number" min="1" max="10080" step="1" required :disabled="editorBusy">
        </div>
        <div class="form-field">
          <label for="alert-threshold">失敗率門檻（%）</label>
          <input id="alert-threshold" v-model="editor.failureThreshold" type="number" min="1" max="100" step="1" required :disabled="editorBusy">
        </div>
        <div class="form-field">
          <label for="alert-samples">最少完成樣本數</label>
          <input id="alert-samples" v-model="editor.failureSamples" type="number" min="1" max="100000" step="1" required :disabled="editorBusy">
        </div>
        <label class="check-field"><input v-model="editor.stuckEnabled" type="checkbox" :disabled="editorBusy">檢查停滯工作</label>
        <div class="form-field">
          <label for="alert-stuck">工作停滯門檻（分鐘）</label>
          <input id="alert-stuck" v-model="editor.stuckMinutes" type="number" min="1" max="10080" step="1" required :disabled="editorBusy">
        </div>
        <label class="check-field"><input v-model="editor.quotaEnabled" type="checkbox" :disabled="editorBusy">檢查請求額度</label>
        <div class="form-field">
          <label for="alert-quota">額度警示比例（%）</label>
          <input id="alert-quota" v-model="editor.quotaPercent" type="number" min="1" max="100" step="1" required :disabled="editorBusy">
        </div>
        <label class="check-field"><input v-model="editor.rateLimitEnabled" type="checkbox" :disabled="editorBusy">檢查 API 限流觸發</label>
        <div class="form-field">
          <label for="alert-rate-samples">15 分鐘內最少拒絕次數</label>
          <input id="alert-rate-samples" v-model="editor.rateLimitSamples" type="number" min="1" max="100000" step="1" required :disabled="editorBusy">
        </div>
        <label class="check-field"><input v-model="editor.loginRiskEnabled" type="checkbox" :disabled="editorBusy">檢查高風險登入活動</label>
        <div class="form-field">
          <label for="alert-login-events">15 分鐘內最少高風險事件</label>
          <input id="alert-login-events" v-model="editor.loginRiskEvents" type="number" min="1" max="1000" step="1" required :disabled="editorBusy">
        </div>
        <label class="check-field"><input v-model="editor.budgetEnabled" type="checkbox" :disabled="editorBusy">顯示月預算警示</label>
        <div class="form-field">
          <label for="alert-cooldown">同條件再次提醒間隔（分鐘）</label>
          <input id="alert-cooldown" v-model="editor.cooldown" type="number" min="1" max="10080" step="1" required :disabled="editorBusy">
        </div>
        <label class="check-field"><input v-model="editor.webhookEnabled" type="checkbox" :disabled="editorBusy">啟用 HTTPS Webhook 投遞</label>
        <div class="form-field">
          <label for="alert-webhook-url">Webhook URL（只寫入，不會回讀）</label>
          <input
            id="alert-webhook-url"
            v-model="editor.webhookUrl"
            type="url"
            maxlength="2048"
            autocomplete="off"
            spellcheck="false"
            autocapitalize="none"
            :placeholder="editor.webhookUrlConfigured ? '已設定；留白保留現有 URL' : 'https://example.com/hooks/vidora'"
            :disabled="editorBusy"
          >
          <p class="field-help">僅接受公開 HTTPS、連接埠 443、無使用者資訊／查詢字串／片段。留白會保留現有 URL；不會回傳或顯示既有值。</p>
        </div>
        <label class="check-field">
          <input v-model="editor.clearWebhookUrl" type="checkbox" :disabled="editorBusy || clearDisabled">
          清除已設定的 Webhook URL（僅能在停用 Webhook 時執行）
        </label>
        <p class="inline-note">Webhook URL：{{ editor.webhookUrlConfigured ? '已設定（不回讀）' : '尚未設定' }}；簽章密鑰：{{ editor.webhookSecretReady ? '已由部署環境設定' : '未設定（選用）' }}。Webhook 採 at-least-once 投遞，接收端應使用 Idempotency-Key 去重。</p>
        <p class="inline-note">通知種類涵蓋 AI 失敗率、停滯工作、請求配額、API 限流觸發、高風險登入活動與月預算；月預算門檻由「月預算」頁面管理，此處不重複設定。通知評估與清理由伺服器定期維護執行。</p>
      </template>
    </AdminEditorDialog>
  </div>
</template>
