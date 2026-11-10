<script setup lang="ts">
/**
 * TimezoneToggle — the shared display-zone select (計畫 U02, X18).
 *
 * Markup is the legacy timezone.ts mount() output verbatim (host
 * [data-timezone-toggle] + "時間" label + the "日期時間顯示時區" select with
 * the two supported zones). The service keeps the ms/UTC server contract and
 * the U03 edit-draft guard; only display formatting follows the selection.
 */
import { computed } from "vue";
import { useTimezone } from "../composables/useTimezone";
import { TIMEZONE_IDS, type TimezoneId } from "../core/time";

const time = useTimezone();

const selected = computed<TimezoneId>(() => time.zone.value);

function onChange(event: Event): void {
  const control = event.target;
  if (control instanceof HTMLSelectElement) time.set(control.value);
}
</script>

<template>
  <label class="timezone-toggle" data-timezone-toggle>
    <span>時間</span>
    <select aria-label="日期時間顯示時區" :value="selected" @change="onChange">
      <option
        v-for="zone in TIMEZONE_IDS"
        :key="zone"
        :value="zone"
      >{{ zone === "UTC" ? "UTC" : "台灣 UTC+8" }}</option>
    </select>
  </label>
</template>

<style src="./timezone.css"></style>
