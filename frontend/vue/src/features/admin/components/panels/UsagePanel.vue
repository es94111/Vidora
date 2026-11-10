<script setup lang="ts">
/**
 * UsagePanel — AI 使用紀錄 (admin.ts:1545 note, :1634-1666 list chrome,
 * :2000-2075 usage groups).
 *
 * - M06: the list is grouped by video (`group=video`); each group lazily
 *   loads its own event sub-list, guarded by the section load epoch so an
 *   old query never overwrites the current one.
 * - M07-adjacent: CSV export keeps the applied filters, one row per request
 *   (no pagination/group param) — `exportCsvUrl` (admin.ts:1655-1659).
 * - X28: unknown token counts render "—" in rows and details.
 */
import { computed, type ComputedRef } from "vue";
import AdminFilters from "../AdminFilters.vue";
import AdminPagination from "../AdminPagination.vue";
import UsageGroupEvents from "./UsageGroupEvents.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { number } from "../../format";
import { FILTERS, SECTIONS, can, exportCsvUrl } from "../../sections";
import type { AdminListPayload, AdminUsageGroup } from "../../types";

const { store, clock } = usePanelContext();

const data: ComputedRef<AdminListPayload<AdminUsageGroup> | null> = computed(() => payloadOf(store.sectionResult, "usage"));
const page = computed(() => store.pageState("usage"));
const canExport = computed(() => can(store.session, "exports.read"));

function summary(): string {
  const list = data.value;
  if (!list) return "";
  const grouped = list.groupedBy === "video";
  const first = list.total ? list.offset + 1 : 0;
  const last = list.offset + list.items.length;
  if (grouped) {
    return list.total
      ? `共 ${number(list.total)} 個影片 · ${number(list.events)} 筆請求 · 顯示 ${number(first)}–${number(last)} 個影片`
      : `共 ${number(list.total)} 個影片 · ${number(list.events)} 筆請求`;
  }
  return list.total
    ? `共 ${number(list.total)} 筆 · 顯示 ${number(first)}–${number(last)} 筆`
    : "共 0 筆";
}

function groupStats(group: AdminUsageGroup): string {
  return `${number(group.events)} 筆事件`;
}

function groupErrors(group: AdminUsageGroup): { label: string; tone: "error" | "ok" } {
  return group.errors
    ? { label: `${number(group.errors)} 失敗`, tone: "error" }
    : { label: "全部成功", tone: "ok" };
}

function groupTime(group: AdminUsageGroup): string {
  return `${clock.format(group.firstAt)} – ${clock.format(group.lastAt)}`;
}
</script>

<template>
  <div>
    <p class="inline-note">僅儲存請求中繼資料，不包含提示詞、模型回答、圖片或音訊。依影片 ID 分組列出；展開影片會載入其 AI 事件，事件可再展開查看完整詳情。Token 未回報時顯示「—」，不推估實際帳單費用。日期為含起訖兩日的 UTC 日期。</p>
    <section class="panel">
      <AdminFilters
        section="usage"
        :specs="FILTERS.usage"
        :values="page.filters"
        :label="SECTIONS.usage.title"
        @apply="(values) => { store.setFilters('usage', values); store.loadSection(); }"
        @reset="store.resetFilters('usage'); store.loadSection()"
      />
      <div class="list-toolbar">
        <p class="list-summary">{{ summary() }}</p>
        <div class="row-actions">
          <a
            v-if="canExport"
            class="button secondary small"
            :href="exportCsvUrl('usage', page.filters)"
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

      <div v-else class="usage-groups">
        <details v-for="group in data.items" :key="group.videoId ?? '__none__'" class="usage-group">
          <summary class="usage-group-summary">
            <div class="usage-group-identity">
              <span class="usage-group-id">{{ group.videoId || '未指定影片' }}</span>
              <span class="usage-group-title">{{ group.videoTitle || '尚無影片標題' }}</span>
            </div>
            <div class="usage-group-stats">
              <span class="usage-group-count">{{ groupStats(group) }}</span>
              <span class="badge" :class="groupErrors(group).tone">{{ groupErrors(group).label }}</span>
              <span class="usage-group-time">{{ groupTime(group) }}</span>
            </div>
          </summary>
          <!-- Lazy body: mounted on first open (native details content is lazy in real browsers). -->
          <UsageGroupEvents :group="group" :epoch="store.loadEpoch" />
        </details>
      </div>

      <AdminPagination
        v-if="data"
        :label="SECTIONS.usage.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('usage', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('usage', offset); store.loadSection(); }"
      />
    </section>
  </div>
</template>
