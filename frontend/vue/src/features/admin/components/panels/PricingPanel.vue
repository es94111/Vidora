<script setup lang="ts">
/**
 * PricingPanel — 模型單價 (admin-operations.ts:255 note, :388-465 rows +
 * auto price catalog, :916-945 pricing editor).
 *
 * X28/M05: prices are decimal strings displayed as-is; deleting a price
 * turns future requests into 未知成本 ("不會以零計價") and existing estimates
 * keep their write-time snapshot. The auto catalog sync reports added/
 * updated/removed counts plus optional backfill (single-shot POST).
 */
import { computed, ref, type ComputedRef, type Ref } from "vue";
import AdminTable from "../AdminTable.vue";
import AdminPagination from "../AdminPagination.vue";
import AdminEditorDialog from "../AdminEditorDialog.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { pricingRow, PRICING_HEADERS } from "../../rows";
import { number } from "../../format";
import { SECTIONS, can } from "../../sections";
import { opsDecimal } from "../../validate";
import type { AdminTableModel } from "../../rowModel";
import type { AdminListPayload, AdminOpCatalog, AdminPricingRow } from "../../types";

const { store, ui, clock, runAction } = usePanelContext();

const data: ComputedRef<AdminListPayload<AdminPricingRow> | null> = computed(() => payloadOf(store.sectionResult, "pricing"));
const catalog: ComputedRef<AdminOpCatalog | null> = computed(() => data.value?.catalog ?? null);
const canWrite = computed(() => can(store.session, "pricing.write"));

const handlers = {
  edit(price: AdminPricingRow) {
    openEditor(price);
  },
  remove(price: AdminPricingRow) {
    void runAction(`pricing-delete:${price.id}`, {
      title: "刪除這筆模型單價？",
      message: "未來的請求若沒有其他完全符合的單價，將被標示為未知成本，不會以零計價。既有估算保留請求當下的單價快照，不會變更。",
      label: "確認刪除",
      destructive: true,
      call: () => ui.api.deletePricing(price.id),
      success: "模型單價已刪除。",
    });
  },
};

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "模型單價",
  headers: PRICING_HEADERS,
  rows: (data.value?.items ?? []).map((price) => pricingRow(price, { clock, capabilities: store.session?.adminCapabilities ?? [] }, handlers)),
}));

const catalogTable: ComputedRef<AdminTableModel> = computed(() => {
  const state = catalog.value;
  const statusLabels: Record<string, [string, string]> = { current: ["已同步", "ok"], error: ["同步失敗", "error"], never: ["尚未同步", "muted"] };
  const [statusText, statusTone] = state ? (statusLabels[state.status] ?? ["等待同步", "warning"]) : ["等待同步", "warning"];
  const badges = state?.stale
    ? [{ label: statusText, tone: statusTone as "ok" | "warning" | "error" | "teal" | "muted" }, { label: "已超過更新間隔", tone: "warning" as const }]
    : [{ label: statusText, tone: statusTone as "ok" | "warning" | "error" | "teal" | "muted" }];
  const rows = state ? [
    { key: "status", cells: [{ kind: "badges" as const, badges }] },
    { key: "count", cells: [{ kind: "text" as const, text: "目錄筆數" }, { kind: "text" as const, text: number(state.rowCount) }] },
    { key: "fetched", cells: [{ kind: "text" as const, text: "最後成功同步" }, { kind: "text" as const, text: clock.format(state.fetchedAt) }] },
    { key: "checked", cells: [{ kind: "text" as const, text: "最後檢查" }, { kind: "text" as const, text: clock.format(state.checkedAt) }] },
    {
      key: "auto",
      cells: [
        { kind: "text" as const, text: "自動更新" },
        { kind: "text" as const, text: state.autoSyncHours ? `每 ${number(state.autoSyncHours)} 小時` : "自動同步已停用，仍可手動同步" },
      ],
    },
    {
      key: "source",
      cells: [
        { kind: "text" as const, text: "價格來源" },
        state.sourceUrl
          ? { kind: "actions" as const, actions: [{ label: state.sourceUrl, href: state.sourceUrl }] }
          : { kind: "text" as const, text: "—" },
      ],
    },
  ] : [];
  return { caption: "自動價格目錄狀態", headers: ["項目", "內容"], rows };
});

/** admin-operations.ts:421-432 — sync verdict copy per catalog status. */
function syncSuccess(result: { sync?: { status: string | null; backfilled: number | null; rowCount: number | null; added: number | null; updated: number | null; removed: number | null } | null }): string {
  const sync = result.sync ?? {
    status: "", backfilled: 0, rowCount: 0, added: 0, updated: 0, removed: 0,
  };
  const backfill = (sync.backfilled ?? 0) > 0 ? `，並補算 ${number(sync.backfilled)} 筆歷史請求金額` : "";
  if (sync.status === "not_modified") return `價格目錄已是最新，無需更新${backfill}。`;
  if (sync.status === "unchanged") return `價格目錄已重新檢查，共 ${number(sync.rowCount)} 筆${backfill}。`;
  return `價格目錄已更新：新增 ${number(sync.added)}、變更 ${number(sync.updated)}、移除 ${number(sync.removed)} 筆，共 ${number(sync.rowCount)} 筆${backfill}。`;
}

function syncCatalog(): void {
  void runAction("pricing-sync", {
    call: () => ui.api.syncPricing(),
    success: syncSuccess,
  });
}

/* ── pricing editor (admin-operations.ts:916-945) ────────────────────── */

interface EditorState {
  price: AdminPricingRow | null;
  serviceId: string;
  model: string;
  inputUsd: string;
  outputUsd: string;
  baseline: string;
}

const editorOpen = ref(false);
const editorBusy = ref(false);
const editorError: Ref<string> = ref("");
const editor: Ref<EditorState | null> = ref(null);

function snapshot(state: EditorState): string {
  return JSON.stringify([state.serviceId, state.model, state.inputUsd, state.outputUsd]);
}

function openEditor(price: AdminPricingRow | null): void {
  if (!canWrite.value || editorOpen.value) return;
  const state: EditorState = {
    price,
    serviceId: price?.serviceId ?? "",
    model: price?.model ?? "",
    inputUsd: price?.inputUsdPerMillion ?? "",
    outputUsd: price?.outputUsdPerMillion ?? "",
    baseline: "",
  };
  state.baseline = snapshot(state);
  editor.value = state;
  editorError.value = "";
  editorOpen.value = true;
  store.guards.editorOpen = true;
}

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
    await ui.api.savePricing(state.price, {
      service_id: state.serviceId.trim(),
      model: state.model.trim(),
      input_usd_per_million: opsDecimal(state.inputUsd, "輸入單價"),
      output_usd_per_million: opsDecimal(state.outputUsd, "輸出單價"),
    });
    closeEditor();
    store.showNotice("變更已儲存。");
    await store.loadSection();
  } catch (cause) {
    editorError.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  } finally {
    editorBusy.value = false;
    store.guards.editorBusy = false;
  }
}

function create(): void {
  openEditor(null);
}

function summary(): string {
  const list = data.value;
  if (!list) return "";
  const first = list.total ? list.offset + 1 : 0;
  const last = list.offset + list.items.length;
  return list.total
    ? `共 ${list.total.toLocaleString("zh-TW")} 筆 · 顯示 ${first.toLocaleString("zh-TW")}–${last.toLocaleString("zh-TW")} 筆`
    : "共 0 筆";
}

/** AdminShell leave gate (panel.ts): resolves true only when actually closed. */
async function discardGuard(): Promise<boolean> {
  await requestClose();
  return !editorOpen.value;
}

defineExpose({ create, discardGuard });
</script>

<template>
  <div>
    <p class="inline-note">手動單價以服務 ID＋模型完全匹配並優先使用；未匹配時才以正規化模型名稱查詢自動目錄。目錄定期同步 models.dev（美元／每百萬 token）；快取輸入採 cache_read，批次價格未提供時留空；長內容分級價格目前採基礎級距。變更只影響後續請求，歷史估算保留寫入當下快照，不會追溯重算。沒有匹配單價的請求標示為未知，不視為零。</p>

    <section v-if="catalog" class="panel">
      <div class="panel-heading">
        <div>
          <h2>自動價格目錄</h2>
          <p>定期同步 models.dev 價格目錄；手動單價優先，未匹配時才使用目錄價格。</p>
        </div>
        <button v-if="canWrite" type="button" class="button secondary small" :disabled="store.isPending('pricing-sync')" @click="syncCatalog">立即同步</button>
      </div>
      <AdminTable :model="catalogTable" :heading-for="(label) => label" :display-value="(value) => value" />
      <p v-if="catalog.lastSourceUrl && catalog.lastSourceUrl !== catalog.sourceUrl" class="inline-note">價格來源已變更；目前仍使用上次同步的目錄，下一次同步會改用新來源。</p>
      <p v-if="catalog.error" class="inline-note">最近一次同步錯誤：{{ catalog.error }}</p>
    </section>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>手動單價</h2>
          <p>完全匹配的服務 ID＋模型優先於自動目錄，適合覆寫特定服務的價格。</p>
        </div>
      </div>
      <div class="list-toolbar">
        <p class="list-summary">{{ summary() }}</p>
      </div>
      <div v-if="!data || !data.items.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>尚未設定手動模型單價</h2>
        <p>未匹配手動單價時會使用自動價格目錄；也可使用「新增模型單價」覆寫特定服務與模型。</p>
      </div>
      <AdminTable v-else :model="tableModel" :heading-for="(label) => label" :display-value="(value) => value" />
      <AdminPagination
        v-if="data"
        :label="SECTIONS.pricing.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('pricing', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('pricing', offset); store.loadSection(); }"
      />
    </section>

    <AdminEditorDialog
      :open="editorOpen && editor !== null"
      :title="editor?.price ? '編輯模型單價' : '新增模型單價'"
      description="輸入與輸出 Token 分開計價，單位皆為每百萬 Token 的 USD。"
      :busy="editorBusy"
      :error="editorError"
      @save="save"
      @request-close="requestClose"
    >
      <template v-if="editor">
        <div class="form-field">
          <label for="pricing-service">服務 ID</label>
          <input id="pricing-service" v-model="editor.serviceId" type="text" required maxlength="160" autocomplete="off" :disabled="Boolean(editor.price) || editorBusy">
          <p class="field-help">{{ editor.price ? '服務 ID 與模型是價格識別鍵，編輯時不可變更；如需變更請刪除後新增。' : '必須與 AI 服務的識別碼完全相符，區分大小寫。' }}</p>
        </div>
        <div class="form-field">
          <label for="pricing-model">模型 ID</label>
          <input id="pricing-model" v-model="editor.model" type="text" required maxlength="160" autocomplete="off" :disabled="Boolean(editor.price) || editorBusy">
          <p class="field-help">必須與供應商模型名稱完全相符；不做模糊比對或預設回退。</p>
        </div>
        <div class="form-field">
          <label for="pricing-input">每百萬輸入 Token 單價（USD）</label>
          <input id="pricing-input" v-model="editor.inputUsd" type="text" inputmode="decimal" required maxlength="32" autocomplete="off" :disabled="editorBusy">
          <p class="field-help">非負十進位字串，最多 6 位小數，最大 1,000,000,000。</p>
        </div>
        <div class="form-field">
          <label for="pricing-output">每百萬輸出 Token 單價（USD）</label>
          <input id="pricing-output" v-model="editor.outputUsd" type="text" inputmode="decimal" required maxlength="32" autocomplete="off" :disabled="editorBusy">
          <p class="field-help">非負十進位字串，最多 6 位小數，最大 1,000,000,000。</p>
        </div>
        <p class="inline-note">價格變更只影響後續請求；既有估算保留寫入當下快照，不會追溯重算。刪除單價可能讓未來請求變成未知成本，未知不會當作零。</p>
      </template>
    </AdminEditorDialog>
  </div>
</template>
