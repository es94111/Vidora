<script setup lang="ts">
/**
 * GoogleDrivePanel — Google Drive 備份 (admin.ts:2977-3105 gdrive progress,
 * :3107-3201 renderGoogleDrive).
 *
 * M10/X29: the sync runs server-side — the UI polls `/api/admin/gdrive`
 * every 2s while `syncing` and treats the server's flags as the verdict;
 * closing the progress view never stops the backup and a disconnect mid-run
 * is refused client-side like the legacy buttons.
 */
import { computed, onBeforeUnmount, ref, watch, type ComputedRef } from "vue";
import { payloadOf, usePanelContext } from "../../panel";
import { gdriveByteLabel, number } from "../../format";
import { can } from "../../sections";
import { usePoller } from "../../../../composables/usePoller";
import type { AdminGDriveProgress, AdminGDriveStatus } from "../../types";

const { store, ui, clock, runAction } = usePanelContext();

const data: ComputedRef<AdminGDriveStatus | null> = computed(() => payloadOf(store.sectionResult, "google-drive"));
const canWrite = computed(() => can(store.session, "settings.write"));
const progressOpen = ref(false);

/** OAuth redirect URI origin for the connect note (templates can't see `window`). */
const oauthRedirectOrigin = typeof window !== "undefined" ? window.location.origin : "";

const status: ComputedRef<AdminGDriveStatus | null> = computed(() => data.value);

function progressOf(value: AdminGDriveStatus | null): AdminGDriveProgress {
  return value?.progress ?? {
    total: null, completed: null, uploaded: null, skipped: null, failed: null,
    currentFile: "", currentBytes: null, currentFileBytes: null,
  };
}

const progressPercent: ComputedRef<number> = computed(() => {
  const progress = progressOf(status.value);
  const total = Math.max(0, progress.total ?? 0);
  const completed = Math.min(total, Math.max(0, progress.completed ?? 0));
  const fileSize = Math.max(0, progress.currentFileBytes ?? 0);
  const fileBytes = Math.min(fileSize, Math.max(0, progress.currentBytes ?? 0));
  const fraction = fileSize > 0 ? fileBytes / fileSize : 0;
  return total > 0 ? Math.min(100, Math.round(((completed + fraction) / total) * 100)) : 0;
});

const progressSummary: ComputedRef<string> = computed(() => {
  const progress = progressOf(status.value);
  const total = Math.max(0, progress.total ?? 0);
  const completed = Math.min(total, Math.max(0, progress.completed ?? 0));
  return status.value?.syncing
    ? total > 0 ? `已處理 ${completed} / ${total} 個檔案 · ${progressPercent.value}%` : "正在準備備份清單…"
    : `備份已完成：共 ${number(progress.total)} 個檔案`;
});

const progressFile: ComputedRef<string> = computed(() => {
  const progress = progressOf(status.value);
  const fileSize = Math.max(0, progress.currentFileBytes ?? 0);
  const fileBytes = Math.min(fileSize, Math.max(0, progress.currentBytes ?? 0));
  return progress.currentFile
    ? `目前檔案：${progress.currentFile}${fileSize > 0 ? `（${gdriveByteLabel(fileBytes)} / ${gdriveByteLabel(fileSize)}）` : ""}`
    : status.value?.syncing ? "正在整理檔案…" : status.value?.lastSync || "備份已結束。";
});

const progressCounts: ComputedRef<string> = computed(() => {
  const progress = progressOf(status.value);
  return `新增 ${number(progress.uploaded)} · 略過 ${number(progress.skipped)} · 失敗 ${number(progress.failed)}`;
});

/** admin.ts:3122-3141 scheduleGDrivePoll — 2s while `syncing`. */
const poller = usePoller(async () => {
  if (!store.authorized || status.value?.syncing !== true) return;
  await store.loadSection();
}, { intervalMs: 2000, immediate: false });

watch(
  () => store.authorized && status.value?.syncing === true,
  (active) => {
    if (active) poller.start();
    else poller.stop();
  },
  { immediate: true },
);

onBeforeUnmount(() => poller.stop());

function sync(): void {
  void runAction("gdrive-sync", {
    title: "備份影片與字幕到 Google Drive？",
    message: "會在 Vidora 備份資料夾下為每部影片建立專屬資料夾，並複製影片原檔與字幕檔。",
    label: "確認執行",
    destructive: true,
    call: () => ui.api.syncGDrive(),
    // The reply only reports the accepted total; completion is the server's.
    success: "備份已開始，完成後此頁會更新結果。",
    after: () => {
      progressOpen.value = true;
    },
  });
}

function disconnect(): void {
  void runAction("gdrive-disconnect", {
    title: "中斷 Google 帳號連接？",
    message: "會移除授權權杖；已備份到雲端硬碟的檔案不受影響，重新連接後可續傳。",
    label: "確認執行",
    destructive: true,
    call: () => ui.api.disconnectGDrive(),
    success: "已中斷 Google 帳號連接。",
  });
}

async function connect(): Promise<void> {
  if (!canWrite.value || store.isPending("gdrive-connect")) return;
  if (!store.beginAction("gdrive-connect")) return;
  try {
    const result = await ui.api.connectGDrive();
    const target = String(result.authorizeUrl || "");
    if (target) window.location.assign(target);
    else store.showNotice("Google 未回傳授權網址。", true);
  } catch (cause) {
    store.showNotice(cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。", true);
  } finally {
    store.endAction("gdrive-connect");
  }
}
</script>

<template>
  <div v-if="status">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>{{ status.reauthRequired ? 'Google 授權已失效' : status.connected ? `已連接：${status.email || 'Google 帳號'}` : '尚未連接 Google 帳號' }}</h2>
          <p>備份目的地：{{ status.folderName }}（雲端硬碟資料夾）</p>
        </div>
      </div>
      <p class="panel-copy">「立即備份影片與字幕」會在 Vidora 備份資料夾下為每部影片建立專屬資料夾，內含影片原檔與字幕檔；字幕沿用影片設定的格式與語言。已備份且內容未變的檔案會略過；本機來源移除後，雲端副本保留。新增影片時，直接貼 Google Drive 的「知道連結的人」分享連結即可匯入。</p>
      <p v-if="status.reauthRequired" class="panel-copy">Google 授權已過期或被撤銷；已備份到雲端硬碟的檔案不受影響，重新授權後可續傳。</p>
      <div class="form-fields">
        <p class="panel-copy">已備份檔案：{{ status.fileCount ? `${status.fileCount} 個` : '尚無' }}</p>
        <p class="panel-copy">上次備份：{{ status.lastSyncAt ? `${clock.format(status.lastSyncAt)}${'\u3000'}${status.lastSync || ''}` : '尚未執行' }}</p>
      </div>

      <section v-if="status.syncing || progressOpen" class="gdrive-progress-inline">
        <div class="gdrive-progress-view">
          <p class="gdrive-progress-summary">{{ progressSummary }}</p>
          <progress
            class="gdrive-progress-bar"
            max="100"
            aria-label="Google Drive 備份進度"
            :value="status.syncing && (progressOf(status).total ?? 0) === 0 ? undefined : progressPercent"
          ></progress>
          <p class="gdrive-progress-file">{{ progressFile }}</p>
          <p class="gdrive-progress-counts">{{ progressCounts }}</p>
          <button v-if="!status.syncing" type="button" class="button secondary" @click="progressOpen = false">關閉進度</button>
        </div>
        <p class="dialog-description">備份會在背景持續執行；關閉此視窗不會中斷備份。</p>
      </section>

      <div class="form-actions">
        <template v-if="status.reauthRequired">
          <button type="button" class="button primary" :disabled="!canWrite || status.syncing" @click="connect">重新授權 Google 帳號</button>
          <button type="button" class="button secondary" :disabled="!canWrite || status.syncing" @click="disconnect">中斷連接</button>
        </template>
        <template v-else-if="status.connected">
          <button type="button" class="button primary" :disabled="!canWrite || status.syncing" @click="sync">
            {{ status.syncing ? '備份進行中…' : '立即備份影片與字幕' }}
          </button>
          <button type="button" class="button secondary" :disabled="!canWrite || status.syncing" @click="disconnect">中斷連接</button>
        </template>
        <button v-else type="button" class="button primary" :disabled="!canWrite" @click="connect">連接 Google 帳號</button>
      </div>
      <p class="inline-note">首次連接請在 Google Cloud 主控台的 OAuth 用戶端加入重新導向 URI：{{ `${oauthRedirectOrigin}/api/admin/gdrive/callback` }}。授權範圍只有 drive.file（本程式建立的檔案）與電子郵件；私有檔案請使用「知道連結的人」分享連結匯入。影片存放在 S3 的部署請用「備份與復原」保存內容。</p>
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
