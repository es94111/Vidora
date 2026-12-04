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
import { errorPresentation } from "../../../../api/errors";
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

// API 層丟出的是 ApiError 純物件（不是 Error 實例），訊息要經
// errorPresentation 取出，否則永遠只會顯示「未知錯誤」。取消（quiet）
// 不是失敗：回傳空字串，由 notifyFailure 決定不顯示通知。
function failure(cause: unknown): string {
  const presentation = errorPresentation(cause);
  if (presentation.quiet) return "";
  if (cause instanceof Error) return cause.message;
  return presentation.message;
}

function notifyFailure(cause: unknown): void {
  const message = failure(cause);
  if (message) store.showNotice(message, true);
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
    notifyFailure(cause);
  } finally {
    busy.value = false;
  }
}

// endpointRegion 是表單中 endpoint 的區域 id（https://<區域>.megas4.com 的
// 第一段），即時解析讓管理員不必等儲存就能確認 bucket 實際放在哪個區域；
// 與後端 Status.endpointRegion 同一規則。
const endpointRegion = computed(() => {
  try {
    const host = new URL(form.endpoint.trim()).hostname;
    const suffix = ".megas4.com";
    return host.endsWith(suffix) ? host.slice(0, -suffix.length) : "";
  } catch {
    return "";
  }
});

async function testConnection(): Promise<void> {
  if (busy.value || !canWrite.value || !data.value) return;
  busy.value = true;
  try {
    const result = await ui.api.testMegaS4(formBody());
    const latency = typeof result.latencyMs === "number" && result.latencyMs >= 0
      ? `（連線延遲約 ${Math.round(result.latencyMs)} 毫秒）`
      : "";
    store.showNotice(`MEGA S4 連線測試成功，bucket 可正常存取${latency}。`);
  } catch (cause) {
    notifyFailure(cause);
  } finally {
    // The secret stays in the form on purpose: Test persists nothing, so
    // clearing here would drop the just-verified key before the save.
    busy.value = false;
  }
}

const migrateBusy = ref(false);

// 搬移進度有自己的顯示狀態：輪詢走 getMegaS4 輕量讀取、只合併 migrate_*
// 欄位，不經 store.loadSection——否則每次換掉 sectionResult 都會觸發上面
// 的 watch(data) 重置表單，把管理員正在輸入的欄位與 secret 每 3 秒吃掉。
const migrateView = reactive({
  status: "",
  total: 0,
  done: 0,
  skipped: 0,
  missing: 0,
  failed: 0,
  bytes: 0,
  finishedAt: "",
  error: "",
  failedKeys: [] as string[],
});

function applyMigrateStatus(status: AdminMegaS4Status): void {
  migrateView.status = status.migrateStatus;
  migrateView.total = status.migrateTotal;
  migrateView.done = status.migrateDone;
  migrateView.skipped = status.migrateSkipped;
  migrateView.missing = status.migrateMissing;
  migrateView.failed = status.migrateFailed;
  migrateView.bytes = status.migrateBytes;
  migrateView.finishedAt = status.migrateFinishedAt;
  migrateView.error = status.migrateError;
  migrateView.failedKeys = [...status.migrateFailedKeys];
}

watch(data, (value) => {
  if (value) applyMigrateStatus(value);
}, { immediate: true });

const migrateRunning = computed(() => migrateView.status === "running");
const migrateStartable = computed(() =>
  Boolean(data.value?.enabled && data.value?.configured && data.value?.migrateBackendActive && !data.value?.migrateDestinationChanged) && !migrateRunning.value);

async function pollMigrate(): Promise<void> {
  try {
    applyMigrateStatus(await ui.api.getMegaS4());
  } catch {
    // 輪詢失敗不打擾使用者：進度暫停更新，下一輪再試。
  }
}

let migratePoll: number | undefined;
watch(migrateRunning, (running) => {
  if (running && migratePoll === undefined) {
    migratePoll = window.setInterval(() => {
      if (!document.hidden) void pollMigrate();
    }, 3000);
  } else if (!running && migratePoll !== undefined) {
    window.clearInterval(migratePoll);
    migratePoll = undefined;
  }
}, { immediate: true });

const migrateResultLabel = computed(() => {
  switch (migrateView.status) {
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
    notifyFailure(cause);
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
    notifyFailure(cause);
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
            <p v-if="endpointRegion" class="field-help">目前 endpoint 區域：{{ endpointRegion }}。播放延遲主要由 bucket 區域與觀眾的距離決定，請選離主要觀眾最近的區域（例如台灣觀眾可選東京 ap-tokyo-1）；更換區域等於換一個 bucket，需重新建立 bucket 並搬移物件。</p>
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
      <p class="panel-copy">搬移會把本機影片以相同的 key 上傳到 bucket，上傳後驗證大小一致才刪除本機檔案；bucket 已有相同大小的物件會直接視為已搬移。失敗的影片保留本機檔案，重新執行即可續傳未完成的部分。搬移不異動任何資料庫紀錄，搬完的影片直接以相同 key 從 bucket 讀取播放。為了保證搬移期間影片隨時可看，搬移只能在 Vidora 已實際以 MEGA S4 為儲存後端時執行：請先儲存設定並重啟服務，讓新上傳的影片先走 MEGA S4，再回來執行搬移。</p>
      <div class="form-actions">
        <button type="button" class="button primary" :disabled="!canWrite || migrateBusy || !migrateStartable" @click="startMigrate">開始搬移</button>
      </div>
      <p v-if="!data.enabled || !data.configured" class="field-help">需先啟用 MEGA S4 並補齊連線設定（endpoint、bucket 與金鑰）才能搬移。</p>
      <p v-else-if="!data.migrateBackendActive" class="field-help">MEGA S4 尚未成為目前啟用中的儲存後端：請先儲存設定並重啟服務，確認新上傳影片已寫入 MEGA S4 後再執行搬移。</p>
      <p v-else-if="data.migrateDestinationChanged" class="field-help">MEGA S4 的 endpoint、bucket 或 Access Key 已在啟動後變更，請先重啟服務使目前設定生效後再執行搬移。</p>
      <div v-if="migrateView.status" class="form-fields">
        <p v-if="migrateRunning" class="panel-copy">搬移中：{{ migrateView.done }} / {{ migrateView.total }} 支（已搬 {{ bytes(migrateView.bytes) }}），進度每 3 秒自動更新。</p>
        <template v-else>
          <p class="panel-copy">上次搬移{{ migrateResultLabel }}：共 {{ migrateView.total }} 支，完成 {{ migrateView.done }} 支（其中 {{ migrateView.skipped }} 支 bucket 已有相同大小）<span v-if="migrateView.finishedAt">｜{{ clock.format(migrateView.finishedAt) }}</span></p>
          <p v-if="migrateView.missing" class="panel-copy">本機檔案不存在而略過：{{ migrateView.missing }} 支。</p>
          <p v-if="migrateView.failed" class="form-error">搬移失敗：{{ migrateView.failed }} 支（本機檔案保留，重新執行可續傳）<span v-if="migrateView.error">｜最後錯誤：{{ migrateView.error }}</span></p>
          <p v-if="migrateView.failedKeys.length" class="field-help">失敗 key（最多 10 個）：{{ migrateView.failedKeys.join("、") }}</p>
        </template>
      </div>
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
