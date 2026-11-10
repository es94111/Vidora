<script setup lang="ts">
/**
 * UsersPanel — 使用者管理 (admin.ts:1878-1903 rows, :2276-2323 user editor,
 * :2325-2343 membership settings).
 *
 * - M02: 新增／編輯（含停用確認）／配額／撤銷登入 with the legacy confirm
 *   copy; staff rows are read-only for operators (canManageUser) and their
 *   enabled checkbox stays locked.
 * - M12: revoking your own account's sessions ends the admin session via
 *   setAuthGate copy「你已撤銷目前帳號的所有登入，請重新登入。」.
 * - X28: monthly_limit blank = 不限次數 (null) and never becomes 0.
 */
import { computed, ref, watch, type ComputedRef, type Ref } from "vue";
import AdminTable from "../AdminTable.vue";
import AdminFilters from "../AdminFilters.vue";
import AdminPagination from "../AdminPagination.vue";
import AdminEditorDialog from "../AdminEditorDialog.vue";
import UserSharesBody from "./UserSharesBody.vue";
import { payloadOf, usePanelContext } from "../../panel";
import { userRow, USER_HEADERS, type UserRowContext } from "../../rows";
import { ROLE_LABELS, SECTIONS, FILTERS } from "../../sections";
import { parseQuota } from "../../validate";
import type { AdminTableModel } from "../../rowModel";
import type { AdminListPayload, AdminMembershipSettings, AdminUserRow } from "../../types";

const { store, ui, clock, runAction, navigate } = usePanelContext();

const data: ComputedRef<AdminListPayload<AdminUserRow> | null> = computed(() => payloadOf(store.sectionResult, "users"));
const membership: ComputedRef<AdminMembershipSettings | null> = computed(() => store.sectionExtra?.membership ?? null);

const isFullAdmin: ComputedRef<boolean> = computed(() => store.session?.adminRole === "admin");

const rowContext: ComputedRef<UserRowContext> = computed(() => ({
  clock,
  sessionRole: store.session?.adminRole ?? "",
  sessionEmail: store.session?.email ?? null,
  capabilities: store.session?.adminCapabilities ?? [],
}));

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: SECTIONS.users.title,
  headers: USER_HEADERS,
  rows: (data.value?.items ?? []).map((user) => userRow(user, rowContext.value, handlers)),
}));

const page = computed(() => store.pageState("users"));

/* ── editor (short-lived form state, §5.2) ───────────────────────────── */

interface EditorState {
  user: AdminUserRow | null;
  email: string;
  displayName: string;
  monthlyLimit: string;
  enabled: boolean;
  staff: boolean;
  membershipRole: string;
  baseline: string;
}

const editorOpen = ref(false);
const editorBusy = ref(false);
const editorError: Ref<string> = ref("");
const editor: Ref<EditorState | null> = ref(null);

function editorSnapshot(state: EditorState): string {
  return JSON.stringify([state.email, state.displayName, state.monthlyLimit, state.enabled, state.membershipRole]);
}

function openEditor(user: AdminUserRow | null): void {
  const staff = Boolean(user?.adminRole || user?.isAdmin);
  const state: EditorState = {
    user,
    email: user?.email ?? "",
    displayName: user?.displayName ?? "",
    monthlyLimit: user?.monthlyLimit === null || user?.monthlyLimit === undefined ? "" : String(user.monthlyLimit),
    enabled: staff || (user ? user.enabled : true),
    staff,
    membershipRole: user?.membershipRole || "user",
    baseline: "",
  };
  state.baseline = editorSnapshot(state);
  editor.value = state;
  editorError.value = "";
  editorOpen.value = true;
  store.guards.editorOpen = true;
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
  editorOpen.value = false;
  store.guards.editorOpen = false;
  editor.value = null;
  editorError.value = "";
}

function clearSensitive(): void {
  // No server secrets in this form (M03 covers keys); typed input still
  // clears on close so nothing lingers in a stale component instance (M12).
  if (editor.value && !editorBusy.value) editor.value.monthlyLimit = "";
}

async function save(): Promise<void> {
  const state = editor.value;
  if (!state || editorBusy.value) return;
  editorBusy.value = true;
  store.guards.editorBusy = true;
  editorError.value = "";
  try {
    const body = {
      display_name: state.displayName.trim(),
      enabled: state.staff ? true : state.enabled,
      monthly_limit: parseQuota(state.monthlyLimit),
      ...(isFullAdmin.value && !state.staff ? { membership_role: state.membershipRole } : {}),
      ...(state.user ? {} : { email: state.email.trim() }),
    };
    if (state.user && !state.user.isAdmin && state.user.enabled && !body.enabled) {
      const accepted = await ui.confirm.confirm(
        "停用此使用者？",
        `${state.user.email} 將無法繼續使用工作區。既有影片與檔案仍會保留，可隨時重新啟用帳號。`,
        "確認停用",
      );
      if (!accepted) return;
    }
    await ui.api.saveUser(state.user, body);
    closeEditor();
    store.showNotice("變更已儲存。");
    await store.loadSection();
  } catch (cause) {
    editorError.value = cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  } finally {
    editorBusy.value = false;
    store.guards.editorBusy = false;
  }
}

/* ── membership settings (full admin only, admin.ts:2325-2343) ───────── */

const registrationOpen = ref(true);
const membershipBusy = ref(false);

watch(membership, (value) => {
  registrationOpen.value = value?.registrationOpen ?? true;
}, { immediate: true });

async function saveMembership(): Promise<void> {
  if (membershipBusy.value || !isFullAdmin.value) return;
  membershipBusy.value = true;
  try {
    await ui.api.saveMembershipSettings({ registration_open: registrationOpen.value });
    store.showNotice("已更新註冊政策。");
    await store.loadSection();
  } catch (cause) {
    store.showNotice(cause instanceof Error ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。", true);
  } finally {
    membershipBusy.value = false;
  }
}

/* ── row handlers (admin.ts:1882-1901) ───────────────────────────────── */

const handlers = {
  edit(user: AdminUserRow) {
    openEditor(user);
  },
  showActivity(email: string) {
    store.setFilters("activity", { owner: email });
    navigate("activity");
  },
  manageShares(user: AdminUserRow) {
    if (store.session?.adminRole !== "admin") return;
    ui.detail.show(`${user.email} · 管理分享`, [{ label: "使用者", value: user.email }], UserSharesBody, { email: user.email });
  },
  revokeSessions(user: AdminUserRow) {
    const self = user.email === store.session?.email;
    void runAction(`revoke:${user.email}`, {
      title: "撤銷此使用者的所有登入？",
      message: `${user.email} 的所有裝置將需要重新登入。此操作不會刪除帳號、影片或檔案。${self ? "\n這也包含你目前的管理員工作階段。" : ""}`,
      label: "確認執行",
      destructive: true,
      call: () => ui.api.revokeUserSessions(user.email),
      success: "已撤銷此帳號的所有登入。",
      reload: !self,
      after: () => {
        if (self) {
          store.logoutLocal();
          store.setGate({ title: "請先登入", message: "你已撤銷目前帳號的所有登入，請重新登入。", retryable: true });
        }
      },
    });
  },
};

function create(): void {
  if (!store.canWrite("users.write") || editorOpen.value) return;
  openEditor(null);
}

function onFilters(values: Record<string, string>): void {
  store.setFilters("users", values);
  void store.loadSection();
}

function summary(): string {
  const list = data.value;
  if (!list) return "";
  const first = list.total ? list.offset + 1 : 0;
  const last = list.offset + list.items.length;
  return list.total
    ? `共 ${list.total.toLocaleString("zh-TW")} 筆 · 顯示 ${first.toLocaleString("zh-TW")}–${last.toLocaleString("zh-TW")} 筆`
    : "共 0 筆";
}

const staff = computed(() => Boolean(editor.value?.staff));

/** AdminShell leave gate (panel.ts): resolves true only when actually closed. */
async function discardGuard(): Promise<boolean> {
  await requestClose();
  return !editorOpen.value;
}

defineExpose({ create, discardGuard });
</script>

<template>
  <div>
    <p class="inline-note">管理角色由部署環境授權，無法在此授予或移除；營運僅可編輯一般使用者，唯讀角色顯示遮蔽紀錄。額度按 UTC 月份計算；留白代表不限次數，0 代表禁止新 AI 請求。</p>

    <section v-if="isFullAdmin && membership !== null" class="panel membership-policy">
      <div class="panel-heading">
        <div>
          <h2>註冊設定</h2>
          <p>關閉註冊只會阻擋新帳號；既有啟用帳號仍可登入。</p>
        </div>
      </div>
      <div class="form-grid">
        <label class="check-field">
          <input v-model="registrationOpen" type="checkbox">
          開放新帳號註冊
        </label>
      </div>
      <button type="button" class="button primary small" :disabled="membershipBusy" @click="saveMembership">儲存會員政策</button>
    </section>

    <section class="panel">
      <AdminFilters
        section="users"
        :specs="FILTERS.users"
        :values="page.filters"
        :label="SECTIONS.users.title"
        @apply="onFilters"
        @reset="store.resetFilters('users'); store.loadSection()"
      />
      <div class="list-toolbar">
        <p class="list-summary">{{ summary() }}</p>
      </div>
      <div v-if="!data || !data.items.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>目前沒有符合條件的紀錄</h2>
        <p>使用「新增使用者」授權帳號，或調整搜尋關鍵字。</p>
      </div>
      <AdminTable
        v-else
        :model="tableModel"
        :heading-for="(label) => label"
        :display-value="(value) => value"
      />
      <AdminPagination
        v-if="data"
        :label="SECTIONS.users.title"
        :total="data.total"
        :limit="data.limit"
        :offset="data.offset"
        :item-count="data.items.length"
        @update:limit="(limit) => { store.setPageSize('users', limit); store.loadSection(); }"
        @update:offset="(offset) => { store.setOffset('users', offset); store.loadSection(); }"
      />
    </section>

    <AdminEditorDialog
      :open="editorOpen && editor !== null"
      :title="editor?.user ? '編輯使用者' : '新增使用者'"
      description="停用不刪除既有資料。所有成員（含登入訪客）共用同一套「每月 AI 請求額度」。"
      :busy="editorBusy"
      :error="editorError"
      @save="save"
      @request-close="requestClose"
      @clear-sensitive="clearSensitive"
    >
      <template v-if="editor">
        <div class="form-field">
          <label for="user-email">Google 帳號電子郵件</label>
          <input id="user-email" v-model="editor.email" type="email" required maxlength="254" autocomplete="off" :disabled="Boolean(editor.user) || editorBusy">
        </div>
        <div class="form-field">
          <label for="user-name">顯示名稱</label>
          <input id="user-name" v-model="editor.displayName" type="text" maxlength="120" autocomplete="off" :disabled="editorBusy">
        </div>
        <div class="form-field">
          <label for="user-limit">每月 AI 請求額度</label>
          <input id="user-limit" v-model="editor.monthlyLimit" type="number" min="0" max="1000000000" step="1" placeholder="不限次數" :disabled="editorBusy">
          <p class="field-help">留白＝不限次數；0＝禁止新 AI 請求。依 UTC 月份計算，清理紀錄不會重設用量。</p>
        </div>
        <label class="check-field">
          <input v-model="editor.enabled" type="checkbox" :disabled="staff || editorBusy">
          {{ staff ? '部署角色必須維持啟用（唯讀）' : '允許此帳號登入' }}
        </label>
        <p class="inline-note">{{ staff ? `部署角色：${ROLE_LABELS[editor.user?.adminRole ?? ''] || '完整管理員'}（由部署環境指定，無法在此變更）。` : '部署管理角色只能透過環境設定授予，無法在此提升。' }}</p>
        <div v-if="isFullAdmin && !staff" class="form-field">
          <label for="user-role">產品會員身分</label>
          <select id="user-role" v-model="editor.membershipRole" :disabled="editorBusy">
            <option value="user">使用者</option>
            <option value="guest">登入訪客</option>
          </select>
        </div>
      </template>
    </AdminEditorDialog>
  </div>
</template>
