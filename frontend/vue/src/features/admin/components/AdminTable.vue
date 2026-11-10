<script setup lang="ts">
/**
 * AdminTable — renders an AdminTableModel with the legacy table semantics
 * (admin.ts:1423-1450): explicit table roles, a card layout below 900px with
 * per-cell column labels (`data-label`), and a keyboard-focusable horizontal
 * scroll region only while it actually scrolls.
 */
import { onBeforeUnmount, onMounted, ref, type Ref } from "vue";
import type { AdminCellModel, AdminTableModel } from "../rowModel";

const props = defineProps<{
  model: AdminTableModel;
  /** Heading treatment: replaces （UTC） with the display-zone label. */
  headingFor: (label: string) => string;
  displayValue: (value: string) => string;
}>();

const wrapRef: Ref<HTMLElement | null> = ref(null);
let observer: ResizeObserver | null = null;

function describeScroller(wrap: HTMLElement): void {
  const scrolls = wrap.scrollWidth > wrap.clientWidth + 1;
  if (scrolls) {
    wrap.setAttribute("tabindex", "0");
    wrap.setAttribute("role", "region");
    wrap.setAttribute("aria-label", `${props.model.caption}，可水平捲動`);
  } else {
    wrap.removeAttribute("tabindex");
    wrap.removeAttribute("role");
    wrap.removeAttribute("aria-label");
  }
}

onMounted(() => {
  const wrap = wrapRef.value;
  if (!wrap || typeof ResizeObserver === "undefined") return;
  observer = new ResizeObserver(() => describeScroller(wrap));
  observer.observe(wrap);
});

onBeforeUnmount(() => {
  observer?.disconnect();
  observer = null;
});

function secondaryLines(cell: AdminCellModel): string[] {
  if (cell.kind !== "lines" || !cell.secondary) return [];
  return cell.secondary.split("\n").filter((line) => line !== "");
}

function quotaPercentOf(cell: Extract<AdminCellModel, { kind: "quota" }>): number | null {
  const { used, limit } = cell;
  if (limit === null || used === null || !Number.isFinite(used) || !Number.isFinite(limit)) return null;
  if (limit === 0) return 100;
  return Math.max(0, Math.min(100, (used / limit) * 100));
}

function actionClass(tone: string | undefined): string {
  if (tone === "danger") return "button danger small";
  if (tone === "subtle-danger") return "button text small subtle-danger";
  return "button text small";
}
</script>

<template>
  <div ref="wrapRef" class="table-scroll" :data-caption="model.caption">
    <table class="data-table" role="table" :data-layout="model.headers.length > 2 ? 'list' : 'pairs'">
      <caption class="sr-only">{{ model.caption }}</caption>
      <thead>
        <tr>
          <th v-for="header in model.headers" :key="header" scope="col">{{ headingFor(header) }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="row in model.rows" :key="row.key">
          <td v-for="(cell, index) in row.cells" :key="index" :data-label="headingFor(model.headers[index] ?? '')">
            <template v-if="cell.kind === 'text'">
              <span :class="cell.mono ? 'cell-mono' : cell.summary ? 'cell-summary' : 'cell-primary'">{{ displayValue(cell.text) }}</span>
            </template>

            <template v-else-if="cell.kind === 'lines'">
              <div>
                <span v-if="cell.badges && cell.badges.length" class="badge-stack">
                  <span v-for="item in cell.badges" :key="item.label" class="badge" :class="item.tone">{{ item.label }}</span>
                </span>
                <span class="cell-primary">{{ displayValue(cell.primary) }}</span>
                <span
                  v-for="(line, lineIndex) in secondaryLines(cell)"
                  :key="lineIndex"
                  :class="cell.monoSecondary ? 'cell-mono' : cell.summary ? 'cell-secondary cell-summary' : 'cell-secondary'"
                >{{ displayValue(line) }}</span>
              </div>
            </template>

            <template v-else-if="cell.kind === 'badges'">
              <div class="badge-stack">
                <span v-for="item in cell.badges" :key="item.label" class="badge" :class="item.tone">{{ item.label }}</span>
                <span v-if="cell.secondary" class="cell-secondary">{{ displayValue(cell.secondary) }}</span>
                <span v-if="cell.note" class="cell-secondary">{{ displayValue(cell.note) }}</span>
              </div>
            </template>

            <template v-else-if="cell.kind === 'quota'">
              <div>
                <span class="quota-label">{{ cell.used === null ? '—' : cell.used.toLocaleString('zh-TW') }} / {{ cell.limit === null ? '不限' : cell.limit.toLocaleString('zh-TW') }}</span>
                <div v-if="quotaPercentOf(cell) !== null" class="quota-track" aria-hidden="true">
                  <div
                    class="quota-fill"
                    :class="{ exceeded: cell.limit !== null && cell.used !== null && cell.used >= cell.limit }"
                    :style="{ width: `${quotaPercentOf(cell) ?? 0}%` }"
                  ></div>
                </div>
                <span class="cell-secondary">UTC 本月 · 請求次數</span>
              </div>
            </template>

            <template v-else-if="cell.kind === 'progress'">
              <div>
                <div class="badge-stack">
                  <span class="badge" :class="cell.badge.tone">{{ cell.badge.label }}</span>
                  <span v-if="cell.note" class="cell-secondary">{{ displayValue(cell.note) }}</span>
                </div>
                <div v-if="cell.percent !== null" class="job-progress" aria-hidden="true">
                  <div class="job-progress-fill" :style="{ width: `${cell.percent}%` }"></div>
                </div>
              </div>
            </template>

            <template v-else>
              <div class="row-actions">
                <template v-for="(action, actionIndex) in cell.actions" :key="actionIndex">
                  <a
                    v-if="action.href"
                    class="button text small"
                    :class="action.tone === 'subtle-danger' ? 'subtle-danger' : ''"
                    :href="action.href"
                    :download="action.download ? '' : undefined"
                    :aria-label="action.ariaLabel"
                    :aria-disabled="action.disabled ? 'true' : undefined"
                  >{{ action.label }}</a>
                  <button
                    v-else
                    type="button"
                    :class="actionClass(action.tone)"
                    :disabled="action.disabled"
                    @click="action.run?.()"
                  >{{ action.label }}</button>
                </template>
              </div>
            </template>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
