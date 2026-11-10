<script setup lang="ts">
/**
 * AuditPanel — 管理稽核紀錄 (admin.ts:1549 note, :1962-1969 rows):
 * read-only; exports themselves leave a record. Detail shows the change
 * summary with JSON pretty-print (detailText).
 */
import { computed, type ComputedRef } from "vue";
import AdminTable from "../AdminTable.vue";
import AdminFilters from "../AdminFilters.vue";
import AdminPagination from "../AdminPagination.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { auditRow, AUDIT_HEADERS } from "../../rows";
import { auditFields } from "../../detail";
import { detailText } from "../../format";
import { FILTERS, SECTIONS, can, exportCsvUrl } from "../../sections";
import type { AdminTableModel } from "../../rowModel";
import type { AdminAuditRow, AdminListPayload } from "../../types";

const { store, ui, clock } = usePanelContext();

const data: ComputedRef<AdminListPayload<AdminAuditRow> | null> = computed(() => payloadOf(store.sectionResult, "audit"));
const page = computed(() => store.pageState("audit"));
const canExport = computed(() => can(store.session, "exports.read"));

const handlers = {
  show(row: AdminAuditRow) {
    ui.detail.show("管理操作詳情", auditFields(row, detailText(row.detail), clock));
  },
};

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: SECTIONS.audit.title,
  headers: AUDIT_HEADERS,
  rows: (data.value?.items ?? []).map((row) => auditRow(row, clock, handlers)),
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
    <p class="inline-note">此清單唯讀；管理員操作與 CSV 匯出會留下紀錄。日期範圍包含起訖兩日（UTC）。</p>
    <section class="panel">
      <AdminFilters
        section="audit"
        :specs="FILTERS.audit"
        :values="page.filters"
        :label="SECTIONS.audit.title"
        @apply="(values) => { store.setFilters('audit', values); store.loadSection(); }"
        @reset="store.resetFilters('audit'); store.loadSection()"
      />
      <div class="list-toolbar">
        <p class="list-summary">{{ summary() }}</p>
        <div class="row-actions">
          <a v-if="canExport" class="button secondary small" :href="exportCsvUrl('audit', page.filters)" download>↓ 匯出 CSV</a>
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
        :label="SECTIONS.audit.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('audit', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('audit', offset); store.loadSection(); }"
      />
    </section>
  </div>
</template>
