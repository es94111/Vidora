<script setup lang="ts">
/**
 * UpdatesPanel — standard Docker image updates.
 *
 * Progress comes from the updater's phase state machine. The UI polls status
 * while busy and binds each install to the image the admin reviewed.
 */
import { computed, onBeforeUnmount, ref, watch, type ComputedRef } from "vue";
import { payloadOf, usePanelContext, updateInstallBody } from "../../panel";
import { updateFields } from "../../detail";
import { UPDATE_BUSY_PHASES, UPDATE_PHASE_LABELS } from "../../format";
import { can } from "../../sections";
import { usePoller } from "../../../../composables/usePoller";
import type { AdminUpdateStatus } from "../../types";

const { store, ui, clock } = usePanelContext();

const data: ComputedRef<AdminUpdateStatus | null> = computed(() => payloadOf(store.sectionResult, "updates"));
const canWrite = computed(() => can(store.session, "updates.write"));

/** admin-updates.ts:57-62 — a busy phase arms a 15-minute deadline. */
const deadline = ref(0);
const busy: ComputedRef<boolean> = computed(() => data.value !== null && UPDATE_BUSY_PHASES.has(data.value.phase));

const phaseLabel: ComputedRef<[string, string]> = computed(() => {
  const status = data.value;
  if (!status) return ["狀態未提供", "muted"];
  return UPDATE_PHASE_LABELS[status.phase] || ["狀態未提供", "muted"];
});

const fields = computed(() => (data.value ? updateFields(data.value, clock) : []));

const notice: ComputedRef<string> = computed(() => {
  const status = data.value;
  if (!status) return "";
  return status.message || "按「檢查最新版」下載並比對映像，檢查不會重啟目前服務。";
});

// The 15-minute deadline expires via a timer (below) — never a computed over
// Date.now(), which Vue would cache indefinitely (M11 deadline parity).
const overDeadline = ref(false);
let deadlineTimer: ReturnType<typeof setTimeout> | null = null;
const UPDATE_DEADLINE_MS = 15 * 60 * 1000;
/** Set after a failed check/install: drives the 2 s re-read wait
 *  (admin-updates.ts:178-183) without ever resending the request (X29). */
const awaitingReconnect = ref(false);

function heading(): [string, string] {
  return ["Vidora Docker 更新", "更新部署環境指定的 latest 映像；不會更新 Docker 引擎，也不會修改其他服務。"];
}

const caution: ComputedRef<string> = computed(() =>
  "更新時服務會短暫重連，但不會強制重新整理使用者畫面；更新完成後可自行決定何時刷新，並嘗試保留播放位置與速度。進行中的背景工作仍可能中斷，請先儲存編輯並建立備份；保留資料卷與設定，但切回舊容器不會還原資料庫。");

const unreachable: ComputedRef<string> = computed(() => {
  const status = data.value;
  if (!status || status.reachable) return "";
  return status.configured
    ? "若正在重啟，頁面會等待重新連線。否則請確認 updater 已啟動、共用權杖一致且沒有對外發佈更新服務連接埠。"
    : "需要一次性部署設定：依 README「從網頁更新 Docker Compose」加入獨立 updater 服務，設定 VIDORA_UPDATER_URL 與 VIDORA_UPDATER_TOKEN。不要把 Docker socket 掛入 Vidora 網頁容器。";
});

/** admin-updates.ts:116-133 scheduleUpdatePoll — 2s status polling while busy
 *  or while the reconnect wait (deadline-armed unreachable / failed request) runs. */
const poller = usePoller(async () => {
  const status = data.value;
  if (!store.authorized || store.activeSection !== "updates") return;
  if (!status && !awaitingReconnect.value) return;
  if (status && !UPDATE_BUSY_PHASES.has(status.phase) && !awaitingReconnect.value
    && !(deadline.value && !status.reachable)) return;
  try {
    await store.loadSection();
  } catch {
    // Keep the reconnect wait alive across transient load failures.
  }
}, { intervalMs: 2000, immediate: false });

// The legacy timer exists only while a busy phase (or the reconnect wait)
// needs it (admin-updates.ts:116-119); the loop never accumulates (G13).
watch(
  () => {
    const status = data.value;
    return store.authorized && store.activeSection === "updates"
      && (awaitingReconnect.value
        || (status !== null
          && (UPDATE_BUSY_PHASES.has(status.phase) || Boolean(deadline.value && !status.reachable))));
  },
  (active) => {
    store.updatePolling = active;
    if (active) poller.start();
    else poller.stop();
  },
  { immediate: true },
);

// A reachable, non-busy status ends the reconnect wait and resets the
// deadline (admin-updates.ts:42-45); a busy phase keeps the deadline armed.
watch(data, (status) => {
  if (!status) return;
  if (status.reachable) awaitingReconnect.value = false;
  if (status.reachable && !UPDATE_BUSY_PHASES.has(status.phase)) resetDeadline();
});

onBeforeUnmount(() => {
  poller.stop();
  resetDeadline();
  store.updatePolling = false;
});

function armDeadline(): void {
  if (deadline.value) return;
  deadline.value = Date.now() + UPDATE_DEADLINE_MS;
  // Expiry must be reactive: a computed caching Date.now() would never flip
  // (admin-updates.ts:42-45 arms *and* resets the deadline per render).
  deadlineTimer = setTimeout(() => {
    overDeadline.value = true;
  }, UPDATE_DEADLINE_MS);
}

/** admin-updates.ts:42-45 — the deadline resets once status is back and calm. */
function resetDeadline(): void {
  deadline.value = 0;
  overDeadline.value = false;
  if (deadlineTimer !== null) {
    clearTimeout(deadlineTimer);
    deadlineTimer = null;
  }
}

function request(operation: "check" | "install"): void {
  const status = data.value;
  if (!status || !canWrite.value || !status.reachable || busy.value || overDeadline.value) return;
  void (async () => {
    if (!store.beginAction("docker-update")) return;
    try {
      if (operation === "install") {
        const confirmBody = `即將安裝 ${status.latestVersion || "已檢查的 latest 映像"}（${status.latestImageId}）。服務會短暫重連，畫面不會強制刷新；更新完成後由使用者選擇是否重新整理。背景工作仍可能中斷，請先儲存編輯並備份資料；切回舊容器不會還原資料庫。`;
        const accepted = await ui.confirm.confirm("更新 Vidora 並重新啟動？", confirmBody, "確認更新", true);
        if (!accepted || !store.authorized) return;
      }
      armDeadline();
      // X29: single-shot (install binds the image the admin saw); completion
      // is the server phase machine's verdict — never this request's settle.
      const next = operation === "check"
        ? await ui.api.checkUpdates()
        : await ui.api.installUpdate(updateInstallBody(status));
      applyStatus(next);
      await store.loadSection();
    } catch (cause) {
      // A failed/disconnected request only marks status; nothing auto-resends.
      // The 2s reconnect wait re-reads status until the server answers again
      // (admin-updates.ts:178-183 synthesised an unreachable payload here).
      awaitingReconnect.value = true;
      armDeadline();
      store.showNotice(`${cause instanceof Error ? cause.message : "更新服務暫時無法連線。"} 將重新讀取狀態，不會自動重送要求。`, true);
    } finally {
      store.endAction("docker-update");
    }
  })();
}

function applyStatus(status: AdminUpdateStatus): void {
  if (data.value && status.phase === "unavailable" && !status.reachable) {
    store.showNotice("更新期間服務暫時無法連線，正在等待重新啟動；不會重複送出更新要求。", true);
  }
}

function refreshPage(): void {
  window.location.reload();
}

const installDisabled: ComputedRef<boolean> = computed(() => {
  const status = data.value;
  return !canWrite.value || !status?.reachable || busy.value || overDeadline.value || status?.canUpdate !== true || store.isPending("docker-update");
});

const checkDisabled: ComputedRef<boolean> = computed(() => {
  const status = data.value;
  return !canWrite.value || !status?.reachable || busy.value || overDeadline.value || store.isPending("docker-update");
});

function headingPairs(): [string, string] {
  return heading();
}

defineExpose({});
</script>

<template>
  <div v-if="data">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>{{ headingPairs()[0] }}</h2>
          <p>{{ headingPairs()[1] }}</p>
        </div>
      </div>
      <div class="update-status" role="status" aria-live="polite">
        <span class="badge" :class="phaseLabel[1]">{{ phaseLabel[0] }}</span>
        <p class="inline-note">{{ notice }}</p>
      </div>
      <dl class="detail-fields">
        <div v-for="field in fields" :key="field.label" :class="{ wide: field.wide }">
          <dt>{{ field.label }}</dt>
          <dd>{{ field.value ?? '—' }}</dd>
        </div>
      </dl>
      <p v-if="unreachable" class="inline-note">{{ unreachable }}</p>
      <p class="inline-note">{{ caution }}</p>
      <div class="row-actions update-actions">
        <button type="button" class="button secondary" :disabled="checkDisabled" @click="request('check')">檢查最新版</button>
        <button type="button" class="button primary" :disabled="installDisabled" @click="request('install')">
          更新至最新版
        </button>
        <button
          v-if="data.phase === 'succeeded'"
          type="button"
          class="button secondary"
          @click="refreshPage"
        >重新載入新版頁面</button>
      </div>
      <p v-if="overDeadline" class="inline-note">等待更新已超過 15 分鐘，尚未確認完成。請稍後重新整理狀態，不要重複送出更新要求。</p>
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
