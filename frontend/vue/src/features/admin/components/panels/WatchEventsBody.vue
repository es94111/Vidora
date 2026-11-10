<script setup lang="ts">
/**
 * WatchEventsBody — admin.ts:1815-1853 showActivity's watch timeline: the
 * received event stream for one watch record with server pagination.
 *
 * M07: times render through the display clock while CSV/date filters stay
 * UTC; the "升級前摘要" prefix appears only when `history_complete` is false
 * and missing events are never guessed.
 */
import { computed, onBeforeUnmount, ref, type ComputedRef, type Ref } from "vue";
import AdminTable from "../AdminTable.vue";
import { usePanelContext } from "../../panel";
import { activitySeconds, number } from "../../format";
import type { AdminTableModel } from "../../rowModel";
import type { AdminActivityEvent } from "../../types";

const props = defineProps<{
  activityId: string;
}>();

const { ui, clock, errorMessage, store } = usePanelContext();
const api = ui.api;

const rows: Ref<AdminActivityEvent[]> = ref([]);
const total = ref(0);
const offset = ref(0);
const limit = ref(100);
const historyComplete: Ref<boolean | null> = ref(null);
const status: Ref<string> = ref("正在載入觀看事件…");
const failed = ref(false);
const busy = ref(false);
let request = 0;
let controller: AbortController | null = null;

const EVENT_LABELS: Record<string, string> = {
  start: "開始／恢復播放",
  heartbeat: "播放回報",
  pause: "暫停／緩衝",
  seek: "跳轉",
  ended: "結束／離開",
  snapshot: "歷史摘要",
};

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "觀看事件",
  headers: ["事件時間（UTC）", "接收時間（UTC）", "事件", "播放位置", "累計實播"],
  rows: rows.value.map((event, index) => ({
    key: `${event.event}-${event.sequence ?? index}`,
    cells: [
      { kind: "text", text: clock.format(event.createdAt) },
      { kind: "text", text: clock.format(event.receivedAt) },
      {
        kind: "text",
        text: `${event.sequence == null ? "" : `#${event.sequence + 1} `}${EVENT_LABELS[event.event] || event.event}`,
      },
      { kind: "text", text: `${activitySeconds(event.position)} / ${activitySeconds(event.duration)}` },
      { kind: "text", text: activitySeconds(event.watchSeconds) },
    ],
  })),
}));

async function load(nextOffset: number): Promise<void> {
  const current = ++request;
  busy.value = true;
  failed.value = false;
  controller?.abort();
  const controllerNow = new AbortController();
  controller = controllerNow;
  status.value = "正在載入觀看事件…";
  rows.value = [];
  try {
    const data = await api.listWatchEvents(props.activityId, limit.value, nextOffset, controllerNow.signal);
    if (current !== request || !store.authorized) return;
    rows.value = data.items;
    offset.value = nextOffset;
    total.value = data.total;
    limit.value = data.limit;
    historyComplete.value = data.historyComplete ?? null;
    status.value = `共 ${number(data.total)} 筆 · 第 ${Math.floor(nextOffset / data.limit) + 1} 頁`;
  } catch (cause) {
    if (current !== request || controllerNow.signal.aborted) return;
    failed.value = true;
    status.value = errorMessage(cause);
  } finally {
    busy.value = false;
  }
}

onBeforeUnmount(() => {
  request += 1;
  controller?.abort();
  controller = null;
  rows.value = [];
});

void load(0);
</script>

<template>
  <div>
    <h3>觀看事件時間軸</h3>
    <p class="inline-note">{{ historyComplete === false ? '此紀錄包含升級前摘要，無法還原先前逐次事件。' : '' }}僅列出實際接收的事件；瀏覽器強制關閉或離線離頁可能無法回報，不會推測補齊。時間為事件發生時間，接收時間可辨識延遲補送。</p>
    <AdminTable v-if="rows.length" :model="tableModel" :heading-for="(label) => label" :display-value="(value) => value" />
    <div class="row-actions">
      <button
        type="button"
        class="button secondary small"
        :disabled="busy || offset === 0"
        @click="load(Math.max(0, offset - limit))"
      >← 上一頁</button>
      <span>{{ status }}</span>
      <button
        type="button"
        class="button secondary small"
        :disabled="busy || offset + rows.length >= total"
        @click="load(offset + limit)"
      >下一頁 →</button>
      <button v-if="failed" type="button" class="button text small" :disabled="busy" @click="load(offset)">重新載入</button>
    </div>
  </div>
</template>
