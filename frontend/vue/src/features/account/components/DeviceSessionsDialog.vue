<script setup lang="ts">
/**
 * DeviceSessionsDialog — the workspace 登入裝置管理 panel (A08).
 *
 * Copy and behaviour follow app.ts:6552-6596 / :6713-6735 verbatim: the
 * caller's own session shows the 目前裝置 badge and carries no revoke
 * button ("撤銷不誤清目前 session"), 其他 session revoke via one confirmation
 * each, and the list refreshes from the server after every action.
 */
import { computed, type ComputedRef } from "vue";
import { deviceSummary, sessionMetaLine, type AccountSecurity } from "../security";
import type { AccountUserSession } from "../types";

const props = defineProps<{
  security: AccountSecurity;
  /** Relative/absolute time formatter (shared timezone service). */
  formatTime: (value: unknown) => string;
  formatRelative: (value: unknown) => string;
}>();

const sessions: ComputedRef<AccountUserSession[]> = computed(() => props.security.sessions.value);
const canRevokeOthers: ComputedRef<boolean> = computed(() =>
  sessions.value.filter((item) => !item.current).length > 0);
</script>

<template>
  <section class="security-section">
    <div class="security-section-head">
      <div>
        <h3>登入裝置</h3>
        <p>管理已登入的裝置與工作階段；登出其他裝置不會影響目前這個工作階段。</p>
      </div>
      <button
        type="button"
        class="text-button"
        :disabled="!canRevokeOthers || security.busy.value"
        @click="security.revokeOthers()"
      >登出其他裝置</button>
    </div>
    <p class="security-status" role="status">{{ security.sessionsStatus.value === 'loading' ? '正在載入已登入的裝置…' : (security.sessionsError.value?.message ?? '') }}</p>
    <ul class="security-list" :aria-busy="security.sessionsStatus.value === 'loading' ? 'true' : 'false'">
      <li v-if="!sessions.length" class="security-empty">目前沒有其他已登入的裝置。</li>
      <li v-for="item in sessions" :key="item.jti" class="security-item">
        <div class="security-item-main">
          <strong>
            {{ deviceSummary(item.device) }}
            <span v-if="item.current" class="security-badge">目前裝置</span>
          </strong>
          <span>{{ sessionMetaLine(item) }}</span>
          <span>最近活動：{{ formatRelative(item.lastActiveAt) || '未知' }} · 登入時間：{{ formatTime(item.createdAt) }}</span>
        </div>
        <button
          v-if="!item.current"
          type="button"
          class="text-button"
          :disabled="security.busy.value"
          @click="security.revokeOne(item.jti)"
        >登出</button>
      </li>
    </ul>
  </section>
</template>
