<script setup lang="ts">
/**
 * ActivityPanel — 使用者活動紀錄 (admin.ts:1537 note, :1854-1874 rows,
 * :1771-1853 detail + watch timeline, :1655-1659 CSV export).
 *
 * M07: this section exists only for the full admin + exports.read
 * (`canView("activity")` gates both nav and load — X24: the data is never
 * fetched for operator/viewer); detail fields mask anonymous/unknown
 * viewers and pre-upgrade fingerprints; the CSV export preserves the
 * applied filters and UTC date semantics.
 */
import { computed, type ComputedRef } from "vue";
import AdminTable from "../AdminTable.vue";
import AdminFilters from "../AdminFilters.vue";
import AdminPagination from "../AdminPagination.vue";
import WatchEventsBody from "./WatchEventsBody.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { activityRow, ACTIVITY_HEADERS } from "../../rows";
import { activityFields } from "../../detail";
import { FILTERS, SECTIONS, can, canView, exportCsvUrl } from "../../sections";
import type { AdminTableModel } from "../../rowModel";
import type { AdminActivityRow, AdminListPayload } from "../../types";

const { store, ui, clock } = usePanelContext();

const data: ComputedRef<AdminListPayload<AdminActivityRow> | null> = computed(() => payloadOf(store.sectionResult, "activity"));
const page = computed(() => store.pageState("activity"));
const canExport = computed(() => can(store.session, "exports.read"));

const handlers = {
  show(row: AdminActivityRow) {
    const fields = activityFields(row, clock, Date.now());
    if (row.type === "watch") {
      ui.detail.show(activityTitle(row), fields, WatchEventsBody, { activityId: row.id });
    } else {
      ui.detail.show(activityTitle(row), fields);
    }
  },
  showOwnerActivity(owner: string) {
    store.setFilters("activity", { owner });
    void store.loadSection();
  },
};

function activityTitle(row: AdminActivityRow): string {
  return row.type === "watch" ? "觀看紀錄詳情" : row.type === "login" ? "登入紀錄詳情" : "AI 使用紀錄詳情";
}

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: SECTIONS.activity.title,
  headers: ACTIVITY_HEADERS,
  rows: (data.value?.items ?? []).map((row) => activityRow(row, clock, Date.now(), handlers)),
}));

const allowed: ComputedRef<boolean> = computed(() => canView(store.session, "activity"));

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
    <p class="inline-note">僅完整管理員可查看，保存最近 90 天並自動清理。觀看詳情含開始、暫停、跳轉、結束與播放回報；以實播時間累計，不計暫停或拖曳。AskAI 詳情包含提問全文與處理結果，清除個人對話不會刪除此紀錄。成功產生的 AI 回答最多保存 20,000 字，不保存原始瀏覽器識別資訊。使用者為實際操作者；匿名／未知無法可靠跨工作階段辨識。依最後更新排序；日期篩選依紀錄開始時間，含起訖兩日（UTC）。升級前未收集的事件與提問無法還原。</p>
    <section v-if="allowed" class="panel">
      <AdminFilters
        section="activity"
        :specs="FILTERS.activity"
        :values="page.filters"
        :label="SECTIONS.activity.title"
        @apply="(values) => { store.setFilters('activity', values); store.loadSection(); }"
        @reset="store.resetFilters('activity'); store.loadSection()"
      />
      <div class="list-toolbar">
        <p class="list-summary">{{ summary() }}</p>
        <div class="row-actions">
          <a
            v-if="canExport"
            class="button secondary small"
            :href="exportCsvUrl('activity', page.filters)"
            download
          >↓ 匯出 CSV</a>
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
        :label="SECTIONS.activity.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('activity', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('activity', offset); store.loadSection(); }"
      />
    </section>
  </div>
</template>
