<script setup lang="ts">
/**
 * HistoryPage — static/history.html + history.ts 的個人觀看紀錄（A01、A09、U02）。
 *
 * This is the logged-in member's personal share-watch history page (not a
 * viewer-facing surface; no retention disclosure copy anywhere — AGENTS.md).
 * Markup and copy are the legacy page verbatim; behavior lives in
 * features/history/flow (session gate → list → logout, 逐行為移植).
 * Time display goes through useTimezone (U02) and re-renders on zone switches.
 */
import { onBeforeUnmount, onMounted } from "vue";
import ThemeToggle from "../components/ThemeToggle.vue";
import AskPromptReviewEntry from "../features/ask/AskPromptReviewEntry.vue";
import TimezoneToggle from "../components/TimezoneToggle.vue";
import UpdateNoticeBanner from "../components/UpdateNoticeBanner.vue";
import { useTimezone } from "../composables/useTimezone";
import { useSessionStore } from "../stores/session";
import { createHistoryFlow } from "../features/history/flow";

const time = useTimezone();
const session = useSessionStore();

const flow = createHistoryFlow({
  session,
  fetchImpl: (input, init) => globalThis.fetch(input, init),
  navigate: (url) => window.location.assign(url),
  // history.ts formatDate(): withZone + the legacy empty fallback (U02).
  formatTime: (value) => time.format(value, { withZone: true, empty: "時間未知" }),
});

onMounted(() => void flow.load());

onBeforeUnmount(() => {
  flow.dispose();
});
</script>

<template>
  <main class="history-page" data-vidora-page="history" aria-labelledby="historyTitle">
    <header class="history-header">
      <a class="history-brand" href="/history" aria-label="Vidora 個人觀看紀錄">vidora</a>
      <h1 id="historyTitle">個人觀看紀錄</h1>
      <TimezoneToggle />
      <ThemeToggle />
      <p>只列出仍有效的分享連結。開啟後仍須通過分享密碼或電子郵件驗證。</p>
      <div class="history-account" id="historyAccount" :hidden="!flow.accountVisible.value">
        <span>目前帳號：<strong id="historyEmail">{{ flow.accountLabel.value }}</strong></span>
        <AskPromptReviewEntry />
        <a href="/">返回官網</a>
        <button id="historyLogout" type="button" :disabled="flow.loggingOut.value" @click="flow.logout()">登出</button>
      </div>
    </header>
    <p id="historyStatus" role="status" aria-live="polite">{{ flow.statusText.value }}</p>
    <p id="historyError" role="alert" :hidden="!flow.errorVisible.value">{{ flow.errorText.value }}</p>
    <ol id="historyItems" class="history-items">
      <li v-for="row in flow.rows.value" :key="row.key">
        <a :href="row.href">{{ row.label }}</a>
        <time :datetime="row.datetime">{{ row.timeText }}</time>
      </li>
    </ol>
    <UpdateNoticeBanner />
  </main>
</template>

<style src="../features/history/history-page.css"></style>
