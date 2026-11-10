<script setup lang="ts">
/**
 * KeysPanel — AI 金鑰管理 (admin.ts:1922-1936 rows, :2373-2393 key editor).
 *
 * M03/X16: the secret is write-only — it rides along with a single save
 * request and lives only in this component's short-lived state. It is
 * cleared on save, cancel, close and unmount; it is never persisted,
 * logged, or read back (the list shows only masked tail + fingerprint).
 */
import { computed, onBeforeUnmount, ref, type ComputedRef, type Ref } from "vue";
import AdminTable from "../AdminTable.vue";
import AdminPagination from "../AdminPagination.vue";
import AdminEditorDialog from "../AdminEditorDialog.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { fillKeyLastUsed, keyRow, KEY_HEADERS } from "../../rows";
import { SECTIONS } from "../../sections";
import type { AdminTableModel } from "../../rowModel";
import type { AdminKeyRow, AdminListPayload } from "../../types";

const { store, ui, clock, runAction } = usePanelContext();

const data: ComputedRef<AdminListPayload<AdminKeyRow> | null> = computed(() => payloadOf(store.sectionResult, "keys"));

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: SECTIONS.keys.title,
  headers: KEY_HEADERS,
  rows: (data.value?.items ?? []).map((key) => {
    const row = keyRow(key, handlers);
    fillKeyLastUsed(row, key, clock);
    return row;
  }),
}));


/* ── editor ──────────────────────────────────────────────────────────── */

interface EditorState {
  key: AdminKeyRow | null;
  name: string;
  secret: string;
  enabled: boolean;
  baseline: string;
}

const editorOpen = ref(false);
const editorBusy = ref(false);
const editorError: Ref<string> = ref("");
const editor: Ref<EditorState | null> = ref(null);

/** Passwords are snapshotted as presence only (admin.ts:1252 formSnapshot). */
function editorSnapshot(state: EditorState): string {
  return JSON.stringify([state.name, Boolean(state.secret), state.enabled]);
}

function openEditor(key: AdminKeyRow | null): void {
  if (key?.readOnly) return;
  const state: EditorState = {
    key,
    name: key?.name ?? "",
    secret: "",
    enabled: key ? key.enabled : true,
    baseline: "",
  };
  state.baseline = editorSnapshot(state);
  editor.value = state;
  editorError.value = "";
  editorOpen.value = true;
  store.guards.editorOpen = true;
}

function clearSecret(): void {
  // M03/M12: the typed secret never survives the dialog.
  if (editor.value) editor.value.secret = "";
}

function editorDirty(): boolean {
  return editor.value !== null && editorSnapshot(editor.value) !== editor.value.baseline;
}

async function requestClose(): Promise<void> {
  if (editorBusy.value) return;
  if (editorDirty()) {
    const accepted = await ui.confirm.confirm(
      "放棄尚未儲存的變更？",
      "這些變更尚未送出，離開後需要重新輸入。新輸入的金鑰也會被清除。",
      "放棄變更",
    );
    if (!accepted) return;
  }
  closeEditor();
}

function closeEditor(): void {
  clearSecret();
  editorOpen.value = false;
  store.guards.editorOpen = false;
  editor.value = null;
  editorError.value = "";
}

async function save(): Promise<void> {
  const state = editor.value;
  if (!state || editorBusy.value) return;
  const secret = state.secret.trim();
  editorBusy.value = true;
  store.guards.editorBusy = true;
  editorError.value = "";
  try {
    if (state.key && (secret || (state.key.enabled && !state.enabled))) {
      const accepted = await ui.confirm.confirm(
        "變更服務使用中的金鑰？",
        `「${state.key.name}」目前綁定 ${state.key.serviceCount ?? 0} 個服務。輪替或停用後，這些服務的後續請求將立即受到影響。`,
        "確認變更",
        false,
      );
      if (!accepted) return;
    }
    await ui.api.saveKey(state.key, {
      name: state.name.trim(),
      enabled: state.enabled,
      ...(secret ? { secret } : {}),
    });
    clearSecret();
    closeEditor();
    store.showNotice("變更已儲存。");
    await store.loadSection();
  } catch (cause) {
    editorError.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  } finally {
    clearSecret();
    editorBusy.value = false;
    store.guards.editorBusy = false;
  }
}

const handlers = {
  edit(key: AdminKeyRow) {
    openEditor(key);
  },
  remove(key: AdminKeyRow) {
    void runAction(`key-delete:${key.id}`, {
      title: "永久刪除這把 AI 金鑰？",
      message: `將刪除「${key.name}」的加密金鑰。刪除後無法還原；使用中的金鑰須先解除服務綁定。`,
      label: "確認刪除",
      destructive: true,
      call: () => ui.api.deleteKey(key.id),
      success: "已刪除 AI 金鑰。",
    });
  },
};

function create(): void {
  if (editorOpen.value) return;
  openEditor(null);
}

onBeforeUnmount(() => {
  // Unmount (navigation / logout) also purges the secret (M12).
  clearSecret();
  editor.value = null;
});

/** AdminShell leave gate (panel.ts): resolves true only when actually closed. */
async function discardGuard(): Promise<boolean> {
  await requestClose();
  return !editorOpen.value;
}

defineExpose({ create, discardGuard });
</script>

<template>
  <div>
    <p class="inline-note">新增金鑰需要部署設定 VIDORA_KEY_ENCRYPTION_KEY，後端以 AES-GCM 加密儲存。環境金鑰只能檢視狀態；使用中的金鑰無法刪除，請先解除服務綁定。</p>
    <section class="panel">
      <div class="list-toolbar">
        <p class="list-summary">共 {{ (data?.total ?? 0).toLocaleString('zh-TW') }} 筆</p>
      </div>
      <div v-if="!data || !data.items.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>尚無可管理的金鑰</h2>
        <p>試著調整篩選條件，或稍後重新整理。</p>
      </div>
      <AdminTable v-else :model="tableModel" :heading-for="(label) => label" :display-value="(value) => value" />
      <AdminPagination
        v-if="data"
        :label="SECTIONS.keys.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('keys', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('keys', offset); store.loadSection(); }"
      />
    </section>

    <AdminEditorDialog
      :open="editorOpen && editor !== null"
      :title="editor?.key ? '編輯 / 輪替 AI 金鑰' : '新增 AI 金鑰'"
      description="金鑰內容不會被 API 回傳。請在金鑰供應商管理介面另行妥善備份。"
      :busy="editorBusy"
      :error="editorError"
      @save="save"
      @request-close="requestClose"
      @clear-sensitive="clearSecret"
    >
      <template v-if="editor">
        <div class="form-field">
          <label for="key-name">金鑰名稱</label>
          <input id="key-name" v-model="editor.name" type="text" required maxlength="120" placeholder="例如：團隊對話服務" autocomplete="off" :disabled="editorBusy">
        </div>
        <div class="form-field">
          <label for="key-secret">{{ editor.key ? '新金鑰（留白則保留原金鑰）' : 'API 金鑰' }}</label>
          <input
            id="key-secret"
            v-model="editor.secret"
            type="password"
            :required="!editor.key"
            autocomplete="new-password"
            maxlength="4096"
            spellcheck="false"
            autocapitalize="none"
            :disabled="editorBusy"
          >
          <p class="field-help">僅用於這次寫入，不會回讀、顯示或儲存於瀏覽器。關閉此視窗即清除輸入。</p>
        </div>
        <label class="check-field">
          <input v-model="editor.enabled" type="checkbox" :disabled="editorBusy">
          啟用金鑰
        </label>
        <p class="inline-note">後端以 AES-GCM 加密儲存；須先設定部署環境 VIDORA_KEY_ENCRYPTION_KEY。輪替或停用金鑰會影響所有綁定此金鑰的服務。</p>
      </template>
    </AdminEditorDialog>
  </div>
</template>
