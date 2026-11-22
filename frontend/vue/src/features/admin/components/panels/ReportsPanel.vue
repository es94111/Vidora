<script setup lang="ts">
/**
 * ReportsPanel — 成本與預算報表 (admin-operations.ts:437-503 costs,
 * :543-621 quality, :623-636 budgets, :946-975 budget editor).
 *
 * X28/M05: unknown stays unknown — a missing cost renders "—", unknown
 * token counts keep "—", `estimate_complete: false` says so explicitly and
 * no precise figure is fabricated from partial data. Decimal amounts stay
 * the server's strings (no float round-trip).
 */
import { computed, onBeforeUnmount, ref, shallowRef, type ComputedRef, type Ref } from "vue";
import AdminFilters from "../AdminFilters.vue";
import AdminTable from "../AdminTable.vue";
import AdminEditorDialog from "../AdminEditorDialog.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { costsOwnerRowCells, COSTS_OWNER_HEADERS, QUALITY_HEADERS, qualityRowCells } from "../../rows";
import { number, opsUsd } from "../../format";
import { FILTERS, SECTIONS, can, canView } from "../../sections";
import { opsDecimal, opsOwnerBudgets } from "../../validate";
import type { AdminTableModel } from "../../rowModel";
import type { AdminBudgetsData, AdminCostsData, AdminQualityData } from "../../types";

const props = defineProps<{
  kind: "costs" | "quality" | "budgets";
}>();

const { store, ui, clock, navigate } = usePanelContext();

const costs: ComputedRef<AdminCostsData | null> = computed(() => payloadOf(store.sectionResult, "costs"));
const quality: ComputedRef<AdminQualityData | null> = computed(() => payloadOf(store.sectionResult, "quality"));
const budgets: ComputedRef<AdminBudgetsData | null> = computed(() => payloadOf(store.sectionResult, "budgets"));
const page = computed(() => store.pageState(props.kind));

const canEditBudgets = computed(() => can(store.session, "budgets.write"));

function budgetValue(budget: { budgetUsd: string | null; reached: boolean } | null | undefined): string {
  if (!budget || budget.budgetUsd === null) return "未設定";
  return budget.reached ? "已警示" : "未達門檻";
}

const ownerTable: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "每位使用者 AI 成本估算",
  headers: COSTS_OWNER_HEADERS,
  rows: (costs.value?.owners ?? []).map((owner) => ({
    key: owner.owner,
    cells: costsOwnerRowCells(owner),
  })),
}));

const unpricedTable: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "缺少單價的模型",
  headers: ["模型", "服務", "未知請求"],
  rows: (costs.value?.unpriced ?? []).map((row) => ({
    key: `${row.serviceId ?? ""}:${row.model ?? ""}`,
    cells: [
      { kind: "text", text: row.model || "模型未回報" },
      { kind: "text", text: row.serviceId || "—" },
      { kind: "text", text: number(row.requests) },
    ],
  })),
}));

const qualityTable: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "服務品質分析",
  headers: QUALITY_HEADERS,
  rows: (quality.value?.items ?? []).map((item) => ({
    key: `${item.serviceId ?? ""}:${item.model ?? ""}`,
    cells: qualityRowCells(item),
  })),
}));

const budgetOwnerTable: ComputedRef<AdminTableModel> = computed(() => {
  const owners = Object.entries(budgets.value?.perOwnerUsd ?? {}).sort(([a], [b]) => a.localeCompare(b));
  return {
    caption: "每位使用者月預算",
    headers: ["使用者", "月預算（USD）"],
    rows: owners.map(([owner, amount]) => ({
      key: owner,
      cells: [{ kind: "text", text: owner }, { kind: "text", text: opsUsd(amount) }],
    })),
  };
});

/* ── budget editor (admin-operations.ts:946-975) ─────────────────────── */

interface BudgetEditorState {
  globalUsd: string;
  warnPercent: string;
  perOwner: string;
  baseline: string;
}

const editorOpen = ref(false);
const editorBusy = ref(false);
const editorLoad = shallowRef<AbortController | null>(null);
const editorError: Ref<string> = ref("");
const editor: Ref<BudgetEditorState | null> = ref(null);

function snapshot(state: BudgetEditorState): string {
  return JSON.stringify([state.globalUsd, state.warnPercent, state.perOwner]);
}

async function openEditor(): Promise<void> {
  if (!budgets.value || !canEditBudgets.value || editorOpen.value || editorLoad.value || store.loadStatus === "loading") return;
  const controller = new AbortController();
  editorLoad.value = controller;
  try {
    // The save replaces the entire owner list, so start with a fresh copy.
    const result = await ui.api.readSection("budgets", {}, controller.signal);
    if (controller.signal.aborted || !store.authorized || !canEditBudgets.value || result.kind !== "budgets") return;
    const data = result.data;
    const owners = Object.entries(data.perOwnerUsd ?? {})
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([owner, amount]) => `${owner}=${amount}`)
      .join("\n");
    const state: BudgetEditorState = {
      globalUsd: data.globalUsd ?? "",
      warnPercent: data.warnPercent === null ? "80" : String(data.warnPercent),
      perOwner: owners,
      baseline: "",
    };
    state.baseline = snapshot(state);
    editor.value = state;
    editorError.value = "";
    editorOpen.value = true;
    store.guards.editorOpen = true;
  } catch (cause) {
    if (!controller.signal.aborted && store.authorized) {
      store.showNotice(cause instanceof Error ? cause.message : "無法載入月預算，請稍後重試。", true);
    }
  } finally {
    editorLoad.value = null;
  }
}

async function requestClose(): Promise<void> {
  if (editorBusy.value) return;
  if (editor.value && snapshot(editor.value) !== editor.value.baseline) {
    const accepted = await ui.confirm.confirm(
      "放棄尚未儲存的變更？",
      "離開後將捨棄尚未儲存的月預算設定。",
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
    await ui.api.saveBudgets({
      currency: "USD",
      global_usd: opsDecimal(state.globalUsd, "全站月預算", { allowBlank: true }),
      per_owner_usd: opsOwnerBudgets(state.perOwner),
      warn_percent: opsDecimal(state.warnPercent, "警示比例", { maximum: 100 }),
      enforcement: "warn_only",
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

/** AdminShell leave gate (panel.ts): resolves true only when actually closed. */
async function discardGuard(): Promise<boolean> {
  editorLoad.value?.abort();
  await requestClose();
  return !editorOpen.value;
}

onBeforeUnmount(() => {
  editorLoad.value?.abort();
  if (editorOpen.value) closeEditor();
});

defineExpose({ discardGuard });
</script>

<template>
  <!-- 成本報表 (X28/M05: unknown ≠ 0) -->
  <div v-if="kind === 'costs' && costs">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>AI 成本估算 · {{ costs.month || '—' }}</h2>
          <p>依請求當下單價與供應商回報 Token 估算 USD。這是估算，不是供應商帳單。</p>
        </div>
        <a v-if="canView(store.session, 'budgets')" class="button secondary small" href="#budgets" @click.prevent="navigate('budgets')">查看月預算</a>
      </div>
      <AdminFilters
        section="costs"
        :specs="FILTERS.costs"
        :values="page.filters"
        :label="SECTIONS.costs.title"
        @apply="(values) => { store.setFilters('costs', values); store.loadSection(); }"
        @reset="store.resetFilters('costs'); store.loadSection()"
      />
    </section>

    <div class="metrics-grid">
      <div class="metric">
        <p class="metric-label"><span class="metric-dot"></span>估算金額</p>
        <strong class="metric-value">{{ opsUsd(costs.totals?.estimatedUsd ?? null) }}</strong>
        <p class="metric-caption">USD · 已定價請求的估算總額</p>
      </div>
      <div class="metric">
        <p class="metric-label"><span class="metric-dot"></span>請求數</p>
        <strong class="metric-value">{{ number(costs.totals?.requests ?? null) }}</strong>
        <p class="metric-caption">{{ number(costs.totals?.known ?? null) }} 已定價 · {{ number(costs.totals?.unknown ?? null) }} 未知 · {{ number(costs.totals?.pending ?? null) }} 待完成</p>
      </div>
      <div class="metric" :class="{ warning: !costs.totals?.estimateComplete }">
        <p class="metric-label"><span class="metric-dot"></span>估算完整度</p>
        <strong class="metric-value">{{ costs.totals?.estimateComplete ? '完整' : '不完整' }}</strong>
        <p class="metric-caption">{{ costs.totals?.estimateComplete ? '所有請求都有成本結果' : '未知與待完成成本不視為零' }}</p>
      </div>
      <div class="metric">
        <p class="metric-label"><span class="metric-dot"></span>全站預算</p>
        <strong class="metric-value">{{ budgetValue(costs.totals?.budget) }}</strong>
        <p class="metric-caption">{{ costs.totals?.budget?.budgetUsd ? `US$ ${costs.totals.budget.budgetUsd} · 僅警示` : '尚未設定全站月預算' }}</p>
      </div>
    </div>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>每位使用者的估算</h2>
          <p>所有者電子郵件由伺服器依角色遮蔽。</p>
        </div>
      </div>
      <div v-if="!costs.owners.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>本月尚無成本資料</h2>
        <p>AI 請求完成後，若已設定完全符合的服務／模型單價，估算會顯示於此。</p>
      </div>
      <AdminTable v-else :model="ownerTable" :heading-for="(label) => label" :display-value="(value) => value" />
      <p v-if="!costs.unpriced.length && (costs.totals?.unknown ?? 0) > 0" class="inline-note">未知請求沒有可用的 Token 回報（例如以秒計價的語音轉錄），因此無法換算金額。</p>
    </section>

    <section v-if="costs.unpriced.length" class="panel">
      <div class="panel-heading">
        <div>
          <h2>缺少單價的模型</h2>
          <p>這些請求建立時找不到單價，因此不列入金額；新增對應單價或價格目錄更新後會自動補算。</p>
        </div>
      </div>
      <AdminTable :model="unpricedTable" :heading-for="(label) => label" :display-value="(value) => value" />
    </section>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>估算範圍與限制</h2>
          <p>未知成本不會以零計算；建立時沒有單價的請求會在取得單價後補算，已有單價快照的請求則永不重算。</p>
        </div>
      </div>
      <dl class="detail-fields">
        <div><dt>幣別</dt><dd>{{ costs.currency || 'USD' }}</dd></div>
        <div><dt>來源</dt><dd>{{ costs.source || '—' }}</dd></div>
        <div><dt>進位方式</dt><dd>{{ costs.rounding || '—' }}</dd></div>
        <div><dt>涵蓋說明</dt><dd>{{ costs.coverage || '—' }}</dd></div>
        <div><dt>已定價</dt><dd>{{ number(costs.totals?.known ?? null) }}</dd></div>
        <div><dt>未知</dt><dd>{{ number(costs.totals?.unknown ?? null) }}</dd></div>
        <div><dt>待完成</dt><dd>{{ number(costs.totals?.pending ?? null) }}</dd></div>
      </dl>
      <p class="inline-note">金額以十進位字串傳回，介面不重新四捨五入或轉成浮點數。單價變更不會追溯重算；已定價請求保留寫入當下的價格快照。</p>
    </section>
  </div>

  <!-- 服務品質 -->
  <div v-else-if="kind === 'quality' && quality">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>服務品質區間</h2>
          <p>{{ quality.start || '—' }} 至 {{ quality.end || '—' }}（UTC）；結束日期不含當日，最多 93 天。</p>
        </div>
      </div>
      <AdminFilters
        section="quality"
        :specs="FILTERS.quality"
        :values="page.filters"
        :label="SECTIONS.quality.title"
        @apply="(values) => { store.setFilters('quality', values); store.loadSection(); }"
        @reset="store.resetFilters('quality'); store.loadSection()"
      />
      <div class="metrics-grid">
        <div class="metric">
          <p class="metric-label"><span class="metric-dot"></span>符合請求</p>
          <strong class="metric-value">{{ number(quality.matchedRecords) }}</strong>
          <p class="metric-caption">完成嘗試 {{ number(quality.items.reduce((sum, item) => sum + (item.completedAttempts ?? 0), 0)) }}</p>
        </div>
        <div class="metric" :class="{ warning: quality.sampled }">
          <p class="metric-label"><span class="metric-dot"></span>取樣筆數</p>
          <strong class="metric-value">{{ number(quality.sampledRecords) }}</strong>
          <p class="metric-caption">{{ quality.sampled ? `超過 ${number(quality.sampleLimit)} 筆上限，僅取最新樣本` : '未超過樣本上限' }}</p>
        </div>
        <div class="metric" :class="{ warning: (quality.omittedCompletedAttempts ?? 0) > 0 }">
          <p class="metric-label"><span class="metric-dot"></span>分組數</p>
          <strong class="metric-value">{{ number(quality.items.length) }}</strong>
          <p class="metric-caption">{{ quality.omittedCompletedAttempts ? `另有 ${number(quality.omittedCompletedAttempts)} 筆因分組上限未列出` : `分組上限 ${number(quality.groupLimit)}` }}</p>
        </div>
        <div class="metric">
          <p class="metric-label"><span class="metric-dot"></span>成功率單位</p>
          <strong class="metric-value">0–1</strong>
          <p class="metric-caption">以成功數 ÷ 完成嘗試計算</p>
        </div>
      </div>
    </section>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>服務／模型品質</h2>
          <p>P95 使用 nearest-rank；延遲樣本為供應商回報且有效的完成嘗試。</p>
        </div>
      </div>
      <div v-if="!quality.items.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>此區間沒有可分析的完成請求</h2>
        <p>調整日期或服務／模型條件；進行中、已阻擋或無效耗時的請求不列入完成嘗試。</p>
      </div>
      <AdminTable v-else :model="qualityTable" :heading-for="(label) => label" :display-value="(value) => value" />
    </section>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>樣本、排除與涵蓋範圍</h2>
          <p>報表只反映保留中的 AI 使用紀錄；已清理的紀錄無法還原。</p>
        </div>
      </div>
      <dl class="detail-fields">
        <div><dt>時區</dt><dd>{{ quality.timezone || 'UTC' }}</dd></div>
        <div><dt>起始（含）</dt><dd>{{ quality.start ?? '—' }}</dd></div>
        <div><dt>結束（不含）</dt><dd>{{ quality.end ?? '—' }}</dd></div>
        <div><dt>P95 方法</dt><dd>{{ quality.p95Method || 'nearest_rank' }}</dd></div>
        <div><dt>成功率單位</dt><dd>{{ quality.successRateUnit || 'fraction' }}</dd></div>
        <div><dt>進行中排除</dt><dd>{{ number(quality.excluded.running) }}</dd></div>
        <div><dt>已阻擋排除</dt><dd>{{ number(quality.excluded.blocked) }}</dd></div>
        <div><dt>其他狀態排除</dt><dd>{{ number(quality.excluded.otherStatus) }}</dd></div>
        <div><dt>無效耗時排除</dt><dd>{{ number(quality.excluded.invalidDuration) }}</dd></div>
        <div><dt>最舊保留紀錄</dt><dd>{{ quality.oldestRetainedAt ? `${clock.format(quality.oldestRetainedAt)} ${clock.label()}` : '—' }}</dd></div>
        <div><dt>涵蓋說明</dt><dd>{{ quality.coverage || '—' }}</dd></div>
      </dl>
    </section>
  </div>

  <!-- 月預算 -->
  <div v-else-if="kind === 'budgets' && budgets">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>月預算設定</h2>
          <p>依 UTC 月份計算；只告警，永遠不會阻擋 AI 推論。</p>
        </div>
        <button v-if="canEditBudgets" type="button" class="button secondary small" :disabled="editorLoad !== null || store.loadStatus === 'loading'" @click="openEditor">編輯預算</button>
      </div>
      <div class="metrics-grid">
        <div class="metric">
          <p class="metric-label"><span class="metric-dot"></span>全站月預算</p>
          <strong class="metric-value">{{ budgets.globalUsd ? opsUsd(budgets.globalUsd) : '未設定' }}</strong>
          <p class="metric-caption">未設定代表不產生全站預算警示</p>
        </div>
        <div class="metric">
          <p class="metric-label"><span class="metric-dot"></span>警示比例</p>
          <strong class="metric-value">{{ budgets.warnPercent ?? '—' }}%</strong>
          <p class="metric-caption">估算達到月預算的此比例時警示</p>
        </div>
        <div class="metric">
          <p class="metric-label"><span class="metric-dot"></span>執行方式</p>
          <strong class="metric-value">只警告</strong>
          <p class="metric-caption">warn_only · 不改變請求次數配額</p>
        </div>
        <div class="metric">
          <p class="metric-label"><span class="metric-dot"></span>個人預算</p>
          <strong class="metric-value">{{ number(Object.keys(budgets.perOwnerUsd ?? {}).length) }}</strong>
          <p class="metric-caption">最多可設定 10,000 位使用者</p>
        </div>
      </div>
    </section>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>每位使用者的月預算</h2>
          <p>僅比較估算金額；成本未知時會標示涵蓋不完整。</p>
        </div>
      </div>
      <div v-if="!Object.keys(budgets.perOwnerUsd ?? {}).length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>尚未設定個人月預算</h2>
        <p>使用「編輯預算」新增使用者電子郵件與 USD 金額；留白代表不設定。</p>
      </div>
      <AdminTable v-else :model="budgetOwnerTable" :heading-for="(label) => label" :display-value="(value) => value" />
    </section>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>預算注意事項</h2>
          <p>預算警示與每月 AI 請求次數配額是兩套獨立機制。</p>
        </div>
      </div>
      <p class="inline-note">估算來自手動設定的模型單價與供應商回報 Token；未定價或尚未完成的請求會使成本涵蓋不完整。預算只供營運警示，不會停止推論或拒絕請求。變更預算不會回溯修改歷史估算。</p>
    </section>
  </div>

  <p v-else class="inline-note">正在載入資料…</p>

  <AdminEditorDialog
    :open="editorOpen && editor !== null"
    title="編輯月預算"
    description="設定全站與每位使用者在 UTC 月份的估算金額門檻。"
    :busy="editorBusy"
    :error="editorError"
    @save="save"
    @request-close="requestClose"
  >
    <template v-if="editor">
      <div class="form-field">
        <label for="budget-global">全站月預算（USD）</label>
        <input id="budget-global" v-model="editor.globalUsd" type="text" inputmode="decimal" maxlength="32" autocomplete="off" placeholder="未設定（不產生全站預算警示）" :disabled="editorBusy">
        <p class="field-help">留白代表不設定；非負十進位字串，最多 6 位小數。全站預算不會阻擋任何推論。</p>
      </div>
      <div class="form-field">
        <label for="budget-warn">警示比例（%）</label>
        <input id="budget-warn" v-model="editor.warnPercent" type="number" min="0" max="100" step="0.000001" required :disabled="editorBusy">
        <p class="field-help">估算達到月預算的此比例時產生警示；僅告警，永不阻擋推論。</p>
      </div>
      <div class="form-field">
        <label for="budget-owners">每位使用者的月預算</label>
        <textarea id="budget-owners" v-model="editor.perOwner" rows="8" placeholder="user@example.com=50&#10;another@example.com=100.5" :disabled="editorBusy"></textarea>
        <p class="field-help">每行「電子郵件=USD 金額」；留白代表不設定。最多 10,000 位。儲存會以此清單完整取代現有個人預算。</p>
      </div>
      <p class="inline-note">幣別固定 USD，執行方式固定為 warn_only；這些是估算警示，不是供應商帳單，也不會改變既有的每月 AI 請求次數配額。成本未知或待完成時會標示涵蓋不完整。</p>
    </template>
  </AdminEditorDialog>
</template>
