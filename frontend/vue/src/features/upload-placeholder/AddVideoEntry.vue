<script setup lang="ts">
/**
 * AddVideoEntry — 新增學習影片／貼上網址匯入入口 (W08 wiring).
 *
 * Legacy entries `#newVideoButton` / `#emptyCreateButton` /
 * `#emptyUrlImportButton` all open `showUrlImportDialog()` on the URL tab
 * (app.ts:5973-5975); the button chrome and copy stay verbatim and the W07
 * disabled placeholder is gone. The entry only announces intent — transfers
 * live in the app-level upload service (§5.1/§5.2), never in this button.
 */
const props = withDefaults(defineProps<{
  label: string;
  variant?: "new-video" | "primary" | "text";
  icon?: "" | "plus" | "arrow-right";
}>(), {
  variant: "primary",
  icon: "",
});

const emit = defineEmits<{ activate: [] }>();
</script>

<template>
  <button
    :class="props.variant === 'new-video' ? 'new-video-button' : props.variant === 'text' ? 'text-button empty-url-import' : 'primary-button'"
    type="button"
    :title="props.variant === 'new-video' ? props.label : undefined"
    @click="emit('activate')"
  >
    <svg v-if="props.icon === 'plus'" class="icon" aria-hidden="true" focusable="false"><use href="#i-plus"/></svg>
    <span :class="props.variant === 'new-video' ? 'new-video-label' : undefined">{{ props.label }}</span>
    <svg v-if="props.icon === 'arrow-right'" class="icon" aria-hidden="true" focusable="false"><use href="#i-arrow-right"/></svg>
  </button>
</template>
