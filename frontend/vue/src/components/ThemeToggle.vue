<script setup lang="ts">
/**
 * ThemeToggle — the shared light/dark/auto switch (計畫 U01, X17).
 *
 * Markup is the legacy [data-theme-toggle] button verbatim (theme.ts
 * syncButtons keeps the aria-label / title / data-mode contract); the service
 * only takes over *subsequent* switching — the saved mode before first paint
 * stays theme-boot's job on legacy shells (X17, "theme-boot 既有職責不變").
 * The sheet is static/theme.css verbatim so every page keeps the same widget
 * and the single light-palette flip.
 */
import { computed, onMounted, ref } from "vue";
import { themeToggleLabel, useTheme, type ThemeMode } from "../composables/useTheme";

const theme = typeof window === "undefined" ? null : useTheme();
const mounted = ref(false);
onMounted(() => { mounted.value = true; });

const mode = computed<ThemeMode>(() => mounted.value ? theme?.mode.value ?? "auto" : "auto");
const label = computed(() => mounted.value ? themeToggleLabel(mode.value) : "切換顯示主題");
</script>

<template>
  <button
    class="theme-toggle"
    data-theme-toggle
    :data-mode="mode"
    type="button"
    :aria-label="label"
    :title="label"
    @click="theme?.cycleMode()"
  >
    <svg class="theme-toggle-icon" viewBox="0 0 24 24" aria-hidden="true" focusable="false"><g class="theme-glyph theme-glyph-auto"><rect x="3" y="4.5" width="18" height="12.5" rx="2"/><path d="M9 21h6M12 17v4"/></g><g class="theme-glyph theme-glyph-light"><circle cx="12" cy="12" r="4"/><path d="M12 3v2.2M12 18.8V21M3 12h2.2M18.8 12H21M5.6 5.6l1.6 1.6M16.8 16.8l1.6 1.6M18.4 5.6l-1.6 1.6M7.2 16.8l-1.6 1.6"/></g><g class="theme-glyph theme-glyph-dark"><path d="M20.5 14.8A8.5 8.5 0 0 1 9.2 3.5 8.5 8.5 0 1 0 20.5 14.8z"/></g></svg>
  </button>
</template>

<style src="./theme.css"></style>
