<script setup lang="ts">
/**
 * UpdatesPanel — 系統更新 (admin-updates.ts:46-192).
 *
 * M11/X29: progress comes from the server's phase state machine
 * (UPDATE_BUSY_PHASES) — the UI only *polls status* every 2s while busy and
 * never infers completion from its own request settling. `install` binds
 * the confirmation to the image the admin saw (`expected_ref` /
 * `expected_image_id`) and is single-shot: a disconnect shows
 * 「將重新讀取狀態，不會自動重送要求。」 and recovery is a status re-query.
 * Switching tabs re-uses the same poller; nothing restarts the update.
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
const bluegreen: ComputedRef<boolean> = computed(() => data.value?.mode === "bluegreen");

const phaseLabel: ComputedRef<[string, string]> = computed(() => {
  const status = data.value;
  if (!status) return ["狀態未提供", "muted"];
  if (bluegreen.value && status.phase === "idle") return ["尚無部署交易", "muted"];
  return UPDATE_PHASE_LABELS[status.phase] || ["狀態未提供", "muted"];
});

const fields = computed(() => (data.value ? updateFields(data.value, clock) : []));

const notice: ComputedRef<string> = computed(() => {
  const status = data.value;
  if (!status) return "";
  return status.message || (bluegreen.value
    ? "按「檢查最新版」比對可用的發行版本；檢查不會重啟目前服務。"
    : "按「檢查最新版」下載並比對映像，檢查不會重啟目前服務。");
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
  return bluegreen.value
    ? ["Vidora 零中斷更新（藍綠）", "以部署控制器執行零中斷更新：候選驗證通過才切換流量；觀察期失敗自動回切，切換後寫入保留。"]
    : ["Vidora Docker 更新", "更新部署環境指定的 latest 映像；不會更新 Docker 引擎，也不會修改其他服務。"];
}

/** admin-updates.ts:104-114 — the standing caution copy per mode. */
const caution: ComputedRef<string> = computed(() => (bluegreen.value
  ? "零中斷更新不會切斷觀看、上傳與登入；舊色排空未完成時會延後退役並保留執行中，不會強制停止。進行中的背景工作由新舊實例依租約接續；切回舊版本不會還原資料庫，切換後的寫入一律保留。"
  : "更新時服務會短暫重連，但不會強制重新整理使用者畫面；更新完成後可自行決定何時刷新，並嘗試保留播放位置與速度。進行中的背景工作仍可能中斷，請先儲存編輯並建立備份；保留資料卷與設定，但切回舊容器不會還原資料庫。"));

const unreachable: ComputedRef<string> = computed(() => {
  const status = data.value;
  if (!status || status.reachable) return "";
  return bluegreen.value
    ? "找不到部署狀態目錄；請確認 VIDORA_DEPLOY_STATE_DIR 與 compose.bluegreen.yaml 的 deploy-state volume 掛載一致。"
    : status.configured
      ? "若正在重啟，頁面會等待重新連線。否則請確認 updater 已啟動、共用權杖一致且沒有對外發佈更新服務連接埠。"
      : "需要一次性部署設定：依 README「從網頁更新 Docker Compose」加入獨立 updater 服務，設定 VIDORA_UPDATER_URL 與 VIDORA_UPDATER_TOKEN。不要把 Docker socket 掛入 Vidora 網頁容器。";
});

const targetNote: ComputedRef<string> = computed(() => {
  const status = data.value;
  if (!status || !(bluegreen.value && !busy.value && status.latestVersion)) return "";
  return status.targetConfigured
    ? "更新目標由 VIDORA_DEPLOY_TARGET_IMAGE 固定（tag 或 digest）。"
    : `可用版本自動取自 Docker Hub 映像標籤（${status.updateSource || "https://hub.docker.com/r/es94111/vidora"}），與排程自動更新同一允許版本集。`;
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
        const confirmTitle = bluegreen.value ? "執行零中斷更新？" : "更新 Vidora 並重新啟動？";
        const confirmBody = bluegreen.value
          ? `即將以零中斷流程更新至 ${status.latestVersion || "目標版本"}。候選驗證通過才切換流量；觀察期失敗會自動回切，切換後寫入保留；舊色排空未完成會延後退役、不強制停止。`
          : `即將安裝 ${status.latestVersion || "已檢查的 latest 映像"}（${status.latestImageId}）。服務會短暫重連，畫面不會強制刷新；更新完成後由使用者選擇是否重新整理。背景工作仍可能中斷，請先儲存編輯並備份資料；切回舊容器不會還原資料庫。`;
        const accepted = await ui.confirm.confirm(confirmTitle, confirmBody, "確認更新", true);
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

function requestAuto(): void {
  const status = data.value;
  if (!status || !canWrite.value || !bluegreen.value) return;
  void (async () => {
    if (!store.beginAction("docker-update")) return;
    try {
      const next = await ui.api.setAutoUpdate(!status.autoUpdate);
      applyStatus(next);
      store.showNotice(next.autoUpdate ? "排程自動更新已啟用" : "排程自動更新已停用");
      await store.loadSection();
    } catch (cause) {
      store.showNotice(cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。", true);
    } finally {
      store.endAction("docker-update");
    }
  })();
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
      <p v-if="targetNote" class="inline-note">{{ targetNote }}</p>
      <p v-if="unreachable" class="inline-note">{{ unreachable }}</p>
      <p class="inline-note">{{ caution }}</p>
      <div class="row-actions update-actions">
        <button type="button" class="button secondary" :disabled="checkDisabled" @click="request('check')">檢查最新版</button>
        <button type="button" class="button primary" :disabled="installDisabled" @click="request('install')">
          {{ bluegreen && data.targetConfigured ? '更新至目標版本' : '更新至最新版' }}
        </button>
        <button
          v-if="bluegreen && canWrite"
          type="button"
          class="button secondary"
          :disabled="store.isPending('docker-update')"
          @click="requestAuto"
        >{{ data.autoUpdate ? '停用排程自動更新' : '啟用排程自動更新' }}</button>
        <button
          v-if="data.phase === 'succeeded' || data.phase === 'committed'"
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
