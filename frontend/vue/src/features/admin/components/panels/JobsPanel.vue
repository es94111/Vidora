<script setup lang="ts">
/**
 * JobsPanel — 處理工作 (admin.ts:1551 note, :1971-1980 rows, :2182-2230
 * detail/logs; admin-operations.ts:683-712 transcription retries).
 *
 * M08: 取消／重試 are single-shot, keyed per job id (duplicate clicks while
 * pending are no-ops) with the legacy owner/quota warning copy; failures
 * stay recoverable in the page notice.
 */
import { computed, ref, type ComputedRef, type Ref } from "vue";
import AdminTable from "../AdminTable.vue";
import AdminFilters from "../AdminFilters.vue";
import AdminPagination from "../AdminPagination.vue";
import AdminEditorDialog from "../AdminEditorDialog.vue";
import JobLogsBody from "./JobLogsBody.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { jobRow, JOB_HEADERS } from "../../rows";
import { jobFields } from "../../detail";
import { FILTERS, SECTIONS, can } from "../../sections";
import { opsInteger } from "../../validate";
import type { AdminTableModel } from "../../rowModel";
import type { AdminJobRow, AdminListPayload, AdminTranscriptionRetrySettings } from "../../types";

const { store, ui, clock, runAction } = usePanelContext();

const data: ComputedRef<AdminListPayload<AdminJobRow> | null> = computed(() => payloadOf(store.sectionResult, "jobs"));
const page = computed(() => store.pageState("jobs"));
const canSettings = computed(() => can(store.session, "settings.write"));

const handlers = {
  show(job: AdminJobRow) {
    ui.detail.show("背景工作詳情與日誌", jobFields(job, clock), JobLogsBody, { jobId: job.id });
  },
  cancel(job: AdminJobRow) {
    void runAction(`job-cancel:${job.id}`, {
      title: "取消這個使用者的工作？",
      message: `擁有者：${job.owner}\n影片：${job.videoTitle || job.videoId}\n工作將停止繼續處理；已完成的步驟與既有檔案不會被刪除。已送出的 AI 請求可能仍會完成。`,
      label: "確認執行",
      destructive: true,
      call: () => ui.api.cancelJob(job.id),
      success: "已送出取消工作要求。",
    });
  },
  retry(job: AdminJobRow) {
    void runAction(`job-retry:${job.id}`, {
      title: "以原擁有者的身分重試工作？",
      message: `擁有者：${job.owner}\n影片：${job.videoTitle || job.videoId}\n重試可能再次送出 AI 請求並計入該使用者的每月額度。`,
      label: "確認執行",
      destructive: true,
      call: () => ui.api.retryJob(job.id),
      success: "已將工作加入重試佇列。",
    });
  },
};

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: SECTIONS.jobs.title,
  headers: JOB_HEADERS,
  rows: (data.value?.items ?? []).map((job) => jobRow(job, { clock, capabilities: store.session?.adminCapabilities ?? [] }, handlers)),
}));

/* ── transcription retry settings editor (admin-operations.ts:683-712) ── */

interface RetryEditorState {
  retries: string;
  delay: string;
  baseline: string;
}

const retryEditorOpen = ref(false);
const retryEditorBusy = ref(false);
const retryEditorError: Ref<string> = ref("");
const retryEditor: Ref<RetryEditorState | null> = ref(null);

function retrySnapshot(state: RetryEditorState): string {
  return JSON.stringify([state.retries, state.delay]);
}

async function openRetryEditor(): Promise<void> {
  if (!canSettings.value || retryEditorOpen.value) return;
  try {
    const settings: AdminTranscriptionRetrySettings = await ui.api.getTranscriptionRetries();
    const state: RetryEditorState = {
      retries: settings.transcriptionRetryCount === null ? "" : String(settings.transcriptionRetryCount),
      delay: settings.transcriptionRetryDelaySeconds === null ? "" : String(settings.transcriptionRetryDelaySeconds),
      baseline: "",
    };
    state.baseline = retrySnapshot(state);
    retryEditor.value = state;
    retryEditorError.value = "";
    retryEditorOpen.value = true;
    store.guards.editorOpen = true;
  } catch (cause) {
    store.showNotice(cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。", true);
  }
}

async function requestRetryClose(): Promise<void> {
  if (retryEditorBusy.value) return;
  if (retryEditor.value && retrySnapshot(retryEditor.value) !== retryEditor.value.baseline) {
    const accepted = await ui.confirm.confirm(
      "放棄尚未儲存的變更？",
      "這些變更尚未送出，離開後需要重新輸入。新輸入的金鑰也會被清除。",
      "放棄變更",
    );
    if (!accepted) return;
  }
  closeRetryEditor();
}

function closeRetryEditor(): void {
  retryEditorOpen.value = false;
  store.guards.editorOpen = false;
  retryEditor.value = null;
  retryEditorError.value = "";
}

async function saveRetry(): Promise<void> {
  const state = retryEditor.value;
  if (!state || retryEditorBusy.value) return;
  retryEditorBusy.value = true;
  store.guards.editorBusy = true;
  retryEditorError.value = "";
  try {
    await ui.api.saveTranscriptionRetries({
      transcription_retry_count: opsInteger(state.retries, "額外重試次數", 0, 10),
      transcription_retry_delay_seconds: opsInteger(state.delay, "重試等待秒數", 1, 3600),
    });
    closeRetryEditor();
    store.showNotice("已更新轉錄重試設定。");
    await store.loadSection();
  } catch (cause) {
    retryEditorError.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  } finally {
    retryEditorBusy.value = false;
    store.guards.editorBusy = false;
  }
}

/** AdminShell leave gate (panel.ts): resolves true only when actually closed. */
async function discardGuard(): Promise<boolean> {
  await requestRetryClose();
  return !retryEditorOpen.value;
}

defineExpose({ discardGuard });
</script>

<template>
  <div>
    <p class="inline-note">這是跨使用者的工作清單，僅提供工作與影片中繼資料，不顯示私人逐字稿。轉錄失敗會依下方管理設定等待後重試，已完成片段會保存供續跑；取消與人工重試仍可能再次使用工作擁有者的 AI 請求額度。</p>
    <section class="panel">
      <AdminFilters
        section="jobs"
        :specs="FILTERS.jobs"
        :values="page.filters"
        :label="SECTIONS.jobs.title"
        @apply="(values) => { store.setFilters('jobs', values); store.loadSection(); }"
        @reset="store.resetFilters('jobs'); store.loadSection()"
      />
      <div class="list-toolbar">
        <p class="list-summary">共 {{ (data?.total ?? 0).toLocaleString('zh-TW') }} 筆</p>
        <div class="row-actions">
          <button v-if="canSettings" type="button" class="button secondary small" @click="openRetryEditor">轉錄重試設定</button>
        </div>
      </div>
      <div v-if="!data || !data.items.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>目前沒有符合條件的紀錄</h2>
        <p>試著調整篩選條件，或稍後重新整理。</p>
      </div>
      <AdminTable v-else :model="tableModel" :heading-for="(label) => label" :display-value="(value) => value" />
      <AdminPagination
        v-if="data"
        :label="SECTIONS.jobs.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('jobs', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('jobs', offset); store.loadSection(); }"
      />
    </section>

    <AdminEditorDialog
      :open="retryEditorOpen && retryEditor !== null"
      title="轉錄重試設定"
      description="失敗的音訊片段會按設定間隔重新嘗試；已完成片段會保留，工作重試時會略過。"
      busy-label="正在儲存…"
      :busy="retryEditorBusy"
      :error="retryEditorError"
      @save="saveRetry"
      @request-close="requestRetryClose"
    >
      <template v-if="retryEditor">
        <div class="form-field">
          <label for="retry-count">額外重試次數</label>
          <input id="retry-count" v-model="retryEditor.retries" type="number" min="0" max="10" step="1" required :disabled="retryEditorBusy">
          <p class="field-help">0 代表失敗後不重試；最多 10 次。此設定適用於自動轉錄與人工轉錄。</p>
        </div>
        <div class="form-field">
          <label for="retry-delay">每次重試等待秒數</label>
          <input id="retry-delay" v-model="retryEditor.delay" type="number" min="1" max="3600" step="1" required :disabled="retryEditorBusy">
          <p class="field-help">等待期間會持續檢查工作取消狀態。允許 1–3,600 秒。</p>
        </div>
      </template>
    </AdminEditorDialog>
  </div>
</template>
