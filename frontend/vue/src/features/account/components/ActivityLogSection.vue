<script setup lang="ts">
/**
 * ActivityLogSection — the user's own activity trail in the account panel:
 * workspace changes, AI tool calls and Ask AI questions with answers from the
 * last 90 days. Read-only; the same records are visible to full admins.
 */
import { onBeforeUnmount, onMounted, ref } from "vue";
import { errorPresentation } from "../../../api/errors";
import {
  createActivityLogApi,
  type ActivityLogApi,
  type ActivityLogEntry,
  type ActivityLogPage,
  type ActivityLogType,
} from "../activity-log";

const props = defineProps<{
  api?: ActivityLogApi;
  formatTime: (value: unknown) => string;
}>();

const PAGE_SIZE = 20;
const api = props.api ?? createActivityLogApi();
const page = ref<ActivityLogPage | null>(null);
const filter = ref<ActivityLogType | "">("");
const offset = ref(0);
const status = ref("");
const expanded = ref<string | null>(null);
let controller: AbortController | null = null;

const TYPE_LABELS: Record<ActivityLogType, string> = { web: "網頁操作", api: "AI 工具", ai: "Ask AI" };
const SOURCE_LABELS: Record<string, string> = { web: "網頁", api: "REST API", mcp: "MCP" };

function summary(entry: ActivityLogEntry): string {
  if (entry.type === "ai") return entry.question || "（沒有提問內容）";
  return entry.action || "—";
}

function detail(entry: ActivityLogEntry): string {
  if (entry.type === "ai") return entry.videoTitle || entry.videoId || "";
  const parts = [SOURCE_LABELS[entry.source || ""] || entry.source || ""];
  if (entry.statusCode != null) parts.push(`HTTP ${entry.statusCode}`);
  if (entry.ipAddress) parts.push(entry.ipAddress);
  return parts.filter(Boolean).join(" · ");
}

async function load(): Promise<void> {
  controller?.abort();
  const current = new AbortController();
  controller = current;
  status.value = "正在載入操作紀錄…";
  try {
    const result = await api.list({ type: filter.value, limit: PAGE_SIZE, offset: offset.value }, current.signal);
    if (controller !== current) return;
    page.value = result;
    status.value = "";
  } catch (cause) {
    if (controller !== current || current.signal.aborted) return;
    status.value = errorPresentation(cause).message;
  }
}

function changeFilter(): void {
  offset.value = 0;
  expanded.value = null;
  void load();
}

function move(step: number): void {
  offset.value = Math.max(0, offset.value + step * PAGE_SIZE);
  expanded.value = null;
  void load();
}

onMounted(() => {
  void load();
});

onBeforeUnmount(() => {
  controller?.abort();
  controller = null;
});
</script>

<template>
  <section class="security-section activity-log">
    <div class="security-section-head">
      <div>
        <h3>我的操作紀錄</h3>
        <p>
          最近 {{ page?.retentionDays ?? 90 }} 天你在網頁上的變更、AI 工具用你的金鑰做的每一次存取，以及 Ask AI 的提問與回答。
          網頁與 AI 工具只記錄做了什麼和對象，不記錄內容。完整管理員也看得到這些紀錄。
        </p>
      </div>
      <label class="activity-log-filter">
        <span>類型</span>
        <select v-model="filter" @change="changeFilter">
          <option value="">全部</option>
          <option value="web">網頁操作</option>
          <option value="api">AI 工具</option>
          <option value="ai">Ask AI</option>
        </select>
      </label>
    </div>
    <p class="security-status" role="status">{{ status }}</p>
    <ul class="security-list">
      <li v-if="page && !page.items.length" class="security-empty">這段期間沒有紀錄。</li>
      <li v-for="entry in page?.items ?? []" :key="entry.id" class="security-item activity-log-item">
        <div class="security-item-main">
          <strong>
            <span class="security-badge">{{ TYPE_LABELS[entry.type] }}</span>
            {{ summary(entry) }}
          </strong>
          <span>{{ formatTime(entry.createdAt) }}<template v-if="detail(entry)"> · {{ detail(entry) }}</template></span>
          <span v-if="entry.type !== 'ai' && entry.target" class="activity-log-target">{{ entry.target }}</span>
          <div v-if="entry.type === 'ai' && expanded === entry.id" class="activity-log-answer">
            {{ entry.answer || '這筆提問沒有保存回答（較早的紀錄或沒有產生回答）。' }}
          </div>
        </div>
        <button
          v-if="entry.type === 'ai'"
          type="button"
          class="text-button"
          :aria-expanded="expanded === entry.id"
          @click="expanded = expanded === entry.id ? null : entry.id"
        >
          {{ expanded === entry.id ? '收起回答' : '看回答' }}
        </button>
      </li>
    </ul>
    <div v-if="page && page.total > PAGE_SIZE" class="activity-log-pager">
      <button type="button" class="text-button" :disabled="offset === 0" @click="move(-1)">上一頁</button>
      <span>{{ offset + 1 }}–{{ Math.min(offset + PAGE_SIZE, page.total) }} / {{ page.total }}</span>
      <button type="button" class="text-button" :disabled="offset + PAGE_SIZE >= page.total" @click="move(1)">下一頁</button>
    </div>
  </section>
</template>
