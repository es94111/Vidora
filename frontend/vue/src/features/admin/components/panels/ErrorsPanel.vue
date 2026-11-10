<script setup lang="ts">
/**
 * ErrorsPanel — 服務錯誤紀錄 (admin.ts:1547 note, :1951-1960 rows,
 * :2096-2098 detail).
 *
 * M08: 標記已處理／重新開啟 is a single-shot PUT keyed by the row id — a
 * second click while pending is a no-op and the failure copy stays in the
 * page notice ("標記已處理只更新追蹤狀態，不會重新執行原工作。").
 */
import { computed, type ComputedRef } from "vue";
import AdminTable from "../AdminTable.vue";
import AdminFilters from "../AdminFilters.vue";
import AdminPagination from "../AdminPagination.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { errorRow, ERROR_HEADERS } from "../../rows";
import { errorFields } from "../../detail";
import { FILTERS, SECTIONS, can, exportCsvUrl } from "../../sections";
import type { AdminTableModel } from "../../rowModel";
import type { AdminErrorRow, AdminListPayload } from "../../types";

const { store, ui, clock, runAction } = usePanelContext();

const data: ComputedRef<AdminListPayload<AdminErrorRow> | null> = computed(() => payloadOf(store.sectionResult, "errors"));
const page = computed(() => store.pageState("errors"));
const canExport = computed(() => can(store.session, "exports.read"));

const handlers = {
  show(row: AdminErrorRow) {
    ui.detail.show("服務錯誤詳情", errorFields(row, clock));
  },
  toggleResolved(row: AdminErrorRow) {
    void runAction(`error:${row.id}`, {
      call: () => ui.api.setErrorResolved(row.id, !row.resolved),
      success: row.resolved ? "已重新開啟此錯誤。" : "已標記為已處理。",
    });
  },
};

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: SECTIONS.errors.title,
  headers: ERROR_HEADERS,
  rows: (data.value?.items ?? []).map((row) => errorRow(row, { clock, capabilities: store.session?.adminCapabilities ?? [] }, handlers)),
}));

function summary(): string {
  const list = data.value;
  if (!list) return "";
  const first = list.total ? list.offset + 1 : 0;
  const last = list.offset + list.items.length;
  return list.total
    ? `共 ${list.total.toLocaleString("zh-TW")} 筆 · 顯示 ${first.toLocaleString("zh-TW")}–${last.toLocaleString("zh-TW")} 筆`
    : "共 0 筆";
}
</script>

<template>
  <div>
    <p class="inline-note">顯示經遮蔽的錯誤摘要，不提供原始追蹤堆疊。標記已處理只更新追蹤狀態，不會重新執行原工作。日期範圍包含起訖兩日（UTC）。</p>
    <section class="panel">
      <AdminFilters
        section="errors"
        :specs="FILTERS.errors"
        :values="page.filters"
        :label="SECTIONS.errors.title"
        @apply="(values) => { store.setFilters('errors', values); store.loadSection(); }"
        @reset="store.resetFilters('errors'); store.loadSection()"
      />
      <div class="list-toolbar">
        <p class="list-summary">{{ summary() }}</p>
        <div class="row-actions">
          <a v-if="canExport" class="button secondary small" :href="exportCsvUrl('errors', page.filters)" download>↓ 匯出 CSV</a>
        </div>
      </div>
      <p v-if="canExport" class="export-note">匯出已套用的篩選條件，最多 10,000 筆。日期與時間使用 UTC；檔案可能包含個人資料，請妥善保管。</p>
      <div v-if="!data || !data.items.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>目前沒有符合條件的紀錄</h2>
        <p>試著調整篩選條件，或稍後重新整理。</p>
      </div>
      <AdminTable v-else :model="tableModel" :heading-for="(label) => label" :display-value="(value) => value" />
      <AdminPagination
        v-if="data"
        :label="SECTIONS.errors.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('errors', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('errors', offset); store.loadSection(); }"
      />
    </section>
  </div>
</template>
