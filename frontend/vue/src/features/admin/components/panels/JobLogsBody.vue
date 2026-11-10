<script setup lang="ts">
/**
 * JobLogsBody — admin.ts:2182-2230 showJob's log region: incremental
 * `after=<id>` pagination over the server's log stream with a manual
 * 重新載入日誌. Late responses are dropped by the request counter.
 */
import { onBeforeUnmount, ref, type Ref } from "vue";
import { usePanelContext } from "../../panel";
import { number } from "../../format";
import type { AdminJobLogRow } from "../../types";

const props = defineProps<{
  jobId: string;
}>();

const { ui, clock, errorMessage, store } = usePanelContext();

const items: Ref<AdminJobLogRow[]> = ref([]);
const total: Ref<number | null> = ref(null);
const after: Ref<string | number> = ref(0);
const status: Ref<string> = ref("正在載入工作日誌…");
const failed = ref(false);
const busy = ref(false);
const canLoadMore = ref(false);
let request = 0;
let controller: AbortController | null = null;

async function fetchLogs(reset: boolean): Promise<void> {
  if (busy.value) return;
  const current = ++request;
  busy.value = true;
  failed.value = false;
  if (reset) {
    items.value = [];
    after.value = 0;
  }
  controller?.abort();
  const now = new AbortController();
  controller = now;
  status.value = "正在載入工作日誌…";
  try {
    const data = await ui.api.listJobLogs(props.jobId, after.value, 100, now.signal);
    if (current !== request || !store.authorized) return;
    items.value = [...items.value, ...data.items];
    total.value = data.total;
    if (data.items.length) after.value = data.items[data.items.length - 1].id;
    canLoadMore.value = data.items.length >= data.limit;
    status.value = `已載入 ${number(items.value.length)} 筆 · 伺服器回報 ${number(total.value)} 筆`;
  } catch (cause) {
    if (current !== request || now.signal.aborted) return;
    failed.value = true;
    status.value = errorMessage(cause);
  } finally {
    busy.value = false;
  }
}

function logMeta(row: AdminJobLogRow): string {
  return `${clock.format(row.createdAt)} ${clock.label()} · ${row.level || "info"}${row.stage ? ` · ${row.stage}` : ""}`;
}

onBeforeUnmount(() => {
  request += 1;
  controller?.abort();
  controller = null;
  items.value = [];
});

void fetchLogs(true);
</script>

<template>
  <div>
    <div class="logs-heading">
      <h3>工作日誌</h3>
      <button type="button" class="button text small" :disabled="busy" @click="fetchLogs(true)">重新載入日誌</button>
    </div>
    <div aria-live="polite">
      <p v-if="failed" class="form-error">{{ status }}</p>
      <p v-else-if="!items.length" class="inline-note">{{ busy ? '正在載入工作日誌…' : '此工作目前沒有日誌。' }}</p>
      <ol v-else class="log-list">
        <li v-for="(row, index) in items" :key="`${row.id}-${index}`">
          <span class="log-meta">{{ logMeta(row) }}</span>{{ row.message || '—' }}
        </li>
      </ol>
      <div class="logs-pagination">
        <span>{{ status }}</span>
        <button v-if="failed" type="button" class="button secondary small" :disabled="busy" @click="fetchLogs(false)">重試載入日誌</button>
        <button v-else type="button" class="button secondary small" :disabled="busy || !canLoadMore" @click="fetchLogs(false)">載入較後的日誌</button>
      </div>
    </div>
  </div>
</template>
