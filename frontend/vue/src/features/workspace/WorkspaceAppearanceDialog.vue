<script setup lang="ts">
import BaseDialog from "../../components/BaseDialog.vue";
import TimezoneToggle from "../../components/TimezoneToggle.vue";
import { THEME_MODE_LABEL, useTheme, type ThemeMode } from "../../composables/useTheme";

withDefaults(defineProps<{ open: boolean }>(), { open: false });
const emit = defineEmits<{ "request-close": [] }>();
const theme = useTheme();
const modes: ThemeMode[] = ["auto", "light", "dark"];
</script>

<template>
  <BaseDialog :open="open" label="外觀設定" @request-close="emit('request-close')">
    <section class="workspace-settings-section" aria-labelledby="workspaceThemeHeading">
      <h3 id="workspaceThemeHeading">顯示主題</h3>
      <p class="workspace-settings-help">選擇深色、亮色，或跟隨裝置的系統外觀。</p>
      <div class="workspace-choice-list" role="group" aria-label="顯示主題">
        <button
          v-for="mode in modes"
          :key="mode"
          class="workspace-choice-button"
          type="button"
          :aria-pressed="theme.mode.value === mode ? 'true' : 'false'"
          @click="theme.setMode(mode)"
        >{{ THEME_MODE_LABEL[mode] }}</button>
      </div>
    </section>
    <section class="workspace-settings-section" aria-labelledby="workspaceTimezoneHeading">
      <h3 id="workspaceTimezoneHeading">顯示時區</h3>
      <TimezoneToggle />
    </section>
  </BaseDialog>
</template>

<style src="../../components/theme.css"></style>
