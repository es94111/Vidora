<script setup lang="ts">
/**
 * RetentionPanel — 資料保留政策 (admin.ts:3283-3412 renderRetention).
 *
 * M09/X23: the form's dirty/busy flags feed the shared refresh protection —
 * auto-refresh skips while `store.guards.formDirty || formBusy`, manual
 * 重新整理 / navigation consults `discardGuard` (「放棄尚未儲存的保留政策？」),
 * and beforeunload warns while dirty. The cleanup action refuses to run
 * while unsaved input exists (legacy inline behaviour).
 */
import { computed, ref, watch, type ComputedRef, type Ref } from "vue";
import { payloadOf, usePanelContext } from "../../panel";
import { number } from "../../format";
import { can } from "../../sections";
import { opsInteger } from "../../validate";
import type { AdminRetentionData } from "../../types";

const { store, ui, clock, runAction } = usePanelContext();

const data: ComputedRef<AdminRetentionData | null> = computed(() => payloadOf(store.sectionResult, "retention"));
const canWrite = computed(() => can(store.session, "settings.write"));

const form = ref({ usageDays: "", errorDays: "", auditDays: "" });
const baseline = ref("");
const error: Ref<string> = ref("");

function snapshot(): string {
  return JSON.stringify([form.value.usageDays, form.value.errorDays, form.value.auditDays]);
}

const dirty: ComputedRef<boolean> = computed(() => snapshot() !== baseline.value);

// The shared skip rules read this flag (M09).
watch(dirty, (value) => {
  store.guards.formDirty = value;
}, { immediate: true });

watch(data, (value) => {
  if (!value) return;
  form.value = {
    usageDays: value.usageDays === null ? "" : String(value.usageDays),
    errorDays: value.errorDays === null ? "" : String(value.errorDays),
    auditDays: value.auditDays === null ? "" : String(value.auditDays),
  };
  baseline.value = snapshot();
  error.value = "";
}, { immediate: true });

const minAudit: ComputedRef<number> = computed(() => Math.max(30, data.value?.minimumAuditDays ?? 30));

async function discardGuard(): Promise<boolean> {
  if (!dirty.value) return true;
  const accepted = await ui.confirm.confirm(
    "放棄尚未儲存的保留政策？",
    "目前輸入的保留天數尚未儲存，離開或重新整理後將捨棄這些變更。",
    "放棄變更",
  );
  if (accepted) {
    baseline.value = snapshot();
    store.guards.formDirty = false;
  }
  return accepted;
}

async function save(): Promise<void> {
  if (!dirty.value || store.guards.formBusy) return;
  store.guards.formBusy = true;
  error.value = "";
  try {
    const accepted = await ui.confirm.confirm(
      "套用新的紀錄保留政策？",
      "縮短保留期限後，超過期限的紀錄可能在下一次自動維護被永久刪除。這不影響使用者影片、檔案與每月 AI 額度計數。",
      "確認套用",
      false,
    );
    if (!accepted || !store.authorized) return;
    await ui.api.saveRetention({
      usage_days: opsInteger(form.value.usageDays, "AI 使用紀錄", 7, 3650),
      error_days: opsInteger(form.value.errorDays, "服務錯誤紀錄", 7, 3650),
      audit_days: opsInteger(form.value.auditDays, "管理稽核紀錄", minAudit.value, 3650),
    });
    baseline.value = snapshot();
    store.guards.formDirty = false;
    store.showNotice("資料保留政策已儲存。");
    await store.loadSection();
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  } finally {
    store.guards.formBusy = false;
  }
}

function cleanup(): void {
  if (store.guards.formBusy) return;
  if (dirty.value) {
    store.showNotice("請先儲存政策，或重新整理並放棄變更後再執行清理。", true);
    return;
  }
  const list = data.value;
  void runAction("retention-cleanup", {
    title: "永久清理過期紀錄？",
    message: `將依已儲存的政策刪除：\nAI 使用紀錄：${number(list?.usageDays ?? null)} 天以前\n服務錯誤紀錄：${number(list?.errorDays ?? null)} 天以前\n管理稽核紀錄：${number(list?.auditDays ?? null)} 天以前\n\n此操作無法還原，不影響影片、檔案或每月 AI 額度計數。`,
    label: "確認執行",
    destructive: true,
    call: () => ui.api.cleanupRetention(),
    success: (result) => {
      const deleted = typeof result.deleted === "object" && result.deleted !== null ? result.deleted : null;
      return `清理完成：使用 ${number(deleted?.usage)} 筆、錯誤 ${number(deleted?.errors)} 筆、稽核 ${number(deleted?.audit)} 筆。`;
    },
  });
}

defineExpose({ discardGuard });
</script>

<template>
  <div v-if="data" class="retention-layout">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>紀錄保留期限</h2>
          <p>期限以天計算；超過期限的紀錄會在維護時清理</p>
        </div>
      </div>
      <form class="retention-form" @submit.prevent="save">
        <div class="form-fields">
          <div class="form-field">
            <label for="retention-usage_days">AI 使用紀錄（天）</label>
            <input id="retention-usage_days" v-model="form.usageDays" type="number" min="7" max="3650" step="1" required :disabled="store.guards.formBusy">
            <p class="field-help">7–3,650 天；不會清除每月請求額度計數器。</p>
          </div>
          <div class="form-field">
            <label for="retention-error_days">服務錯誤紀錄（天）</label>
            <input id="retention-error_days" v-model="form.errorDays" type="number" min="7" max="3650" step="1" required :disabled="store.guards.formBusy">
            <p class="field-help">7–3,650 天，包含已處理與未處理的錯誤。</p>
          </div>
          <div class="form-field">
            <label for="retention-audit_days">管理稽核紀錄（天）</label>
            <input id="retention-audit_days" v-model="form.auditDays" type="number" :min="minAudit" max="3650" step="1" required :disabled="store.guards.formBusy">
            <p class="field-help">至少保留 {{ number(minAudit) }} 天，最多 3,650 天。</p>
          </div>
        </div>
        <p v-if="error" class="form-error" role="alert">{{ error }}</p>
        <div class="form-actions">
          <span v-if="dirty" class="dirty-label">有尚未儲存的變更</span>
          <button v-if="canWrite" type="submit" class="button primary" :disabled="!dirty || store.guards.formBusy">儲存政策</button>
        </div>
      </form>
    </section>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>維護與清理</h2>
          <p>自動維護會定期套用已儲存的政策</p>
        </div>
      </div>
      <div class="retention-note">
        <p>上次清理：{{ data.lastCleanupAt ? `${clock.format(data.lastCleanupAt)} ${clock.label()}` : '尚未執行或未提供' }}</p>
        <ul>
          <li>手動清理使用伺服器上已儲存的期限，不使用未儲存的欄位值。</li>
          <li>清理後無法還原紀錄，請先依需求匯出 CSV。</li>
          <li>保留使用者、影片、檔案與每月 AI 額度計數，不會因清理而重新取得額度。</li>
        </ul>
        <button v-if="canWrite" type="button" class="button danger" :disabled="store.guards.formBusy" @click="cleanup">立即清理過期紀錄</button>
      </div>
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
