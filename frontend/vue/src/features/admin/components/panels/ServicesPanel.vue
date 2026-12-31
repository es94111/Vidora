<script setup lang="ts">
/**
 * ServicesPanel — AI 服務管理 (admin.ts:1905-1920 rows, :2613-2880
 * service editor incl. model listing + tier limits, :2113-2200 tests).
 *
 * - M03: the 臨時 API Key input rides with the model-listing request only
 *   ("只隨本次讀取送出，不會儲存或寫入稽核"); it is cleared on close,
 *   cancel, save and unmount and never persisted (X16).
 * - M04: 連線測試 / 測試轉錄 run through ServiceTestBody with cancel +
 *   failure states; capabilities and results are presented separately and a
 *   chat test says plainly that a SAY HI inference is sent (counted).
 * - X28: the tier preview renders 原廠未公布 for missing figures instead of
 *   zeros.
 */
import { computed, onBeforeUnmount, ref, type ComputedRef, type Ref } from "vue";
import AdminTable from "../AdminTable.vue";
import AdminPagination from "../AdminPagination.vue";
import AdminEditorDialog from "../AdminEditorDialog.vue";
import ModelLimitsCatalog from "./ModelLimitsCatalog.vue";
import MacSpeechFields from "./MacSpeechFields.vue";
import ServiceTestBody from "./ServiceTestBody.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { serviceRow, SERVICE_HEADERS, type ServiceRowContext } from "../../rows";
import {
  kindLabel,
  limitsTierLabel,
  limitsValueLabel,
  number,
  PROTOCOL_CHOICES,
  resolveLimitsEntry,
} from "../../format";
import { isMacModel, macModelLabel, readMacChoice, votersOf, type MacChoice } from "../../macSpeech";
import { SECTIONS, can } from "../../sections";
import { LOCAL_ENDPOINT_HELP_HOSTS, validateApiEndpoint } from "../../validate";
import type { AdminTableModel } from "../../rowModel";
import type {
  AdminKeyRow,
  AdminLimitsCatalog,
  AdminListPayload,
  AdminServiceRow,
} from "../../types";

const { store, ui, runAction } = usePanelContext();

const data: ComputedRef<AdminListPayload<AdminServiceRow> | null> = computed(() => payloadOf(store.sectionResult, "services"));
const catalog: ComputedRef<AdminLimitsCatalog | null> = computed(() => store.sectionExtra?.catalog ?? null);
const canWrite = computed(() => can(store.session, "services.write"));

const rowContext: ComputedRef<ServiceRowContext> = computed(() => ({
  capabilities: store.session?.adminCapabilities ?? [],
  limitsDocument: catalog.value?.document,
}));

const handlers = {
  edit(service: AdminServiceRow, clone: boolean) {
    void openEditor(service, clone);
  },
  test(service: AdminServiceRow) {
    openTest(service, "test");
  },
  testTranscription(service: AdminServiceRow) {
    chooseSample(service);
  },
  remove(service: AdminServiceRow) {
    void runAction(`service-delete:${service.id}`, {
      title: "刪除這個 AI 服務？",
      message: `將移除「${service.name}」的後台設定，保留既有紀錄及金鑰。若同類型已無後台服務，可恢復使用環境服務；否則須確認仍有啟用中的預設服務。`,
      label: "確認刪除",
      destructive: true,
      call: () => ui.api.deleteService(service.id),
      success: "已刪除 AI 服務，請確認預設服務狀態。",
    });
  },
};

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: SECTIONS.services.title,
  headers: SERVICE_HEADERS,
  rows: (data.value?.items ?? []).map((service) => serviceRow(service, rowContext.value, handlers)),
}));

/* ── service tests (M04) ─────────────────────────────────────────────── */

function openTest(service: AdminServiceRow, mode: "test" | "transcription", file?: Blob, fileName?: string, extension?: string): void {
  const inference = mode === "test" && service.kind === "chat";
  const fields = mode === "test"
    ? [
      { label: "服務", value: service.name },
      { label: "測試方式", value: inference ? "GET models，並送出 SAY HI 測試推論。" : "僅 GET models；轉錄推論請使用測試轉錄。" },
    ]
    : [
      { label: "服務", value: service.name },
      { label: "音訊樣本", value: fileName || "" },
      { label: "資料處理", value: "使用實際轉錄推論；音訊與逐字稿均不會保存。" },
    ];
  ui.detail.show(
    mode === "test" ? "服務連線測試" : "轉錄模型測試",
    fields,
    ServiceTestBody,
    { serviceId: service.id, mode, file: file ?? null, fileName, extension },
  );
}

/** admin.ts:2147-2158 chooseTranscriptionSample — hidden file picker. */
function chooseSample(service: AdminServiceRow): void {
  const picker = document.createElement("input");
  picker.type = "file";
  picker.accept = ".wav,.mp3,.aiff,.aac,.ogg,.flac,.m4a,.opus,.webm";
  picker.hidden = true;
  picker.addEventListener("change", () => {
    const file = picker.files?.[0];
    picker.remove();
    if (!file) return;
    const dot = file.name.lastIndexOf(".");
    const extension = dot > 0 ? file.name.slice(dot).toLowerCase() : "";
    openTest(service, "transcription", file, file.name, extension);
  }, { once: true });
  picker.addEventListener("cancel", () => picker.remove(), { once: true });
  document.body.append(picker);
  picker.click();
}

/* ── editor (admin.ts:2613-2880) ─────────────────────────────────────── */

interface EditorState {
  service: AdminServiceRow | null;
  editing: boolean;
  name: string;
  kind: string;
  baseUrl: string;
  protocol: string;
  keyId: string;
  model: string;
  /** The models of the Mac transcription service, or null for any other service. */
  mac: MacChoice | null;
  macInstalled: string[] | null;
  temporaryKey: string;
  modelOptions: { recommended: { id: string; label: string | null }[]; other: { id: string; label: string | null }[] };
  modelStatus: string;
  modelStatusError: boolean;
  tier: string;
  retryCount: string;
  retryWait: string;
  rpm: string;
  tpm: string;
  rpd: string;
  enabled: boolean;
  isDefault: boolean;
  backupId: string;
  baseline: string;
}

const editorOpen = ref(false);
const editorBusy = ref(false);
const editorError: Ref<string> = ref("");
const editor: Ref<EditorState | null> = ref(null);
const keyRows: Ref<AdminKeyRow[]> = ref([]);
const serviceRowsForBackup: Ref<AdminServiceRow[]> = ref([]);
let modelGeneration = 0;
let savePending = false;

function snapshot(state: EditorState): string {
  // Temporary key snapshotted as presence only (X16).
  return JSON.stringify([
    state.name, state.kind, state.baseUrl, state.protocol, state.keyId, state.model,
    Boolean(state.temporaryKey), state.tier, state.retryCount, state.retryWait,
    state.rpm, state.tpm, state.rpd, state.enabled, state.isDefault, state.backupId, state.mac,
  ]);
}

async function listAll<T>(kind: "keys" | "services"): Promise<T[]> {
  const items: T[] = [];
  let offset = 0;
  while (true) {
    const result = await ui.api.readSection(kind, { limit: 100, offset });
    if (result.kind !== kind) return items;
    const list = result.data as AdminListPayload<T>;
    items.push(...list.items);
    if (list.offset + list.items.length >= list.total) return items;
    if (!list.items.length || list.offset < offset) throw new Error("清單分頁資料不正確，請稍後重試。");
    offset = list.offset + list.items.length;
  }
}

async function openEditor(service: AdminServiceRow | null, clone = false): Promise<void> {
  if (!canWrite.value || editorOpen.value) return;
  try {
    const [keys, services] = await Promise.all([listAll<AdminKeyRow>("keys"), listAll<AdminServiceRow>("services")]);
    keyRows.value = keys;
    serviceRowsForBackup.value = services;
  } catch (cause) {
    store.showNotice(cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。", true);
    return;
  }
  const editing = Boolean(service && !clone && !service.readOnly);
  const state: EditorState = {
    service: service && !clone && !service.readOnly ? service : null,
    editing,
    name: service ? `${service.name}${clone ? "（自訂）" : ""}` : "",
    kind: service?.kind || "chat",
    baseUrl: service?.baseUrl || "",
    protocol: service?.protocol || "auto",
    keyId: service?.keyId || "",
    model: service?.model || "",
    mac: service && isMacModel(service.model) ? readMacChoice(service.model, service.voters, false) : null,
    macInstalled: null,
    temporaryKey: "",
    modelOptions: { recommended: [], other: [] },
    modelStatus: "尚未讀取模型清單。",
    modelStatusError: false,
    tier: service?.limitsTier || "",
    retryCount: String(service?.retryCount ?? 3),
    retryWait: String(service?.retryWaitSeconds ?? 30),
    rpm: String(service?.rpm ?? 0),
    tpm: String(service?.tpm ?? 0),
    rpd: String(service?.rpd ?? 0),
    enabled: service ? service.enabled : true,
    isDefault: service ? service.isDefault : false,
    backupId: service?.backupId || "",
    baseline: "",
  };
  state.baseline = snapshot(state);
  editor.value = state;
  editorError.value = "";
  editorOpen.value = true;
  store.guards.editorOpen = true;
  if (state.mac) state.modelStatus = MAC_STATUS;
  else applyTier();
}

const MAC_STATUS = "還沒檢查。Mac 正在轉錄時，要等手上那一段做完才會回應。";

/** "mac" is a transcription service whose models run on the user's own Mac. */
function chooseKind(event: Event): void {
  const state = editor.value;
  if (!state) return;
  const choice = (event.target as HTMLSelectElement).value;
  const mac = choice === "mac";
  state.kind = mac ? "transcription" : choice;
  state.mac = mac ? readMacChoice("", undefined, true) : null;
  state.macInstalled = null;
  resetModelOptions(mac ? MAC_STATUS : "服務類型已變更，請重新讀取模型清單。");
  if (!mac) applyTier();
}

async function checkMac(): Promise<void> {
  const state = editor.value;
  if (!state) return;
  state.macInstalled = null;
  await loadModels();
  if (editor.value !== state || state.modelStatusError) return;
  state.macInstalled = [...state.modelOptions.recommended, ...state.modelOptions.other].map((item) => item.id).filter(isMacModel);
  state.modelStatusError = !state.macInstalled.length;
  state.modelStatus = state.macInstalled.length
    ? `這台 Mac 已安裝：${state.macInstalled.map(macModelLabel).join("、")}。`
    : "這個位址有回應，但不是 Vidora 的 Mac 轉錄服務。";
}

function keyChoices(): [string, string][] {
  const state = editor.value;
  const choices: [string, string][] = [["", "選擇金鑰（不顯示內容）"]];
  for (const key of keyRows.value) {
    choices.push([key.id, `${key.name} · ${key.readOnly ? "環境" : "後台"}${key.enabled ? "" : " · 已停用 / 未設定"}`]);
  }
  if (state?.keyId && !keyRows.value.some((key) => key.id === state.keyId)) {
    choices.push([state.keyId, `${state.keyId} · 目前綁定（不可用）`]);
  }
  return choices;
}

function backupChoices(): [string, string][] {
  const state = editor.value;
  const options: [string, string][] = [["", "不使用備援服務"]];
  const selfId = state?.editing ? state.service?.id ?? "" : "";
  for (const item of serviceRowsForBackup.value) {
    if (item.kind !== (state?.kind ?? "") || item.readOnly || item.id === selfId) continue;
    options.push([item.id, item.name]);
  }
  const bound = state?.editing ? state.service?.backupId || "" : "";
  if (bound && !options.some(([value]) => value === bound)) {
    options.push([bound, `${bound} · 目前綁定（不可用）`]);
  }
  return options;
}

function tierChoices(): [string, string][] {
  const choices: [string, string][] = [["", "自訂（使用下方 RPM／TPM／RPD）"]];
  const document = catalog.value?.document;
  if (document) {
    for (const provider of document.providers) {
      for (const item of provider.tiers) choices.push([`${provider.id}:${item.id}`, `${provider.name} — ${item.name}`]);
    }
  }
  const bound = editor.value?.tier || "";
  if (bound && !choices.some(([value]) => value === bound)) {
    choices.push([bound, `${bound} · 目前綁定（目錄無此等級）`]);
  }
  return choices;
}

/** admin.ts:2766-2803 applyTier — catalog figures preview the tier limits. */
function applyTier(): void {
  const state = editor.value;
  if (!state) return;
  const manual = !state.tier || state.tier === "manual";
  if (manual) {
    state.modelStatus = "自訂模式：以下方數值排隊節流；0 代表不限制，RPD 達到額度僅提醒、不攔截。";
    return;
  }
  const matched = resolveLimitsEntry(catalog.value?.document, state.model.trim(), state.kind, state.tier);
  const label = limitsTierLabel(state.tier, catalog.value?.document);
  const published = matched && (matched.entry.rpm != null || matched.entry.tpm != null || matched.entry.rpd != null);
  if (matched && published) {
    const { entry } = matched;
    if (entry.rpm != null && entry.rpm <= 10000) state.rpm = String(entry.rpm);
    if (entry.tpm != null && entry.tpm <= 1000000000) state.tpm = String(entry.tpm);
    if (entry.rpd != null && entry.rpd <= 1000000000) state.rpd = String(entry.rpd);
    state.modelStatus = `${label}（${matched.model.name || matched.model.id}）：${limitsValueLabel(entry)}；未公布的項目沿用自訂值。`;
  } else if (matched) {
    state.modelStatus = `${label}（${matched.model.name || matched.model.id}）：原廠未公布數值，全部沿用自訂值。`;
  } else {
    state.modelStatus = `${label}：目錄沒有符合模型「${state.model.trim() || "（尚未填寫）"}」的項目，將沿用自訂值。`;
  }
}

function resetModelOptions(message = "端點或 API 格式已變更，請重新讀取模型清單。"): void {
  const state = editor.value;
  if (!state) return;
  modelGeneration += 1;
  state.modelOptions = { recommended: [], other: [] };
  state.macInstalled = null;
  state.modelStatus = message;
  state.modelStatusError = false;
}

/** admin.ts:2659-2745 loadModels — POST /api/admin/services/models. */
async function loadModels(): Promise<void> {
  const state = editor.value;
  if (!state || editorBusy.value || !store.authorized) return;
  const generation = ++modelGeneration;
  try {
    validateApiEndpoint(state.baseUrl.trim());
  } catch (error) {
    state.modelStatus = error instanceof Error ? error.message : "端點無效。";
    state.modelStatusError = true;
    return;
  }
  const secret = state.temporaryKey.trim();
  if (!secret && !state.keyId) {
    state.modelStatus = "請先選擇綁定金鑰，或輸入臨時 API Key。";
    state.modelStatusError = true;
    return;
  }
  state.modelStatus = "正在向供應商讀取模型清單…";
  state.modelStatusError = false;
  try {
    const result = await ui.api.readModels({
      base_url: state.baseUrl.trim(),
      protocol: state.mac ? "openai" : state.protocol,
      kind: state.kind,
      key_id: state.keyId,
      ...(secret ? { secret } : {}),
    });
    if (generation !== modelGeneration || !store.authorized) return;
    state.modelOptions = { recommended: result.models, other: result.other };
    const counts = result.models.length + result.other.length;
    if (!counts) {
      state.modelStatus = result.filtered
        ? `供應商回傳的 ${number(result.filtered)} 個模型都不適用於${kindLabel(state.kind)}（已隱藏）。請確認服務類型，或直接輸入模型 ID。`
        : "供應商未回傳可用模型；請確認 API 格式、端點與金鑰權限。";
      state.modelStatusError = true;
      return;
    }
    let message = result.models.length
      ? `已讀取 ${number(result.total ?? result.models.length)} 個適用於${kindLabel(state.kind)}的模型`
      : `未找到明確標示為${kindLabel(state.kind)}的模型`;
    if (result.otherTotal) message += `${result.models.length ? "，" : "；"}另有 ${number(result.otherTotal)} 個用途未確認的模型，請自行判斷`;
    if (result.filtered) message += `；已隱藏 ${number(result.filtered)} 個不相容此服務的模型`;
    if (result.truncated) message += `，僅顯示前 ${number(counts)} 個`;
    state.modelStatus = `${message}。請從選單選擇，或直接編輯模型名稱。`;
  } catch (cause) {
    if (generation === modelGeneration && store.authorized) {
      state.modelStatus = cause instanceof Error ? cause.message : "讀取模型清單失敗。";
      state.modelStatusError = true;
    }
  }
}

function pickModel(id: string): void {
  const state = editor.value;
  if (!state || !id) return;
  state.model = id;
}

function clearTemporaryKey(): void {
  // M03/M12: the temporary key dies with the dialog — never stored/logged.
  if (editor.value) editor.value.temporaryKey = "";
}

async function requestClose(): Promise<void> {
  if (editorBusy.value) return;
  if (editor.value && snapshot(editor.value) !== editor.value.baseline) {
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
  clearTemporaryKey();
  modelGeneration += 1;
  editorOpen.value = false;
  store.guards.editorOpen = false;
  editor.value = null;
  editorError.value = "";
}

async function save(): Promise<void> {
  const state = editor.value;
  if (!state || editorBusy.value || savePending) return;
  savePending = true;
  editorError.value = "";
  try {
    validateApiEndpoint(state.baseUrl.trim());
    if ((!state.editing || state.isDefault || state.service?.isDefault)) {
      const accepted = await ui.confirm.confirm(
        "確認 AI 服務設定？",
        `類型：${kindLabel(state.kind)}\n${state.isDefault && state.enabled ? "此服務將成為該類型的預設服務，取代原本的預設選擇。" : "此變更可能使該類型沒有啟用中的預設服務，並停用對應 AI 能力；不會自動回退到環境服務。"}${state.backupId ? "\n主服務無法使用時將自動改用備援服務。" : ""}`,
        "確認儲存",
        false,
      );
      if (!accepted) return;
    }
    editorBusy.value = true;
    store.guards.editorBusy = true;
    await ui.api.saveService(state.service, {
      name: state.name.trim(),
      kind: state.kind,
      base_url: state.baseUrl.trim(),
      protocol: state.mac ? "openai" : state.protocol,
      model: state.mac ? state.mac.main : state.model.trim(),
      key_id: state.keyId,
      backup_id: state.mac ? "" : state.backupId,
      enabled: state.enabled,
      is_default: state.isDefault,
      retry_count: Number(state.retryCount),
      retry_wait_seconds: Number(state.retryWait),
      rpm: Number(state.rpm),
      tpm: Number(state.tpm),
      rpd: Number(state.rpd),
      limits_tier: state.tier || "manual",
      ...(state.mac ? { voters: votersOf(state.mac) } : {}),
    });
    closeEditor();
    store.showNotice("變更已儲存。");
    await store.loadSection();
  } catch (cause) {
    editorError.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  } finally {
    savePending = false;
    clearTemporaryKey();
    editorBusy.value = false;
    store.guards.editorBusy = false;
  }
}

function create(): void {
  if (!canWrite.value || editorOpen.value) return;
  void openEditor(null);
}

onBeforeUnmount(() => {
  clearTemporaryKey();
  editor.value = null;
});

const servicesNote = "環境服務唯讀，可建立自訂設定覆寫。同類型只允許一個預設服務；已有後台設定卻沒有啟用中的預設服務時，該能力會停用，不會自動改回環境服務。每個服務可設定失敗重試次數、錯誤等待秒數與 RPM／TPM／RPD 呼叫限制：超過 RPM／TPM 的請求會排隊依序送出，RPD 僅提醒不攔截。每個服務可指定同類型的備援服務：主服務無法使用（連線失敗、逾時、金鑰被拒、404、408、429 或 5xx）且自身重試用盡時，自動改用備援服務；內容過長等請求錯誤不會切換，備援亦可再指定備援、依序嘗試。每次實際執行的呼叫以執行服務記入 AI 使用紀錄。連線測試會讀取 models，並為對話服務送出 SAY HI 測試推論以顯示回覆；推論會計入 AI 使用紀錄與配額，但不保存提示詞或回覆。轉錄服務請使用測試轉錄驗證實際推論，音訊與逐字稿不會保存。";

/** admin.ts:2636 API 端點 help copy (marker-safe host list, B05). */
const endpointHelp = `公開端點僅支援 HTTPS；HTTP 僅限 ${LOCAL_ENDPOINT_HELP_HOSTS} 或私有 IPv4 位址（10/8、172.16/12、192.168/16、100.64/10）。HTTP 不加密，請僅在可信任的區域網路或 VPN 使用。Vidora 在 Docker 內執行時，本機位址會自動改走 Docker 主機。不要把金鑰放在網址、帳號密碼或查詢參數內。`;

/** AdminShell leave gate (panel.ts): resolves true only when actually closed. */
async function discardGuard(): Promise<boolean> {
  await requestClose();
  return !editorOpen.value;
}

defineExpose({ create, discardGuard });
</script>

<template>
  <div>
    <p class="inline-note">{{ servicesNote }}</p>
    <ModelLimitsCatalog
      v-if="catalog"
      :catalog="catalog"
      :editable="canWrite"
      @saved="() => undefined"
    />
    <section class="panel">
      <div class="list-toolbar">
        <p class="list-summary">共 {{ (data?.total ?? 0).toLocaleString('zh-TW') }} 筆</p>
      </div>
      <div v-if="!data || !data.items.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>目前沒有符合條件的紀錄</h2>
        <p>試著調整篩選條件，或稍後重新整理。</p>
      </div>
      <AdminTable v-else :model="tableModel" :heading-for="(label) => label" :display-value="(value) => value" />
      <AdminPagination
        v-if="data"
        :label="SECTIONS.services.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('services', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('services', offset); store.loadSection(); }"
      />
    </section>

    <AdminEditorDialog
      :open="editorOpen && editor !== null"
      :title="editor?.editing ? '編輯 AI 服務' : editor?.service ? '建立自訂服務設定' : '新增 AI 服務'"
      description="先綁定金鑰、指定模型並設定重試與呼叫限制，再選擇是否設為預設。儲存後可執行連線測試；對話服務會送出 SAY HI 測試推論。"
      :busy="editorBusy"
      :error="editorError"
      @save="save"
      @request-close="requestClose"
    >
      <template v-if="editor">
        <div class="form-field">
          <label for="service-name">服務名稱</label>
          <input id="service-name" v-model="editor.name" type="text" required maxlength="120" placeholder="例如：主要對話服務" :disabled="editorBusy">
        </div>
        <div class="form-field">
          <label for="service-kind">服務類型</label>
          <select id="service-kind" :value="editor.mac ? 'mac' : editor.kind" :disabled="editor.editing || editorBusy" @change="chooseKind">
            <option value="chat">對話</option>
            <option value="transcription">語音轉錄</option>
            <option value="mac">語音轉錄（我的 Mac）</option>
          </select>
          <p v-if="editor.editing" class="field-help">既有服務無法更改類型；如需不同類型，請新增服務。</p>
        </div>
        <div class="form-field">
          <label for="service-url">{{ editor.mac ? 'Mac 位址' : 'API 端點' }}</label>
          <input id="service-url" v-model="editor.baseUrl" type="url" required maxlength="1000" :placeholder="editor.mac ? 'http://100.64.0.10:8766/v1' : 'https://api.example.com/v1'" :disabled="editorBusy" @input="resetModelOptions()">
          <p class="field-help">{{ editor.mac ? '填 Mac 上轉錄服務啟動時顯示的網址。只接受本機、內網或 Tailscale 的 IP 位址。' : endpointHelp }}</p>
        </div>
        <div v-if="!editor.mac" class="form-field">
          <label for="service-protocol">API 格式</label>
          <select id="service-protocol" v-model="editor.protocol" :disabled="editorBusy" @change="resetModelOptions()">
            <option v-for="[value, text] in PROTOCOL_CHOICES" :key="value" :value="value">{{ text }}</option>
          </select>
          <p class="field-help">自動偵測會依端點網址判斷。若金鑰回應 401 / 403，請改選與供應商相符的格式（OpenAI、Gemini 或 OpenAI 相容）。</p>
        </div>
        <div class="form-field">
          <label for="service-key">綁定 API 金鑰</label>
          <select id="service-key" v-model="editor.keyId" required :disabled="editorBusy" @change="resetModelOptions('金鑰已變更，請重新讀取模型清單。')">
            <option v-for="[value, text] in keyChoices()" :key="value" :value="value">{{ text }}</option>
          </select>
          <p class="field-help">下拉清單只包含金鑰名稱與狀態，不會讀取金鑰內容。請先在 AI 金鑰管理新增或設定環境金鑰。<template v-if="editor.mac">這把金鑰要和 Mac 上的 STT_API_KEY 相同。</template></p>
        </div>
        <MacSpeechFields
          v-if="editor.mac"
          :choice="editor.mac"
          :installed="editor.macInstalled"
          :status="editor.modelStatus"
          :status-error="editor.modelStatusError"
          :disabled="editorBusy"
          @change="(choice) => { if (editor) editor.mac = choice; }"
          @check="checkMac"
        />
        <template v-if="!editor.mac">
        <div class="form-field">
          <label for="service-model">模型名稱</label>
          <input id="service-model" v-model="editor.model" type="text" required maxlength="160" placeholder="輸入或選擇供應商提供的模型 ID" :disabled="editorBusy" @input="applyTier">
          <p class="field-help">可直接輸入模型 ID，或按下方「讀取可用模型」從供應商清單選擇；清單會依服務類型過濾，用途未確認的模型會列在「其他模型」。</p>
        </div>
        <div class="form-field">
          <label for="service-model-options">供應商模型清單</label>
          <div class="model-picker-actions">
            <select id="service-model-options" :disabled="!editor.modelOptions.recommended.length && !editor.modelOptions.other.length || editorBusy" @change="pickModel(($event.target as HTMLSelectElement).value)">
              <option value="">選擇讀取到的模型</option>
              <optgroup v-if="editor.modelOptions.recommended.length" :label="editor.kind === 'transcription' ? '適用於語音轉錄' : '適用於對話'">
                <option v-for="item in editor.modelOptions.recommended" :key="item.id" :value="item.id">{{ item.label && item.label !== item.id ? `${item.label}（${item.id}）` : item.id }}</option>
              </optgroup>
              <optgroup v-if="editor.modelOptions.other.length" label="其他模型（用途未確認，請自行判斷）">
                <option v-for="item in editor.modelOptions.other" :key="item.id" :value="item.id">{{ item.label && item.label !== item.id ? `${item.label}（${item.id}）` : item.id }}</option>
              </optgroup>
            </select>
            <button type="button" class="button secondary small" :disabled="editorBusy" @click="loadModels">讀取可用模型</button>
          </div>
          <div class="form-field">
            <label for="service-temp-key">臨時 API Key（選填）</label>
            <input
              id="service-temp-key"
              v-model="editor.temporaryKey"
              type="password"
              maxlength="4096"
              autocomplete="new-password"
              spellcheck="false"
              autocapitalize="none"
              :disabled="editorBusy"
            >
            <p class="field-help">留白時使用上方綁定金鑰。填寫時只隨本次讀取送出，不會儲存或寫入稽核；儲存服務仍需綁定已建立的金鑰。</p>
          </div>
          <p class="field-help model-status" :class="{ error: editor.modelStatusError }" role="status" aria-live="polite">{{ editor.modelStatus }}</p>
        </div>
        <p class="inline-note">呼叫限制在下一次呼叫生效；超過 RPM／TPM 的請求會在伺服器排隊依序送出，不會同時大量呼叫。環境預設服務請先「建立自訂設定」再調整。</p>
        <div class="form-field">
          <label for="service-tier">付費等級</label>
          <select id="service-tier" v-model="editor.tier" :disabled="editorBusy" @change="applyTier">
            <option v-for="[value, text] in tierChoices()" :key="value" :value="value">{{ text }}</option>
          </select>
          <p class="field-help">選擇付費等級後，RPM／TPM／RPD 以「AI 限額目錄」中該等級的原廠數值為準，每次呼叫即時解析、修改目錄立即生效；目錄未公布的項目沿用下方自訂值。選「自訂」則完全使用下方數值。</p>
        </div>
        <div class="form-field">
          <label for="service-retry">失敗重試次數</label>
          <input id="service-retry" v-model="editor.retryCount" type="number" min="0" max="10" step="1" required :disabled="editorBusy">
          <p class="field-help">呼叫失敗（HTTP 408、429、503 或確認尚未送出的連線失敗）時的額外重試次數；其他 5xx 不重試同一服務以免重送可能已處理的請求；若設定備援，仍會切換並可能另產生費用；即時 WebSocket 僅在握手階段、尚未送出設定或音訊前重試；連線成功後不重放設定或音訊串流；0 代表不重試，最多 10 次。</p>
        </div>
        <div class="form-field">
          <label for="service-retry-wait">錯誤等待秒數</label>
          <input id="service-retry-wait" v-model="editor.retryWait" type="number" min="1" max="3600" step="1" required :disabled="editorBusy">
          <p class="field-help">每次重試前的等待秒數；實際等待會隨機落在一半到該秒數之間，避免同時重試再度觸發限流。供應商回傳 Retry-After 時以該值為準。1–3,600 秒。</p>
        </div>
        <div class="form-field">
          <label for="service-rpm">每分鐘請求數（RPM）</label>
          <input id="service-rpm" v-model="editor.rpm" type="number" min="0" max="10000" step="1" required :disabled="editorBusy">
          <p class="field-help">1 分鐘內最多呼叫幾次；超過的請求排隊等待、均勻送出。0 代表不限制。</p>
        </div>
        <div class="form-field">
          <label for="service-tpm">每分鐘 Token 數（TPM）</label>
          <input id="service-tpm" v-model="editor.tpm" type="number" min="0" max="1000000000" step="1" required :disabled="editorBusy">
          <p class="field-help">每分鐘 token 用量上限（依供應商回報的用量計算）；接近上限時新請求排隊等待。0 代表不限制。</p>
        </div>
        <div class="form-field">
          <label for="service-rpd">每日請求數（RPD）</label>
          <input id="service-rpd" v-model="editor.rpd" type="number" min="0" max="1000000000" step="1" required :disabled="editorBusy">
          <p class="field-help">每日請求額度；今日額度用完時僅在服務清單提醒、不攔截呼叫。0 代表不設額度。</p>
        </div>
        </template>
        <label class="check-field"><input v-model="editor.enabled" type="checkbox" :disabled="editorBusy">啟用服務</label>
        <label class="check-field"><input v-model="editor.isDefault" type="checkbox" :disabled="editorBusy">設為此類型的預設服務</label>
        <p v-if="editor.mac" class="inline-note">Mac 連不上時，轉錄會停下來，不會改送雲端。</p>
        <div v-else class="form-field">
          <label for="service-backup">備援服務</label>
          <select id="service-backup" v-model="editor.backupId" :disabled="editorBusy">
            <option v-for="[value, text] in backupChoices()" :key="value" :value="value">{{ text }}</option>
          </select>
          <p class="field-help">主服務無法使用（連線失敗、逾時、金鑰被拒、404、408、429 或 5xx）且自身重試用盡時，自動改用備援服務；內容過長等請求錯誤不會切換。備援可再指定自己的備援、依序嘗試，不可形成循環。每次實際執行的呼叫才計入該服務的 AI 使用紀錄。</p>
          <p v-if="editor.kind === 'transcription'" class="field-help">備援若是不同的模型，AI 校正也會用它重聽可疑的片段；兩個模型互相核對，能找出更多聽錯的字。</p>
        </div>
        <p class="inline-note warning">同一類型只會保留一個預設服務。已有後台設定、但未啟用預設服務時，該能力會停用，不會自動回退到環境設定。環境服務本身無法編輯或刪除。</p>
      </template>
    </AdminEditorDialog>
  </div>
</template>
