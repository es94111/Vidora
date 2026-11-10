<script setup lang="ts">
/**
 * OverviewPanel — read-only 報表 (admin.ts:1452-1501 renderOverview +
 * :1503-1527 renderTrend). W12 只讀先行: no mutations at all.
 *
 * X28: a null success rate / token count renders "—" (the caption says
 * unknown values are not estimated); no figure is invented.
 */
import { computed, type ComputedRef } from "vue";
import AdminTable from "../AdminTable.vue";
import { usePanelContext, payloadOf } from "../../panel";
import { kindLabel, number, protocolLabel, serviceCallLimits, sourceLabel } from "../../format";
import { badge, cellLines, type AdminCellModel, type AdminTableModel } from "../../rowModel";
import type { AdminOverviewData, AdminServiceRow } from "../../types";

const { store, navigate } = usePanelContext();

const data: ComputedRef<AdminOverviewData | null> = computed(() => payloadOf(store.sectionResult, "overview"));

const period: ComputedRef<string> = computed(() => `${number(data.value?.periodDays ?? null)} 天`);

function metricValue(value: number | null, suffix = ""): string {
  return value === null ? "—" : `${number(value)}${suffix}`;
}

const serviceTable: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "AI 服務配置",
  headers: ["服務", "類型 / 模型", "設定來源", "目前狀態"],
  rows: (data.value?.services ?? []).map((service: AdminServiceRow) => ({
    key: service.id,
    cells: [
      cellLines(service.name, service.baseUrl),
      cellLines(kindLabel(service.kind), `${service.model} · ${protocolLabel(service.protocol)}`),
      { kind: "text", text: sourceLabel(service.source) },
      serviceStateCell(service),
    ],
  })),
}));

function serviceStateCell(service: AdminServiceRow): AdminCellModel {
  const badges: ReturnType<typeof badge>[] = [];
  if (service.effective) badges.push(badge("目前生效", "ok"));
  else if (!service.enabled) badges.push(badge("已停用"));
  else if (!service.keyAvailable) badges.push(badge("金鑰不可用", "warning"));
  else badges.push(badge("待命"));
  if (service.isDefault) badges.push(badge("預設", "teal"));
  return { kind: "badges", badges, note: serviceCallLimits(service, undefined) };
}

interface TrendDay {
  day: string;
  requests: number;
  errors: number;
}

const trend: ComputedRef<TrendDay[]> = computed(() =>
  (data.value?.trend ?? []).map((point) => ({
    day: point.day,
    requests: point.requests ?? 0,
    errors: point.errors ?? 0,
  })),
);

const trendMax: ComputedRef<number> = computed(() =>
  Math.max(1, ...trend.value.flatMap((item) => [item.requests, item.errors])),
);

function barHeight(value: number): string {
  return `${Math.max(0, Math.min(100, (value / trendMax.value) * 100))}%`;
}

const axisDays: ComputedRef<string[]> = computed(() => {
  const items = trend.value;
  if (!items.length) return [];
  return [items[0].day, items[Math.floor((items.length - 1) / 2)].day, items[items.length - 1].day];
});

const trendTable: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "每日 AI 請求與錯誤",
  headers: ["日期（UTC）", "請求數", "錯誤數"],
  rows: trend.value.map((item) => ({
    key: item.day,
    cells: [
      { kind: "text", text: item.day },
      { kind: "text", text: number(item.requests) },
      { kind: "text", text: number(item.errors) },
    ],
  })),
}));

const trendPeak: ComputedRef<number> = computed(() => Math.max(...trend.value.map((item) => item.requests), 0));
</script>

<template>
  <div v-if="data">
    <div class="metrics-grid">
      <div class="metric">
        <p class="metric-label"><span class="metric-dot"></span>AI 請求</p>
        <strong class="metric-value">{{ metricValue(data.stats.requests) }}</strong>
        <p class="metric-caption">近 {{ period }} · 包含所有請求狀態</p>
      </div>
      <div class="metric warning">
        <p class="metric-label"><span class="metric-dot"></span>服務錯誤</p>
        <strong class="metric-value">{{ metricValue(data.stats.errors) }}</strong>
        <p class="metric-caption">近 {{ period }} · 待追蹤與已處理</p>
      </div>
      <div class="metric">
        <p class="metric-label"><span class="metric-dot"></span>AI 請求成功率</p>
        <strong class="metric-value">{{ data.stats.successRate === null ? '—' : `${number(data.stats.successRate)}%` }}</strong>
        <p class="metric-caption">近 {{ period }} · 伺服器彙總</p>
      </div>
      <div class="metric">
        <p class="metric-label"><span class="metric-dot"></span>進行中的工作</p>
        <strong class="metric-value">{{ metricValue(data.stats.activeJobs) }}</strong>
        <p class="metric-caption">跨使用者 · 排隊與執行中</p>
      </div>
    </div>

    <div class="overview-grid">
      <section class="panel">
        <div class="panel-heading">
          <div>
            <h2>AI 請求趨勢</h2>
            <p>近 {{ period }} · 每日請求與錯誤數</p>
          </div>
        </div>
        <div v-if="!trend.length" class="empty-state">
          <span class="empty-symbol" aria-hidden="true">◫</span>
          <h2>尚無每日用量數據</h2>
          <p>開始使用 AI 服務後，實際的請求趨勢將顯示於此。 </p>
        </div>
        <div v-else class="chart-wrap">
          <div class="chart-legend">
            <span><i class="legend-dot"></i>請求</span>
            <span><i class="legend-dot error"></i>錯誤</span>
          </div>
          <div class="trend-chart" aria-hidden="true">
            <div
              v-for="item in trend"
              :key="item.day"
              class="trend-column"
              :title="`${item.day} UTC：${number(item.requests)} 次請求、${number(item.errors)} 個錯誤`"
            >
              <span class="trend-bar" :style="{ height: barHeight(item.requests) }"></span>
              <span class="trend-bar error" :style="{ height: barHeight(item.errors) }"></span>
            </div>
          </div>
          <div class="chart-axis">
            <span v-for="day in axisDays" :key="day">{{ day }} UTC</span>
          </div>
          <p class="chart-summary">每日最高 {{ number(trendPeak) }} 次請求；完整數值可展開下方表格。</p>
          <details class="chart-data">
            <summary>查看每日數據表</summary>
            <AdminTable :model="trendTable" :heading-for="(label) => label" :display-value="(value) => value" />
          </details>
        </div>
      </section>

      <section class="panel">
        <div class="panel-heading">
          <div>
            <h2>工作區資源</h2>
            <p>真實用量，不推估 API 費用</p>
          </div>
        </div>
        <div class="overview-meta">
          <dl>
            <div><dt>使用者總數</dt><dd>{{ number(data.stats.users) }}</dd></div>
            <div><dt>啟用中的使用者</dt><dd>{{ number(data.stats.enabledUsers) }}</dd></div>
            <div><dt>輸入 Token</dt><dd>{{ number(data.stats.inputTokens) }}</dd></div>
            <div><dt>輸出 Token</dt><dd>{{ number(data.stats.outputTokens) }}</dd></div>
          </dl>
          <p class="inline-note">Token 僅計入供應商有回報的數據；未提供以「—」表示。不換算或推估實際帳單金額。</p>
          <div class="quick-links">
            <a class="button text small" href="#usage" @click.prevent="navigate('usage')">查看使用紀錄 →</a>
            <a class="button text small" href="#errors" @click.prevent="navigate('errors')">檢查錯誤 →</a>
          </div>
        </div>
      </section>
    </div>

    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>AI 服務配置</h2>
          <p>有效的預設服務決定目前可使用的能力</p>
        </div>
        <a class="button text small" href="#services" @click.prevent="navigate('services')">管理服務 →</a>
      </div>
      <div v-if="!data.services.length" class="empty-state">
        <span class="empty-symbol" aria-hidden="true">◫</span>
        <h2>尚未設定 AI 服務</h2>
        <p>請前往 AI 服務管理新增服務，或檢查部署環境設定。</p>
      </div>
      <AdminTable v-else :model="serviceTable" :heading-for="(label) => label" :display-value="(value) => value" />
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
