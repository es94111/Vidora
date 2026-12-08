<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { usePoller } from "../../../../composables/usePoller";
import { payloadOf, usePanelContext } from "../../panel";
import { RESTIC_AVAILABILITY, validResticTime, type ResticSchedule, type ResticStatus } from "../../restic";
import { can } from "../../sections";

const { store, ui, runAction } = usePanelContext();
const polled = ref<ResticStatus | null>(null);
const state = computed(() => polled.value ?? payloadOf(store.sectionResult, "restic"));
watch(() => store.sectionResult, () => { polled.value = null; });
const schedule = computed(() => state.value?.schedule);
const canWrite = computed(() => can(store.session, "backups.write"));
const pending = computed(() => store.pendingKeys.includes("restic-run") || store.pendingKeys.includes("restic-schedule"));
const running = computed(() => state.value?.lastRun?.status === "running");
const draft = ref<ResticSchedule | null>(null);
const enabled = computed({
  get: () => (draft.value ?? schedule.value)?.enabled ?? false,
  set: (value) => { draft.value = { enabled: value, time: time.value }; },
});
const time = computed({
  get: () => (draft.value ?? schedule.value)?.time ?? "",
  set: (value) => { draft.value = { enabled: enabled.value, time: value }; },
});
const changed = computed(() => schedule.value && (enabled.value !== schedule.value.enabled || time.value !== schedule.value.time));
const runLabels = { running: "備份中", succeeded: "備份完成", failed: "備份失敗" };
const dateTime = new Intl.DateTimeFormat("zh-TW", {
  timeZone: "Asia/Taipei", dateStyle: "medium", timeStyle: "short",
});

function formatDate(value: string | null): string {
  const timestamp = value ? Date.parse(value) : Number.NaN;
  return Number.isFinite(timestamp) ? dateTime.format(timestamp) : "—";
}

function saveSchedule(): void {
  if (!canWrite.value || pending.value || !changed.value || !validResticTime(time.value)) return;
  const body = { enabled: enabled.value, time: time.value };
  void runAction("restic-schedule", {
    call: () => ui.api.saveResticSchedule(body),
    success: "已儲存 Restic 備份排程。",
    after: () => { draft.value = null; },
  });
}

function startBackup(): void {
  if (!canWrite.value || running.value || pending.value || state.value?.availability !== "ready") return;
  void runAction("restic-run", {
    title: "立即執行 Restic 備份？",
    message: "備份由獨立容器執行。你可以離開這個頁面，稍後回來查看結果。",
    label: "開始備份",
    destructive: false,
    call: () => ui.api.runResticBackup(),
    success: "已接受備份請求，完成後會更新狀態。",
  });
}

const poll = usePoller(async () => {
  if (document.hidden || pending.value || store.guards.confirmOpen || store.activeSection !== "restic") return;
  const baseline = store.sectionResult;
  const next = await ui.api.readSection("restic", {}).catch(() => null);
  if (next?.kind === "restic" && store.activeSection === "restic" && store.authorized &&
      !pending.value && store.sectionResult === baseline) polled.value = next.data;
}, { intervalMs: 5000, immediate: false });
watch(() => store.authorized && store.activeSection === "restic", (active) => {
  if (active) poll.start();
  else poll.stop();
}, { immediate: true });
onBeforeUnmount(poll.stop);
</script>

<template>
  <section v-if="state" class="admin-panel" aria-label="Restic 備份">
    <p role="status">{{ RESTIC_AVAILABILITY[state.availability] }}</p>
    <form v-if="schedule" class="admin-inline-form" @submit.prevent="saveSchedule">
      <fieldset :disabled="!canWrite || pending">
        <legend>每日備份排程</legend>
        <label><input v-model="enabled" type="checkbox"> 啟用每日備份</label>
        <label for="restic-schedule-time">每日時間（臺北時間）</label>
        <input id="restic-schedule-time" v-model="time" type="time" required>
        <button v-if="canWrite" type="submit" class="primary-button" :disabled="!changed">儲存排程</button>
      </fieldset>
      <p>下次執行 {{ state.nextRunAt ? formatDate(state.nextRunAt) : "排程已停用" }}</p>
    </form>
    <button
      v-if="canWrite && schedule"
      type="button"
      class="primary-button"
      :disabled="running || pending || state.availability !== 'ready'"
      @click="startBackup"
    >立即備份</button>
    <section aria-labelledby="restic-run-heading">
      <h2 id="restic-run-heading">上次執行</h2>
      <template v-if="state.lastRun">
        <p>{{ runLabels[state.lastRun.status] }} · {{ state.lastRun.trigger === "scheduled" ? "排程" : "手動" }}</p>
        <p>開始 {{ formatDate(state.lastRun.startedAt) }}<span v-if="state.lastRun.finishedAt"> · 結束 {{ formatDate(state.lastRun.finishedAt) }}</span></p>
        <p v-if="state.lastRun.message">{{ state.lastRun.message }}</p>
      </template>
      <p v-else>目前沒有執行紀錄。</p>
    </section>
    <section aria-labelledby="restic-snapshots-heading">
      <h2 id="restic-snapshots-heading">已驗證快照</h2>
      <p v-if="state.snapshots.length === 0">目前沒有已驗證的快照。</p>
      <ul v-else>
        <li v-for="snapshot in state.snapshots" :key="snapshot.id">
          <time :datetime="snapshot.time">{{ formatDate(snapshot.time) }}</time>
          · <code class="restic-snapshot-id">{{ snapshot.id }}</code>
        </li>
      </ul>
    </section>
  </section>
</template>

<style scoped>
.restic-snapshot-id {
  overflow-wrap: anywhere;
}
</style>
