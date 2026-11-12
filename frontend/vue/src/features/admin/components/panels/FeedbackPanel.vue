<script setup lang="ts">
import { computed } from "vue";
import AdminPagination from "../AdminPagination.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { SECTIONS } from "../../sections";
import type { AdminFeedbackRow, AdminListPayload } from "../../types";

const { store, clock } = usePanelContext();
const data = computed((): AdminListPayload<AdminFeedbackRow> | null => payloadOf(store.sectionResult, "feedback"));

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
  <section class="feedback-inbox panel" aria-labelledby="feedback-inbox-title">
    <div class="list-toolbar">
      <h2 id="feedback-inbox-title" class="feedback-inbox__heading">使用者問題回報</h2>
      <p class="list-summary">{{ summary() }}</p>
    </div>
    <p v-if="store.loadStatus === 'loading'" class="feedback-inbox__state" role="status">正在載入回報…</p>
    <p v-else-if="store.loadStatus === 'error'" class="feedback-inbox__state feedback-inbox__state--error" role="alert">
      {{ store.loadError?.message ?? "無法載入問題回報。" }}
    </p>
    <div v-else-if="data && data.items.length" class="feedback-inbox__list">
      <article v-for="report in data.items" :key="report.id" class="feedback-inbox__item">
        <header class="feedback-inbox__meta">
          <time :datetime="report.createdAt">{{ clock.format(report.createdAt) }}</time>
          <span>回報者：{{ report.owner }}</span>
          <span v-if="report.videoId">影片：{{ report.videoTitle || report.videoId }}</span>
          <span v-else>未附影片</span>
        </header>
        <p class="feedback-inbox__description">{{ report.description }}</p>
      </article>
    </div>
    <div v-else class="feedback-inbox__empty">
      <span aria-hidden="true">✉</span>
      <p>目前沒有問題回報。</p>
    </div>
    <AdminPagination
      v-if="data"
      :label="SECTIONS.feedback.title"
      :total="data.total"
      :limit="data.limit"
      :offset="data.offset"
      :item-count="data.items.length"
      @update:limit="(limit) => { store.setPageSize('feedback', limit); store.loadSection(); }"
      @update:offset="(offset) => { store.setOffset('feedback', offset); store.loadSection(); }"
    />
  </section>
</template>

<style scoped>
.feedback-inbox { display: grid; gap: 1rem; }
.feedback-inbox__heading { margin: 0; font-size: 1rem; }
.feedback-inbox__list { display: grid; gap: 0.75rem; }
.feedback-inbox__item { border: 1px solid var(--line); border-radius: 0.7rem; background: var(--panel); padding: 0.9rem 1rem; }
.feedback-inbox__meta { display: flex; flex-wrap: wrap; gap: 0.45rem 1rem; color: var(--text-2); font-size: 0.8rem; }
.feedback-inbox__description { margin: 0.75rem 0 0; white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.55; }
.feedback-inbox__state, .feedback-inbox__empty { padding: 1.5rem; color: var(--text-2); text-align: center; }
.feedback-inbox__state--error { color: var(--danger-ink); }
.feedback-inbox__empty span { color: var(--warn-ink); font-size: 1.4rem; }
.feedback-inbox__empty p { margin: 0.35rem 0 0; }
</style>
