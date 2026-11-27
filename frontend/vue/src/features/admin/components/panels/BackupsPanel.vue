<script setup lang="ts">
/**
 * BackupsPanel — 備份與復原 (admin-operations.ts:252 note, :346-386 rows,
 * :785-830 settings, :831-877 upload, :879-914 restore, :975-988 create).
 *
 * M10/X29: every long operation is judged by the server's status machine —
 * 建立 reports "已開始，完成後會自動更新狀態。" until `status: complete`;
 * the 3s backup poll reloads the list (skipping while a dialog/pending op/
 * hidden tab, exactly like admin.ts:1260-1273); a restore is single-shot and
 * never auto-resent after a disconnect (the list can simply be re-queried).
 */
import { computed, onBeforeUnmount, ref, watch, type ComputedRef, type Ref } from "vue";
import AdminTable from "../AdminTable.vue";
import AdminPagination from "../AdminPagination.vue";
import AdminEditorDialog from "../AdminEditorDialog.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { backupRow, BACKUP_HEADERS } from "../../rows";
import { bytes, opsUnixDate } from "../../format";
import { SECTIONS, can } from "../../sections";
import { opsInteger, parseBackupMaxBytes } from "../../validate";
import { usePoller } from "../../../../composables/usePoller";
import { useTimezone } from "../../../../composables/useTimezone";
import type { AdminTableModel } from "../../rowModel";
import type { AdminBackupRow, AdminBackupSettings, AdminListPayload } from "../../types";

const { store, ui, clock, runAction } = usePanelContext();
const time = useTimezone();

const data: ComputedRef<AdminListPayload<AdminBackupRow> | null> = computed(() => payloadOf(store.sectionResult, "backups"));
const canWrite = computed(() => can(store.session, "backups.write"));

const handlers = {
  validate(backup: AdminBackupRow) {
    void runAction(`backup-validate:${backup.id}`, {
      call: () => ui.api.validateBackup(backup.id),
      success: (result) => result.backup?.status === "complete" ? "備份驗證通過。" : "備份驗證失敗，已標示為無效。",
    });
  },
  restore(backup: AdminBackupRow) {
    openRestore(backup);
  },
  remove(backup: AdminBackupRow) {
    void runAction(`backup-delete:${backup.id}`, {
      title: "永久刪除這份備份？",
      message: "備份檔將從伺服器刪除，此操作無法復原。若仍需保留，請先下載。",
      label: "確認刪除",
      destructive: true,
      call: () => ui.api.deleteBackup(backup.id),
      success: "備份已刪除。",
    });
  },
};

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "備份清單",
  headers: BACKUP_HEADERS,
  rows: (data.value?.items ?? []).map((backup) => backupRow(backup, {
    clock,
    capabilities: store.session?.adminCapabilities ?? [],
    backupRunning: store.backupRunning,
  }, handlers)),
}));

function summary(): string {
  const list = data.value;
  if (!list) return "";
  const first = list.total ? list.offset + 1 : 0;
  const last = list.offset + list.items.length;
  return list.total
    ? `共 ${list.total.toLocaleString("zh-TW")} 筆 · 顯示 ${first.toLocaleString("zh-TW")}–${last.toLocaleString("zh-TW")} 筆`
    : "共 0 筆";
}

/** admin.ts:1260-1273 scheduleBackupPoll — 3s cadence, skip while busy. */
const backupPoll = usePoller(async () => {
  if (!store.authorized || store.activeSection !== "backups" || !store.backupRunning) return;
  if (store.guards.editorOpen || store.guards.confirmOpen || store.pendingKeys.length > 0
    || store.guards.editorBusy || store.guards.formBusy || document.hidden) return;
  await store.loadSection();
}, { intervalMs: 3000, immediate: false });

// The poller exists only while a backup actually runs (admin.ts:1260-1263).
watch(
  () => store.authorized && store.activeSection === "backups" && store.backupRunning,
  (active) => {
    if (active) backupPoll.start();
    else backupPoll.stop();
  },
  { immediate: true },
);

onBeforeUnmount(() => backupPoll.stop());

/* ── create (admin-operations.ts:975-988) ────────────────────────────── */

function create(): void {
  if (!canWrite.value || store.backupRunning) return;
  void runAction("backup-create", {
    title: "立即建立備份？",
    message: "開始前會檢查預估大小與磁碟空間。建立快照後在背景壓縮加密；支援硬連結的檔案系統上，網站可照常使用。S3 物件與部署密鑰不包含在內，請另行保存原始 VIDORA_DATABASE_KEY。",
    label: "確認執行",
    destructive: true,
    call: () => ui.api.createBackup(),
    // X29: "送出" is not "完成" — the copy reflects the server status.
    success: (result) => result.backup?.status === "complete" ? "備份已建立並完成。" : "備份已開始，完成後會自動更新狀態。",
  });
}

/* ── shared editor chrome ────────────────────────────────────────────── */

type EditorKind = "settings" | "upload" | "restore";

const editorKind: Ref<EditorKind | null> = ref(null);
const editorBusy = ref(false);
const editorError: Ref<string> = ref("");
const settingsBaseline = ref("");

function closeEditor(): void {
  editorKind.value = null;
  editorError.value = "";
  settingsBaseline.value = "";
  store.guards.editorOpen = false;
  clearUploadInput();
  restoreTarget.value = null;
  restoreConfirm.value = "";
  restoreAck.value = false;
}

function editorDirty(): boolean {
  if (editorKind.value === "settings") return JSON.stringify(settingsForm.value) !== settingsBaseline.value;
  if (editorKind.value === "upload") return uploadBlob.value !== null;
  if (editorKind.value === "restore") return restoreConfirm.value !== "" || restoreAck.value;
  return false;
}

async function requestClose(): Promise<void> {
  if (editorBusy.value) return;
  if (editorDirty()) {
    const accepted = await ui.confirm.confirm(
      "放棄尚未儲存的變更？",
      "關閉後將捨棄目前輸入的備份設定、已選取的檔案或還原確認。",
      "放棄變更",
    );
    if (!accepted) return;
  }
  closeEditor();
}

/* ── settings editor (admin-operations.ts:785-830) ───────────────────── */

const settings: Ref<AdminBackupSettings | null> = ref(null);
const settingsForm = ref({ enabled: false, daily: "", retain: "", maxGib: "" });

async function openSettings(): Promise<void> {
  if (!canWrite.value || editorKind.value) return;
  try {
    const loaded: AdminBackupSettings = await ui.api.getBackupSettings();
    settings.value = loaded;
    const maxGib = (loaded.maxArchiveBytes ?? 0) / 1024 ** 3;
    settingsForm.value = {
      enabled: loaded.enabled,
      daily: loaded.dailyUtc ? time.shiftDaily(loaded.dailyUtc, false) : "",
      retain: loaded.retainCount === null ? "" : String(loaded.retainCount),
      maxGib: Number(maxGib.toFixed(4)).toString(),
    };
    settingsBaseline.value = JSON.stringify(settingsForm.value);
    editorKind.value = "settings";
    editorError.value = "";
    store.guards.editorOpen = true;
  } catch (cause) {
    store.showNotice(cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。", true);
  }
}

async function saveSettings(): Promise<void> {
  if (editorBusy.value) return;
  editorBusy.value = true;
  store.guards.formBusy = true;
  editorError.value = "";
  try {
    const utc = time.shiftDaily(settingsForm.value.daily.trim(), true);
    if (!utc) throw new Error("每日執行時間須為 HH:MM（24 小時制）。");
    await ui.api.saveBackupSettings({
      enabled: settingsForm.value.enabled,
      daily_utc: utc,
      retain_count: opsInteger(settingsForm.value.retain, "保留份數", 1, 50),
      max_archive_bytes: parseBackupMaxBytes(settingsForm.value.maxGib),
    });
    closeEditor();
    store.showNotice("變更已儲存。");
    await store.loadSection();
  } catch (cause) {
    editorError.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  } finally {
    editorBusy.value = false;
    store.guards.formBusy = false;
  }
}

/* ── upload editor (admin-operations.ts:831-877) ─────────────────────── */

const uploadFile: Ref<string> = ref("");
const uploadBlob: Ref<File | null> = ref(null);

function openUpload(): void {
  if (!canWrite.value || editorKind.value) return;
  uploadFile.value = "";
  uploadBlob.value = null;
  editorKind.value = "upload";
  editorError.value = "";
  store.guards.editorOpen = true;
}

function onUploadFile(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLInputElement) || !target.files || target.files.length === 0) {
    uploadBlob.value = null;
    uploadFile.value = "";
    return;
  }
  uploadBlob.value = target.files[0];
  uploadFile.value = target.files[0].name;
}

async function saveUpload(): Promise<void> {
  const selected = uploadBlob.value;
  if (editorBusy.value) return;
  if (!selected) {
    editorError.value = "請選擇欲上傳的 .vdb 備份檔案。";
    return;
  }
  if (!selected.name.toLowerCase().endsWith(".vdb")) {
    editorError.value = "僅支援 .vdb 格式之備份檔案。";
    return;
  }
  if (selected.size <= 0) {
    editorError.value = "備份檔案不可為空。";
    return;
  }
  editorBusy.value = true;
  store.guards.formBusy = true;
  editorError.value = "";
  try {
    await ui.api.uploadBackup(selected);
    clearUploadInput();
    closeEditor();
    store.showNotice("備份檔上傳成功並完成驗證。");
    await store.loadSection();
  } catch (cause) {
    editorError.value = cause instanceof Error ? cause.message : "無法連線到伺服器上傳備份檔，請檢查網路後重試。";
  } finally {
    editorBusy.value = false;
    store.guards.formBusy = false;
  }
}

function clearUploadInput(): void {
  // M12: the picked file handle never outlives the dialog.
  uploadFile.value = "";
  uploadBlob.value = null;
}

/* ── restore editor (admin-operations.ts:879-914) ────────────────────── */

const restoreTarget: Ref<AdminBackupRow | null> = ref(null);
const restoreConfirm = ref("");
const restoreAck = ref(false);

function openRestore(backup: AdminBackupRow): void {
  if (!canWrite.value || editorKind.value) return;
  restoreTarget.value = backup;
  restoreConfirm.value = "";
  restoreAck.value = false;
  editorKind.value = "restore";
  editorError.value = "";
  store.guards.editorOpen = true;
}

async function saveRestore(): Promise<void> {
  const backup = restoreTarget.value;
  if (!backup || editorBusy.value) return;
  editorError.value = "";
  try {
    if (restoreConfirm.value.trim() !== "RESTORE") {
      throw new Error("請輸入大寫 RESTORE 以確認執行還原。");
    }
    if (!restoreAck.value) {
      throw new Error("請勾選確認已了解密鑰獨立管理事項。");
    }
    const confirmed = await ui.confirm.confirm(
      "確定要執行線上還原？",
      `還原將以備份 ${backup.id} 覆蓋目前系統資料庫與媒體檔案。還原期間所有讀寫將短暫暫停，此操作無法中途取消。`,
      "確認執行還原",
      true,
    );
    if (!confirmed) return;
  } catch (cause) {
    editorError.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
    return;
  }
  const backupId = backup.id;
  editorBusy.value = true;
  store.guards.formBusy = true;
  try {
    // X29/M10: one shot only — a lost response is re-queried, never re-sent.
    await ui.api.restoreBackup(backupId);
    restoreConfirm.value = "";
    restoreAck.value = false;
    closeEditor();
    store.showNotice("系統已成功還原至指定備份。");
    await store.loadSection();
  } catch (cause) {
    editorError.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  } finally {
    editorBusy.value = false;
    store.guards.formBusy = false;
  }
}

/** AdminShell leave gate (panel.ts): resolves true only when actually closed. */
async function discardGuard(): Promise<boolean> {
  await requestClose();
  return editorKind.value === null;
}

defineExpose({ create, discardGuard });
</script>

<template>
  <section v-if="data?.managedBy === 'coolify'" class="panel">
    <div class="panel-heading">
      <div>
        <h2>Coolify 備份</h2>
        <p>在 Coolify 專案的 Backups 分別管理 PostgreSQL 與 /data 影片資料卷。需要還原舊 .vdb 時，請先還原到獨立的 SQLite 環境。</p>
      </div>
    </div>
  </section>
  <div v-else>
    <p class="inline-note">備份在背景執行，完成後自動更新。加密 .vdb 包含 SQLCipher 資料庫與本機媒體，排程預設停用；支援上傳、驗證、下載與安全還原，拒絕舊明碼 ZIP。VIDORA_DATABASE_KEY 與其他密鑰不會備份，必須另行保存；遺失資料庫金鑰即無法恢復。</p>
    <section class="panel">
      <div class="list-toolbar">
        <p class="list-summary">{{ summary() }}</p>
        <div class="row-actions">
          <template v-if="canWrite">
            <button type="button" class="button secondary small" :disabled="store.backupRunning" @click="openUpload">上傳備份</button>
            <button type="button" class="button secondary small" :disabled="store.backupRunning" @click="openSettings">備份設定</button>
          </template>
        </div>
      </div>
      <div v-if="!data || !data.items.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>尚無備份紀錄</h2>
        <p>可先檢查備份設定並啟用排程，或使用「立即備份」建立第一份快照。</p>
      </div>
      <AdminTable v-else :model="tableModel" :heading-for="(label) => label" :display-value="(value) => value" />
      <AdminPagination
        v-if="data"
        :label="SECTIONS.backups.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('backups', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('backups', offset); store.loadSection(); }"
      />
    </section>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>還原與安全復原</h2>
          <p>系統支援管理後台安全線上還原，亦可在停止伺服器後於部署主機執行離線指令還原。</p>
        </div>
      </div>
      <p class="inline-note">【線上還原】點擊備份清單中「還原」按鈕，系統會在無進行中背景工作且取得安全排他鎖定後，建立 restore-rollback-* 復原點並線上還原資料庫與媒體檔案；排他屏障最多等待 30 秒，逾時即以 409 拒絕。</p>
      <pre class="inline-note"><code>vidora-archive restore ARCHIVE --confirm RESTORE --acknowledge-separate-secrets</code></pre>
      <p class="inline-note">【中斷復原】線上還原中途若服務停止，下次啟動會自動回滾未完成的還原；亦可手動執行離線復原指令：</p>
      <pre class="inline-note"><code>vidora-archive recover</code></pre>
      <p class="inline-note">先以原始 VIDORA_DATABASE_KEY 驗證整份 .vdb 的認證標記，再解開並檢查雜湊、結構與 SQLCipher 完整性；錯誤金鑰、損壞或舊明碼 ZIP 均拒絕。伺服器仍執行或上次還原留下的日誌尚未復原時也會拒絕。請分開保存資料庫、AI 憑證及環境／工作階段密鑰。</p>
    </section>

    <!-- 備份設定 -->
    <AdminEditorDialog
      :open="editorKind === 'settings'"
      title="備份設定"
      description="備份預設停用。啟用後由伺服器維護執行緒依 UTC 每日排程；手動備份仍可在清單頁建立。"
      :busy="editorBusy"
      :error="editorError"
      @save="saveSettings"
      @request-close="requestClose"
    >
      <label class="check-field">
        <input v-model="settingsForm.enabled" type="checkbox" :disabled="editorBusy">
        啟用每日排程備份
      </label>
      <div class="form-field">
        <label for="backup-daily">每日執行時間（{{ clock.label() }}，24 小時制）</label>
        <input id="backup-daily" v-model="settingsForm.daily" type="time" required :disabled="editorBusy">
        <p class="field-help">儲存時轉回 UTC；同一 UTC 日期僅會執行一次，重啟後不會重複建立。</p>
      </div>
      <div class="form-field">
        <label for="backup-retain">保留份數</label>
        <input id="backup-retain" v-model="settingsForm.retain" type="number" min="1" max="50" step="1" required :disabled="editorBusy">
        <p class="field-help">保留 1–50 份已完成的備份；失敗紀錄另外保留最近 20 筆，不會擠掉可復原的備份。</p>
      </div>
      <div class="form-field">
        <label for="backup-max">單一備份大小上限（GiB）</label>
        <input id="backup-max" v-model="settingsForm.maxGib" type="number" min="0.0009765625" max="100" step="any" required :disabled="editorBusy">
        <p class="field-help">1 MiB–100 GiB。開始前先估算大小及磁碟空間，超限會顯示原因。</p>
      </div>
      <p class="inline-note">{{ settings?.consistency || '伺服器寫入活動整合後才提供一致性保證。' }}</p>
      <p class="inline-note">{{ settings?.mediaNotice || '本機媒體備份範圍請參考部署設定。' }}</p>
      <p class="inline-note">{{ settings?.restoreGuidance || '可在備份清單執行安全線上還原，或停止服務後使用離線 CLI；請另行保存加密與工作階段密鑰。' }}</p>
    </AdminEditorDialog>

    <!-- 上傳備份 -->
    <AdminEditorDialog
      :open="editorKind === 'upload'"
      title="上傳備份檔案"
      description="上傳已存在的 .vdb 加密備份封存檔。伺服器會串流接收並自動驗證。"
      save-label="確認上傳"
      busy-label="正在上傳並驗證…"
      :busy="editorBusy"
      :error="editorError"
      @save="saveUpload"
      @request-close="requestClose"
    >
      <div class="form-field">
        <label for="backup-file">選擇備份封存檔案 (.vdb)</label>
        <input id="backup-file" type="file" accept=".vdb" required :disabled="editorBusy" @change="onUploadFile">
        <p class="field-help">支援以 SQLCipher 與 AES-256-GCM 封裝之 .vdb 備份檔。上傳後系統會立即驗證雜湊與完整性。</p>
      </div>
      <p class="inline-note">伺服器將以目前部署之 VIDORA_DATABASE_KEY 驗證封存完整性與密鑰相符性，通過後登錄至備份清單。上傳過程不影響既有服務運作。</p>
    </AdminEditorDialog>

    <!-- 線上還原 -->
    <AdminEditorDialog
      :open="editorKind === 'restore' && restoreTarget !== null"
      title="線上還原備份"
      description="將系統安全還原至此備份封存點。此操作將覆蓋現有資料庫與媒體檔案。"
      save-label="執行線上還原"
      busy-label="正在還原…"
      :busy="editorBusy"
      :error="editorError"
      @save="saveRestore"
      @request-close="requestClose"
    >
      <template v-if="restoreTarget">
        <p class="inline-note warning">警告：線上還原將覆蓋目前的資料庫與本機媒體檔案！系統會在還原前自動建立復原點（restore-rollback-*）。若有正在處理中的背景工作（如轉錄或對話），或屏障於 30 秒內無法取得，系統將拒絕還原以防止資料不一致。若還原中途服務停止，下次啟動會自動復原被覆蓋的檔案。</p>
        <p class="inline-note">準備還原之備份 ID：{{ restoreTarget.id }} · 大小：{{ bytes(restoreTarget.sizeBytes) }} · 建立時間：{{ opsUnixDate(restoreTarget.createdAt, clock) }} {{ clock.label() }}</p>
        <div class="form-field">
          <label for="restore-confirm">請輸入 RESTORE 以確認還原</label>
          <input id="restore-confirm" v-model="restoreConfirm" type="text" required placeholder="RESTORE" autocomplete="off" :disabled="editorBusy">
          <p class="field-help">請輸入大寫 RESTORE 才能執行還原操作。</p>
        </div>
        <label class="check-field">
          <input v-model="restoreAck" type="checkbox" :disabled="editorBusy">
          我了解資料庫與環境密鑰／AI API 金鑰各自獨立管理
        </label>
      </template>
    </AdminEditorDialog>
  </div>
</template>
