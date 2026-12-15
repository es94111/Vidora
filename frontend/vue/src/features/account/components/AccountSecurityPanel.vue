<script setup lang="ts">
/**
 * AccountSecurityPanel — the workspace 帳號能力面板 (A07–A10): device
 * sessions, login activity, revocation and sign-out, composed for mounting
 * inside the workspace shell (§5.1 帳號: SessionMenu /
 * DeviceSessionsDialog / LoginActivityDialog).
 *
 * - A07: a 401 during load or revoke clears the lists once and reports —
 *   nothing is resent and no stale row is repainted.
 * - A09: closing the panel / logout clears the security state and bumps its
 *   request generation, so late responses cannot refill it (M12).
 * - A10: when another tab revokes this identity, the next call converges via
 *   `onUnauthorized` and stops — the backend remains the final authority.
 */
import { computed, onBeforeUnmount, ref } from "vue";
import BaseDialog from "../../../components/BaseDialog.vue";
import { useToast } from "../../../composables/useToast";
import { useTimezone } from "../../../composables/useTimezone";
import { useWorkspaceConfirm } from "../../workspace/confirmation";
import { createAccountApi, type AccountApi } from "../api";
import { createAccountSecurity, type AccountSecurity } from "../security";
import DeviceSessionsDialog from "./DeviceSessionsDialog.vue";
import LoginActivityDialog from "./LoginActivityDialog.vue";
import ApiTokensSection from "./ApiTokensSection.vue";
import ActivityLogSection from "./ActivityLogSection.vue";
import type { ApiTokensApi } from "../api-tokens";
import type { ActivityLogApi } from "../activity-log";

const props = defineProps<{
  /** Injected API double for tests; defaults to the real account client. */
  api?: AccountApi;
  /** Called when the session is no longer valid (workspace sign-in flow). */
  onUnauthorized?: () => void;
  /** Post-logout step; defaults to the legacy page reload (app.ts:6740). */
  afterLogout?: () => void;
  hasWorkspaceDraft?: () => boolean;
  /** Injected API-key client double for tests. */
  apiTokens?: ApiTokensApi;
  activityLog?: ActivityLogApi;
}>();

const toast = useToast();
const time = useTimezone();
const confirmAction = useWorkspaceConfirm();
const open = ref(false);

const security: AccountSecurity = createAccountSecurity({
  api: props.api ?? createAccountApi({
    onUnauthorized: () => {
      security.clear();
      props.onUnauthorized?.();
    },
  }),
  confirm: confirmAction,
  hasWorkspaceDraft: props.hasWorkspaceDraft,
  afterLogout: () => (props.afterLogout ?? (() => window.location.reload()))(),
  notify: (message, isError) => toast.show(isError ? "error" : "success", message),
});

const formatTime = computed(() => (value: unknown) => time.format(value, { withZone: true }));
const formatRelative = computed(() => (value: unknown) => time.formatRelative(value));

async function toggle(): Promise<void> {
  if (open.value) {
    close();
    return;
  }
  open.value = true;
  await security.loadAll();
}

function close(): void {
  open.value = false;
  // A09/M12: closing the dialog drops every cached row immediately.
  security.clear();
}

function logoutEverywhere(): void {
  void security.logout(true);
}

function logout(): void {
  void security.logout(false);
}

onBeforeUnmount(() => {
  security.clear();
});
</script>

<template>
  <div class="account-security-entry">
    <button type="button" class="session-action session-action-security" title="管理帳號安全" @click="toggle">
      <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-shield"/></svg><span>帳號安全</span>
    </button>
    <BaseDialog :open="open" label="帳號安全" class="security-dialog" @request-close="close">
      <DeviceSessionsDialog
        :security="security"
        :format-time="(value) => formatTime(value)"
        :format-relative="(value) => formatRelative(value)"
      />
      <LoginActivityDialog :security="security" :format-time="(value) => formatTime(value)" />
      <ApiTokensSection v-if="open" :api="props.apiTokens" :format-time="(value) => formatTime(value)" />
      <ActivityLogSection v-if="open" :api="props.activityLog" :format-time="(value) => formatTime(value)" />
      <section class="security-global-logout">
        <p>登出會結束這個工作階段；登出所有裝置會讓其他瀏覽器也重新登入，並讓所有 API 金鑰與已授權的 AI 工具失效。</p>
        <button type="button" class="text-button security-logout-everywhere" @click="logoutEverywhere">登出所有裝置</button>
        <button type="button" class="text-button" @click="logout">登出</button>
      </section>
      <template #footer>
        <div class="dialog-footer">
          <button type="button" class="button secondary" @click="close">關閉</button>
        </div>
      </template>
    </BaseDialog>
  </div>
</template>
