<script setup lang="ts">
/**
 * UsageGroupEvents — admin.ts:2020-2075 loadUsageGroup / usageEvent: one
 * video's AI events, fetched lazily on first expand with 25-row pages and a
 * "載入更多事件" continuation.
 *
 * M06: writes are guarded by the parent's load epoch — a sub-list loaded
 * for a superseded query is dropped, never appended into the new view.
 */
import { computed, onBeforeUnmount, ref, type ComputedRef, type Ref } from "vue";
import AdminTable from "../AdminTable.vue";
import { usePanelContext } from "../../panel";
import { usageFields } from "../../detail";
import { duration, kindLabel, number, statusBadgeLabel } from "../../format";
import { badge, cellLines, type AdminTableModel } from "../../rowModel";
import type { AdminUsageGroup, AdminUsageRow } from "../../types";

const props = defineProps<{
  group: AdminUsageGroup;
  /** Section load epoch from the store (stale sub-lists are dropped). */
  epoch: number;
}>();

const { store, ui, clock } = usePanelContext();

const rows: Ref<AdminUsageRow[]> = ref([]);
const total = ref(0);
const offset = ref(0);
const status: Ref<string> = ref("正在載入事件…");
const busy = ref(false);
const failed = ref(false);
const limit = 25;
let controller: AbortController | null = null;

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "AI 事件",
  headers: ["時間（UTC）", "類型 / 操作", "結果", "Token（輸入 / 輸出）", "耗時", "詳情"],
  rows: rows.value.map((row) => {
    const [label, tone] = statusBadgeLabel(row.status);
    return {
      key: row.id,
      cells: [
        { kind: "text", text: clock.format(row.createdAt) },
        cellLines(`${kindLabel(row.kind)} · ${row.operation || "未指定操作"}`, row.model || "未提供模型"),
        { kind: "badges", badges: [badge(label, tone as "ok" | "warning" | "error" | "teal" | "muted")] },
        { kind: "text", text: `${number(row.inputTokens)} / ${number(row.outputTokens)}` },
        { kind: "text", text: duration(row.durationMs) },
        {
          kind: "actions",
          actions: [{
            label: "檢視",
            run: () => showDetail(row),
          }],
        },
      ],
    };
  }),
}));

async function fetchPage(): Promise<void> {
  if (busy.value || props.epoch !== store.loadEpoch || !store.authorized) return;
  busy.value = true;
  failed.value = false;
  controller?.abort();
  const current = new AbortController();
  controller = current;
  try {
    const data = await ui.api.listUsageEvents(props.group.videoId, limit, offset.value, current.signal);
    if (props.epoch !== store.loadEpoch || !store.authorized) return;
    rows.value = [...rows.value, ...data.items];
    offset.value += data.items.length;
    total.value = data.total;
    status.value = data.total
      ? `已載入 ${number(offset.value)} / ${number(data.total)} 筆事件`
      : "此影片尚無 AI 事件。";
  } catch (cause) {
    if (current.signal.aborted || props.epoch !== store.loadEpoch) return;
    failed.value = true;
    status.value = `事件載入失敗：${cause instanceof Error ? cause.message : "未知錯誤"}`;
  } finally {
    busy.value = false;
  }
}

function showDetail(row: AdminUsageRow): void {
  ui.detail.show("AI 請求詳情", usageFields(row, clock));
}

onBeforeUnmount(() => {
  controller?.abort();
  controller = null;
  rows.value = [];
});

void fetchPage();
</script>

<template>
  <div class="usage-group-body">
    <AdminTable v-if="rows.length" :model="tableModel" :heading-for="(label) => label" :display-value="(value) => value" />
    <div class="usage-group-footer">
      <span class="usage-group-status">{{ status }}</span>
      <button
        v-if="failed || offset < total"
        type="button"
        class="button secondary"
        :disabled="busy"
        @click="fetchPage"
      >{{ failed ? '重新載入事件' : '載入更多事件' }}</button>
    </div>
  </div>
</template>
