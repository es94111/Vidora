<script setup lang="ts">
/**
 * HealthPanel — 系統健康 (admin.ts:2950-2975 renderHealth): local readiness
 * only ("此處不是外部 AI 服務的即時健康探測").
 */
import { computed, type ComputedRef } from "vue";
import AdminTable from "../AdminTable.vue";
import { usePanelContext, payloadOf } from "../../panel";
import { bytes, statusBadgeLabel } from "../../format";
import { badge, cellLines, type AdminTableModel } from "../../rowModel";
import type { AdminHealthData } from "../../types";

const { store, clock, navigate } = usePanelContext();

const data: ComputedRef<AdminHealthData | null> = computed(() => payloadOf(store.sectionResult, "health"));

const checksTable: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "檢查項目",
  headers: ["檢查項目", "狀態"],
  rows: (data.value?.checks ?? []).map((check) => {
    const [label, tone] = statusBadgeLabel(check.status);
    return {
      key: check.name,
      cells: [
        cellLines(check.name, check.detail),
        { kind: "badges", badges: [badge(label, tone as "ok" | "warning" | "error" | "teal" | "muted")] },
      ],
    };
  }),
}));
</script>

<template>
  <div v-if="data">
    <section class="panel health-summary">
      <span class="health-orb" :class="{ warning: data.status !== 'ok' }" aria-hidden="true">{{ data.status === 'ok' ? '✓' : '!' }}</span>
      <div>
        <h2>{{ data.status === 'ok' ? '本機系統檢查正常' : '有設定或資源需要留意' }}</h2>
        <p>檢查時間：{{ clock.format(data.checkedAt) }} {{ clock.label() }} · 僅檢查本機狀態，不會執行外部推論。</p>
      </div>
    </section>

    <div class="storage-grid">
      <section class="panel storage-card">
        <h3>儲存空間總計</h3>
        <strong>{{ bytes(data.storage.totalBytes) }}</strong>
        <p>部署所在磁碟</p>
      </section>
      <section class="panel storage-card">
        <h3>可用空間</h3>
        <strong>{{ bytes(data.storage.freeBytes) }}</strong>
        <p>剩餘容量</p>
      </section>
      <section class="panel storage-card">
        <h3>SQLite 資料庫</h3>
        <strong>{{ bytes(data.storage.databaseBytes) }}</strong>
        <p>目前資料庫檔案大小</p>
      </section>
    </div>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>檢查項目</h2>
          <p>外部 AI 端點如需驗證，請至 AI 服務執行連線測試</p>
        </div>
        <a class="button text small" href="#services" @click.prevent="navigate('services')">AI 服務 →</a>
      </div>
      <div v-if="!data.checks.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>尚無檢查結果</h2>
        <p>請稍後重新整理。</p>
      </div>
      <AdminTable v-else :model="checksTable" :heading-for="(label) => label" :display-value="(value) => value" />
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
