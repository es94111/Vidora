<script setup lang="ts">
/**
 * MegaS4Panel — MEGA S4 儲存設定。
 *
 * 比照 WebSearchPanel 的金鑰處理：secret key 是 write-only（「留空以保留
 * 現有金鑰」），只顯示是否已設定，絕不持久化到瀏覽器。輸入值只在儲存
 * 成功後與面板卸載時清除；測試連線不清除——它不寫入任何設定，清掉會
 * 讓接著按儲存時遺失剛測好的金鑰（初次設定誤報缺 secret、輪替時默默
 * 沿用舊金鑰）。儲存後端（影片存放位置）的切換在伺服器啟動時決定，
 * 因此儲存只更新設定，重啟後才生效；測試連線與備份上傳則立即使用表單
 * 或已儲存的值。
 */
import { computed, onBeforeUnmount, reactive, ref, watch, type ComputedRef } from "vue";
import { payloadOf, usePanelContext } from "../../panel";
import { bytes } from "../../format";
import { can } from "../../sections";
import type { AdminMegaS4Status } from "../../types";

const { store, ui, clock } = usePanelContext();

const data: ComputedRef<AdminMegaS4Status | null> = computed(() => payloadOf(store.sectionResult, "mega-s4"));
const canWrite = computed(() => can(store.session, "settings.write"));
const busy = ref(false);

const form = reactive({
  enabled: false,
  endpoint: "",
  bucket: "",
  region: "",
  accessKeyId: "",
  secretKey: "",
});

watch(data, (value) => {
  if (!value) return;
  form.enabled = value.enabled;
  form.endpoint = value.endpoint;
  form.bucket = value.bucket;
  form.region = value.region;
  form.accessKeyId = value.accessKeyId;
  form.secretKey = "";
}, { immediate: true });

function clearSecret(): void {
  form.secretKey = "";
}

function formBody(): Record<string, unknown> {
  const body: Record<string, unknown> = {
    enabled: form.enabled,
    endpoint: form.endpoint.trim(),
    bucket: form.bucket.trim(),
    region: form.region.trim(),
    access_key_id: form.accessKeyId.trim(),
  };
  const secret = form.secretKey.trim();
  if (secret) body.secret_key = secret;
  return body;
}

function failure(cause: unknown): string {
  return cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
}

async function save(): Promise<void> {
  if (busy.value || !canWrite.value || !data.value) return;
  busy.value = true;
  try {
    await ui.api.saveMegaS4(formBody());
    clearSecret();
    store.showNotice("MEGA S4 設定已儲存；影片儲存後端的變更需重啟 Vidora 才生效。");
    await store.loadSection();
  } catch (cause) {
    store.showNotice(failure(cause), true);
  } finally {
    busy.value = false;
  }
}

async function testConnection(): Promise<void> {
  if (busy.value || !canWrite.value || !data.value) return;
  busy.value = true;
  try {
    await ui.api.testMegaS4(formBody());
    store.showNotice("MEGA S4 連線測試成功，bucket 可正常存取。");
  } catch (cause) {
    store.showNotice(failure(cause), true);
  } finally {
    // The secret stays in the form on purpose: Test persists nothing, so
    // clearing here would drop the just-verified key before the save.
    busy.value = false;
  }
}

const migrateBusy = ref(false);
const migrateRunning = computed(() => data.value?.migrateStatus === "running");
const migrateStartable = computed(() =>
  Boolean(data.value?.enabled && data.value?.configured) && !migrateRunning.value);

let migratePoll: number | undefined;
watch(migrateRunning, (running) => {
  if (running && migratePoll === undefined) {
    migratePoll = window.setInterval(() => {
      if (!document.hidden) void store.loadSection();
    }, 3000);
  } else if (!running && migratePoll !== undefined) {
    window.clearInterval(migratePoll);
    migratePoll = undefined;
  }
}, { immediate: true });

const migrateResultLabel = computed(() => {
  switch (data.value?.migrateStatus) {
    case "completed": return "已完成";
    case "partial": return "部分完成";
    case "failed": return "失敗";
    case "interrupted": return "已中斷（服務重啟）";
    default: return "";
  }
});

async function startMigrate(): Promise<void> {
  if (migrateBusy.value || !canWrite.value || !data.value || !migrateStartable.value) return;
  migrateBusy.value = true;
  try {
    await ui.api.migrateMegaS4();
    store.showNotice("搬移作業已啟動，進度會自動更新。");
    await store.loadSection();
  } catch (cause) {
    store.showNotice(failure(cause), true);
  } finally {
    migrateBusy.value = false;
  }
}

async function uploadBackup(): Promise<void> {
  if (busy.value || !canWrite.value || !data.value) return;
  busy.value = true;
  try {
    await ui.api.backupMegaS4();
    store.showNotice("最新一份本機備份已上傳到 MEGA S4。");
    await store.loadSection();
  } catch (cause) {
    store.showNotice(failure(cause), true);
  } finally {
    busy.value = false;
  }
}

onBeforeUnmount(() => {
  clearSecret();
  if (migratePoll !== undefined) {
    window.clearInterval(migratePoll);
    migratePoll = undefined;
  }
});
</script>

<template>
  <div v-if="data" class="retention-layout">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>MEGA S4 連線設定</h2>
          <p>{{ data.enabled ? (data.configured ? '已啟用，設定完整' : '已啟用，但設定尚不完整') : '尚未啟用' }}；secret key 只顯示是否已設定，不回讀。</p>
        </div>
      </div>
      <p class="panel-copy">啟用後，Vidora 會把影片原檔存放在 MEGA S4 的 bucket（S3 相容介面）。儲存後端的切換在啟動時決定：儲存這裡的設定後，需重啟 Vidora 才會生效；「測試連線」與「上傳備份」則立即使用目前表單／已儲存的值。</p>
      <form class="retention-form" @submit.prevent="save">
        <div class="form-fields">
          <label class="check-field">
            <input v-model="form.enabled" type="checkbox" :disabled="!canWrite || busy">
            啟用 MEGA S4 作為影片儲存後端
          </label>
          <div class="form-field">
            <label for="megas4-endpoint">Endpoint</label>
            <input
              id="megas4-endpoint"
              v-model="form.endpoint"
              type="url"
              placeholder="https://ap-tokyo-1.megas4.com"
              autocomplete="off"
              :disabled="!canWrite || busy"
            >
            <p class="field-help">MEGA S4 的 S3 端點，形式為 https://&lt;endpoint-id&gt;.megas4.com，必須是 https。</p>
          </div>
          <div class="form-field">
            <label for="megas4-bucket">Bucket</label>
            <input
              id="megas4-bucket"
              v-model="form.bucket"
              type="text"
              autocomplete="off"
              :disabled="!canWrite || busy"
            >
          </div>
          <div class="form-field">
            <label for="megas4-region">簽名 Region</label>
            <input
              id="megas4-region"
              v-model="form.region"
              type="text"
              placeholder="us-east-1"
              autocomplete="off"
              :disabled="!canWrite || busy"
            >
            <p class="field-help">MEGA S4 的簽名 region 預設為 us-east-1，與 bucket 的實際區域無關；留空即用預設值。</p>
          </div>
          <div class="form-field">
            <label for="megas4-access-key">Access Key ID</label>
            <input
              id="megas4-access-key"
              v-model="form.accessKeyId"
              type="text"
              autocomplete="off"
              :disabled="!canWrite || busy"
            >
          </div>
          <div class="form-field">
            <label for="megas4-secret-key">Secret Access Key</label>
            <input
              id="megas4-secret-key"
              v-model="form.secretKey"
              type="password"
              maxlength="512"
              autocomplete="new-password"
              :placeholder="data.hasSecret ? '留空以保留現有金鑰' : '貼上 Secret Access Key'"
              :disabled="!canWrite || busy"
            >
            <p class="field-help">狀態：{{ data.hasSecret ? '已設定（加密保存）' : '未設定' }}。金鑰加密存放在資料庫，不會回傳到瀏覽器。</p>
          </div>
        </div>
        <div class="form-actions">
          <button type="submit" class="button primary" :disabled="!canWrite || busy">儲存設定</button>
          <button type="button" class="button secondary" :disabled="!canWrite || busy" @click="testConnection">測試連線</button>
          <button type="button" class="button secondary" :disabled="!canWrite || busy || !data.backupAvailable" @click="uploadBackup">上傳最新備份</button>
        </div>
        <p v-if="!data.backupAvailable" class="field-help">PostgreSQL 部署的備份由 Coolify 管理（pg_dump 與資料卷備份），此上傳僅支援舊版 .vdb 本機備份來源，因此目前無法使用。</p>
      </form>
      <div class="form-fields">
        <p class="panel-copy">上次備份上傳：{{ data.lastBackupAt ? `${clock.format(data.lastBackupAt)}｜${data.lastBackupKey}` : '尚未執行' }}</p>
        <p v-if="data.lastBackupError" class="form-error">上次備份上傳失敗：{{ data.lastBackupError }}</p>
        <p v-if="data.updatedAt" class="panel-copy">設定最後更新：{{ clock.format(data.updatedAt) }}</p>
      </div>
      <p v-if="data.backupAvailable" class="inline-note">備份上傳會把「備份與復原」中最新一份已完成的本機備份，串流上傳到 bucket 的 backups/ 資料夾，本機檔案保留不刪。</p>
    </section>
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>搬移既有影片</h2>
          <p>把切換前留在本機的影片原檔搬到 MEGA S4 bucket。</p>
        </div>
      </div>
      <p class="panel-copy">搬移會把本機影片以相同的 key 上傳到 bucket，上傳後驗證大小一致才刪除本機檔案；bucket 已有相同大小的物件會直接視為已搬移。失敗的影片保留本機檔案，重新執行即可續傳未完成的部分。搬移在背景執行，完成後重啟 Vidora 即全部改走 MEGA S4。</p>
      <div class="form-actions">
        <button type="button" class="button primary" :disabled="!canWrite || migrateBusy || !migrateStartable" @click="startMigrate">開始搬移</button>
      </div>
      <p v-if="!data.enabled || !data.configured" class="field-help">需先啟用 MEGA S4 並補齊連線設定（endpoint、bucket 與金鑰）才能搬移。</p>
      <div v-if="data.migrateStatus" class="form-fields">
        <p v-if="migrateRunning" class="panel-copy">搬移中：{{ data.migrateDone }} / {{ data.migrateTotal }} 支（已搬 {{ bytes(data.migrateBytes) }}），進度每 3 秒自動更新。</p>
        <template v-else>
          <p class="panel-copy">上次搬移{{ migrateResultLabel }}：共 {{ data.migrateTotal }} 支，完成 {{ data.migrateDone }} 支（其中 {{ data.migrateSkipped }} 支 bucket 已有相同大小）<span v-if="data.migrateFinishedAt">｜{{ clock.format(data.migrateFinishedAt) }}</span></p>
          <p v-if="data.migrateMissing" class="panel-copy">本機檔案不存在而略過：{{ data.migrateMissing }} 支。</p>
          <p v-if="data.migrateFailed" class="form-error">搬移失敗：{{ data.migrateFailed }} 支（本機檔案保留，重新執行可續傳）<span v-if="data.migrateError">｜最後錯誤：{{ data.migrateError }}</span></p>
          <p v-if="data.migrateFailedKeys.length" class="field-help">失敗 key（最多 10 個）：{{ data.migrateFailedKeys.join("、") }}</p>
        </template>
      </div>
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
