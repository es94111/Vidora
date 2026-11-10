<script setup lang="ts">
/**
 * LoginActivityDialog — the workspace 登入活動 panel (A07/A10).
 *
 * Copy follows app.ts:6598-6676 verbatim: risk badges (高風險/請留意),
 * reason + flag labels, and the empty state「最近 30 天沒有登入紀錄。」.
 */
import { computed, type ComputedRef } from "vue";
import {
  deviceSummary,
  LOGIN_ACTIVITY_FLAGS,
  LOGIN_ACTIVITY_REASONS,
  type AccountSecurity,
} from "../security";
import type { AccountLoginActivity } from "../types";

const props = defineProps<{
  security: AccountSecurity;
  formatTime: (value: unknown) => string;
}>();

const events: ComputedRef<AccountLoginActivity[]> = computed(() => props.security.activity.value);

function title(item: AccountLoginActivity): string {
  return item.status === "success" ? "登入成功" : "登入失敗";
}

function deviceLine(item: AccountLoginActivity): string {
  return `${deviceSummary(item.device)} · ${item.ipAddress || "IP 未記錄"} · ${item.locationLabel || "位置未知"}`;
}

function reasonText(item: AccountLoginActivity): string {
  return `原因：${LOGIN_ACTIVITY_REASONS[item.reason ?? ""] || (item.reason ?? "")}`;
}

function flagLabels(item: AccountLoginActivity): string[] {
  return item.flags
    .filter((flag) => LOGIN_ACTIVITY_FLAGS[flag])
    .map((flag) => LOGIN_ACTIVITY_FLAGS[flag]);
}
</script>

<template>
  <section class="security-section">
    <div class="security-section-head">
      <div>
        <h3>登入活動</h3>
        <p>最近 30 天的登入成功與失敗紀錄。</p>
      </div>
    </div>
    <p class="security-status" role="status">{{ security.activityStatus.value === 'loading' ? '正在載入登入活動…' : (security.activityError.value?.message ?? '') }}</p>
    <ul class="security-list" :aria-busy="security.activityStatus.value === 'loading' ? 'true' : 'false'">
      <li v-if="!events.length" class="security-empty">最近 30 天沒有登入紀錄。</li>
      <li
        v-for="(item, index) in events"
        :key="index"
        class="security-item"
        :class="item.risk === 'high' ? 'security-risk-high' : item.risk === 'warning' ? 'security-risk-warning' : ''"
      >
        <div class="security-item-main">
          <strong>
            {{ title(item) }}
            <span
              v-if="item.risk !== 'normal'"
              class="security-badge security-risk-badge"
              :class="item.risk === 'high' ? 'is-high' : 'is-warning'"
            >{{ item.risk === 'high' ? '高風險' : '請留意' }}</span>
          </strong>
          <span>{{ deviceLine(item) }}</span>
          <span>{{ formatTime(item.createdAt) }}</span>
          <span v-if="item.status === 'failed' && item.reason">{{ reasonText(item) }}</span>
          <span v-if="flagLabels(item).length" class="security-flags">
            <span v-for="label in flagLabels(item)" :key="label" class="security-flag">{{ label }}</span>
          </span>
        </div>
      </li>
    </ul>
  </section>
</template>
